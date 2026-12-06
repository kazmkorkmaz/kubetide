package k8s

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Supported distributions. Kept as plain strings so they can be stored in the DB.
const (
	DistroRKE2    = "rke2"
	DistroK3s     = "k3s"
	DistroK0s     = "k0s"
	DistroK8s     = "k8s"
	DistroUnknown = "unknown"
)

// distroRepos maps each distro to the GitHub repository its releases come from.
var distroRepos = map[string]string{
	DistroRKE2: "rancher/rke2",
	DistroK3s:  "k3s-io/k3s",
	DistroK0s:  "k0sproject/k0s",
	DistroK8s:  "kubernetes/kubernetes",
}

// fallbackVersions is used until the first successful GitHub fetch (or when offline).
var fallbackVersions = map[string]VersionInfo{
	DistroRKE2: {Stable: "v1.34.2+rke2r1", Latest: "v1.34.2+rke2r1"},
	DistroK3s:  {Stable: "v1.34.2+k3s1", Latest: "v1.34.2+k3s1"},
	DistroK0s:  {Stable: "v1.34.2+k0s.0", Latest: "v1.34.2+k0s.0"},
	DistroK8s:  {Stable: "v1.34.2", Latest: "v1.34.2"},
}

// NormalizeDistro maps unknown/empty values onto a distro we can fetch releases for.
func NormalizeDistro(d string) string {
	if _, ok := distroRepos[d]; ok {
		return d
	}
	return DistroK8s
}

// Upgrade methods.
const (
	MethodSUC     = "suc"     // system-upgrade-controller Plans (k3s, rke2)
	MethodKubeadm = "kubeadm" // per-node privileged job running kubeadm upgrade + kubelet swap
	MethodK0s     = "k0s"     // per-node privileged job swapping the k0s binary and restarting
)

// NodeJobUpgradesEnabled reports whether the experimental per-node upgrade methods
// (kubeadm, k0s) are switched on. For now Kubetide only upgrades distros that
// system-upgrade-controller supports (k3s, RKE2); set KUBETIDE_EXPERIMENTAL_NODEJOB=true
// to re-enable the others while they are being worked on.
func NodeJobUpgradesEnabled() bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv("KUBETIDE_EXPERIMENTAL_NODEJOB")))
	return v == "1" || v == "true" || v == "yes"
}

// UpgradeMethod returns how Kubetide upgrades a distro, or "" if it can't.
func UpgradeMethod(d string) string {
	switch d {
	case DistroRKE2, DistroK3s:
		return MethodSUC
	case DistroK8s:
		if NodeJobUpgradesEnabled() {
			return MethodKubeadm
		}
	case DistroK0s:
		if NodeJobUpgradesEnabled() {
			return MethodK0s
		}
	}
	return ""
}

// UnsupportedReason explains why a distro can't be upgraded by Kubetide ("" if it can).
func UnsupportedReason(d string) string {
	if UpgradeMethod(d) != "" {
		return ""
	}
	return "Kubetide currently upgrades only system-upgrade-controller distros (k3s, RKE2); " + d + " is not supported yet"
}

// IsSUCUpgradable reports whether the distro can be upgraded via system-upgrade-controller.
func IsSUCUpgradable(d string) bool { return UpgradeMethod(d) == MethodSUC }

// MaxMinorHop is how many minors a single upgrade job may jump. The Kubernetes version-skew
// policy requires control planes to move one minor at a time, and that holds for k3s/RKE2 too.
// (SUC jobs can opt out with options.allow_minor_skip.)
func MaxMinorHop(d string) int {
	return 1
}

// ParseMinor exposes the minor-version parser to other packages.
func ParseMinor(v string) int { return parseMinor(v) }

type VersionInfo struct {
	Distro    string    `json:"distro"`
	Stable    string    `json:"stable"`
	Latest    string    `json:"latest"`
	FetchedAt time.Time `json:"fetched_at"`
	Source    string    `json:"source"` // "github" or "fallback"
}

// ── release cache ────────────────────────────────────────────────────────────
//
// Requests never reach the network: the release lists are loaded by the releases service on
// its schedule (or by an admin's "check now"), shared through the database, and served from
// memory here. Air-gapped installations use a manually maintained list instead.

