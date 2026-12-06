package k8s

import (
	"fmt"
	"strconv"
	"strings"
)

// CompatStatus represents how compatible a tool is with a given K8s minor version
type CompatStatus string

const (
	CompatOK      CompatStatus = "ok"
	CompatWarn    CompatStatus = "warn"    // version not explicitly tested but likely works
	CompatUnknown CompatStatus = "unknown" // no data
	CompatBreak   CompatStatus = "break"   // known incompatible
)

type CompatResult struct {
	Tool    string       `json:"tool"`
	Version string       `json:"version"`
	K8sMin  int          `json:"k8s_min"`
	K8sMax  int          `json:"k8s_max"`
	Status  CompatStatus `json:"status"`
	Note    string       `json:"note"`
}

// compatEntry defines the K8s minor version range a specific app version supports.
// AppPrefix is matched against the tool's AppVersion (e.g., "2.9" matches "2.9.3", "v2.9.1")
type compatEntry struct {
	chart     string // chart name pattern (lowercase, substring match)
	appPrefix string // app version prefix (e.g., "2.9")
	minK8s    int
	maxK8s    int
}

// Source: official compatibility matrices from each project's docs
var compatMatrix = []compatEntry{
	// ArgoCD  https://argo-cd.readthedocs.io/en/stable/operator-manual/installation/
	{chart: "argo-cd", appPrefix: "2.7", minK8s: 24, maxK8s: 28},
	{chart: "argo-cd", appPrefix: "2.8", minK8s: 25, maxK8s: 29},
	{chart: "argo-cd", appPrefix: "2.9", minK8s: 26, maxK8s: 30},
	{chart: "argo-cd", appPrefix: "2.10", minK8s: 27, maxK8s: 31},
	{chart: "argo-cd", appPrefix: "2.11", minK8s: 28, maxK8s: 32},
	{chart: "argo-cd", appPrefix: "2.12", minK8s: 29, maxK8s: 33},

	// cert-manager  https://cert-manager.io/docs/installation/supported-releases/
	{chart: "cert-manager", appPrefix: "1.12", minK8s: 22, maxK8s: 28},
	{chart: "cert-manager", appPrefix: "1.13", minK8s: 22, maxK8s: 29},
	{chart: "cert-manager", appPrefix: "1.14", minK8s: 22, maxK8s: 30},
	{chart: "cert-manager", appPrefix: "1.15", minK8s: 22, maxK8s: 31},
	{chart: "cert-manager", appPrefix: "1.16", minK8s: 22, maxK8s: 32},

	// Rancher  https://www.suse.com/suse-rancher/support-matrix/
	{chart: "rancher", appPrefix: "2.7", minK8s: 23, maxK8s: 26},
	{chart: "rancher", appPrefix: "2.8", minK8s: 25, maxK8s: 28},
	{chart: "rancher", appPrefix: "2.9", minK8s: 27, maxK8s: 31},
	{chart: "rancher", appPrefix: "2.10", minK8s: 29, maxK8s: 32},
	{chart: "rancher", appPrefix: "2.11", minK8s: 31, maxK8s: 33},

	// kube-prometheus-stack / Prometheus
	{chart: "kube-prometheus-stack", appPrefix: "0.6", minK8s: 24, maxK8s: 29},
	{chart: "kube-prometheus-stack", appPrefix: "0.7", minK8s: 26, maxK8s: 31},
	{chart: "kube-prometheus-stack", appPrefix: "0.8", minK8s: 28, maxK8s: 33},

	// ingress-nginx  https://github.com/kubernetes/ingress-nginx
	{chart: "ingress-nginx", appPrefix: "1.9", minK8s: 24, maxK8s: 29},
	{chart: "ingress-nginx", appPrefix: "1.10", minK8s: 25, maxK8s: 30},
	{chart: "ingress-nginx", appPrefix: "1.11", minK8s: 26, maxK8s: 31},
	{chart: "ingress-nginx", appPrefix: "1.12", minK8s: 27, maxK8s: 32},

	// Longhorn  https://longhorn.io/docs/
	{chart: "longhorn", appPrefix: "1.5", minK8s: 24, maxK8s: 28},
	{chart: "longhorn", appPrefix: "1.6", minK8s: 25, maxK8s: 29},
	{chart: "longhorn", appPrefix: "1.7", minK8s: 26, maxK8s: 31},
	{chart: "longhorn", appPrefix: "1.8", minK8s: 28, maxK8s: 33},

	// Velero  https://velero.io/docs/
	{chart: "velero", appPrefix: "1.12", minK8s: 24, maxK8s: 29},
	{chart: "velero", appPrefix: "1.13", minK8s: 25, maxK8s: 30},
	{chart: "velero", appPrefix: "1.14", minK8s: 26, maxK8s: 31},
	{chart: "velero", appPrefix: "1.15", minK8s: 27, maxK8s: 32},

	// Flux  https://fluxcd.io/flux/installation/
	{chart: "flux", appPrefix: "2.2", minK8s: 25, maxK8s: 29},
	{chart: "flux", appPrefix: "2.3", minK8s: 26, maxK8s: 30},
	{chart: "flux", appPrefix: "2.4", minK8s: 27, maxK8s: 31},

	// Harbor  https://goharbor.io/
	{chart: "harbor", appPrefix: "2.9", minK8s: 24, maxK8s: 29},
	{chart: "harbor", appPrefix: "2.10", minK8s: 25, maxK8s: 30},
	{chart: "harbor", appPrefix: "2.11", minK8s: 26, maxK8s: 31},
}

