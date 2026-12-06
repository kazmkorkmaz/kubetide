package k8s

import (
	"context"
	"fmt"
	"sort"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// WorkloadRisk is something that can hurt while nodes are drained and restarted.
type WorkloadRisk struct {
	Kind      string `json:"kind"` // pdb_blocks_drain, bare_pod, single_replica, local_storage, not_ready
	Severity  string `json:"severity"`
	Namespace string `json:"namespace"`
	Name      string `json:"name"`   // workload, PDB or pod
	Object    string `json:"object"` // Deployment, StatefulSet, PodDisruptionBudget, Pod
	Detail    string `json:"detail"`
}

const maxRisks = 50

// Namespaces whose objects belong to the upgrade machinery itself.
var riskIgnoredNamespaces = map[string]bool{"system-upgrade": true, "kubetide-agent": true, "kubetide-system": true}

var riskRank = map[string]int{"pdb_blocks_drain": 0, "bare_pod": 1, "single_replica": 2, "local_storage": 3, "not_ready": 4}

// AssessWorkloadRisks looks for workloads that a rolling node upgrade (cordon, drain,
// restart) would interrupt or block. pods is the full pod list already read by the caller.
func AssessWorkloadRisks(ctx context.Context, c *ClusterClient, pods []corev1.Pod) (risks []WorkloadRisk, counts map[string]int) {
	counts = map[string]int{}
	add := func(r WorkloadRisk) {
		if riskIgnoredNamespaces[r.Namespace] {
			return
		}
		counts[r.Kind]++
		risks = append(risks, r)
	}
	opts := metav1.ListOptions{ResourceVersion: "0"}

	// PDBs that allow no disruption make drains hang until the upgrade times out.
	if pdbs, err := c.Clientset.PolicyV1().PodDisruptionBudgets("").List(ctx, opts); err == nil {
		for _, p := range pdbs.Items {
			if p.Status.ExpectedPods > 0 && p.Status.DisruptionsAllowed == 0 {
				add(WorkloadRisk{Kind: "pdb_blocks_drain", Severity: "critical", Namespace: p.Namespace, Name: p.Name, Object: "PodDisruptionBudget",
					Detail: fmt.Sprintf("allows 0 disruptions (%d/%d healthy, %d required) — draining its nodes will hang", p.Status.CurrentHealthy, p.Status.ExpectedPods, p.Status.DesiredHealthy)})
			}
		}
	}

	if deps, err := c.Clientset.AppsV1().Deployments("").List(ctx, opts); err == nil {
		for _, d := range deps.Items {
			want := int32(1)
			if d.Spec.Replicas != nil {
				want = *d.Spec.Replicas
			}
			switch {
			case want == 1:
				add(WorkloadRisk{Kind: "single_replica", Severity: "warning", Namespace: d.Namespace, Name: d.Name, Object: "Deployment",
					Detail: "1 replica — unavailable while its node is drained"})
			case want > 1 && d.Status.AvailableReplicas < want:
				add(WorkloadRisk{Kind: "not_ready", Severity: "warning", Namespace: d.Namespace, Name: d.Name, Object: "Deployment",
					Detail: fmt.Sprintf("only %d/%d replicas available before the upgrade", d.Status.AvailableReplicas, want)})
			}
		}
	}
	if sts, err := c.Clientset.AppsV1().StatefulSets("").List(ctx, opts); err == nil {
		for _, s := range sts.Items {
			want := int32(1)
			if s.Spec.Replicas != nil {
				want = *s.Spec.Replicas
			}
			switch {
			case want == 1:
				add(WorkloadRisk{Kind: "single_replica", Severity: "warning", Namespace: s.Namespace, Name: s.Name, Object: "StatefulSet",
					Detail: "1 replica — unavailable while its node is drained"})
			case want > 1 && s.Status.ReadyReplicas < want:
				add(WorkloadRisk{Kind: "not_ready", Severity: "warning", Namespace: s.Namespace, Name: s.Name, Object: "StatefulSet",
					Detail: fmt.Sprintf("only %d/%d replicas ready before the upgrade", s.Status.ReadyReplicas, want)})
			}
		}
	}

	for _, p := range pods {
		if isTerminal(p) || p.Spec.NodeName == "" {
			continue
		}
		if len(p.OwnerReferences) == 0 {
			if _, mirror := p.Annotations[corev1.MirrorPodAnnotationKey]; !mirror {
				add(WorkloadRisk{Kind: "bare_pod", Severity: "critical", Namespace: p.Namespace, Name: p.Name, Object: "Pod",
					Detail: "no controller — a drain deletes it and nothing recreates it"})
			}
			continue
		}
		for _, v := range p.Spec.Volumes {
			if v.EmptyDir != nil && v.EmptyDir.Medium != corev1.StorageMediumMemory {
				add(WorkloadRisk{Kind: "local_storage", Severity: "warning", Namespace: p.Namespace, Name: p.Name, Object: "Pod",
					Detail: fmt.Sprintf("emptyDir volume %q is lost when the pod is drained", v.Name)})
				break
			}
			if v.HostPath != nil {
				add(WorkloadRisk{Kind: "local_storage", Severity: "warning", Namespace: p.Namespace, Name: p.Name, Object: "Pod",
					Detail: fmt.Sprintf("hostPath %s ties the pod to node %s", v.HostPath.Path, p.Spec.NodeName)})
				break
			}
		}
	}

	sort.SliceStable(risks, func(i, j int) bool { return riskRank[risks[i].Kind] < riskRank[risks[j].Kind] })
	if len(risks) > maxRisks {
		risks = risks[:maxRisks]
	}
	if risks == nil {
		risks = []WorkloadRisk{}
	}
	return risks, counts
}

// SUCInstalled reports whether system-upgrade-controller runs, from a pod list.
func SUCInstalled(pods []corev1.Pod) bool {
	for _, p := range pods {
		if p.Namespace == "system-upgrade" && (p.Labels["app"] == "system-upgrade-controller" || p.Labels["app.kubernetes.io/name"] == "system-upgrade-controller") && p.Status.Phase == corev1.PodRunning {
			return true
		}
	}
	return false
}
