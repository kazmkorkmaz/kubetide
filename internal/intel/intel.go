// Package intel is Kubetide's upgrade intelligence: from what the inventory already knows
// (no extra cluster reads) it answers, for the whole fleet,
//   - which clusters are ready to upgrade, and what blocks the others
//   - which version each cluster can go to next, and how far behind / out of support it is
//   - which clusters have critical problems
//   - in which order to upgrade (urgency, and a rollout plan in waves: dev → staging → prod)
//   - which workloads are at risk while nodes are drained
//   - how the rollout stops if something fails, and how to recover
package intel

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/kubetide/kubetide/internal/inventory"
	"github.com/kubetide/kubetide/internal/k8s"
	"github.com/kubetide/kubetide/internal/store"
)

// Readiness values.
const (
	Ready       = "ready"       // can be upgraded now
	Caution     = "caution"     // can be upgraded, but read the findings first
	Blocked     = "blocked"     // fix the critical findings first
	UpToDate    = "up_to_date"  // nothing newer to go to
	Unsupported = "unsupported" // Kubetide cannot upgrade this cluster
	Unknown     = "unknown"     // not observed yet
)

type Finding struct {
	Severity string `json:"severity"` // critical, warning, info
	Code     string `json:"code"`
	Title    string `json:"title"`
	Detail   string `json:"detail,omitempty"`
	Fix      string `json:"fix,omitempty"`
}

type Assessment struct {
	ClusterID      string `json:"cluster_id"`
	Name           string `json:"name"`
	Distro         string `json:"distro"`
	Environment    string `json:"environment"`
	EnvGuessed     bool   `json:"environment_guessed"`
	CurrentVersion string `json:"current_version"`
	Nodes          int    `json:"nodes"`

	Readiness string    `json:"readiness"`
	Findings  []Finding `json:"findings"`

	// Versions
	RecommendedTarget string   `json:"recommended_target,omitempty"`
	TargetReason      string   `json:"target_reason,omitempty"`
	Candidates        []string `json:"candidates"`
	LatestStable      string   `json:"latest_stable"`
	MinorsBehind      int      `json:"minors_behind"`
	HopsToLatest      int      `json:"hops_to_latest"` // upgrade jobs needed to reach the latest stable minor
	PatchAvailable    bool     `json:"patch_available"`
	Supported         bool     `json:"supported"` // within the upstream support window (3 newest minors)

	// Urgency: higher = upgrade sooner.
	Urgency        int      `json:"urgency"`
	UrgencyReasons []string `json:"urgency_reasons"`

	Risks      []k8s.WorkloadRisk `json:"workload_risks"`
	RiskCounts map[string]int     `json:"risk_counts"`

	StopPlan StopPlan `json:"stop_plan"`

	ObservedAt *time.Time `json:"observed_at,omitempty"`
	StatsAt    *time.Time `json:"stats_at,omitempty"`
}

// StopPlan recommends how to roll out safely and what happens / what to do on failure.
type StopPlan struct {
	Strategy         string   `json:"strategy"` // rolling | canary
	StopOnFailure    bool     `json:"stop_on_failure"`
	HealthCheck      bool     `json:"health_check"`
	FailOnRegression bool     `json:"fail_on_regression"`
	BeforeUpgrade    []string `json:"before_upgrade"`
	OnFailure        []string `json:"on_failure"`
	Recovery         []string `json:"recovery"`
}

type Wave struct {
	Number   int      `json:"number"`
	Label    string   `json:"label"`
	Clusters []string `json:"clusters"` // cluster IDs
	Reason   string   `json:"reason"`
}

type Summary struct {
	Total        int `json:"total"`
	Ready        int `json:"ready"`
	Caution      int `json:"caution"`
	Blocked      int `json:"blocked"`
	UpToDate     int `json:"up_to_date"`
	Unsupported  int `json:"unsupported"`
	Unknown      int `json:"unknown"`
	Critical     int `json:"critical"` // clusters with a critical finding
	OutOfSupport int `json:"out_of_support"`
}

type Report struct {
	GeneratedAt time.Time    `json:"generated_at"`
	Summary     Summary      `json:"summary"`
	Clusters    []Assessment `json:"clusters"`      // most urgent first
	Rollout     []Wave       `json:"rollout"`       // suggested batch waves (ready + caution clusters)
	Excluded    []string     `json:"excluded"`      // cluster IDs left out of the rollout (blocked)
	Releases    string       `json:"releases_note"` // where version data comes from
}

