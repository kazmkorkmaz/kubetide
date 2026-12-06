package planner

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/kubetide/kubetide/internal/k8s"
)

// RancherSupportMatrix maps Rancher minor version → supported K8s minor versions
var RancherSupportMatrix = map[int][]int{
	7:  {23, 24, 25, 26},
	8:  {25, 26, 27, 28},
	9:  {27, 28, 29, 30, 31},
	10: {29, 30, 31, 32},
	11: {31, 32, 33, 34},
}

type Step struct {
	From      string   `json:"from"`
	To        string   `json:"to"`
	FromMinor int      `json:"from_minor"`
	ToMinor   int      `json:"to_minor"`
	Risk      string   `json:"risk"` // low, medium, high
	Notes     []string `json:"notes"`
}

type RancherUpgrade struct {
	RequiredVersion string `json:"required_version"`
	Reason          string `json:"reason"`
	BeforeStep      int    `json:"before_step"` // 0-based step index
}

type Plan struct {
	From            string           `json:"from"`
	To              string           `json:"to"`
	Steps           []Step           `json:"steps"`
	TotalSteps      int              `json:"total_steps"`
	Warnings        []string         `json:"warnings"`
	RancherUpgrades []RancherUpgrade `json:"rancher_upgrades,omitempty"`
	Feasible        bool             `json:"feasible"`
}

func Calculate(ctx context.Context, from, to string, rancherManaged bool, rancherVersion string) (*Plan, error) {
	fromMinor := parseMinor(from)
	toMinor := parseMinor(to)
	fromMajor := parseMajor(from)

	if fromMinor < 0 || toMinor < 0 {
		return nil, fmt.Errorf("cannot parse version: from=%s to=%s", from, to)
	}
	if toMinor < fromMinor {
		return nil, fmt.Errorf("downgrade not supported (%s → %s)", from, to)
	}

	plan := &Plan{
		From:     from,
		To:       to,
		Feasible: true,
	}

	if fromMinor == toMinor {
		// patch-only upgrade
		plan.Steps = []Step{{
			From: from, To: to,
			FromMinor: fromMinor, ToMinor: toMinor,
			Risk:  "low",
			Notes: []string{"Patch-only upgrade — same minor version, lowest risk"},
		}}
		plan.TotalSteps = 1
		return plan, nil
	}

	// fetch available versions to find latest patch per minor
	versionsByMinor := map[int]string{}
	distro := k8s.DetectDistro(from)
	versions, err := k8s.GetAvailableVersions(ctx, distro)
	if err != nil || len(versions) == 0 {
		// fallback: generate synthetic versions
		for m := fromMinor; m <= toMinor; m++ {
			versionsByMinor[m] = syntheticVersion(distro, fromMajor, m)
		}
	} else {
		for _, v := range versions {
			minor := parseMinor(v)
			if minor < 0 {
				continue
			}
			if k8s.IsPreRelease(v) {
				continue
			}
			if _, exists := versionsByMinor[minor]; !exists {
				versionsByMinor[minor] = v // first = latest (sorted desc)
			}
		}
		// fill gaps with synthetic if not found
		for m := fromMinor; m <= toMinor; m++ {
			if _, ok := versionsByMinor[m]; !ok {
				versionsByMinor[m] = syntheticVersion(distro, fromMajor, m)
			}
		}
	}

	// build hop list
	hops := buildHops(fromMinor, toMinor)

	for i, hop := range hops {
		var fromVer, toVer string
		if i == 0 {
			fromVer = from
		} else {
			fromVer = versionsByMinor[hop.from]
		}
		if hop.to == toMinor {
			toVer = to
		} else {
			toVer = versionsByMinor[hop.to]
		}

		step := Step{
			From:      fromVer,
			To:        toVer,
			FromMinor: hop.from,
			ToMinor:   hop.to,
			Risk:      riskLevel(hop.to - hop.from),
			Notes:     buildNotes(hop.from, hop.to),
		}
		plan.Steps = append(plan.Steps, step)
	}

	plan.TotalSteps = len(plan.Steps)

	// warnings
	diff := toMinor - fromMinor
	if diff > 3 {
		plan.Warnings = append(plan.Warnings, fmt.Sprintf("Large version jump (%d minors). Allow extra time and test in staging first.", diff))
	}
	if diff > 1 {
		plan.Warnings = append(plan.Warnings, "Verify deprecated API usage before each hop with `kubectl api-resources --verbs=list`")
	}
	plan.Warnings = append(plan.Warnings, "Take an etcd snapshot before each upgrade step")
	plan.Warnings = append(plan.Warnings, "Verify workloads are healthy between steps before proceeding")

	// Rancher compatibility
	if rancherManaged && rancherVersion != "" {
		plan.RancherUpgrades = checkRancherCompatibility(hops, rancherVersion, versionsByMinor, to)
		if len(plan.RancherUpgrades) > 0 {
			plan.Warnings = append(plan.Warnings, "Rancher must be upgraded before some K8s upgrade steps — see rancher_upgrades")
		}
	} else if rancherManaged {
		plan.Warnings = append(plan.Warnings, "Rancher-managed cluster detected but no Rancher version provided. Provide rancher_version for compatibility check.")
	}

	// sort warnings: put Rancher ones first
	sort.Slice(plan.Warnings, func(i, j int) bool {
		return strings.Contains(plan.Warnings[i], "Rancher")
	})

	return plan, nil
}

