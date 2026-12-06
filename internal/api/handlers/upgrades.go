package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/kubetide/kubetide/internal/auth"
	"github.com/kubetide/kubetide/internal/inventory"
	"github.com/kubetide/kubetide/internal/jobs"
	"github.com/kubetide/kubetide/internal/k8s"
	"github.com/kubetide/kubetide/internal/notify"
	"github.com/kubetide/kubetide/internal/preflight"
	"github.com/kubetide/kubetide/internal/store"
	"github.com/kubetide/kubetide/internal/upgrade"
)

type UpgradeHandler struct {
	store  *store.Store
	k8sMgr *k8s.Manager
	inv    *inventory.Service
	engine *upgrade.Engine
}

func NewUpgradeHandler(s *store.Store, m *k8s.Manager, inv *inventory.Service, e *upgrade.Engine) *UpgradeHandler {
	return &UpgradeHandler{store: s, k8sMgr: m, inv: inv, engine: e}
}

func (h *UpgradeHandler) List(w http.ResponseWriter, r *http.Request) {
	clusterID := r.URL.Query().Get("cluster_id")
	jobs, err := h.store.ListUpgradeJobs(clusterID)
	if err != nil {
		jsonError(w, "db error", http.StatusInternalServerError)
		return
	}
	jsonOK(w, jobs)
}

func (h *UpgradeHandler) Get(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	job, err := h.store.GetUpgradeJob(id)
	if err != nil {
		jsonError(w, "not found", http.StatusNotFound)
		return
	}
	jsonOK(w, job)
}

type createUpgradeRequest struct {
	ClusterID     string          `json:"cluster_id"`
	Strategy      string          `json:"strategy"`
	TargetVersion string          `json:"target_version"`
	Options       json.RawMessage `json:"options"`
}

func (h *UpgradeHandler) Create(w http.ResponseWriter, r *http.Request) {
	var req createUpgradeRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonError(w, "invalid request", http.StatusBadRequest)
		return
	}
	job, _, err := jobs.Create(r.Context(), h.store, h.inv, &jobs.Request{
		ClusterID:     req.ClusterID,
		Strategy:      req.Strategy,
		TargetVersion: req.TargetVersion,
		Options:       req.Options,
		User:          auth.GetUsername(r),
	})
	if err != nil {
		jsonError(w, err.Error(), jobs.HTTPStatus(err))
		return
	}
	if job.Status == store.StatusPendingApproval {
		name := req.ClusterID
		if c, err := h.store.GetCluster(req.ClusterID); err == nil {
			name = c.Name
		}
		h.engine.Events.Emit(notify.Event{
			Type: notify.UpgradePendingApproval, Severity: notify.SeverityWarning,
			Title: name + ": upgrade waits for approval", Link: "/upgrades/" + job.ID, Cluster: name,
			Fields: map[string]string{"Cluster": name, "From": job.CurrentVersion, "To": job.TargetVersion, "Requested by": job.CreatedBy},
		})
	}
	w.WriteHeader(http.StatusCreated)
	jsonOK(w, job)
}

type approvalRequest struct {
	Action  string `json:"action"` // approve, reject
	Comment string `json:"comment"`
}

func (h *UpgradeHandler) Approve(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	job, err := h.store.GetUpgradeJob(id)
	if err != nil {
		jsonError(w, "not found", http.StatusNotFound)
		return
	}
	if job.Status != store.StatusPendingApproval {
		jsonError(w, "job is not pending approval", http.StatusBadRequest)
		return
	}

	var req approvalRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonError(w, "invalid request", http.StatusBadRequest)
		return
	}

	job.ApprovedBy = auth.GetUsername(r)
	job.ApprovalComment = req.Comment
	now := time.Now()
	job.ApprovedAt = &now

	if req.Action == "approve" {
		if busy, _ := h.store.HasRunningJob(job.ClusterID); busy {
			jsonError(w, "this cluster already has an upgrade running — wait for it to finish", http.StatusConflict)
			return
		}
		job.Status = store.StatusApproved
	} else {
		job.Status = store.StatusRejected
	}

	if err := h.store.UpdateUpgradeJob(job); err != nil {
		jsonError(w, "db error", http.StatusInternalServerError)
		return
	}
	jsonOK(w, job)
}

func (h *UpgradeHandler) Cancel(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	job, err := h.store.GetUpgradeJob(id)
	if err != nil {
		jsonError(w, "not found", http.StatusNotFound)
		return
	}
	if job.Status != store.StatusInProgress && job.Status != store.StatusApproved {
		jsonError(w, "job is not in progress", http.StatusBadRequest)
		return
	}

	h.engine.CancelJob(id)
	_ = h.store.UpdateJobStatus(id, store.StatusFailed)
	jsonOK(w, map[string]string{"message": "job cancelled"})
}

func (h *UpgradeHandler) Rollback(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if err := h.engine.RollbackJob(r.Context(), id); err != nil {
		jsonError(w, err.Error(), http.StatusBadRequest)
		return
	}
	jsonOK(w, map[string]string{"message": "rollback initiated"})
}

