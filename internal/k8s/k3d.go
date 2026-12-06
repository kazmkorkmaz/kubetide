package k8s

import (
	"encoding/json"
	"strings"

	corev1 "k8s.io/api/core/v1"
)

// K3dSUCUnsafeNodes returns the k3d nodes that the k3s-upgrade image would break.
//
// In a k3d container, k3s runs as a child of `/bin/sh /bin/k3d-entrypoint.sh <args>`.
// k3s-upgrade treats the parent process as a k3s supervisor whenever its command line
// contains "k3s", and then writes the new binary over the parent's executable. With
// arguments like `--tls-san k3d-k3s-prod-serverlb` (any cluster name containing "k3s")
// that executable is /bin/sh, so the container can no longer start its entrypoint and
// loops with "No help topic for '/bin/k3d-entrypoint.sh'".
//
// k3s records its arguments in the k3s.io/node-args annotation, which mirror the
// entrypoint's arguments, so the hazard can be read from the API.
func K3dSUCUnsafeNodes(nodes []corev1.Node) []string {
	var unsafe []string
	for _, n := range nodes {
		if !IsK3dNode(n) {
			continue
		}
		raw := n.Annotations["k3s.io/node-args"]
		var args []string
		if json.Unmarshal([]byte(raw), &args) != nil {
			args = []string{raw}
		}
		for _, a := range args {
			if strings.Contains(a, "k3s") {
				unsafe = append(unsafe, n.Name)
				break
			}
		}
	}
	return unsafe
}

// IsK3dNode reports whether a node is a k3d container (k3s running in Docker).
func IsK3dNode(n corev1.Node) bool {
	return strings.HasPrefix(n.Name, "k3d-") && strings.HasPrefix(n.Spec.ProviderID, "k3s://")
}