type releaseEntry struct {
	versions  []string
	fetchedAt time.Time
	source    string // github (or mirror), manual
}

var (
	releaseMu    sync.RWMutex
	releaseCache = map[string]*releaseEntry{}
)

// Distros lists the distributions Kubetide knows releases for.
func Distros() []string {
	out := make([]string, 0, len(distroRepos))
	for d := range distroRepos {
		out = append(out, d)
	}
	sort.Strings(out)
	return out
}

// SetReleases installs a release list (newest first after sorting).
func SetReleases(distro string, versions []string, fetchedAt time.Time, source string) {
	v := append([]string(nil), versions...)
	SortVersionsDesc(v)
	releaseMu.Lock()
	releaseCache[NormalizeDistro(distro)] = &releaseEntry{versions: v, fetchedAt: fetchedAt, source: source}
	releaseMu.Unlock()
}

// GetVersionInfo returns stable/latest for a distro from the loaded list (or built-in
// fallback values when nothing is loaded).
func GetVersionInfo(distro string) VersionInfo {
	distro = NormalizeDistro(distro)
	releaseMu.RLock()
	e := releaseCache[distro]
	releaseMu.RUnlock()
	if e == nil || len(e.versions) == 0 {
		fb := fallbackVersions[distro]
		fb.Distro = distro
		fb.Source = "fallback"
		return fb
	}
	return VersionInfo{Distro: distro, Stable: findStable(e.versions), Latest: e.versions[0], FetchedAt: e.fetchedAt, Source: e.source}
}

// ErrNoReleases means no release list is loaded for the distro yet.
var ErrNoReleases = fmt.Errorf("no release list loaded yet — run a release check in Settings, or add versions manually for air-gapped installations")

// GetAvailableVersions returns the loaded releases for the distro, newest first.
func GetAvailableVersions(_ context.Context, distro string) ([]string, error) {
	releaseMu.RLock()
	defer releaseMu.RUnlock()
	if e := releaseCache[NormalizeDistro(distro)]; e != nil && len(e.versions) > 0 {
		return e.versions, nil
	}
	return nil, ErrNoReleases
}

type githubRelease struct {
	TagName    string `json:"tag_name"`
	Draft      bool   `json:"draft"`
	Prerelease bool   `json:"prerelease"`
}

// ReleaseSource says where release lists are fetched from.
type ReleaseSource struct {
	APIBase string // https://api.github.com, or a mirror serving the same API
	Token   string
	Client  *http.Client
}

// FetchReleases downloads a distro's releases, newest first. Older minors (needed to step a
// 1.26 cluster forward) are several pages deep, so a few pages are read; only the first
// one has to succeed.
func FetchReleases(ctx context.Context, src ReleaseSource, distro string) ([]string, error) {
	distro = NormalizeDistro(distro)
	var releases []githubRelease
	for page := 1; page <= releasePages; page++ {
		batch, err := fetchReleasePage(ctx, src, distroRepos[distro], page)
		if err != nil {
			if page == 1 {
				return nil, err
			}
			break
		}
		releases = append(releases, batch...)
		if len(batch) < 100 {
			break
		}
	}
	var versions []string
	for _, r := range releases {
		if r.TagName == "" || r.Draft || parseSemver(r.TagName) == nil {
			continue
		}
		versions = append(versions, r.TagName)
	}
	SortVersionsDesc(versions)
	if len(versions) == 0 {
		return nil, fmt.Errorf("no releases found for %s", distro)
	}
	return versions, nil
}

const releasePages = 6

func fetchReleasePage(ctx context.Context, src ReleaseSource, repo string, page int) ([]githubRelease, error) {
	base := strings.TrimRight(src.APIBase, "/")
	if base == "" {
		base = "https://api.github.com"
	}
	url := fmt.Sprintf("%s/repos/%s/releases?per_page=100&page=%d", base, repo, page)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github.v3+json")
	req.Header.Set("User-Agent", "kubetide")
	tok := src.Token
	if tok == "" {
		tok = os.Getenv("GITHUB_TOKEN")
	}
	if tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	client := src.Client
	if client == nil {
		client = HTTPClient(30 * time.Second)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch releases: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s returned %s", base, resp.Status)
	}
	body, _ := io.ReadAll(resp.Body)
	var releases []githubRelease
	if err := json.Unmarshal(body, &releases); err != nil {
		return nil, err
	}
	return releases, nil
}

