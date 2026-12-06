// Package health takes a snapshot of a cluster's nodes and workloads before an upgrade and
// compares it with the state afterwards, so an upgrade only counts as successful when it did
// not break anything that was working before.
package health

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/kubetide/kubetide/internal/k8s"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// Namespaces whose pods are created by the upgrade itself and are expected to come and go.
var ignoredNamespaces = map[string]bool{
	"system-upgrade":  true,
	"kubetide-system": true,
	"kubetide-agent":  true, // restarts with the API server it tunnels to
}

// Container waiting reasons that mean a pod is broken rather than just starting.
var badWaitingReasons = map[string]bool{
	"CrashLoopBackOff":           true,
	"ImagePullBackOff":           true,
	"ErrImagePull":               true,
	"CreateContainerConfigError": true,
	"CreateContainerError":       true,
	"InvalidImageName":           true,
	"RunContainerError":          true,
}

type Workload struct {
	Kind      string `json:"kind"`
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
	Desired   int32  `json:"desired"`
	Ready     int32  `json:"ready"`
}

func (w Workload) Healthy() bool { return w.Ready >= w.Desired }
func (w Workload) Key() string   { return w.Kind + "/" + w.Namespace + "/" + w.Name }

// Snapshot is the health-relevant state of a cluster at one moment.
type Snapshot struct {
	TakenAt    time.Time           `json:"taken_at"`
	Nodes      map[string]bool     `json:"nodes"`     // name → Ready
	Workloads  map[string]Workload `json:"workloads"` // Workload.Key() → state
	BrokenPods map[string]string   `json:"broken"`    // owner key (ns/owner) → reason
}

// Issue is one problem found after the upgrade.
type Issue struct {
	Kind    string `json:"kind"` // node, workload, pod
	Object  string `json:"object"`
	Message string `json:"message"`
}

// Report is what is stored on the upgrade job.
type Report struct {
	Status           string    `json:"status"` // healthy, degraded, skipped
	Message          string    `json:"message"`
	BeforeAt         time.Time `json:"before_at"`
	CheckedAt        time.Time `json:"checked_at"`
	Nodes            int       `json:"nodes"`
	NodesReady       int       `json:"nodes_ready"`
	WorkloadsChecked int       `json:"workloads_checked"`
	WorkloadsHealthy int       `json:"workloads_healthy"`
	Issues           []Issue   `json:"issues"`       // regressions caused by (or during) the upgrade
	PreExisting      []Issue   `json:"pre_existing"` // already broken before the upgrade, not counted
}

const (
	StatusHealthy  = "healthy"
	StatusDegraded = "degraded"
	StatusSkipped  = "skipped"
)

// Take reads nodes, deployments, statefulsets, daemonsets and pods.
func Take(ctx context.Context, c *k8s.ClusterClient) (*Snapshot, error) {
	s := &Snapshot{
		TakenAt:    time.Now(),
		Nodes:      map[string]bool{},
		Workloads:  map[string]Workload{},
		BrokenPods: map[string]string{},
	}
	cs := c.Clientset
	nodes, err := cs.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("list nodes: %w", err)
	}
	for _, n := range nodes.Items {
		ready := false
		for _, cond := range n.Status.Conditions {
			if cond.Type == corev1.NodeReady {
				ready = cond.Status == corev1.ConditionTrue
			}
		}
		s.Nodes[n.Name] = ready
	}

	add := func(w Workload) {
		if !ignoredNamespaces[w.Namespace] {
			s.Workloads[w.Key()] = w
		}
	}
	deps, err := cs.AppsV1().Deployments("").List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("list deployments: %w", err)
	}
	for _, d := range deps.Items {
		desired := int32(1)
		if d.Spec.Replicas != nil {
			desired = *d.Spec.Replicas
		}
		add(Workload{"Deployment", d.Namespace, d.Name, desired, d.Status.AvailableReplicas})
	}
	sts, err := cs.AppsV1().StatefulSets("").List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("list statefulsets: %w", err)
	}
	for _, d := range sts.Items {
		desired := int32(1)
		if d.Spec.Replicas != nil {
			desired = *d.Spec.Replicas
		}
		add(Workload{"StatefulSet", d.Namespace, d.Name, desired, d.Status.ReadyReplicas})
	}
	dss, err := cs.AppsV1().DaemonSets("").List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("list daemonsets: %w", err)
	}
	for _, d := range dss.Items {
		add(Workload{"DaemonSet", d.Namespace, d.Name, d.Status.DesiredNumberScheduled, d.Status.NumberAvailable})
	}

	pods, err := cs.CoreV1().Pods("").List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("list pods: %w", err)
	}
	for _, p := range pods.Items {
		if ignoredNamespaces[p.Namespace] || p.Status.Phase == corev1.PodSucceeded || p.DeletionTimestamp != nil {
			continue
		}
		if reason := brokenReason(p); reason != "" {
			s.BrokenPods[ownerKey(p)] = reason
		}
	}
	return s, nil
}