type Input struct {
	Clusters []store.Cluster
	Entries  map[string]inventory.Entry
	Jobs     []store.UpgradeJob // newest first
	Interval time.Duration      // inventory interval (staleness)
	Now      time.Time
}

var (
	reProd    = regexp.MustCompile(`(?i)(^|[-_.])(prod|prd|production|live)([-_.]|$)`)
	reStaging = regexp.MustCompile(`(?i)(^|[-_.])(stag|staging|stg|uat|qa|preprod|pre-prod|test)([-_.]|$)`)
	reDev     = regexp.MustCompile(`(?i)(^|[-_.])(dev|develop|development|sandbox|lab|local|edge|demo)([-_.]|$)`)
)

// Environment returns the cluster's environment and whether it was guessed from the name.
func Environment(c store.Cluster) (string, bool) {
	if c.Environment != "" {
		return c.Environment, false
	}
	switch {
	case reProd.MatchString(c.Name):
		return "prod", true
	case reStaging.MatchString(c.Name):
		return "staging", true
	case reDev.MatchString(c.Name):
		return "dev", true
	}
	return "prod", true // unknown clusters are treated with production care
}

var envRank = map[string]int{"dev": 0, "staging": 1, "prod": 2}

func Assess(ctx context.Context, in Input) Report {
	if in.Now.IsZero() {
		in.Now = time.Now()
	}
	latestJob := map[string]store.UpgradeJob{}
	for _, j := range in.Jobs {
		if _, ok := latestJob[j.ClusterID]; !ok {
			latestJob[j.ClusterID] = j
		}
	}

	rep := Report{GeneratedAt: in.Now, Clusters: []Assessment{}, Rollout: []Wave{}, Excluded: []string{}}
	for _, c := range in.Clusters {
		a := assessCluster(ctx, c, in.Entries[c.ID], latestJob[c.ID], in.Interval, in.Now)
		rep.Clusters = append(rep.Clusters, a)
	}
	sort.SliceStable(rep.Clusters, func(i, j int) bool {
		a, b := rep.Clusters[i], rep.Clusters[j]
		if a.Urgency != b.Urgency {
			return a.Urgency > b.Urgency
		}
		return a.Name < b.Name
	})

	s := &rep.Summary
	for _, a := range rep.Clusters {
		s.Total++
		switch a.Readiness {
		case Ready:
			s.Ready++
		case Caution:
			s.Caution++
		case Blocked:
			s.Blocked++
		case UpToDate:
			s.UpToDate++
		case Unsupported:
			s.Unsupported++
		default:
			s.Unknown++
		}
		for _, f := range a.Findings {
			if f.Severity == "critical" {
				s.Critical++
				break
			}
		}
		if a.CurrentVersion != "" && !a.Supported {
			s.OutOfSupport++
		}
		if a.Readiness == Blocked {
			rep.Excluded = append(rep.Excluded, a.ClusterID)
		}
	}
	rep.Rollout = planWaves(rep.Clusters)
	vi := k8s.GetVersionInfo(k8s.DistroK3s)
	rep.Releases = fmt.Sprintf("release data: %s", vi.Source)
	if !vi.FetchedAt.IsZero() {
		rep.Releases += ", checked " + vi.FetchedAt.Format(time.RFC3339)
	}
	return rep
}

