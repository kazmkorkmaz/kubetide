package upgrade

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/kubetide/kubetide/internal/k8s"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	sigsyaml "sigs.k8s.io/yaml"
)

// Options controls how an upgrade job rolls out. It is stored on the job (JSON) so every
// run is reproducible and auditable. Fields that only apply to one method are ignored by the others.
type Options struct {
	// ── rollout ──
	ServerConcurrency    int  `json:"server_concurrency"`     // control-plane nodes upgraded at once (SUC)
	AgentConcurrency     int  `json:"agent_concurrency"`      // worker nodes upgraded at once (all methods)
	AllowMinorSkip       bool `json:"allow_minor_skip"`       // allow jumping more than one minor (SUC only, unsafe)
	ServerTimeoutMinutes int  `json:"server_timeout_minutes"` // give up on the control-plane phase after this long
	AgentTimeoutMinutes  int  `json:"agent_timeout_minutes"`  // give up on the worker phase after this long

	// ── node preparation ──
	Cordon       bool         `json:"cordon"`        // mark nodes unschedulable before upgrading
	DrainServers bool         `json:"drain_servers"` // evict workloads from control-plane nodes
	DrainAgents  bool         `json:"drain_agents"`  // evict workloads from worker nodes
	Drain        DrainOptions `json:"drain"`

	// ── scheduling (SUC) ──
	ServerTolerations []Toleration      `json:"server_tolerations"`
	AgentTolerations  []Toleration      `json:"agent_tolerations"`
	AgentNodeSelector map[string]string `json:"agent_node_selector"` // extra labels a worker must have to be upgraded

	// ── images & controller ──
	UpgradeImage       string `json:"upgrade_image"`         // SUC: repository of the upgrade image (tag = target version)
	ServiceAccountName string `json:"service_account_name"`  // SUC: service account the upgrade jobs run as
	SUCVersion         string `json:"suc_version"`           // SUC: controller release installed when missing
	SUCManifestBaseURL string `json:"suc_manifest_base_url"` // SUC: where crd.yaml / system-upgrade-controller.yaml are fetched from
	NodeImage          string `json:"node_image"`            // kubeadm/k0s: image of the per-node upgrade pod

	// ── post-upgrade health validation ──
	HealthCheck            bool `json:"health_check"`              // compare nodes/workloads before and after the upgrade
	HealthTimeoutMinutes   int  `json:"health_timeout_minutes"`    // how long workloads may take to recover
	HealthFailOnRegression bool `json:"health_fail_on_regression"` // fail the job (and stop a batch) when something broke
}

type DrainOptions struct {
	IgnoreDaemonSets         bool   `json:"ignore_daemonsets"`
	DeleteEmptydirData       bool   `json:"delete_emptydir_data"`
	Force                    bool   `json:"force"`
	DisableEviction          bool   `json:"disable_eviction"`
	TimeoutSeconds           int    `json:"timeout_seconds"`
	GracePeriodSeconds       int    `json:"grace_period_seconds"` // -1 = use each pod's own grace period
	SkipWaitForDeleteTimeout int    `json:"skip_wait_for_delete_timeout"`
	PodSelector              string `json:"pod_selector"`
}

type Toleration struct {
	Key      string `json:"key,omitempty"`
	Operator string `json:"operator,omitempty"` // Exists | Equal
	Value    string `json:"value,omitempty"`
	Effect   string `json:"effect,omitempty"` // NoSchedule | PreferNoSchedule | NoExecute | "" (all)
}

// DefaultOptions returns safe defaults for a method + strategy.
func DefaultOptions(method, strategy string) Options {
	agents := 2
	if strategy == "canary" {
		agents = 1
	}
	o := Options{
		ServerConcurrency:    1,
		AgentConcurrency:     agents,
		ServerTimeoutMinutes: 30,
		AgentTimeoutMinutes:  45,
		Cordon:               true,
		DrainServers:         false,
		DrainAgents:          true,
		Drain: DrainOptions{
			IgnoreDaemonSets:         true,
			DeleteEmptydirData:       true,
			Force:                    false,
			TimeoutSeconds:           600,
			GracePeriodSeconds:       -1,
			SkipWaitForDeleteTimeout: 60,
		},
		AgentNodeSelector:      map[string]string{},
		AgentTolerations:       []Toleration{},
		HealthCheck:            true,
		HealthTimeoutMinutes:   10,
		HealthFailOnRegression: true,
	}
	switch method {
	case k8s.MethodSUC:
		o.ServerTolerations = []Toleration{
			{Key: "CriticalAddonsOnly", Operator: "Exists"},
			{Key: "node-role.kubernetes.io/control-plane", Operator: "Exists", Effect: "NoSchedule"},
			{Key: "node-role.kubernetes.io/master", Operator: "Exists", Effect: "NoSchedule"},
			{Key: "node-role.kubernetes.io/etcd", Operator: "Exists", Effect: "NoExecute"},
		}
		o.ServiceAccountName = "system-upgrade"
		o.SUCVersion = defaultSUCVersion
		o.SUCManifestBaseURL = "https://github.com/rancher/system-upgrade-controller/releases/download"
	default:
		o.ServerTolerations = []Toleration{}
		o.NodeImage = nodeJobImage() // KUBETIDE_NODE_IMAGE or busybox:1.36
	}
	return o
}

