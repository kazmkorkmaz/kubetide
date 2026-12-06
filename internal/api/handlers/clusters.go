package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/kubetide/kubetide/internal/inventory"
	"github.com/kubetide/kubetide/internal/k8s"
	"github.com/kubetide/kubetide/internal/store"
	"github.com/kubetide/kubetide/internal/tunnel"
)

type ClusterHandler struct {
	store  *store.Store
	k8sMgr *k8s.Manager
	inv    *inventory.Service
	hub    *tunnel.Hub
	agent  AgentConfig
}

// AgentConfig is what agent manifests are built from.
type AgentConfig struct {
	PublicURL string // how agents reach Kubetide; empty = derived from the request
	Image     string
}

func NewClusterHandler(s *store.Store, m *k8s.Manager, inv *inventory.Service, hub *tunnel.Hub, agent AgentConfig) *ClusterHandler {
	return &ClusterHandler{store: s, k8sMgr: m, inv: inv, hub: hub, agent: agent}
}

type addClusterRequest struct {
	Name        string `json:"name"`
	Mode        string `json:"mode"` // direct (default) | agent
	APIEndpoint string `json:"api_endpoint"`
	CACert      string `json:"ca_cert"`
	Token       string `json:"token"`
	ServerURL   string `json:"server_url"` // agent mode: Kubetide URL as seen from the cluster
	clusterSettings
}

// clusterSettings are optional fields shared by create and update; nil = unchanged.
type clusterSettings struct {
	Environment   *string `json:"environment"`
	ProxyMode     *string `json:"proxy_mode"` // "" (global setting), direct, custom
	ProxyURL      *string `json:"proxy_url"`
	ProxyUsername *string `json:"proxy_username"`
	ProxyPassword *string `json:"proxy_password"` // empty string keeps the stored password
	NoProxy       *string `json:"no_proxy"`
}

var validEnvironments = map[string]bool{"": true, "dev": true, "staging": true, "prod": true}

// apply copies the given settings onto c and reports whether the connection changed.
func (cs clusterSettings) apply(c *store.Cluster) (proxyChanged bool, err error) {
	if cs.Environment != nil {
		if !validEnvironments[*cs.Environment] {
			return false, fmt.Errorf("environment must be dev, staging, prod or empty")
		}
		c.Environment = *cs.Environment
	}
	set := func(dst *string, v *string) {
		if v != nil && strings.TrimSpace(*v) != *dst {
			*dst, proxyChanged = strings.TrimSpace(*v), true
		}
	}
	if cs.ProxyMode != nil && *cs.ProxyMode != "" && *cs.ProxyMode != "direct" && *cs.ProxyMode != "custom" {
		return false, fmt.Errorf("proxy_mode must be empty (global), direct or custom")
	}
	set(&c.ProxyMode, cs.ProxyMode)
	set(&c.ProxyURL, cs.ProxyURL)
	set(&c.ProxyUsername, cs.ProxyUsername)
	set(&c.NoProxy, cs.NoProxy)
	if cs.ProxyPassword != nil && *cs.ProxyPassword != "" {
		c.ProxyPassword, proxyChanged = *cs.ProxyPassword, true
	}
	if c.ProxyMode == "custom" && c.ProxyURL == "" {
		return false, fmt.Errorf("a custom proxy needs a proxy URL")
	}
	return proxyChanged, nil
}

func clusterProxy(c *store.Cluster) func(*http.Request) (*url.URL, error) {
	return k8s.ClusterProxyFrom(c.ProxyMode, c.ProxyURL, c.ProxyUsername, c.ProxyPassword, c.NoProxy)
}

