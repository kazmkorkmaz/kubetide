package health

import (
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func snap(nodes map[string]bool, ws []Workload, broken map[string]string) *Snapshot {
	s := &Snapshot{TakenAt: time.Now(), Nodes: nodes, Workloads: map[string]Workload{}, BrokenPods: broken}
	if s.BrokenPods == nil {
		s.BrokenPods = map[string]string{}
	}
	for _, w := range ws {
		s.Workloads[w.Key()] = w
	}
	return s
}

func TestCompareHealthy(t *testing.T) {
	before := snap(map[string]bool{"a": true}, []Workload{{"Deployment", "default", "web", 2, 2}}, nil)
	after := snap(map[string]bool{"a": true}, []Workload{{"Deployment", "default", "web", 2, 2}, {"Deployment", "x", "new", 1, 0}}, nil)
	r := Compare(before, after)
	// a workload that did not exist before and is not ready yet is still a regression candidate
	if r.Status != StatusDegraded || len(r.Issues) != 1 {
		t.Fatalf("new unready workload should be reported, got %+v", r)
	}
	after.Workloads["Deployment/x/new"] = Workload{"Deployment", "x", "new", 1, 1}
	if r := Compare(before, after); r.Status != StatusHealthy {
		t.Fatalf("expected healthy, got %+v", r)
	}
}

func TestComparePreExistingIgnored(t *testing.T) {
	before := snap(map[string]bool{"a": true, "b": false},
		[]Workload{{"Deployment", "default", "broken", 1, 0}},
		map[string]string{"default/broken": "CrashLoopBackOff"})
	after := snap(map[string]bool{"a": true, "b": false},
		[]Workload{{"Deployment", "default", "broken", 1, 0}},
		map[string]string{"default/broken": "CrashLoopBackOff"})
	r := Compare(before, after)
	if r.Status != StatusHealthy || len(r.Issues) != 0 || len(r.PreExisting) != 3 {
		t.Fatalf("pre-existing problems must not degrade: %+v", r)
	}
}

func TestCompareRegressions(t *testing.T) {
	before := snap(map[string]bool{"a": true, "b": true},
		[]Workload{{"DaemonSet", "kube-system", "cni", 2, 2}}, nil)
	after := snap(map[string]bool{"a": false},
		[]Workload{{"DaemonSet", "kube-system", "cni", 2, 1}},
		map[string]string{"default/api": "ImagePullBackOff"})
	r := Compare(before, after)
	// node a NotReady, node b gone, cni 1/2, api pod broken
	if r.Status != StatusDegraded || len(r.Issues) != 4 {
		t.Fatalf("expected 4 regressions, got %d: %+v", len(r.Issues), r.Issues)
	}
}

func TestOwnerKeyStripsReplicaSetHash(t *testing.T) {
	yes := true
	p := corev1.Pod{ObjectMeta: metav1.ObjectMeta{
		Namespace: "default", Name: "web-7d9f-abcde",
		Labels:          map[string]string{"pod-template-hash": "7d9f"},
		OwnerReferences: []metav1.OwnerReference{{Kind: "ReplicaSet", Name: "web-7d9f", Controller: &yes}},
	}}
	if k := ownerKey(p); k != "default/web" {
		t.Fatalf("got %s", k)
	}
}
