package preflight

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"

	"github.com/kubetide/kubetide/internal/k8s"
	corev1 "k8s.io/api/core/v1"
	policyv1 "k8s.io/api/policy/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type CheckResult struct {
	Name    string `json:"name"`
	Status  string `json:"status"` // pass, fail, warn
	Message string `json:"message"`
}

type Results struct {
	Checks  []CheckResult `json:"checks"`
	Passed  bool          `json:"passed"`
	Summary string        `json:"summary"`
}

func Run(ctx context.Context, client *k8s.ClusterClient, apiEndpoint, distro string) (*Results, error) {
	results := &Results{}

	type checkFn func(context.Context, *k8s.ClusterClient) CheckResult

	checks := []checkFn{
		checkAllNodesReady,
		checkNoNotReadyPods,
		checkPDBs,
		checkEtcdHealth,
	}
	switch k8s.UpgradeMethod(distro) {
	case k8s.MethodSUC:
		checks = append(checks, checkSUCInstalled, checkK3dSUCSafe)
	case k8s.MethodKubeadm, k8s.MethodK0s:
		checks = append(checks, checkNodeJobAllowed)
	}
	checks = append(checks, checkRancher)
	if apiEndpoint != "" {
		checks = append(checks, func(ctx context.Context, c *k8s.ClusterClient) CheckResult {
			return checkCertExpiry(ctx, apiEndpoint)
		})
	}

	failCount := 0
	for _, fn := range checks {
		r := fn(ctx, client)
		results.Checks = append(results.Checks, r)
		if r.Status == "fail" {
			failCount++
		}
	}

	results.Passed = failCount == 0
	if results.Passed {
		results.Summary = "All checks passed"
	} else {
		results.Summary = fmt.Sprintf("%d check(s) failed", failCount)
	}
	return results, nil
}

func checkAllNodesReady(ctx context.Context, c *k8s.ClusterClient) CheckResult {
	r := CheckResult{Name: "All nodes ready"}
	nodes, err := c.Clientset.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
	if err != nil {
		r.Status = "fail"
		r.Message = err.Error()
		return r
	}

	notReady := []string{}
	for _, n := range nodes.Items {
		for _, cond := range n.Status.Conditions {
			if cond.Type == corev1.NodeReady && cond.Status != corev1.ConditionTrue {
				notReady = append(notReady, n.Name)
			}
		}
	}

	if len(notReady) > 0 {
		r.Status = "fail"
		r.Message = fmt.Sprintf("Not ready nodes: %v", notReady)
	} else {
		r.Status = "pass"
		r.Message = fmt.Sprintf("All %d nodes are ready", len(nodes.Items))
	}
	return r
}

func checkNoNotReadyPods(ctx context.Context, c *k8s.ClusterClient) CheckResult {
	r := CheckResult{Name: "No critical pod failures"}
	pods, err := c.Clientset.CoreV1().Pods("").List(ctx, metav1.ListOptions{
		FieldSelector: "status.phase=Failed",
	})
	if err != nil {
		r.Status = "warn"
		r.Message = "Could not check pods: " + err.Error()
		return r
	}

	critical := 0
	for _, p := range pods.Items {
		if p.Namespace == "kube-system" || p.Namespace == "system-upgrade" {
			critical++
		}
	}

	if critical > 0 {
		r.Status = "warn"
		r.Message = fmt.Sprintf("%d failed pods in system namespaces", critical)
	} else {
		r.Status = "pass"
		r.Message = "No critical pod failures"
	}
	return r
}

func checkPDBs(ctx context.Context, c *k8s.ClusterClient) CheckResult {
	r := CheckResult{Name: "Pod Disruption Budgets"}
	pdbs, err := c.Clientset.PolicyV1().PodDisruptionBudgets("").List(ctx, metav1.ListOptions{})
	if err != nil {
		r.Status = "warn"
		r.Message = "Could not check PDBs: " + err.Error()
		return r
	}

	blocking := []string{}
	for _, pdb := range pdbs.Items {
		if !isPDBHealthy(pdb) {
			blocking = append(blocking, fmt.Sprintf("%s/%s", pdb.Namespace, pdb.Name))
		}
	}

	if len(blocking) > 0 {
		r.Status = "warn"
		r.Message = fmt.Sprintf("PDBs that may block drain: %v", blocking)
	} else {
		r.Status = "pass"
		r.Message = fmt.Sprintf("All %d PDBs are healthy", len(pdbs.Items))
	}
	return r
}

func isPDBHealthy(pdb policyv1.PodDisruptionBudget) bool {
	return pdb.Status.DisruptionsAllowed > 0 || pdb.Status.CurrentHealthy >= pdb.Status.DesiredHealthy
}

func checkSUCInstalled(ctx context.Context, c *k8s.ClusterClient) CheckResult {
	r := CheckResult{Name: "System Upgrade Controller"}
	pods, err := c.Clientset.CoreV1().Pods("system-upgrade").List(ctx, metav1.ListOptions{
		LabelSelector: "app=system-upgrade-controller",
	})
	if err != nil || len(pods.Items) == 0 {
		r.Status = "warn"
		r.Message = "system-upgrade-controller not found — will be installed automatically before upgrade"
		return r
	}
	for _, p := range pods.Items {
		if p.Status.Phase == corev1.PodRunning {
			r.Status = "pass"
			r.Message = "system-upgrade-controller is running"
			return r
		}
	}
	r.Status = "warn"
	r.Message = "system-upgrade-controller pod not running"
	return r
}