type clusterResponse struct {
	store.Cluster
	Status           string           `json:"status"`
	StatusMessage    string           `json:"status_message,omitempty"`
	CurrentVersion   string           `json:"current_version"`
	NodeCount        int              `json:"node_count"`
	ReadyCount       int              `json:"ready_count"`
	NotReadyNodes    []string         `json:"not_ready_nodes"`
	PodCount         int              `json:"pod_count"`
	LatestStable     string           `json:"latest_stable"`
	LatestVersion    string           `json:"latest_version"`
	VersionsBehind   int              `json:"versions_behind"`
	UpgradeSupported bool             `json:"upgrade_supported"`
	UpgradeMethod    string           `json:"upgrade_method"`
	Rancher          *k8s.RancherInfo `json:"rancher,omitempty"`
	ObservedAt       *time.Time       `json:"observed_at,omitempty"` // when the shown state was read from the cluster
	// Stale: the shown state is not current (last read failed or is too old); it is the last
	// state successfully read.
	Stale     bool                `json:"stale"`
	LastError string              `json:"last_error,omitempty"`
	Failures  int                 `json:"failures,omitempty"`
	Stats     *inventory.Stats    `json:"stats,omitempty"`
	StatsAt   *time.Time          `json:"stats_at,omitempty"`
	Agent     *store.AgentSession `json:"agent,omitempty"`
}

// List answers from the inventory cache in one round trip; ?refresh=true reads every
// cluster live first (bounded concurrency).
func (h *ClusterHandler) List(w http.ResponseWriter, r *http.Request) {
	clusters, err := h.store.ListClusters()
	if err != nil {
		jsonError(w, "db error", http.StatusInternalServerError)
		return
	}
	if r.URL.Query().Get("refresh") == "true" {
		var wg sync.WaitGroup
		sem := make(chan struct{}, 16)
		for _, c := range clusters {
			wg.Add(1)
			sem <- struct{}{}
			go func(id string) {
				defer wg.Done()
				defer func() { <-sem }()
				_, _ = h.inv.Fresh(r.Context(), id)
			}(c.ID)
		}
		wg.Wait()
	}
	ids := make([]string, len(clusters))
	for i, c := range clusters {
		ids[i] = c.ID
	}
	entries := h.inv.GetMany(r.Context(), ids)
	resp := make([]clusterResponse, len(clusters))
	for i, c := range clusters {
		resp[i] = h.respond(c, entries[c.ID])
	}
	jsonOK(w, resp)
}

func (h *ClusterHandler) Get(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	c, err := h.store.GetCluster(id)
	if err != nil {
		jsonError(w, "not found", http.StatusNotFound)
		return
	}
	jsonOK(w, h.enrich(r.Context(), *c, r.URL.Query().Get("refresh") == "true"))
}

func (h *ClusterHandler) Create(w http.ResponseWriter, r *http.Request) {
	var req addClusterRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonError(w, "invalid request", http.StatusBadRequest)
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Mode == "agent" {
		h.createAgentCluster(w, r, req)
		return
	}
	if req.Name == "" || req.APIEndpoint == "" || req.Token == "" {
		jsonError(w, "name, api_endpoint and token are required", http.StatusBadRequest)
		return
	}

	c := &store.Cluster{
		ID:          uuid.NewString(),
		Name:        req.Name,
		Mode:        "direct",
		APIEndpoint: req.APIEndpoint,
		CACert:      req.CACert,
		Token:       req.Token,
	}
	if _, err := req.clusterSettings.apply(c); err != nil {
		jsonError(w, err.Error(), http.StatusBadRequest)
		return
	}

	// test connectivity before saving
	if err := h.k8sMgr.AddCluster(c.ID, c.APIEndpoint, c.CACert, c.Token, clusterProxy(c)); err != nil {
		jsonError(w, "cannot connect to cluster: "+err.Error(), http.StatusBadRequest)
		return
	}

	// the live read in enrich below detects the distro and stores it
	if err := h.store.CreateCluster(c); err != nil {
		h.k8sMgr.RemoveCluster(c.ID)
		jsonError(w, "db error: "+err.Error(), http.StatusInternalServerError)
		return
	}

	w.WriteHeader(http.StatusCreated)
	jsonOK(w, h.enrich(r.Context(), *c, true))
}

