package k8s

import (
	"reflect"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func node(name, providerID, args string) corev1.Node {
	return corev1.Node{
		ObjectMeta: metav1.ObjectMeta{Name: name, Annotations: map[string]string{"k3s.io/node-args": args}},
		Spec:       corev1.NodeSpec{ProviderID: providerID},
	}
}

func TestK3dSUCUnsafeNodes(t *testing.T) {
	nodes := []corev1.Node{
		// k3d cluster named k3s-staging: the serverlb SAN contains "k3s"
		node("k3d-k3s-staging-server-0", "k3s://k3d-k3s-staging-server-0",
			`["server","--tls-san","host.docker.internal","--tls-san","k3d-k3s-staging-serverlb"]`),
		// agent of the same cluster: arguments are just "agent"
		node("k3d-k3s-staging-agent-0", "k3s://k3d-k3s-staging-agent-0", `["agent"]`),
		// k3d cluster whose name does not contain "k3s"
		node("k3d-kubecase-dev-server-0", "k3s://k3d-kubecase-dev-server-0",
			`["server","--tls-san","k3d-kubecase-dev-serverlb"]`),
		// a real k3s host is never at risk, whatever its arguments
		node("k3s-node-1", "k3s://k3s-node-1", `["server","--tls-san","k3s.example.com"]`),
	}
	got := K3dSUCUnsafeNodes(nodes)
	want := []string{"k3d-k3s-staging-server-0"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("K3dSUCUnsafeNodes = %v, want %v", got, want)
	}
}