// checkK3dSUCSafe fails when k3s-upgrade would overwrite /bin/sh in a k3d node container.
func checkK3dSUCSafe(ctx context.Context, c *k8s.ClusterClient) CheckResult {
	r := CheckResult{Name: "k3d compatibility"}
	nodes, err := c.Clientset.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
	if err != nil {
		r.Status = "warn"
		r.Message = "Could not list nodes: " + err.Error()
		return r
	}
	if unsafe := k8s.K3dSUCUnsafeNodes(nodes.Items); len(unsafe) > 0 {
		r.Status = "fail"
		r.Message = fmt.Sprintf("k3d nodes %v: k3s-upgrade would overwrite /bin/sh in the container (its arguments contain \"k3s\") and the node would not restart; upgrade k3d clusters by changing the node image instead", unsafe)
		return r
	}
	r.Status = "pass"
	r.Message = "no k3d nodes at risk"
	return r
}

func checkEtcdHealth(ctx context.Context, c *k8s.ClusterClient) CheckResult {
	r := CheckResult{Name: "etcd health"}
	// Check via kube-system endpoint health or component statuses
	_, err := c.Clientset.CoreV1().ComponentStatuses().List(ctx, metav1.ListOptions{})
	if err != nil {
		// ComponentStatuses deprecated in 1.19+ but try anyway
		r.Status = "warn"
		r.Message = "Cannot verify etcd health via ComponentStatuses (deprecated in 1.19+)"
		return r
	}

	// Check if etcd pods are running in kube-system
	pods, err := c.Clientset.CoreV1().Pods("kube-system").List(ctx, metav1.ListOptions{
		LabelSelector: "component=etcd",
	})
	if err != nil {
		r.Status = "warn"
		r.Message = "Could not check etcd pods: " + err.Error()
		return r
	}

	if len(pods.Items) == 0 {
		r.Status = "warn"
		r.Message = "No etcd pods found in kube-system (may be using external etcd)"
		return r
	}

	notRunning := 0
	for _, p := range pods.Items {
		if p.Status.Phase != corev1.PodRunning {
			notRunning++
		}
	}

	if notRunning > 0 {
		r.Status = "fail"
		r.Message = fmt.Sprintf("%d/%d etcd pods not running", notRunning, len(pods.Items))
	} else {
		r.Status = "pass"
		r.Message = fmt.Sprintf("All %d etcd pods running", len(pods.Items))
	}
	return r
}

func checkCertExpiry(ctx context.Context, apiEndpoint string) CheckResult {
	r := CheckResult{Name: "API server certificate"}

	u, err := url.Parse(apiEndpoint)
	if err != nil {
		r.Status = "warn"
		r.Message = "Cannot parse API endpoint: " + err.Error()
		return r
	}

	host := u.Hostname()
	port := u.Port()
	if port == "" {
		port = "6443"
	}

	dialer := &net.Dialer{Timeout: 5 * time.Second}
	tlsConn, err := tls.DialWithDialer(dialer, "tcp", net.JoinHostPort(host, port), &tls.Config{
		InsecureSkipVerify: true, //nolint:gosec // we just want cert info
	})
	if err != nil {
		r.Status = "warn"
		r.Message = "Cannot connect to check cert: " + err.Error()
		return r
	}
	defer tlsConn.Close()

	certs := tlsConn.ConnectionState().PeerCertificates
	if len(certs) == 0 {
		r.Status = "warn"
		r.Message = "No certificates returned"
		return r
	}

	cert := certs[0]
	daysLeft := int(time.Until(cert.NotAfter).Hours() / 24)

	if daysLeft < 0 {
		r.Status = "fail"
		r.Message = fmt.Sprintf("Certificate EXPIRED %d days ago", -daysLeft)
	} else if daysLeft < 30 {
		r.Status = "fail"
		r.Message = fmt.Sprintf("Certificate expires in %d days — renew before upgrade", daysLeft)
	} else if daysLeft < 90 {
		r.Status = "warn"
		r.Message = fmt.Sprintf("Certificate expires in %d days", daysLeft)
	} else {
		r.Status = "pass"
		names := strings.Join(cert.DNSNames, ", ")
		if names == "" {
			names = cert.Subject.CommonName
		}
		r.Message = fmt.Sprintf("Valid for %d more days (expires %s)", daysLeft, cert.NotAfter.Format("2006-01-02"))
	}
	return r
}

// checkNodeJobAllowed verifies Kubetide may run privileged host-PID pods (needed for kubeadm/k0s upgrades).
func checkNodeJobAllowed(ctx context.Context, c *k8s.ClusterClient) CheckResult {
	r := CheckResult{Name: "Privileged node access"}
	ns, err := c.Clientset.CoreV1().Namespaces().Get(ctx, "kubetide-system", metav1.GetOptions{})
	if err == nil && ns.Labels["pod-security.kubernetes.io/enforce"] != "" && ns.Labels["pod-security.kubernetes.io/enforce"] != "privileged" {
		r.Status = "fail"
		r.Message = "kubetide-system namespace enforces Pod Security '" + ns.Labels["pod-security.kubernetes.io/enforce"] + "'; upgrade pods need 'privileged'"
		return r
	}
	r.Status = "pass"
	r.Message = "upgrade pods will run privileged in kubetide-system (one per node)"
	return r
}

// checkRancher warns when a cluster is managed by Rancher.
func checkRancher(ctx context.Context, c *k8s.ClusterClient) CheckResult {
	r := CheckResult{Name: "Rancher management"}
	ri := k8s.DetectRancher(ctx, c, nil)
	switch {
	case !ri.Managed:
		r.Status = "pass"
		r.Message = "not managed by Rancher"
	case ri.Provisioned:
		r.Status = "fail"
		r.Message = "provisioned by Rancher " + ri.AgentVersion + " — upgrade from Rancher instead"
	default:
		r.Status = "warn"
		r.Message = "imported into Rancher " + ri.AgentVersion + " — check the target version is supported by that Rancher release"
	}
	return r
}