type agentSetupResponse struct {
	Cluster   clusterResponse `json:"cluster"`
	ServerURL string          `json:"server_url"`
	Manifest  string          `json:"manifest"` // contains the token: shown once
}

// createAgentCluster registers a cluster that will be reached through an agent. Nothing is
// read from the cluster until the agent connects.
func (h *ClusterHandler) createAgentCluster(w http.ResponseWriter, r *http.Request, req addClusterRequest) {
	if req.Name == "" {
		jsonError(w, "name is required", http.StatusBadRequest)
		return
	}
	token, hash := tunnel.NewToken()
	id := uuid.NewString()
	c := &store.Cluster{ID: id, Name: req.Name, Mode: "agent", APIEndpoint: "agent://" + id, AgentTokenHash: hash}
	if req.Environment != nil && validEnvironments[*req.Environment] {
		c.Environment = *req.Environment
	}
	if err := h.store.CreateCluster(c); err != nil {
		jsonError(w, "db error: "+err.Error(), http.StatusInternalServerError)
		return
	}
	if err := h.k8sMgr.AddAgentCluster(id, h.hub.Transport(id)); err != nil {
		jsonError(w, err.Error(), http.StatusInternalServerError)
		return
	}
	server := h.serverURL(r, req.ServerURL)
	w.WriteHeader(http.StatusCreated)
	jsonOK(w, agentSetupResponse{
		Cluster: h.respond(*c, inventory.Entry{}), ServerURL: server,
		Manifest: AgentManifest(h.agent.Image, server, id, token),
	})
}

