package k8s

import (
	"context"
	"strings"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// RancherInfo describes how (and whether) a downstream cluster is managed by Rancher.
type RancherInfo struct {
	Managed      bool   `json:"managed"`
	AgentVersion string `json:"agent_version,omitempty"` // rancher-agent image tag == Rancher server version
	ServerURL    string `json:"server_url,omitempty"`
	ClusterID    string `json:"cluster_id,omitempty"` // c-xxxxx / c-m-xxxxx when the agent exposes it
	// Provisioned is true when Rancher itself created the cluster (RKE2/k3s node driver or custom).
	// Those clusters must be upgraded from Rancher — Rancher reconciles the version back otherwise.
	Provisioned bool   `json:"provisioned"`
	Mode        string `json:"mode,omitempty"` // "provisioned" | "imported" | "local"
	AgentReady  bool   `json:"agent_ready"`
}

// DetectRancher looks for the cattle-cluster-agent that Rancher installs into every
// downstream cluster, and for the Rancher server itself (the "local" cluster).
func DetectRancher(ctx context.Context, c *ClusterClient, nodes []NodeInfo) *RancherInfo {
	ri := &RancherInfo{}

	dep, err := c.Clientset.AppsV1().Deployments("cattle-system").Get(ctx, "cattle-cluster-agent", metav1.GetOptions{})
	if err != nil {
		// Rancher server installed here → this is Rancher's own "local" cluster.
		if srv, err2 := c.Clientset.AppsV1().Deployments("cattle-system").Get(ctx, "rancher", metav1.GetOptions{}); err2 == nil {
			ri.Managed = true
			ri.Mode = "local"
			ri.AgentReady = srv.Status.AvailableReplicas > 0
			if len(srv.Spec.Template.Spec.Containers) > 0 {
				ri.AgentVersion = imageTag(srv.Spec.Template.Spec.Containers[0].Image)
			}
		}
		return ri
	}

	ri.Managed = true
	ri.AgentReady = dep.Status.AvailableReplicas > 0
	for _, ctr := range dep.Spec.Template.Spec.Containers {
		if strings.Contains(ctr.Image, "rancher-agent") || ri.AgentVersion == "" {
			ri.AgentVersion = imageTag(ctr.Image)
		}
		for _, env := range ctr.Env {
			switch env.Name {
			case "CATTLE_SERVER":
				ri.ServerURL = env.Value
			case "CATTLE_CLUSTER_ID", "CATTLE_CLUSTER_NAME":
				if ri.ClusterID == "" {
					ri.ClusterID = env.Value
				}
			}
		}
	}

	// Rancher-provisioned (v2prov) nodes carry rke.cattle.io/* labels or annotations;
	// imported clusters do not.
	for _, n := range nodes {
		for k := range n.Labels {
			if strings.HasPrefix(k, "rke.cattle.io/") || strings.HasPrefix(k, "cattle.io/creator") {
				ri.Provisioned = true
			}
		}
	}
	if !ri.Provisioned {
		if ns, err := c.Clientset.CoreV1().Namespaces().Get(ctx, "cattle-system", metav1.GetOptions{}); err == nil {
			if hasProvisioningAnnotation(ns) {
				ri.Provisioned = true
			}
		}
	}
	if ri.Provisioned {
		ri.Mode = "provisioned"
	} else {
		ri.Mode = "imported"
	}
	return ri
}

func hasProvisioningAnnotation(ns *corev1.Namespace) bool {
	for k := range ns.Annotations {
		if strings.HasPrefix(k, "rke.cattle.io/") {
			return true
		}
	}
	return false
}

func imageTag(image string) string {
	if i := strings.LastIndex(image, ":"); i > 0 && !strings.Contains(image[i:], "/") {
		return image[i+1:]
	}
	return ""
}