// CheckCompat returns a CompatResult for a tool against a given K8s minor version
func CheckCompat(tool InstalledTool, k8sMinor int) CompatResult {
	res := CompatResult{
		Tool:    tool.Name,
		Version: tool.AppVersion,
		Status:  CompatUnknown,
		Note:    "No compatibility data available",
	}
	if tool.AppVersion == "" || k8sMinor <= 0 {
		return res
	}

	appVer := strings.TrimPrefix(tool.AppVersion, "v")
	chartLower := strings.ToLower(tool.Name)

	for _, e := range compatMatrix {
		if !contains(chartLower, e.chart) {
			continue
		}
		if !strings.HasPrefix(appVer, e.appPrefix) {
			continue
		}
		res.K8sMin = e.minK8s
		res.K8sMax = e.maxK8s

		if k8sMinor < e.minK8s {
			res.Status = CompatBreak
			res.Note = fmt.Sprintf("Requires K8s ≥ 1.%d (current: 1.%d)", e.minK8s, k8sMinor)
		} else if k8sMinor > e.maxK8s {
			res.Status = CompatBreak
			res.Note = fmt.Sprintf("Not tested beyond K8s 1.%d — upgrade this tool first", e.maxK8s)
		} else {
			res.Status = CompatOK
			res.Note = fmt.Sprintf("Supported on K8s 1.%d–1.%d", e.minK8s, e.maxK8s)
		}
		return res
	}

	// No exact entry — try fuzzy: find any entry for this tool and extrapolate
	var entries []compatEntry
	for _, e := range compatMatrix {
		if contains(chartLower, e.chart) {
			entries = append(entries, e)
		}
	}
	if len(entries) > 0 {
		// Use broadest known range as a hint
		minK := entries[0].minK8s
		maxK := entries[len(entries)-1].maxK8s
		res.K8sMin = minK
		res.K8sMax = maxK
		res.Status = CompatWarn
		res.Note = fmt.Sprintf("Version %s not in matrix — known range 1.%d–1.%d", appVer, minK, maxK)
	}
	return res
}

// parseK8sMinor extracts the minor version from a K8s/RKE2 version string
func parseK8sMinor(version string) int {
	v := strings.TrimPrefix(version, "v")
	parts := strings.Split(v, ".")
	if len(parts) < 2 {
		return -1
	}
	n, err := strconv.Atoi(parts[1])
	if err != nil {
		return -1
	}
	return n
}

// CheckAllCompat checks all tools against a K8s version
func CheckAllCompat(tools []InstalledTool, k8sVersion string) []CompatResult {
	minor := parseK8sMinor(k8sVersion)
	results := make([]CompatResult, 0, len(tools))
	for _, t := range tools {
		results = append(results, CheckCompat(t, minor))
	}
	return results
}