// RotateAgentToken issues a new agent token (the old one stops working, connected agents
// are dropped) and returns the manifest to apply.
func (h *ClusterHandler) RotateAgentToken(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	c, err := h.store.GetCluster(id)
	if err != nil {
		jsonError(w, "not found", http.StatusNotFound)
		return
	}
	if c.Mode != "agent" {
		jsonError(w, "the cluster is connected directly, not through an agent", http.StatusBadRequest)
		return
	}
	var req struct {
		ServerURL string `json:"server_url"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	token, hash := tunnel.NewToken()
	c.AgentTokenHash = hash
	if err := h.store.UpdateCluster(c); err != nil {
		jsonError(w, "db error", http.StatusInternalServerError)
		return
	}
	h.hub.Disconnect(id)
	server := h.serverURL(r, req.ServerURL)
	jsonOK(w, agentSetupResponse{
		Cluster: h.enrich(r.Context(), *c, false), ServerURL: server,
		Manifest: AgentManifest(h.agent.Image, server, id, token),
	})
}

func (h *ClusterHandler) serverURL(r *http.Request, override string) string {
	if u := strings.TrimRight(strings.TrimSpace(override), "/"); u != "" {
		return u
	}
	if h.agent.PublicURL != "" {
		return strings.TrimRight(h.agent.PublicURL, "/")
	}
	scheme := "http"
	if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" {
		scheme = "https"
	}
	host := r.Header.Get("X-Forwarded-Host")
	if host == "" {
		host = r.Host
	}
	return scheme + "://" + host
}

type updateClusterRequest struct {
	Name        string `json:"name"`
	APIEndpoint string `json:"api_endpoint"`
	CACert      string `json:"ca_cert"`
	Token       string `json:"token"`
	clusterSettings
}

func (h *ClusterHandler) Update(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	c, err := h.store.GetCluster(id)
	if err != nil {
		jsonError(w, "not found", http.StatusNotFound)
		return
	}

	var req updateClusterRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonError(w, "invalid request", http.StatusBadRequest)
		return
	}

	if req.Name != "" {
		c.Name = req.Name
	}
	proxyChanged, err := req.clusterSettings.apply(c)
	if err != nil {
		jsonError(w, err.Error(), http.StatusBadRequest)
		return
	}

	if c.Mode == "agent" {
		// reached through its agent: there is no endpoint or token to change
		req.APIEndpoint, req.Token, req.CACert = "", "", c.CACert
	}
	reconnect := (req.APIEndpoint != "" && req.APIEndpoint != c.APIEndpoint) ||
		(req.Token != "" && req.Token != c.Token) ||
		(req.CACert != c.CACert) || (proxyChanged && c.Mode != "agent")

	if req.APIEndpoint != "" {
		c.APIEndpoint = req.APIEndpoint
	}
	if req.CACert != "" || reconnect {
		c.CACert = req.CACert
	}
	if req.Token != "" {
		c.Token = req.Token
	}

	if reconnect {
		h.k8sMgr.RemoveCluster(id)
		if err := h.k8sMgr.AddCluster(c.ID, c.APIEndpoint, c.CACert, c.Token, clusterProxy(c)); err != nil {
			jsonError(w, "cannot connect to cluster: "+err.Error(), http.StatusBadRequest)
			return
		}
	}

	if err := h.store.UpdateCluster(c); err != nil {
		jsonError(w, "db error", http.StatusInternalServerError)
		return
	}
	jsonOK(w, h.enrich(r.Context(), *c, reconnect))
}

func (h *ClusterHandler) Delete(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if _, err := h.store.GetCluster(id); err != nil {
		jsonError(w, "not found", http.StatusNotFound)
		return
	}
	h.k8sMgr.RemoveCluster(id)
	h.inv.Forget(id)
	h.hub.Disconnect(id)
	if err := h.store.DeleteCluster(id); err != nil {
		jsonError(w, "db error", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// GetInfo returns the full cluster view for the cluster page. Reads are shared and reused
// for up to 10 s, so several open pages cost one read; ?refresh=true always reads live.
func (h *ClusterHandler) GetInfo(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if _, err := h.k8sMgr.GetClient(id); err != nil {
		jsonError(w, "cluster not connected", http.StatusBadGateway)
		return
	}
	maxAge := 10 * time.Second
	if r.URL.Query().Get("refresh") == "true" {
		maxAge = 0
	}
	e, err := h.inv.Details(r.Context(), id, maxAge)
	if err != nil {
		jsonError(w, "failed to get cluster info: "+err.Error(), http.StatusBadGateway)
		return
	}
	info := *e.Info // copy: the cached value is shared
	vi := k8s.GetVersionInfo(info.Distro)
	info.LatestStable = vi.Stable
	info.VersionsBehind = k8s.MinorVersionsBehind(info.CurrentVersion, vi.Stable)
	info.ObservedAt = &e.ObservedAt
	jsonOK(w, info)
}

func (h *ClusterHandler) GetWorkloads(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	client, err := h.k8sMgr.GetClient(id)
	if err != nil {
		jsonError(w, "cluster not connected", http.StatusBadGateway)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()

	tools, err := k8s.GetInstalledTools(ctx, client)
	if err != nil {
		jsonError(w, "failed to get workloads: "+err.Error(), http.StatusBadGateway)
		return
	}

	// Also run compat check if target_version query param provided
	targetVersion := r.URL.Query().Get("target_version")
	currentVersion := r.URL.Query().Get("current_version")

	type workloadResponse struct {
		Tools         []k8s.InstalledTool `json:"tools"`
		CompatCurrent []k8s.CompatResult  `json:"compat_current,omitempty"`
		CompatTarget  []k8s.CompatResult  `json:"compat_target,omitempty"`
	}

	resp := workloadResponse{Tools: tools}
	if currentVersion != "" {
		resp.CompatCurrent = k8s.CheckAllCompat(tools, currentVersion)
	}
	if targetVersion != "" {
		resp.CompatTarget = k8s.CheckAllCompat(tools, targetVersion)
	}
	jsonOK(w, resp)
}

func (h *ClusterHandler) GetMirrors(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	client, err := h.k8sMgr.GetClient(id)
	if err != nil {
		jsonError(w, "cluster not connected", http.StatusBadGateway)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	mirrors, err := k8s.GetRegistryMirrors(ctx, client)
	if err != nil {
		jsonError(w, "failed to get mirrors: "+err.Error(), http.StatusBadGateway)
		return
	}
	jsonOK(w, mirrors)
}

func (h *ClusterHandler) GetVersions(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()

	// Use stored distro field (set at registration / enrich time)
	distro := k8s.DistroK8s
	if c, err := h.store.GetCluster(id); err == nil {
		distro = k8s.NormalizeDistro(c.Distro)
	}

	versions, err := k8s.GetAvailableVersions(ctx, distro)
	if err != nil {
		jsonError(w, "failed to fetch versions: "+err.Error(), http.StatusBadGateway)
		return
	}
	jsonOK(w, versions)
}

// enrich adds the cluster's observed state from the inventory; live forces a consistent
// read first.
func (h *ClusterHandler) enrich(ctx context.Context, c store.Cluster, live bool) clusterResponse {
	if live {
		_, _ = h.inv.Fresh(ctx, c.ID)
	}
	return h.respond(c, h.inv.Get(ctx, c.ID))
}

func (h *ClusterHandler) respond(c store.Cluster, e inventory.Entry) (resp clusterResponse) {
	resp = clusterResponse{Cluster: c, Status: "disconnected", NotReadyNodes: []string{}}
	if c.Mode == "agent" {
		resp.Agent = h.hub.Status(c.ID)
	}
	defer func() {
		resp.UpgradeMethod = k8s.UpgradeMethod(resp.Distro)
		resp.UpgradeSupported = resp.UpgradeMethod != "" && (resp.Rancher == nil || !resp.Rancher.Provisioned)
		if resp.CurrentVersion == "" {
			return
		}
		vi := k8s.GetVersionInfo(resp.Distro)
		resp.LatestStable = vi.Stable
		resp.LatestVersion = vi.Latest
		resp.VersionsBehind = k8s.MinorVersionsBehind(resp.CurrentVersion, vi.Stable)
	}()

	resp.Stale = e.Stale(h.inv.Interval())
	resp.LastError, resp.Failures = e.Err, e.Failures
	if e.Stats != nil {
		resp.Stats = e.Stats
		statsAt := e.StatsAt
		resp.StatsAt = &statsAt
		resp.PodCount = e.Stats.PodCount
	}
	if !e.ObservedAt.IsZero() {
		observed := e.ObservedAt
		resp.ObservedAt = &observed
	}
	switch {
	case e.Err != "" && e.Info == nil:
		resp.Status = "error"
	case e.Err != "":
		resp.Status = "error" // last known state is still shown below, marked stale
	case e.Info != nil:
		resp.Status = "connected"
	}
	if e.Err != "" {
		resp.StatusMessage = e.Err
		if e.Err == "no client registered" || strings.Contains(e.Err, tunnel.ErrNotConnected.Error()) {
			resp.Status = "disconnected"
		}
	}
	if c.Mode == "agent" && resp.Agent == nil && e.Info == nil {
		resp.Status, resp.StatusMessage = "disconnected", "waiting for the agent to connect"
	}
	info := e.Info
	if info == nil {
		return resp
	}
	resp.CurrentVersion = info.CurrentVersion
	resp.NodeCount = len(info.Nodes)
	resp.ReadyCount = info.ReadyCount
	for _, n := range info.Nodes {
		if n.Status != "Ready" {
			resp.NotReadyNodes = append(resp.NotReadyNodes, n.Name)
		}
	}
	resp.Rancher = info.Rancher
	if d := k8s.DetectDistro(info.CurrentVersion); d != k8s.DistroUnknown {
		resp.Distro = d
	}
	return resp
}