func brokenReason(p corev1.Pod) string {
	if p.Status.Phase == corev1.PodFailed && !isJobPod(p) {
		return "Failed"
	}
	for _, st := range append(append([]corev1.ContainerStatus{}, p.Status.InitContainerStatuses...), p.Status.ContainerStatuses...) {
		if w := st.State.Waiting; w != nil && badWaitingReasons[w.Reason] {
			return w.Reason
		}
	}
	return ""
}

func isJobPod(p corev1.Pod) bool {
	for _, o := range p.OwnerReferences {
		if o.Kind == "Job" {
			return true
		}
	}
	return false
}

// ownerKey groups pods by the workload that owns them, so a recreated pod with a new name
// still matches its predecessor (ReplicaSet hashes are stripped).
func ownerKey(p corev1.Pod) string {
	for _, o := range p.OwnerReferences {
		if o.Controller == nil || !*o.Controller {
			continue
		}
		name := o.Name
		if o.Kind == "ReplicaSet" {
			if h := p.Labels["pod-template-hash"]; h != "" {
				name = strings.TrimSuffix(name, "-"+h)
			}
		}
		return p.Namespace + "/" + name
	}
	return p.Namespace + "/" + p.Name
}

// Compare reports what got worse between before and after. Things that were already broken
// before the upgrade are listed separately and do not make the result degraded.
func Compare(before, after *Snapshot) Report {
	r := Report{Status: StatusHealthy, BeforeAt: before.TakenAt, CheckedAt: after.TakenAt, Issues: []Issue{}, PreExisting: []Issue{}}

	r.Nodes = len(after.Nodes)
	for name, ready := range after.Nodes {
		if ready {
			r.NodesReady++
			continue
		}
		iss := Issue{"node", name, "node is NotReady"}
		if wasReady, ok := before.Nodes[name]; ok && !wasReady {
			r.PreExisting = append(r.PreExisting, iss)
		} else {
			r.Issues = append(r.Issues, iss)
		}
	}
	for name, wasReady := range before.Nodes {
		if _, ok := after.Nodes[name]; !ok && wasReady {
			r.Issues = append(r.Issues, Issue{"node", name, "node disappeared from the cluster"})
		}
	}

	for key, w := range after.Workloads {
		r.WorkloadsChecked++
		if w.Healthy() {
			r.WorkloadsHealthy++
			continue
		}
		iss := Issue{"workload", fmt.Sprintf("%s %s/%s", w.Kind, w.Namespace, w.Name), fmt.Sprintf("%d/%d ready", w.Ready, w.Desired)}
		if b, ok := before.Workloads[key]; ok && !b.Healthy() {
			iss.Message += fmt.Sprintf(" (was %d/%d before)", b.Ready, b.Desired)
			r.PreExisting = append(r.PreExisting, iss)
		} else {
			r.Issues = append(r.Issues, iss)
		}
	}

	for key, reason := range after.BrokenPods {
		iss := Issue{"pod", key, reason}
		if _, ok := before.BrokenPods[key]; ok {
			r.PreExisting = append(r.PreExisting, iss)
		} else {
			r.Issues = append(r.Issues, iss)
		}
	}

	sortIssues(r.Issues)
	sortIssues(r.PreExisting)
	if len(r.Issues) > 0 {
		r.Status = StatusDegraded
		r.Message = fmt.Sprintf("%d problem(s) appeared after the upgrade", len(r.Issues))
	} else {
		r.Message = fmt.Sprintf("%d/%d nodes ready, %d/%d workloads healthy — nothing got worse", r.NodesReady, r.Nodes, r.WorkloadsHealthy, r.WorkloadsChecked)
	}
	return r
}

func sortIssues(is []Issue) {
	sort.Slice(is, func(i, j int) bool {
		if is[i].Kind != is[j].Kind {
			return is[i].Kind < is[j].Kind
		}
		return is[i].Object < is[j].Object
	})
}

// Summary is a one-line list of the first few issues, for logs and error messages.
func (r Report) Summary(max int) string {
	parts := []string{}
	for i, is := range r.Issues {
		if i == max {
			parts = append(parts, fmt.Sprintf("+%d more", len(r.Issues)-max))
			break
		}
		parts = append(parts, is.Object+": "+is.Message)
	}
	return strings.Join(parts, "; ")
}
