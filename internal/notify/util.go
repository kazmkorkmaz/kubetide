package notify

import (
	"encoding/base64"
	"sort"
)

func base64Std(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

func sortedKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