func assessCluster(ctx context.Context, c store.Cluster, e inventory.Entry, last store.UpgradeJob, interval time.Duration, now time.Time) Assessment {
	env, guessed := Environment(c)
	a := Assessment{
		ClusterID: c.ID, Name: c.Name, Distro: c.Distro, Environment: env, EnvGuessed: guessed,
		Findings: []Finding{}, Candidates: []string{}, UrgencyReasons: []string{}, Risks: []k8s.WorkloadRisk{}, RiskCounts: map[string]int{},
	}
	add := func(sev, code, title, detail, fix string) {
		a.Findings = append(a.Findings, Finding{Severity: sev, Code: code, Title: title, Detail: detail, Fix: fix})
	}
	if !e.ObservedAt.IsZero() {
		t := e.ObservedAt
		a.ObservedAt = &t
	}

	// ── reachability ──
	if e.Info == nil {
		if e.Err != "" {
			add("critical", "unreachable", "Cluster unreachable", e.Err, "Check the API endpoint, credentials, network/proxy settings or the agent.")
			a.Readiness = Blocked
		} else {
			a.Readiness = Unknown
		}
		a.StopPlan = stopPlan(a, c)
		return a
	}
	info := e.Info
	a.CurrentVersion = info.CurrentVersion
	a.Nodes = len(info.Nodes)
	if d := k8s.DetectDistro(info.CurrentVersion); d != k8s.DistroUnknown {
		a.Distro = d
	}
	if e.Err != "" {
		add("critical", "unreachable", fmt.Sprintf("Cluster not answering (%d failed reads)", e.Failures), e.Err,
			"The data below is the last known state. Check connectivity before upgrading.")
	} else if e.Stale(interval) {
		add("warning", "stale", "Cluster state is old", "last read "+e.ObservedAt.Format(time.RFC3339), "")
	}

	// ── versions ──
	vi := k8s.GetVersionInfo(a.Distro)
	a.LatestStable = vi.Stable
	cur, latest := k8s.ParseMinor(a.CurrentVersion), k8s.ParseMinor(vi.Stable)
	a.MinorsBehind = k8s.MinorVersionsBehind(a.CurrentVersion, vi.Stable)
	if hop := k8s.MaxMinorHop(a.Distro); hop > 0 && a.MinorsBehind > 0 {
		a.HopsToLatest = (a.MinorsBehind + hop - 1) / hop
	}
	a.Supported = cur <= 0 || latest <= 0 || cur >= latest-2
	cands, err := k8s.UpgradeCandidates(ctx, a.Distro, a.CurrentVersion)
	if err == nil {
		a.Candidates = cands
	}
	for _, v := range a.Candidates {
		if k8s.ParseMinor(v) == cur {
			a.PatchAvailable = true
			break
		}
	}
	if len(a.Candidates) > 0 {
		a.RecommendedTarget = a.Candidates[0]
		if k8s.ParseMinor(a.RecommendedTarget) > cur {
			a.TargetReason = "latest patch of the next minor — one minor per upgrade, as Kubernetes requires"
		} else {
			a.TargetReason = "latest patch of the current minor"
		}
	}
	if err != nil && k8s.UpgradeMethod(a.Distro) != "" {
		add("warning", "no_releases", "No release list", err.Error(), "Run a release check in Settings → Releases, or add versions manually (air-gapped).")
	}

	// urgency
	if !a.Supported {
		a.Urgency += 50 + 5*a.MinorsBehind
		a.UrgencyReasons = append(a.UrgencyReasons, fmt.Sprintf("out of upstream support (%d minors behind %s)", a.MinorsBehind, shortMinor(vi.Stable)))
		add("warning", "out_of_support", "Kubernetes minor out of support",
			fmt.Sprintf("%s is %d minors behind the latest stable %s; upstream supports the 3 newest minors.", shortMinor(a.CurrentVersion), a.MinorsBehind, shortMinor(vi.Stable)),
			fmt.Sprintf("Plan %d upgrade(s) to get back into support.", a.HopsToLatest))
	} else if a.MinorsBehind > 0 {
		a.Urgency += 15 * a.MinorsBehind
		a.UrgencyReasons = append(a.UrgencyReasons, fmt.Sprintf("%d minor(s) behind", a.MinorsBehind))
	}
	if a.PatchAvailable {
		a.Urgency += 10
		a.UrgencyReasons = append(a.UrgencyReasons, "newer patch release of the current minor (bug and security fixes)")
	}

	// ── can Kubetide upgrade it at all ──
	if k8s.UpgradeMethod(a.Distro) == "" {
		add("info", "unsupported_distro", "Upgrades not supported for "+a.Distro, k8s.UnsupportedReason(a.Distro), "")
		a.Readiness = Unsupported
	}
	if info.Rancher != nil && info.Rancher.Provisioned {
		add("info", "rancher_provisioned", "Managed by Rancher", "Rancher provisioned this cluster; upgrade it from Rancher.", "")
		a.Readiness = Unsupported
	}

	// ── health ──
	var notReady []string
	for _, n := range info.Nodes {
		if n.Status != "Ready" {
			notReady = append(notReady, n.Name)
		}
	}
	if len(notReady) > 0 {
		add("critical", "nodes_not_ready", fmt.Sprintf("%d node(s) not ready", len(notReady)), strings.Join(notReady, ", "),
			"A node that is not Ready cannot be upgraded safely: repair or remove it first.")
	}
	if info.VersionSkew {
		add("warning", "version_skew", "Nodes run different versions", "", "Finish or repeat the previous upgrade before starting a new one.")
	}

	// last upgrade
	switch last.Status {
	case store.StatusApproved, store.StatusInProgress, store.StatusRollingBack:
		add("critical", "upgrade_running", "An upgrade is already running", "", "Wait for it to finish.")
	case store.StatusPendingApproval:
		add("info", "upgrade_pending", "An upgrade waits for approval", fmt.Sprintf("to %s", last.TargetVersion), "")
	case store.StatusFailed:
		add("warning", "last_upgrade_failed", "The last upgrade failed", last.ErrorMessage, "Read its log and fix the cause before retrying.")
	}
	if last.HealthStatus == "degraded" && last.Status == store.StatusCompleted {
		add("warning", "last_upgrade_degraded", "The last upgrade left regressions", "", "Check the health report of the last upgrade.")
	}

	// stats tier: workloads, failing pods
	if st := e.Stats; st != nil {
		if !e.StatsAt.IsZero() {
			t := e.StatsAt
			a.StatsAt = &t
		}
		a.Risks, a.RiskCounts = st.WorkloadRisks, st.RiskCounts
		if a.RiskCounts == nil {
			a.RiskCounts = map[string]int{}
		}
		if n := a.RiskCounts["pdb_blocks_drain"]; n > 0 {
			add("critical", "pdb_blocks_drain", fmt.Sprintf("%d PodDisruptionBudget(s) block draining", n), "",
				"Scale the workloads up, relax the PDBs, or upgrade without drain (cordon only).")
		}
		if n := a.RiskCounts["bare_pod"]; n > 0 {
			add("warning", "bare_pods", fmt.Sprintf("%d pod(s) without a controller", n), "A drain deletes them for good.", "Run them under a Deployment/StatefulSet, or accept losing them.")
		}
		if n := a.RiskCounts["single_replica"]; n > 0 {
			add("warning", "single_replicas", fmt.Sprintf("%d single-replica workload(s)", n), "Unavailable while their node drains.", "Scale to 2+ replicas with a PDB for zero downtime.")
		}
		// failing now (crash loop, image pull, pending…) vs. only restarted often in the past
		var critPods, flappy []string
		for _, p := range st.ProblemPods {
			if p.Namespace != "kube-system" {
				continue
			}
			if p.Reason == "Restarting" {
				flappy = append(flappy, fmt.Sprintf("%s (%d restarts)", p.Name, p.Restarts))
			} else {
				critPods = append(critPods, p.Name+" ("+p.Reason+")")
			}
		}
		if len(critPods) > 0 {
			add("critical", "system_pods_failing", fmt.Sprintf("%d kube-system pod(s) failing", len(critPods)), strings.Join(first(critPods, 5), ", "),
				"Fix control-plane / system pods before upgrading.")
		}
		if len(flappy) > 0 {
			add("warning", "system_pods_restarting", fmt.Sprintf("%d kube-system pod(s) restarted often", len(flappy)), strings.Join(first(flappy, 5), ", "),
				"Running now, but check why they restarted (kubectl -n kube-system describe pod).")
		}
		if len(critPods) == 0 && len(flappy) == 0 && len(st.ProblemPods) > 0 {
			add("info", "pods_failing", fmt.Sprintf("%d pod(s) failing", len(st.ProblemPods)), "Already failing before the upgrade — the health check ignores pre-existing problems.", "")
		}
		if len(st.PressuredNodes) > 0 {
			add("warning", "node_pressure", "Node resource pressure", strings.Join(st.PressuredNodes, ", "), "Free resources: drained pods must fit on the remaining nodes.")
		}
		if !st.SUCInstalled && k8s.UpgradeMethod(a.Distro) == k8s.MethodSUC {
			add("info", "suc_missing", "system-upgrade-controller not installed", "Kubetide installs it when the first upgrade starts.", "")
		}
	} else {
		add("info", "no_workload_data", "Workload analysis pending", "Collected in the background every few minutes.", "")
	}

	if len(info.Nodes) == 1 {
		add("warning", "single_node", "Single-node cluster", "Every workload is down while the node restarts.", "Schedule a maintenance window.")
	}

	// ── readiness ──
	if a.Readiness == "" {
		hasCrit, hasWarn := false, false
		for _, f := range a.Findings {
			if urgencyOnly[f.Code] {
				continue // a reason to upgrade, not a risk of upgrading
			}
			hasCrit = hasCrit || f.Severity == "critical"
			hasWarn = hasWarn || f.Severity == "warning"
		}
		switch {
		case len(a.Candidates) == 0 && err == nil:
			a.Readiness = UpToDate
		case hasCrit:
			a.Readiness = Blocked
		case hasWarn:
			a.Readiness = Caution
		default:
			a.Readiness = Ready
		}
	}
	sort.SliceStable(a.Findings, func(i, j int) bool { return sevRank[a.Findings[i].Severity] < sevRank[a.Findings[j].Severity] })
	a.StopPlan = stopPlan(a, c)
	return a
}