// ParseOptions merges user JSON over the defaults, so partial option sets are fine.
func ParseOptions(raw, method, strategy string) (Options, error) {
	o := DefaultOptions(method, strategy)
	if strings.TrimSpace(raw) == "" || raw == "null" {
		return o, nil
	}
	if err := json.Unmarshal([]byte(raw), &o); err != nil {
		return o, fmt.Errorf("invalid options: %w", err)
	}
	return o, o.Validate(method)
}

func (o Options) Validate(method string) error {
	var errs []string
	if o.ServerConcurrency < 1 || o.ServerConcurrency > 10 {
		errs = append(errs, "server_concurrency must be 1–10")
	}
	if o.AgentConcurrency < 1 || o.AgentConcurrency > 50 {
		errs = append(errs, "agent_concurrency must be 1–50")
	}
	if o.ServerTimeoutMinutes < 5 || o.AgentTimeoutMinutes < 5 {
		errs = append(errs, "timeouts must be at least 5 minutes")
	}
	if o.Drain.TimeoutSeconds < 0 || o.Drain.SkipWaitForDeleteTimeout < 0 {
		errs = append(errs, "drain timeouts cannot be negative")
	}
	if o.HealthCheck && (o.HealthTimeoutMinutes < 1 || o.HealthTimeoutMinutes > 120) {
		errs = append(errs, "health_timeout_minutes must be 1–120")
	}
	if o.Drain.GracePeriodSeconds < -1 {
		errs = append(errs, "drain.grace_period_seconds must be -1 or more")
	}
	for _, t := range append(append([]Toleration{}, o.ServerTolerations...), o.AgentTolerations...) {
		if t.Operator != "" && t.Operator != "Exists" && t.Operator != "Equal" {
			errs = append(errs, "toleration operator must be Exists or Equal")
		}
		if t.Operator == "Exists" && t.Value != "" {
			errs = append(errs, "toleration with operator Exists cannot have a value")
		}
		switch t.Effect {
		case "", "NoSchedule", "PreferNoSchedule", "NoExecute":
		default:
			errs = append(errs, "toleration effect must be NoSchedule, PreferNoSchedule, NoExecute or empty")
		}
	}
	for _, s := range []string{o.UpgradeImage, o.NodeImage, o.ServiceAccountName, o.SUCVersion} {
		if strings.ContainsAny(s, " \t\n\"'`$;&|") {
			errs = append(errs, fmt.Sprintf("invalid characters in %q", s))
		}
	}
	if method == k8s.MethodSUC && o.SUCManifestBaseURL != "" && !strings.HasPrefix(o.SUCManifestBaseURL, "http") {
		errs = append(errs, "suc_manifest_base_url must be an http(s) URL")
	}
	if len(errs) > 0 {
		return fmt.Errorf("%s", strings.Join(errs, "; "))
	}
	return nil
}

// ── SUC plan rendering ───────────────────────────────────────────────────────

const (
	serverLabel = "upgrade.kubetide.io/server"
	agentLabel  = "upgrade.kubetide.io/agent"
)

func ServerPlanName(jobID string) string { return "ktide-server-" + jobID[:8] }
func AgentPlanName(jobID string) string  { return "ktide-agent-" + jobID[:8] }

func tolerationsToObj(ts []Toleration) []interface{} {
	out := make([]interface{}, 0, len(ts))
	for _, t := range ts {
		m := map[string]interface{}{}
		if t.Key != "" {
			m["key"] = t.Key
		}
		if t.Operator != "" {
			m["operator"] = t.Operator
		}
		if t.Value != "" {
			m["value"] = t.Value
		}
		if t.Effect != "" {
			m["effect"] = t.Effect
		}
		out = append(out, m)
	}
	return out
}

func (o Options) drainObj() map[string]interface{} {
	d := map[string]interface{}{
		"ignoreDaemonSets":   o.Drain.IgnoreDaemonSets,
		"deleteEmptydirData": o.Drain.DeleteEmptydirData,
		"force":              o.Drain.Force,
		"disableEviction":    o.Drain.DisableEviction,
	}
	if o.Drain.TimeoutSeconds > 0 {
		d["timeout"] = int64(o.Drain.TimeoutSeconds) * 1_000_000_000 // time.Duration in ns
	}
	if o.Drain.GracePeriodSeconds >= 0 {
		d["gracePeriod"] = int64(o.Drain.GracePeriodSeconds)
	}
	if o.Drain.SkipWaitForDeleteTimeout > 0 {
		d["skipWaitForDeleteTimeout"] = int64(o.Drain.SkipWaitForDeleteTimeout)
	}
	if o.Drain.PodSelector != "" {
		d["podSelector"] = map[string]interface{}{"matchLabels": parseSelector(o.Drain.PodSelector)}
	}
	return d
}