type hop struct{ from, to int }

func buildHops(fromMinor, toMinor int) []hop {
	var hops []hop
	// max 1 minor per hop (safest), but if toMinor-fromMinor == 2 allow direct
	for cur := fromMinor; cur < toMinor; {
		next := cur + 1
		hops = append(hops, hop{cur, next})
		cur = next
	}
	return hops
}

func riskLevel(minorDiff int) string {
	switch {
	case minorDiff == 1:
		return "low"
	case minorDiff == 2:
		return "medium"
	default:
		return "high"
	}
}

func buildNotes(fromMinor, toMinor int) []string {
	notes := []string{}
	diff := toMinor - fromMinor
	if diff == 1 {
		notes = append(notes, "One minor version hop — standard upgrade path")
	}
	// Known notable changes
	if toMinor == 29 {
		notes = append(notes, "K8s 1.29: PodDisruptionBudget policy/v1 is now GA — verify PDB specs")
	}
	if toMinor == 30 {
		notes = append(notes, "K8s 1.30: Volumes using in-tree plugins should be migrated to CSI drivers")
	}
	if toMinor == 31 {
		notes = append(notes, "K8s 1.31: AppArmor graduated to stable — review security profiles")
	}
	if toMinor == 32 {
		notes = append(notes, "K8s 1.32: Dynamic Resource Allocation (DRA) changes — verify GPU/special hardware workloads")
	}
	if toMinor == 33 {
		notes = append(notes, "K8s 1.33: Review removed APIs before upgrading")
	}
	return notes
}

func checkRancherCompatibility(hops []hop, rancherVersion string, versionsByMinor map[int]string, finalTo string) []RancherUpgrade {
	rancherMinor := parseRancherMinor(rancherVersion)
	if rancherMinor < 0 {
		return nil
	}

	supported, ok := RancherSupportMatrix[rancherMinor]
	if !ok {
		return nil
	}

	supportedSet := map[int]bool{}
	for _, m := range supported {
		supportedSet[m] = true
	}

	var upgrades []RancherUpgrade
	for i, h := range hops {
		if !supportedSet[h.to] {
			// find the minimum Rancher version that supports this K8s minor
			requiredRancherMinor := findMinRancherForK8s(h.to)
			if requiredRancherMinor > 0 {
				upgrades = append(upgrades, RancherUpgrade{
					RequiredVersion: fmt.Sprintf("v2.%d.x", requiredRancherMinor),
					Reason:          fmt.Sprintf("Rancher %s does not support K8s 1.%d", rancherVersion, h.to),
					BeforeStep:      i,
				})
			}
		}
	}
	return upgrades
}

func findMinRancherForK8s(k8sMinor int) int {
	best := -1
	for rancherMinor, k8sVersions := range RancherSupportMatrix {
		for _, v := range k8sVersions {
			if v == k8sMinor {
				if best < 0 || rancherMinor < best {
					best = rancherMinor
				}
			}
		}
	}
	return best
}

var minorRe = regexp.MustCompile(`^v?\d+\.(\d+)`)
var majorRe = regexp.MustCompile(`^v?(\d+)`)
var rancherRe = regexp.MustCompile(`v?2\.(\d+)`)

func parseMinor(v string) int {
	m := minorRe.FindStringSubmatch(v)
	if m == nil {
		return -1
	}
	n, _ := strconv.Atoi(m[1])
	return n
}

func parseMajor(v string) int {
	m := majorRe.FindStringSubmatch(v)
	if m == nil {
		return 1
	}
	n, _ := strconv.Atoi(m[1])
	return n
}

func parseRancherMinor(v string) int {
	m := rancherRe.FindStringSubmatch(v)
	if m == nil {
		return -1
	}
	n, _ := strconv.Atoi(m[1])
	return n
}

// syntheticVersion builds a placeholder x.y.0 version in the distro's tag format.
func syntheticVersion(distro string, major, minor int) string {
	base := fmt.Sprintf("v%d.%d.0", major, minor)
	switch distro {
	case k8s.DistroRKE2:
		return base + "+rke2r1"
	case k8s.DistroK3s:
		return base + "+k3s1"
	case k8s.DistroK0s:
		return base + "+k0s.0"
	}
	return base
}