func (h *UpgradeHandler) GetLogs(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	logs, err := h.store.GetLogs(id)
	if err != nil {
		jsonError(w, "db error", http.StatusInternalServerError)
		return
	}
	jsonOK(w, logs)
}

func (h *UpgradeHandler) RunPreflight(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	cluster, err := h.store.GetCluster(id)
	if err != nil {
		jsonError(w, "cluster not found", http.StatusNotFound)
		return
	}

	client, err := h.k8sMgr.GetClient(cluster.ID)
	if err != nil {
		jsonError(w, "cluster not connected", http.StatusBadGateway)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()

	results, err := preflight.Run(ctx, client, cluster.APIEndpoint, cluster.Distro)
	if err != nil {
		jsonError(w, "preflight error: "+err.Error(), http.StatusInternalServerError)
		return
	}
	jsonOK(w, results)
}

// OptionDefaults returns the default upgrade options for a cluster's method and a strategy.
// GET /api/upgrades/options?cluster_id=…&strategy=…
func (h *UpgradeHandler) OptionDefaults(w http.ResponseWriter, r *http.Request) {
	cluster, err := h.store.GetCluster(r.URL.Query().Get("cluster_id"))
	if err != nil {
		jsonError(w, "cluster not found", http.StatusNotFound)
		return
	}
	distro := k8s.NormalizeDistro(cluster.Distro)
	method := k8s.UpgradeMethod(distro)
	jsonOK(w, map[string]interface{}{
		"distro":  distro,
		"method":  method,
		"options": upgrade.DefaultOptions(method, r.URL.Query().Get("strategy")),
	})
}

type previewRequest struct {
	ClusterID     string          `json:"cluster_id"`
	Strategy      string          `json:"strategy"`
	TargetVersion string          `json:"target_version"`
	Options       json.RawMessage `json:"options"`
}

// PreviewManifests renders exactly what Kubetide would apply for the given options.
// POST /api/upgrades/options/preview
func (h *UpgradeHandler) PreviewManifests(w http.ResponseWriter, r *http.Request) {
	var req previewRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonError(w, "invalid request", http.StatusBadRequest)
		return
	}
	cluster, err := h.store.GetCluster(req.ClusterID)
	if err != nil {
		jsonError(w, "cluster not found", http.StatusNotFound)
		return
	}
	client, err := h.k8sMgr.GetClient(cluster.ID)
	if err != nil {
		jsonError(w, "cluster not connected", http.StatusBadGateway)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
	defer cancel()
	info, err := k8s.GetClusterInfo(ctx, client)
	if err != nil {
		jsonError(w, "failed to get cluster info: "+err.Error(), http.StatusBadGateway)
		return
	}
	method := k8s.UpgradeMethod(info.Distro)
	if method == "" {
		jsonError(w, k8s.UnsupportedReason(info.Distro), http.StatusBadRequest)
		return
	}
	opts, err := upgrade.ParseOptions(string(req.Options), method, req.Strategy)
	if err != nil {
		jsonError(w, err.Error(), http.StatusBadRequest)
		return
	}
	target := req.TargetVersion
	if target == "" {
		target = info.CurrentVersion
	}
	var cp, worker string
	for _, n := range info.Nodes {
		isCP := false
		for _, role := range n.Roles {
			if role == "control-plane" || role == "master" {
				isCP = true
			}
		}
		if isCP && cp == "" {
			cp = n.Name
		} else if !isCP && worker == "" {
			worker = n.Name
		}
	}
	out, err := upgrade.RenderManifests(method, "preview0000", info.CurrentVersion, target, opts, cp, worker)
	if err != nil {
		jsonError(w, err.Error(), http.StatusBadRequest)
		return
	}
	jsonOK(w, map[string]string{"method": method, "yaml": out})
}

// Manifests renders the manifests of an existing job from its stored options.
// GET /api/upgrades/{id}/manifests
func (h *UpgradeHandler) Manifests(w http.ResponseWriter, r *http.Request) {
	job, err := h.store.GetUpgradeJob(chi.URLParam(r, "id"))
	if err != nil {
		jsonError(w, "not found", http.StatusNotFound)
		return
	}
	method := job.Method
	if method == "" {
		method = k8s.MethodSUC
	}
	opts, err := upgrade.ParseOptions(job.Options, method, job.Strategy)
	if err != nil {
		jsonError(w, err.Error(), http.StatusBadRequest)
		return
	}
	var cp string
	var nodes []upgrade.NodeProgress
	_ = json.Unmarshal([]byte(job.NodeProgress), &nodes)
	worker := ""
	for _, n := range nodes {
		if n.Role == "control-plane" && cp == "" {
			cp = n.Name
		} else if n.Role != "control-plane" && worker == "" {
			worker = n.Name
		}
	}
	out, err := upgrade.RenderManifests(method, job.ID, job.CurrentVersion, job.TargetVersion, opts, cp, worker)
	if err != nil {
		jsonError(w, err.Error(), http.StatusBadRequest)
		return
	}
	jsonOK(w, map[string]interface{}{"method": method, "yaml": out, "options": opts})
}
