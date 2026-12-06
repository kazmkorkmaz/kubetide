package k8s

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type NodeInfo struct {
	Name           string            `json:"name"`
	Roles          []string          `json:"roles"`
	Status         string            `json:"status"`
	Version        string            `json:"version"`
	InternalIP     string            `json:"internal_ip"`
	Labels         map[string]string `json:"labels"`
	MemoryPressure bool              `json:"memory_pressure"`
	DiskPressure   bool              `json:"disk_pressure"`
	PIDPressure    bool              `json:"pid_pressure"`
	PodCount       int               `json:"pod_count"`

	OSImage          string    `json:"os_image"`
	KernelVersion    string    `json:"kernel_version"`
	ContainerRuntime string    `json:"container_runtime"`
	Architecture     string    `json:"architecture"`
	Unschedulable    bool      `json:"unschedulable"`
	Taints           []string  `json:"taints"`
	CreatedAt        time.Time `json:"created_at"`

	// CPU values are millicores, memory values are bytes. Usage is -1 when metrics are unavailable.
	CPUCapacity       int64 `json:"cpu_capacity"`
	CPUAllocatable    int64 `json:"cpu_allocatable"`
	CPURequests       int64 `json:"cpu_requests"`
	CPUUsage          int64 `json:"cpu_usage"`
	MemoryCapacity    int64 `json:"memory_capacity"`
	MemoryAllocatable int64 `json:"memory_allocatable"`
	MemoryRequests    int64 `json:"memory_requests"`
	MemoryUsage       int64 `json:"memory_usage"`
	PodCapacity       int64 `json:"pod_capacity"`
}

type ResourceTotals struct {
	CPUCapacity       int64 `json:"cpu_capacity"`
	CPUAllocatable    int64 `json:"cpu_allocatable"`
	CPURequests       int64 `json:"cpu_requests"`
	CPUUsage          int64 `json:"cpu_usage"`
	MemoryCapacity    int64 `json:"memory_capacity"`
	MemoryAllocatable int64 `json:"memory_allocatable"`
	MemoryRequests    int64 `json:"memory_requests"`
	MemoryUsage       int64 `json:"memory_usage"`
	PodCapacity       int64 `json:"pod_capacity"`
}

type PodPhaseCounts struct {
	Running   int `json:"running"`
	Pending   int `json:"pending"`
	Succeeded int `json:"succeeded"`
	Failed    int `json:"failed"`
	Unknown   int `json:"unknown"`
}

type WorkloadCounts struct {
	Deployments       int `json:"deployments"`
	DeploymentsReady  int `json:"deployments_ready"`
	StatefulSets      int `json:"statefulsets"`
	StatefulSetsReady int `json:"statefulsets_ready"`
	DaemonSets        int `json:"daemonsets"`
	DaemonSetsReady   int `json:"daemonsets_ready"`
	Services          int `json:"services"`
}

type NamespaceSummary struct {
	Name      string `json:"name"`
	Status    string `json:"status"`
	PodCount  int    `json:"pod_count"`
	CPUReq    int64  `json:"cpu_requests"`
	MemoryReq int64  `json:"memory_requests"`
}

type EventSummary struct {
	Type      string    `json:"type"`
	Reason    string    `json:"reason"`
	Kind      string    `json:"kind"`
	Object    string    `json:"object"`
	Namespace string    `json:"namespace"`
	Message   string    `json:"message"`
	Count     int32     `json:"count"`
	LastSeen  time.Time `json:"last_seen"`
}

type PodProblem struct {
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
	Phase     string `json:"phase"`
	Reason    string `json:"reason"`
	Restarts  int32  `json:"restarts"`
	Node      string `json:"node"`
}

