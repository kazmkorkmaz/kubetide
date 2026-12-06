package k8s

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"strings"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// InstalledTool represents a detected workload or package on the cluster
type InstalledTool struct {
	Name         string `json:"name"`
	ReleaseName  string `json:"release_name"`
	AppVersion   string `json:"app_version"`
	ChartVersion string `json:"chart_version"`
	Namespace    string `json:"namespace"`
	Method       string `json:"method"`   // helm | manifest | operator
	Category     string `json:"category"` // gitops | security | monitoring | storage | ingress | rancher | other
	Status       string `json:"status"`   // deployed | failed | unknown
}

// helmSecret is the JSON structure stored in Helm v3 release secrets
type helmSecret struct {
	Chart struct {
		Metadata struct {
			Name       string `json:"name"`
			Version    string `json:"version"`
			AppVersion string `json:"appVersion"`
		} `json:"metadata"`
	} `json:"chart"`
	Name      string `json:"name"`
	Namespace string `json:"namespace"`
	Info      struct {
		Status string `json:"status"`
	} `json:"info"`
}

func decodeHelmRelease(raw []byte) (*helmSecret, error) {
	decoded, err := base64.StdEncoding.DecodeString(string(raw))
	if err != nil {
		return nil, err
	}
	gr, err := gzip.NewReader(bytes.NewReader(decoded))
	if err != nil {
		return nil, err
	}
	defer gr.Close()
	data, err := io.ReadAll(gr)
	if err != nil {
		return nil, err
	}
	var rel helmSecret
	if err := json.Unmarshal(data, &rel); err != nil {
		return nil, err
	}
	return &rel, nil
}

// well-known tools detectable by namespace + labels when not installed via Helm
var wellKnown = []struct {
	namespace string
	name      string
	category  string
	method    string
}{
	{"argocd", "ArgoCD", "gitops", "manifest"},
	{"cattle-system", "Rancher", "rancher", "manifest"},
	{"cert-manager", "cert-manager", "security", "manifest"},
	{"longhorn-system", "Longhorn", "storage", "manifest"},
	{"velero", "Velero", "storage", "manifest"},
	{"monitoring", "kube-prometheus-stack", "monitoring", "manifest"},
	{"kube-prometheus-stack", "kube-prometheus-stack", "monitoring", "manifest"},
	{"logging", "logging-operator", "monitoring", "manifest"},
	{"ingress-nginx", "ingress-nginx", "ingress", "manifest"},
	{"traefik", "Traefik", "ingress", "manifest"},
	{"flux-system", "Flux", "gitops", "manifest"},
	{"tekton-pipelines", "Tekton", "cicd", "manifest"},
	{"gitlab-runner", "GitLab Runner", "cicd", "manifest"},
	{"harbor", "Harbor", "registry", "manifest"},
	{"minio", "MinIO", "storage", "manifest"},
}

func toolCategory(chartName string) string {
	n := strings.ToLower(chartName)
	switch {
	case contains(n, "argo"):
		return "gitops"
	case contains(n, "flux"):
		return "gitops"
	case contains(n, "rancher") || contains(n, "cattle"):
		return "rancher"
	case contains(n, "cert-manager") || contains(n, "vault") || contains(n, "external-secrets"):
		return "security"
	case contains(n, "longhorn") || contains(n, "velero") || contains(n, "minio") || contains(n, "rook"):
		return "storage"
	case contains(n, "prometheus") || contains(n, "grafana") || contains(n, "loki") || contains(n, "jaeger"):
		return "monitoring"
	case contains(n, "nginx") || contains(n, "traefik") || contains(n, "istio") || contains(n, "gateway"):
		return "ingress"
	case contains(n, "harbor") || contains(n, "registry"):
		return "registry"
	case contains(n, "tekton") || contains(n, "gitlab") || contains(n, "jenkins"):
		return "cicd"
	default:
		return "other"
	}
}

func GetInstalledTools(ctx context.Context, c *ClusterClient) ([]InstalledTool, error) {
	var tools []InstalledTool
	seen := map[string]bool{}

	// 1. Helm v3 releases — stored as Secrets with owner=helm label
	secrets, err := c.Clientset.CoreV1().Secrets("").List(ctx, metav1.ListOptions{
		LabelSelector: "owner=helm,status=deployed",
	})
	if err == nil {
		for _, s := range secrets.Items {
			raw, ok := s.Data["release"]
			if !ok {
				continue
			}
			rel, err := decodeHelmRelease(raw)
			if err != nil {
				continue
			}
			key := rel.Name + "/" + rel.Namespace
			if seen[key] {
				continue
			}
			seen[key] = true
			tools = append(tools, InstalledTool{
				Name:         rel.Chart.Metadata.Name,
				ReleaseName:  rel.Name,
				AppVersion:   rel.Chart.Metadata.AppVersion,
				ChartVersion: rel.Chart.Metadata.Version,
				Namespace:    rel.Namespace,
				Method:       "helm",
				Category:     toolCategory(rel.Chart.Metadata.Name),
				Status:       rel.Info.Status,
			})
		}
	}

	// 2. Well-known tools detected by namespace existence (fallback when not Helm-installed)
	namespaces, err := c.Clientset.CoreV1().Namespaces().List(ctx, metav1.ListOptions{})
	if err == nil {
		nsSet := map[string]bool{}
		for _, ns := range namespaces.Items {
			nsSet[ns.Name] = true
		}
		for _, wk := range wellKnown {
			if !nsSet[wk.namespace] {
				continue
			}
			// Skip if already found via Helm in this namespace
			alreadyCovered := false
			for _, t := range tools {
				if t.Namespace == wk.namespace {
					alreadyCovered = true
					break
				}
			}
			if alreadyCovered {
				continue
			}
			// Try to find version from deployment image tag
			version := detectVersionFromDeployments(ctx, c, wk.namespace)
			tools = append(tools, InstalledTool{
				Name:        wk.name,
				ReleaseName: wk.namespace,
				AppVersion:  version,
				Namespace:   wk.namespace,
				Method:      wk.method,
				Category:    wk.category,
				Status:      "deployed",
			})
		}
	}

	return tools, nil
}

// detectVersionFromDeployments tries to extract a version from deployment container images
func detectVersionFromDeployments(ctx context.Context, c *ClusterClient, namespace string) string {
	deps, err := c.Clientset.AppsV1().Deployments(namespace).List(ctx, metav1.ListOptions{})
	if err != nil || len(deps.Items) == 0 {
		return ""
	}
	for _, d := range deps.Items {
		for _, container := range d.Spec.Template.Spec.Containers {
			// image format: registry/name:version
			parts := strings.Split(container.Image, ":")
			if len(parts) >= 2 {
				tag := parts[len(parts)-1]
				// skip digest references or latest
				if tag != "latest" && !strings.HasPrefix(tag, "sha256") {
					return tag
				}
			}
		}
	}
	return ""
}
