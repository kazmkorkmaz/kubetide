package k8s

import (
	"context"

	"gopkg.in/yaml.v3"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// RegistryMirror represents a single mirror entry from registries.yaml
type RegistryMirror struct {
	Source    string   `json:"source"`
	Endpoints []string `json:"endpoints"`
}

// rke2RegistriesYAML is the structure of /etc/rancher/rke2/registries.yaml
type rke2RegistriesYAML struct {
	Mirrors map[string]struct {
		Endpoint []string `yaml:"endpoint"`
	} `yaml:"mirrors"`
}

// GetRegistryMirrors reads the rke2-registries ConfigMap from kube-system.
// Clusters that have a registries.yaml baked into a ConfigMap will expose their mirrors here.
// Returns empty slice (not error) when the ConfigMap doesn't exist.
func GetRegistryMirrors(ctx context.Context, c *ClusterClient) ([]RegistryMirror, error) {
	// Conventional ConfigMap names operators/admins use to store registries.yaml
	candidates := []string{"rke2-registries", "rke2-registry-config", "k3s-registries", "registries"}
	var content string
	for _, name := range candidates {
		cm, err := c.Clientset.CoreV1().ConfigMaps("kube-system").Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			if k8serrors.IsNotFound(err) {
				continue
			}
			return nil, err
		}
		for _, key := range []string{"registries.yaml", "config", "data"} {
			if v, ok := cm.Data[key]; ok {
				content = v
				break
			}
		}
		if content != "" {
			break
		}
	}
	if content == "" {
		return []RegistryMirror{}, nil
	}

	var cfg rke2RegistriesYAML
	if err := yaml.Unmarshal([]byte(content), &cfg); err != nil {
		return []RegistryMirror{}, nil
	}

	result := make([]RegistryMirror, 0, len(cfg.Mirrors))
	for src, m := range cfg.Mirrors {
		result = append(result, RegistryMirror{Source: src, Endpoints: m.Endpoint})
	}
	return result, nil
}