// ── semver helpers ───────────────────────────────────────────────────────────

var semverRe = regexp.MustCompile(`^v?(\d+)\.(\d+)\.(\d+)(-[0-9A-Za-z.\-]+)?(\+[0-9A-Za-z.\-]+)?$`)

type semver struct {
	major, minor, patch int
	pre                 string
	build               string
}

func parseSemver(v string) *semver {
	m := semverRe.FindStringSubmatch(strings.TrimSpace(v))
	if m == nil {
		return nil
	}
	maj, _ := strconv.Atoi(m[1])
	min, _ := strconv.Atoi(m[2])
	pat, _ := strconv.Atoi(m[3])
	return &semver{maj, min, pat, strings.TrimPrefix(m[4], "-"), strings.TrimPrefix(m[5], "+")}
}

// compareSemver returns >0 if a is newer than b.
func compareSemver(a, b *semver) int {
	if a.major != b.major {
		return a.major - b.major
	}
	if a.minor != b.minor {
		return a.minor - b.minor
	}
	if a.patch != b.patch {
		return a.patch - b.patch
	}
	// a release beats any pre-release of the same version
	if a.pre == "" && b.pre != "" {
		return 1
	}
	if a.pre != "" && b.pre == "" {
		return -1
	}
	if a.pre != b.pre {
		return strings.Compare(a.pre, b.pre)
	}
	// distro revision (k3s1 vs k3s2, rke2r1 vs rke2r2)
	return naturalCompare(a.build, b.build)
}

var digitsRe = regexp.MustCompile(`\d+`)

func naturalCompare(a, b string) int {
	na, nb := digitsRe.FindAllString(a, -1), digitsRe.FindAllString(b, -1)
	for i := 0; i < len(na) && i < len(nb); i++ {
		x, _ := strconv.Atoi(na[i])
		y, _ := strconv.Atoi(nb[i])
		if x != y {
			return x - y
		}
	}
	return strings.Compare(a, b)
}

// SortVersionsDesc sorts version strings newest-first; unparseable values go last.
func SortVersionsDesc(versions []string) {
	sort.SliceStable(versions, func(i, j int) bool {
		a, b := parseSemver(versions[i]), parseSemver(versions[j])
		if a == nil || b == nil {
			return b == nil && a != nil
		}
		return compareSemver(a, b) > 0
	})
}

func IsPreRelease(v string) bool {
	s := parseSemver(v)
	if s == nil {
		l := strings.ToLower(v)
		return strings.Contains(l, "alpha") || strings.Contains(l, "beta") || strings.Contains(l, "rc")
	}
	return s.pre != ""
}

func findStable(versions []string) string {
	for _, v := range versions {
		if !IsPreRelease(v) {
			return v
		}
	}
	return versions[0]
}

// MinorVersionsBehind returns how many Kubernetes minor versions behind `current` is vs `target`
func MinorVersionsBehind(current, target string) int {
	cm := parseMinor(current)
	tm := parseMinor(target)
	if cm < 0 || tm < 0 {
		return 0
	}
	diff := tm - cm
	if diff < 0 {
		return 0
	}
	return diff
}

var minorRe = regexp.MustCompile(`^v?\d+\.(\d+)`)

func parseMinor(v string) int {
	m := minorRe.FindStringSubmatch(v)
	if m == nil {
		return -1
	}
	n, err := strconv.Atoi(m[1])
	if err != nil {
		return -1
	}
	return n
}

// DetectDistro infers the distribution from a kubelet version string:
//
//	v1.30.4+rke2r1 → rke2, v1.30.4+k3s1 → k3s, v1.30.4+k0s → k0s, v1.30.4 → k8s
func DetectDistro(version string) string {
	v := strings.ToLower(version)
	switch {
	case v == "":
		return DistroUnknown
	case strings.Contains(v, "rke2"):
		return DistroRKE2
	case strings.Contains(v, "k3s"):
		return DistroK3s
	case strings.Contains(v, "k0s"):
		return DistroK0s
	default:
		return DistroK8s
	}
}

func contains(s, sub string) bool { return strings.Contains(s, sub) }
