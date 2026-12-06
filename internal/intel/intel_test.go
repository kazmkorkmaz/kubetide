package intel

import (
	"context"
	"testing"
	"time"

	"github.com/kubetide/kubetide/internal/inventory"
	"github.com/kubetide/kubetide/internal/k8s"
	"github.com/kubetide/kubetide/internal/store"
)

func node(name, status string) k8s.NodeInfo { return k8s.NodeInfo{Name: name, Status: status} }

func entry(version string, stats *inventory.Stats, nodes ...k8s.NodeInfo) inventory.Entry {
	return inventory.Entry{
		Info:       &k8s.ClusterInfo{CurrentVersion: version, Nodes: nodes},
		ObservedAt: time.Now(), Stats: stats, StatsAt: time.Now(),
	}
}

func TestAssessFleet(t *testing.T) {
	k8s.SetReleases(k8s.DistroK3s, []string{
		"v1.34.2+k3s1", "v1.33.6+k3s1", "v1.32.9+k3s1", "v1.31.5+k3s1", "v1.30.8+k3s1",
		"v1.29.12+k3s1", "v1.28.15+k3s1", "v1.27.16+k3s1", "v1.26.15+k3s1",
	}, time.Now(), "github")

	clean := &inventory.Stats{SUCInstalled: true, RiskCounts: map[string]int{}}
	pdb := &inventory.Stats{SUCInstalled: true, RiskCounts: map[string]int{"pdb_blocks_drain": 1},
		WorkloadRisks: []k8s.WorkloadRisk{{Kind: "pdb_blocks_drain", Namespace: "db", Name: "pg"}}}

	clusters := []store.Cluster{
		{ID: "dev", Name: "k3s-dev", Distro: "k3s"},
		{ID: "stg", Name: "k3s-staging", Distro: "k3s"},
		{ID: "prod1", Name: "k3s-prod-eu", Distro: "k3s"},
		{ID: "prod2", Name: "k3s-prod-us", Distro: "k3s"},
		{ID: "broken", Name: "k3s-prod-broken", Distro: "k3s"},
		{ID: "latest", Name: "lab-latest", Distro: "k3s"},
		{ID: "down", Name: "edge-down", Distro: "k3s"},
	}
	three := []k8s.NodeInfo{node("a", "Ready"), node("b", "Ready"), node("c", "Ready")}
	entries := map[string]inventory.Entry{
		"dev":    entry("v1.33.1+k3s1", clean, three...),
		"stg":    entry("v1.32.1+k3s1", clean, three...),
		"prod1":  entry("v1.26.15+k3s1", clean, three...),
		"prod2":  entry("v1.32.1+k3s1", clean, append(three, node("d", "Ready"))...),
		"broken": entry("v1.32.1+k3s1", pdb, node("a", "Ready"), node("b", "NotReady")),
		"latest": entry("v1.34.2+k3s1", clean, three...),
		"down":   {Err: "connection refused", Failures: 3},
	}
	jobs := []store.UpgradeJob{{ClusterID: "stg", Status: store.StatusFailed, ErrorMessage: "timeout"}}

	r := Assess(context.Background(), Input{Clusters: clusters, Entries: entries, Jobs: jobs, Interval: 30 * time.Second})
	by := map[string]Assessment{}
	for _, a := range r.Clusters {
		by[a.ClusterID] = a
	}

	if a := by["prod1"]; a.Supported || a.Readiness != Ready || a.RecommendedTarget != "v1.27.16+k3s1" || a.HopsToLatest != 8 {
		t.Fatalf("1.26 cluster: supported=%v readiness=%s target=%s hops=%d", a.Supported, a.Readiness, a.RecommendedTarget, a.HopsToLatest)
	}
	if r.Clusters[0].ClusterID != "prod1" {
		t.Fatalf("the out-of-support cluster must be most urgent, got %s", r.Clusters[0].Name)
	}
	if a := by["broken"]; a.Readiness != Blocked || !has(a, "nodes_not_ready") || !has(a, "pdb_blocks_drain") {
		t.Fatalf("broken cluster must be blocked by its node and PDB: %+v", a.Findings)
	}
	if a := by["stg"]; a.Readiness != Caution || !has(a, "last_upgrade_failed") {
		t.Fatalf("a failed last upgrade is a caution: %s %+v", a.Readiness, a.Findings)
	}
	if by["latest"].Readiness != UpToDate || by["down"].Readiness != Blocked {
		t.Fatalf("latest=%s down=%s", by["latest"].Readiness, by["down"].Readiness)
	}
	if a := by["dev"]; a.RecommendedTarget != "v1.34.2+k3s1" || a.StopPlan.Strategy != "canary" {
		t.Fatalf("dev: target %s strategy %s", a.RecommendedTarget, a.StopPlan.Strategy)
	}

	// waves: dev, staging, prod canary (smallest ready prod), prod rest; blocked ones excluded
	want := [][]string{{"dev"}, {"stg"}, {"prod1"}, {"prod2"}}
	if len(r.Rollout) != len(want) {
		t.Fatalf("rollout: %+v", r.Rollout)
	}
	for i, w := range want {
		if len(r.Rollout[i].Clusters) != len(w) || r.Rollout[i].Clusters[0] != w[0] {
			t.Fatalf("wave %d: %+v, want %v", i+1, r.Rollout[i], w)
		}
	}
	if r.Summary.Blocked != 2 || len(r.Excluded) != 2 || r.Summary.OutOfSupport != 1 {
		t.Fatalf("summary %+v excluded %v", r.Summary, r.Excluded)
	}
}

func has(a Assessment, code string) bool {
	for _, f := range a.Findings {
		if f.Code == code {
			return true
		}
	}
	return false
}

func TestEnvironmentGuess(t *testing.T) {
	for name, want := range map[string]string{
		"prod-tr-west-1": "prod", "k3s-staging": "staging", "uat-cluster": "staging", "k3s-dev": "dev",
		"local-k3d-dev": "dev", "payments": "prod", "edge-01": "dev",
	} {
		if got, _ := Environment(store.Cluster{Name: name}); got != want {
			t.Errorf("%s: got %s want %s", name, got, want)
		}
	}
	if got, guessed := Environment(store.Cluster{Name: "k3s-dev", Environment: "prod"}); got != "prod" || guessed {
		t.Error("an explicit environment wins over the name")
	}
}