type ClusterInfo struct {
	Nodes          []NodeInfo `json:"nodes"`
	CurrentVersion string     `json:"current_version"`
	Distro         string     `json:"distro"`
	LatestStable   string     `json:"latest_stable"`
	VersionsBehind int        `json:"versions_behind"`
	ServerCount    int        `json:"server_count"`
	AgentCount     int        `json:"agent_count"`
	ReadyCount     int        `json:"ready_count"`
	PodCount       int        `json:"pod_count"`
	NamespaceCount int        `json:"namespace_count"`
	CreatedAt      time.Time  `json:"created_at"` // oldest node — approximates cluster age
	VersionSkew    bool       `json:"version_skew"`
	ObservedAt     *time.Time `json:"observed_at,omitempty"` // set by the API: when this was read from the cluster

	Rancher          *RancherInfo   `json:"rancher"`
	Pods             PodPhaseCounts `json:"pods"`
	Resources        ResourceTotals `json:"resources"`
	MetricsAvailable bool           `json:"metrics_available"`

	// Populated by GetClusterDetails only.
	Workloads   *WorkloadCounts    `json:"workloads,omitempty"`
	Namespaces  []NamespaceSummary `json:"namespaces,omitempty"`
	Events      []EventSummary     `json:"events,omitempty"`
	ProblemPods []PodProblem       `json:"problem_pods,omitempty"`
	// What a rolling node upgrade would interrupt or block (top entries, plus counts by kind).
	WorkloadRisks []WorkloadRisk `json:"workload_risks,omitempty"`
	RiskCounts    map[string]int `json:"risk_counts,omitempty"`
	SUCInstalled  bool           `json:"suc_installed"`
}

// GetClusterInfo is a consistent (quorum) read of nodes, versions and Rancher state — the
// facts upgrade decisions depend on. It does not list pods, so it stays cheap on large
// clusters.
func GetClusterInfo(ctx context.Context, c *ClusterClient) (*ClusterInfo, error) {
	info, _, err := collectBase(ctx, c, false, "")
	return info, err
}

// GetClusterSummary is GetClusterInfo served from the API server's watch cache
// (resourceVersion=0): no etcd round trip, possibly a moment behind. For background refreshes.
func GetClusterSummary(ctx context.Context, c *ClusterClient) (*ClusterInfo, error) {
	info, _, err := collectBase(ctx, c, false, "0")
	return info, err
}

// GetClusterDetails adds pods, resource requests, metrics, workload health, namespaces,
// warning events and unhealthy pods. It lists every pod, so it is the expensive read.
func GetClusterDetails(ctx context.Context, c *ClusterClient) (*ClusterInfo, error) {
	info, pods, err := collectBase(ctx, c, true, "0")
	if err != nil {
		return nil, err
	}

	var wg sync.WaitGroup
	wg.Add(5)
	go func() { defer wg.Done(); info.WorkloadRisks, info.RiskCounts = AssessWorkloadRisks(ctx, c, pods) }()
	go func() { defer wg.Done(); applyMetrics(ctx, c, info) }()
	go func() { defer wg.Done(); info.Workloads = collectWorkloads(ctx, c) }()
	go func() { defer wg.Done(); info.Events = collectEvents(ctx, c) }()
	go func() { defer wg.Done(); info.Namespaces = collectNamespaces(ctx, c, pods) }()
	wg.Wait()

	info.ProblemPods = findProblemPods(pods)
	info.SUCInstalled = SUCInstalled(pods)
	return info, nil
}