var sevRank = map[string]int{"critical": 0, "warning": 1, "info": 2}

// urgencyOnly findings raise urgency but do not make an upgrade riskier.
var urgencyOnly = map[string]bool{"out_of_support": true}

func stopPlan(a Assessment, c store.Cluster) StopPlan {
	p := StopPlan{Strategy: "rolling", StopOnFailure: true, HealthCheck: true, FailOnRegression: true}
	if a.Nodes >= 3 {
		p.Strategy = "canary" // one node first, the rest only if it comes back healthy
	}
	tool := "k3s"
	if a.Distro == k8s.DistroRKE2 {
		tool = "rke2"
	}
	p.BeforeUpgrade = []string{
		fmt.Sprintf("Take an etcd snapshot on a server node: %s etcd-snapshot save --name pre-upgrade-%s (single-server k3s with SQLite: copy /var/lib/rancher/k3s/server/db).", tool, strings.ReplaceAll(a.CurrentVersion, "+", "-")),
		"Back up application data of stateful workloads.",
	}
	if a.RiskCounts["pdb_blocks_drain"] > 0 {
		p.BeforeUpgrade = append(p.BeforeUpgrade, "Resolve the PodDisruptionBudgets that allow 0 disruptions, or the drain will hang until the timeout.")
	}
	if a.Environment == "prod" {
		p.BeforeUpgrade = append(p.BeforeUpgrade, "Upgrade a dev/staging cluster on the same version first and let it run for a while.")
	}
	p.OnFailure = []string{
		"Kubetide stops the rollout: it deletes the upgrade plans, so system-upgrade-controller upgrades no further node.",
		"With stop on failure, a batch skips every later wave.",
		"With the health check, a regression after the upgrade (workloads that do not recover) fails the job instead of passing silently.",
		"Nodes that were already upgraded keep the new version; nodes left cordoned are listed in the job log (kubectl uncordon <node> after checking them).",
	}
	p.Recovery = []string{
		"Read the job log and the health report to find the failing node or workload.",
		"Fix the cause, then start the upgrade again to the same version.",
		"After a patch upgrade (same minor), Roll back on the upgrade page re-applies the previous version through system-upgrade-controller.",
		fmt.Sprintf("Kubernetes does not support going back a minor version: restore the etcd snapshot (%s server --cluster-reset --cluster-reset-restore-path=<snapshot>) and reinstall the previous version on every node.", tool),
	}
	return p
}

