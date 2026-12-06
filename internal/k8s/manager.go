package k8s

import (
	"fmt"
	"net/http"
	"net/url"
	"sync"

	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

type ClusterClient struct {
	Clientset     *kubernetes.Clientset
	DynamicClient dynamic.Interface
	RESTConfig    *rest.Config
}

type Manager struct {
	mu      sync.RWMutex
	clients map[string]*ClusterClient // key: cluster ID
}

func NewManager() *Manager {
	return &Manager{
		clients: make(map[string]*ClusterClient),
	}
}

// AddCluster registers a directly reached cluster. proxy decides per request whether and
// which proxy to use (nil: the global setting).
func (m *Manager) AddCluster(id, endpoint, caCert, token string, proxy func(*http.Request) (*url.URL, error)) error {
	client, err := newClusterClient(endpoint, caCert, token, proxy)
	if err != nil {
		return err
	}
	m.mu.Lock()
	m.clients[id] = client
	m.mu.Unlock()
	return nil
}

func (m *Manager) RemoveCluster(id string) {
	m.mu.Lock()
	delete(m.clients, id)
	m.mu.Unlock()
}

func (m *Manager) GetClient(id string) (*ClusterClient, error) {
	m.mu.RLock()
	c, ok := m.clients[id]
	m.mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("cluster %s not connected", id)
	}
	return c, nil
}

// AddAgentCluster registers a cluster reached through a Kubetide agent tunnel: every API
// request goes through rt instead of a direct connection.
func (m *Manager) AddAgentCluster(id string, rt http.RoundTripper) error {
	cfg := &rest.Config{Host: "http://kubetide-agent", Transport: rt}
	client, err := clientFor(cfg)
	if err != nil {
		return err
	}
	m.mu.Lock()
	m.clients[id] = client
	m.mu.Unlock()
	return nil
}

func newClusterClient(endpoint, caCert, token string, proxy func(*http.Request) (*url.URL, error)) (*ClusterClient, error) {
	if proxy == nil {
		proxy = GlobalProxy
	}
	cfg := &rest.Config{
		Host:        endpoint,
		BearerToken: token,
		Proxy:       proxy,
		TLSClientConfig: rest.TLSClientConfig{
			Insecure: caCert == "",
		},
	}
	if caCert != "" {
		cfg.TLSClientConfig.CAData = []byte(caCert)
		cfg.TLSClientConfig.Insecure = false
	}
	return clientFor(cfg)
}

func clientFor(cfg *rest.Config) (*ClusterClient, error) {
	// Kubetide talks to many clusters: allow more requests per cluster than client-go's
	// defaults (5 QPS) so a busy upgrade does not throttle itself.
	cfg.QPS, cfg.Burst = 20, 40
	cfg.Timeout = 0

	// Built-in APIs speak protobuf: several times smaller and faster to decode than JSON,
	// which matters when listing nodes/pods of hundreds of clusters.
	pb := rest.CopyConfig(cfg)
	pb.AcceptContentTypes = "application/vnd.kubernetes.protobuf,application/json"
	pb.ContentType = "application/vnd.kubernetes.protobuf"
	cs, err := kubernetes.NewForConfig(pb)
	if err != nil {
		return nil, fmt.Errorf("create clientset: %w", err)
	}

	// CRDs (SUC plans) only support JSON.
	dc, err := dynamic.NewForConfig(rest.CopyConfig(cfg))
	if err != nil {
		return nil, fmt.Errorf("create dynamic client: %w", err)
	}

	return &ClusterClient{Clientset: cs, DynamicClient: dc, RESTConfig: cfg}, nil
}