func parseSelector(s string) map[string]interface{} {
	out := map[string]interface{}{}
	for _, part := range strings.Split(s, ",") {
		kv := strings.SplitN(strings.TrimSpace(part), "=", 2)
		if len(kv) == 2 && kv[0] != "" {
			out[strings.TrimSpace(kv[0])] = strings.TrimSpace(kv[1])
		}
	}
	return out
}

func (o Options) upgradeImage(currentVersion string) string {
	if o.UpgradeImage != "" {
		return o.UpgradeImage
	}
	if strings.Contains(currentVersion, "rke2") {
		return "rancher/rke2-upgrade"
	}
	return "rancher/k3s-upgrade"
}

// RenderPlan builds one SUC Plan. role is "server" or "agent".
func (o Options) RenderPlan(name, role, currentVersion, targetVersion string) *unstructured.Unstructured {
	match := map[string]interface{}{}
	concurrency := int64(o.ServerConcurrency)
	tolerations := o.ServerTolerations
	drain := o.DrainServers
	if role == "server" {
		match[serverLabel] = "true"
	} else {
		match[agentLabel] = "true"
		for k, v := range o.AgentNodeSelector {
			match[k] = v
		}
		concurrency = int64(o.AgentConcurrency)
		tolerations = o.AgentTolerations
		drain = o.DrainAgents
	}

	spec := map[string]interface{}{
		"concurrency":        concurrency,
		"version":            targetVersion,
		"nodeSelector":       map[string]interface{}{"matchLabels": match},
		"serviceAccountName": o.ServiceAccountName,
		"cordon":             o.Cordon,
		"upgrade":            map[string]interface{}{"image": o.upgradeImage(currentVersion)},
	}
	if len(tolerations) > 0 {
		spec["tolerations"] = tolerationsToObj(tolerations)
	}
	if drain {
		spec["drain"] = o.drainObj()
	}

	return &unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": "upgrade.cattle.io/v1",
		"kind":       "Plan",
		"metadata": map[string]interface{}{
			"name":      name,
			"namespace": sucNamespace,
			"labels":    map[string]interface{}{"app.kubernetes.io/managed-by": "kubetide"},
		},
		"spec": spec,
	}}
}

// RenderPlansYAML renders both plans as a multi-document YAML string for previews / audit.
func (o Options) RenderPlansYAML(jobID, currentVersion, targetVersion string) (string, error) {
	var docs []string
	for _, p := range []struct{ name, role string }{
		{ServerPlanName(jobID), "server"}, {AgentPlanName(jobID), "agent"},
	} {
		b, err := sigsyaml.Marshal(o.RenderPlan(p.name, p.role, currentVersion, targetVersion).Object)
		if err != nil {
			return "", err
		}
		docs = append(docs, fmt.Sprintf("# %s nodes\n%s", p.role, b))
	}
	return strings.Join(docs, "---\n"), nil
}

// RenderManifests renders what a job applies: the two SUC Plans, or for kubeadm/k0s the
// per-node upgrade pod (one is shown; Kubetide creates one per node in order).
func RenderManifests(method, jobID, currentVersion, targetVersion string, o Options, cpNode, workerNode string) (string, error) {
	if len(jobID) < 8 {
		jobID += "00000000"
	}
	if method == k8s.MethodSUC {
		return o.RenderPlansYAML(jobID, currentVersion, targetVersion)
	}
	var docs []string
	for _, n := range []struct{ node, mode, role string }{{cpNode, "apply", "first control-plane node"}, {workerNode, "node", "each worker node"}} {
		if n.node == "" {
			continue
		}
		script, err := nodeScript(method, n.mode, targetVersion)
		if err != nil {
			return "", err
		}
		pod := UpgradePod(podNameFor(jobID, n.node), n.node, jobID, script, o.NodeImage)
		pod.TypeMeta.APIVersion, pod.TypeMeta.Kind = "v1", "Pod"
		b, err := sigsyaml.Marshal(pod)
		if err != nil {
			return "", err
		}
		y := strings.Replace(string(b), "status: {}\n", "", 1)
		y = strings.Replace(y, "  creationTimestamp: null\n", "", 1)
		docs = append(docs, fmt.Sprintf("# %s — one pod like this per node, created by Kubetide in order\n%s", n.role, y))
	}
	if len(docs) == 0 {
		return "# no nodes found\n", nil
	}
	return strings.Join(docs, "---\n"), nil
}