func collectBase(ctx context.Context, c *ClusterClient, withPods bool, rv string) (*ClusterInfo, []corev1.Pod, error) {
	nodes, err := c.Clientset.CoreV1().Nodes().List(ctx, metav1.ListOptions{ResourceVersion: rv})
	if err != nil {
		return nil, nil, fmt.Errorf("list nodes: %w", err)
	}

	info := &ClusterInfo{Nodes: []NodeInfo{}}
	versionSet := map[string]int{}

	for _, n := range nodes.Items {
		ni := nodeToInfo(n)
		info.Nodes = append(info.Nodes, ni)
		if ni.Status == "Ready" {
			info.ReadyCount++
		}
		if isServer(n) {
			info.ServerCount++
		} else {
			info.AgentCount++
		}
		versionSet[ni.Version]++
		if info.CreatedAt.IsZero() || ni.CreatedAt.Before(info.CreatedAt) {
			info.CreatedAt = ni.CreatedAt
		}
	}
	for v, count := range versionSet {
		if count > versionSet[info.CurrentVersion] {
			info.CurrentVersion = v
		}
	}
	info.VersionSkew = len(versionSet) > 1
	info.Distro = DetectDistro(info.CurrentVersion)

	// servers first, then by name — stable ordering for the UI
	sort.SliceStable(info.Nodes, func(i, j int) bool {
		si, sj := isServerRoles(info.Nodes[i].Roles), isServerRoles(info.Nodes[j].Roles)
		if si != sj {
			return si
		}
		return info.Nodes[i].Name < info.Nodes[j].Name
	})

	var podItems []corev1.Pod
	if withPods {
		pods, err := c.Clientset.CoreV1().Pods("").List(ctx, metav1.ListOptions{ResourceVersion: rv})
		if err == nil {
			podItems = pods.Items
			byNode := map[string]int{}
			cpuReq := map[string]int64{}
			memReq := map[string]int64{}
			for _, p := range pods.Items {
				switch p.Status.Phase {
				case corev1.PodRunning:
					info.Pods.Running++
				case corev1.PodPending:
					info.Pods.Pending++
				case corev1.PodSucceeded:
					info.Pods.Succeeded++
				case corev1.PodFailed:
					info.Pods.Failed++
				default:
					info.Pods.Unknown++
				}
				if p.Spec.NodeName == "" || isTerminal(p) {
					continue
				}
				byNode[p.Spec.NodeName]++
				cpu, mem := podRequests(p)
				cpuReq[p.Spec.NodeName] += cpu
				memReq[p.Spec.NodeName] += mem
			}
			info.PodCount = len(pods.Items)
			for i := range info.Nodes {
				n := &info.Nodes[i]
				n.PodCount = byNode[n.Name]
				n.CPURequests = cpuReq[n.Name]
				n.MemoryRequests = memReq[n.Name]
			}
		}
	}

	for _, n := range info.Nodes {
		r := &info.Resources
		r.CPUCapacity += n.CPUCapacity
		r.CPUAllocatable += n.CPUAllocatable
		r.CPURequests += n.CPURequests
		r.MemoryCapacity += n.MemoryCapacity
		r.MemoryAllocatable += n.MemoryAllocatable
		r.MemoryRequests += n.MemoryRequests
		r.PodCapacity += n.PodCapacity
	}
	info.Resources.CPUUsage = -1
	info.Resources.MemoryUsage = -1

	if withPods {
		if ns, err := c.Clientset.CoreV1().Namespaces().List(ctx, metav1.ListOptions{ResourceVersion: rv}); err == nil {
			info.NamespaceCount = len(ns.Items)
		}
	}

	info.Rancher = DetectRancher(ctx, c, info.Nodes)
	return info, podItems, nil
}

func isTerminal(p corev1.Pod) bool {
	return p.Status.Phase == corev1.PodSucceeded || p.Status.Phase == corev1.PodFailed
}

func podRequests(p corev1.Pod) (cpu, mem int64) {
	for _, ctr := range p.Spec.Containers {
		if q, ok := ctr.Resources.Requests[corev1.ResourceCPU]; ok {
			cpu += q.MilliValue()
		}
		if q, ok := ctr.Resources.Requests[corev1.ResourceMemory]; ok {
			mem += q.Value()
		}
	}
	return
}

func nodeToInfo(n corev1.Node) NodeInfo {
	ni := NodeInfo{
		Name:             n.Name,
		Version:          n.Status.NodeInfo.KubeletVersion,
		Labels:           n.Labels,
		OSImage:          n.Status.NodeInfo.OSImage,
		KernelVersion:    n.Status.NodeInfo.KernelVersion,
		ContainerRuntime: n.Status.NodeInfo.ContainerRuntimeVersion,
		Architecture:     n.Status.NodeInfo.Architecture,
		Unschedulable:    n.Spec.Unschedulable,
		CreatedAt:        n.CreationTimestamp.Time,
		Taints:           []string{},
		CPUUsage:         -1,
		MemoryUsage:      -1,
		Status:           "Unknown",
	}

	ni.CPUCapacity = n.Status.Capacity.Cpu().MilliValue()
	ni.CPUAllocatable = n.Status.Allocatable.Cpu().MilliValue()
	ni.MemoryCapacity = n.Status.Capacity.Memory().Value()
	ni.MemoryAllocatable = n.Status.Allocatable.Memory().Value()
	ni.PodCapacity = n.Status.Allocatable.Pods().Value()

	for _, t := range n.Spec.Taints {
		s := t.Key
		if t.Value != "" {
			s += "=" + t.Value
		}
		ni.Taints = append(ni.Taints, s+":"+string(t.Effect))
	}

	for label := range n.Labels {
		if strings.HasPrefix(label, "node-role.kubernetes.io/") {
			ni.Roles = append(ni.Roles, strings.TrimPrefix(label, "node-role.kubernetes.io/"))
		}
	}
	sort.Strings(ni.Roles)
	if len(ni.Roles) == 0 {
		ni.Roles = []string{"worker"}
	}

	for _, c := range n.Status.Conditions {
		switch c.Type {
		case corev1.NodeReady:
			if c.Status == corev1.ConditionTrue {
				ni.Status = "Ready"
			} else {
				ni.Status = "NotReady"
			}
		case corev1.NodeMemoryPressure:
			ni.MemoryPressure = c.Status == corev1.ConditionTrue
		case corev1.NodeDiskPressure:
			ni.DiskPressure = c.Status == corev1.ConditionTrue
		case corev1.NodePIDPressure:
			ni.PIDPressure = c.Status == corev1.ConditionTrue
		}
	}

	for _, addr := range n.Status.Addresses {
		if addr.Type == corev1.NodeInternalIP {
			ni.InternalIP = addr.Address
		}
	}
	return ni
}

