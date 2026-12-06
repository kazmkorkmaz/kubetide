package k8s

import "context"

// UpgradeCandidates lists the releases a cluster on `current` can move to in one job:
// newer, stable releases of the same distro on the current minor or the next one.
// The result is newest first, so [0] is the default suggestion (the latest patch of the
// next minor when one exists, otherwise the latest patch of the current minor).
func UpgradeCandidates(ctx context.Context, distro, current string) ([]string, error) {
	cur := parseSemver(current)
	if cur == nil {
		return nil, nil
	}
	versions, err := GetAvailableVersions(ctx, distro)
	if err != nil {
		return nil, err
	}
	out := []string{}
	for _, v := range versions {
		s := parseSemver(v)
		if s == nil || s.pre != "" || DetectDistro(v) != distro {
			continue
		}
		if s.major != cur.major || s.minor < cur.minor || s.minor > cur.minor+MaxMinorHop(distro) {
			continue
		}
		if compareSemver(s, cur) <= 0 {
			continue
		}
		out = append(out, v)
	}
	SortVersionsDesc(out)
	return out, nil
}

// IsNewerVersion reports whether a is a newer release than b. Unparseable values are never newer.
func IsNewerVersion(a, b string) bool {
	x, y := parseSemver(a), parseSemver(b)
	if x == nil || y == nil {
		return false
	}
	return compareSemver(x, y) > 0
}