// planWaves groups upgradable clusters: lower environments first, the first production
// cluster alone as a canary.
func planWaves(as []Assessment) []Wave {
	byEnv := map[string][]Assessment{}
	for _, a := range as {
		if a.Readiness == Ready || a.Readiness == Caution {
			byEnv[a.Environment] = append(byEnv[a.Environment], a)
		}
	}
	// within an environment: ready before caution, smaller before larger
	order := func(l []Assessment) {
		sort.SliceStable(l, func(i, j int) bool {
			if (l[i].Readiness == Ready) != (l[j].Readiness == Ready) {
				return l[i].Readiness == Ready
			}
			if l[i].Nodes != l[j].Nodes {
				return l[i].Nodes < l[j].Nodes
			}
			return l[i].Urgency > l[j].Urgency
		})
	}
	ids := func(l []Assessment) []string {
		out := make([]string, len(l))
		for i, a := range l {
			out[i] = a.ClusterID
		}
		return out
	}
	var waves []Wave
	addWave := func(label, reason string, l []Assessment) {
		if len(l) == 0 {
			return
		}
		waves = append(waves, Wave{Number: len(waves) + 1, Label: label, Clusters: ids(l), Reason: reason})
	}
	dev, stg, prod := byEnv["dev"], byEnv["staging"], byEnv["prod"]
	order(dev)
	order(stg)
	order(prod)
	addWave("Development", "lowest risk: surfaces problems with the new version first", dev)
	addWave("Staging", "production-like: validates the version before production", stg)
	if len(prod) > 1 {
		addWave("Production canary", "one production cluster first, the smallest ready one", prod[:1])
		addWave("Production", "the remaining production clusters", prod[1:])
	} else {
		addWave("Production", "after the lower environments succeeded", prod)
	}
	if waves == nil {
		waves = []Wave{}
	}
	return waves
}

func shortMinor(v string) string {
	m := k8s.ParseMinor(v)
	if m <= 0 {
		return v
	}
	return fmt.Sprintf("1.%d", m)
}

func first(l []string, n int) []string {
	if len(l) > n {
		return l[:n]
	}
	return l
}