func isServer(n corev1.Node) bool {
	_, cp := n.Labels["node-role.kubernetes.io/control-plane"]
	_, master := n.Labels["node-role.kubernetes.io/master"]
	return cp || master
}

func isServerRoles(roles []string) bool {
	for _, r := range roles {
		if r == "control-plane" || r == "master" {
			return true
		}
	}
	return false
}

// ── details ──────────────────────────────────────────────────────────────────

type nodeMetricsList struct {
	Items []struct {
		Metadata struct {
			Name string `json:"name"`
		} `json:"metadata"`
		Usage map[string]string `json:"usage"`
	} `json:"items"`
}

// applyMetrics reads node usage from metrics-server, if it is installed.
func applyMetrics(ctx context.Context, c *ClusterClient, info *ClusterInfo) {
	raw, err := c.Clientset.Discovery().RESTClient().Get().
		AbsPath("/apis/metrics.k8s.io/v1beta1/nodes").SetHeader("Accept", "application/json").DoRaw(ctx)
	if err != nil {
		return
	}
	var list nodeMetricsList
	if json.Unmarshal(raw, &list) != nil || len(list.Items) == 0 {
		return
	}

	type usage struct{ cpu, mem int64 }
	byNode := map[string]usage{}
	for _, it := range list.Items {
		var u usage
		if q, err := resource.ParseQuantity(it.Usage["cpu"]); err == nil {
			u.cpu = q.MilliValue()
		}
		if q, err := resource.ParseQuantity(it.Usage["memory"]); err == nil {
			u.mem = q.Value()
		}
		byNode[it.Metadata.Name] = u
	}

	info.MetricsAvailable = true
	info.Resources.CPUUsage, info.Resources.MemoryUsage = 0, 0
	for i := range info.Nodes {
		u, ok := byNode[info.Nodes[i].Name]
		if !ok {
			continue
		}
		info.Nodes[i].CPUUsage = u.cpu
		info.Nodes[i].MemoryUsage = u.mem
		info.Resources.CPUUsage += u.cpu
		info.Resources.MemoryUsage += u.mem
	}
}

func collectWorkloads(ctx context.Context, c *ClusterClient) *WorkloadCounts {
	w := &WorkloadCounts{}
	apps := c.Clientset.AppsV1()
	if l, err := apps.Deployments("").List(ctx, metav1.ListOptions{}); err == nil {
		w.Deployments = len(l.Items)
		for _, d := range l.Items {
			want := int32(1)
			if d.Spec.Replicas != nil {
				want = *d.Spec.Replicas
			}
			if d.Status.AvailableReplicas >= want {
				w.DeploymentsReady++
			}
		}
	}
	if l, err := apps.StatefulSets("").List(ctx, metav1.ListOptions{}); err == nil {
		w.StatefulSets = len(l.Items)
		for _, s := range l.Items {
			want := int32(1)
			if s.Spec.Replicas != nil {
				want = *s.Spec.Replicas
			}
			if s.Status.ReadyReplicas >= want {
				w.StatefulSetsReady++
			}
		}
	}
	if l, err := apps.DaemonSets("").List(ctx, metav1.ListOptions{}); err == nil {
		w.DaemonSets = len(l.Items)
		for _, d := range l.Items {
			if d.Status.NumberReady >= d.Status.DesiredNumberScheduled {
				w.DaemonSetsReady++
			}
		}
	}
	if l, err := c.Clientset.CoreV1().Services("").List(ctx, metav1.ListOptions{}); err == nil {
		w.Services = len(l.Items)
	}
	return w
}

func collectEvents(ctx context.Context, c *ClusterClient) []EventSummary {
	l, err := c.Clientset.CoreV1().Events("").List(ctx, metav1.ListOptions{FieldSelector: "type=Warning"})
	if err != nil {
		return []EventSummary{}
	}
	out := make([]EventSummary, 0, len(l.Items))
	for _, e := range l.Items {
		last := e.LastTimestamp.Time
		if last.IsZero() {
			last = e.EventTime.Time
		}
		if last.IsZero() {
			last = e.CreationTimestamp.Time
		}
		count := e.Count
		if count == 0 {
			count = 1
		}
		out = append(out, EventSummary{
			Type:      e.Type,
			Reason:    e.Reason,
			Kind:      e.InvolvedObject.Kind,
			Object:    e.InvolvedObject.Name,
			Namespace: e.InvolvedObject.Namespace,
			Message:   strings.TrimSpace(e.Message),
			Count:     count,
			LastSeen:  last,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].LastSeen.After(out[j].LastSeen) })
	if len(out) > 30 {
		out = out[:30]
	}
	return out
}

func collectNamespaces(ctx context.Context, c *ClusterClient, pods []corev1.Pod) []NamespaceSummary {
	l, err := c.Clientset.CoreV1().Namespaces().List(ctx, metav1.ListOptions{})
	if err != nil {
		return []NamespaceSummary{}
	}
	idx := map[string]*NamespaceSummary{}
	out := make([]NamespaceSummary, len(l.Items))
	for i, ns := range l.Items {
		out[i] = NamespaceSummary{Name: ns.Name, Status: string(ns.Status.Phase)}
		idx[ns.Name] = &out[i]
	}
	for _, p := range pods {
		s, ok := idx[p.Namespace]
		if !ok || isTerminal(p) {
			continue
		}
		s.PodCount++
		cpu, mem := podRequests(p)
		s.CPUReq += cpu
		s.MemoryReq += mem
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].PodCount != out[j].PodCount {
			return out[i].PodCount > out[j].PodCount
		}
		return out[i].Name < out[j].Name
	})
	return out
}

var badWaitingReasons = map[string]bool{
	"CrashLoopBackOff": true, "ImagePullBackOff": true, "ErrImagePull": true,
	"CreateContainerConfigError": true, "CreateContainerError": true, "InvalidImageName": true,
}

func findProblemPods(pods []corev1.Pod) []PodProblem {
	out := []PodProblem{}
	for _, p := range pods {
		if p.Status.Phase == corev1.PodSucceeded {
			continue
		}
		var restarts int32
		reason := ""
		for _, cs := range p.Status.ContainerStatuses {
			restarts += cs.RestartCount
			if cs.State.Waiting != nil && badWaitingReasons[cs.State.Waiting.Reason] {
				reason = cs.State.Waiting.Reason
			}
		}
		switch {
		case reason != "":
		case p.Status.Phase == corev1.PodFailed || p.Status.Phase == corev1.PodUnknown:
			reason = p.Status.Reason
			if reason == "" {
				reason = string(p.Status.Phase)
			}
		case p.Status.Phase == corev1.PodPending && time.Since(p.CreationTimestamp.Time) > 2*time.Minute:
			reason = "Pending"
			for _, c := range p.Status.Conditions {
				if c.Type == corev1.PodScheduled && c.Status == corev1.ConditionFalse && c.Reason != "" {
					reason = c.Reason
				}
			}
		case restarts >= 5:
			reason = "Restarting"
		default:
			continue
		}
		out = append(out, PodProblem{
			Namespace: p.Namespace,
			Name:      p.Name,
			Phase:     string(p.Status.Phase),
			Reason:    reason,
			Restarts:  restarts,
			Node:      p.Spec.NodeName,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Restarts > out[j].Restarts })
	if len(out) > 25 {
		out = out[:25]
	}
	return out
}
