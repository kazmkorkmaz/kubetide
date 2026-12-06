package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/kubetide/kubetide/internal/auth"
	"github.com/kubetide/kubetide/internal/batch"
	"github.com/kubetide/kubetide/internal/inventory"
	"github.com/kubetide/kubetide/internal/jobs"
	"github.com/kubetide/kubetide/internal/k8s"
	"github.com/kubetide/kubetide/internal/notify"
	"github.com/kubetide/kubetide/internal/store"
	"github.com/kubetide/kubetide/internal/upgrade"
)

type BatchHandler struct {
	store  *store.Store
	inv    *inventory.Service
	runner *batch.Runner
}

func NewBatchHandler(s *store.Store, inv *inventory.Service, r *batch.Runner) *BatchHandler {
	return &BatchHandler{store: s, inv: inv, runner: r}
}

// ── responses ────────────────────────────────────────────────────────────────

type batchItemResponse struct {
	store.UpgradeBatchItem
	Job *store.UpgradeJob `json:"job,omitempty"`
}

type batchResponse struct {
	store.UpgradeBatch
	Items []batchItemResponse `json:"items"`
	Waves []int               `json:"waves"`
}

func (h *BatchHandler) respond(b *store.UpgradeBatch) batchResponse {
	resp := batchResponse{UpgradeBatch: *b, Waves: batch.Waves(b.Items), Items: make([]batchItemResponse, 0, len(b.Items))}
	for _, it := range b.Items {
		ir := batchItemResponse{UpgradeBatchItem: it}
		if it.JobID != "" {
			if j, err := h.store.GetUpgradeJob(it.JobID); err == nil {
				j.Cluster = store.Cluster{}
				ir.Job = j
			}
		}
		resp.Items = append(resp.Items, ir)
	}
	return resp
}

func (h *BatchHandler) List(w http.ResponseWriter, r *http.Request) {
	bs, err := h.store.ListBatches()
	if err != nil {
		jsonError(w, "db error", http.StatusInternalServerError)
		return
	}
	out := make([]batchResponse, 0, len(bs))
	for i := range bs {
		out = append(out, h.respond(&bs[i]))
	}
	jsonOK(w, out)
}

func (h *BatchHandler) Get(w http.ResponseWriter, r *http.Request) {
	b, err := h.store.GetBatch(chi.URLParam(r, "id"))
	if err != nil {
		jsonError(w, "not found", http.StatusNotFound)
		return
	}
	jsonOK(w, h.respond(b))
}

// ── create ───────────────────────────────────────────────────────────────────

type createBatchRequest struct {
	Name          string          `json:"name"`
	Strategy      string          `json:"strategy"`
	Options       json.RawMessage `json:"options"`
	StopOnFailure *bool           `json:"stop_on_failure"`
	WaveApproval  string          `json:"wave_approval"`
	MaxParallel   int             `json:"max_parallel"` // 0 = whole wave at once
	Items         []struct {
		ClusterID     string `json:"cluster_id"`
		Wave          int    `json:"wave"`
		TargetVersion string `json:"target_version"`
	} `json:"items"`
}

type itemError struct {
	ClusterID string `json:"cluster_id"`
	Error     string `json:"error"`
}

// Create validates every cluster of the batch up front (pre-flight runs later, right before
// each wave starts) and stores the batch waiting for approval.
func (h *BatchHandler) Create(w http.ResponseWriter, r *http.Request) {
	var req createBatchRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonError(w, "invalid request", http.StatusBadRequest)
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" {
		req.Name = "Batch " + time.Now().Format("2006-01-02 15:04")
	}
	if len(req.Items) == 0 {
		jsonError(w, "select at least one cluster", http.StatusBadRequest)
		return
	}
	if req.Strategy != store.StrategyCanary {
		req.Strategy = store.StrategyRolling
	}
	if req.WaveApproval != "manual" {
		req.WaveApproval = "auto"
	}
	if req.MaxParallel < 0 || req.MaxParallel > 500 {
		jsonError(w, "max_parallel must be between 0 (no limit) and 500", http.StatusBadRequest)
		return
	}
	opts, err := upgrade.ParseOptions(string(req.Options), k8s.MethodSUC, req.Strategy)
	if err != nil {
		jsonError(w, err.Error(), http.StatusBadRequest)
		return
	}
	optsJSON, _ := json.Marshal(opts)

	seen := map[string]bool{}
	for _, it := range req.Items {
		if seen[it.ClusterID] {
			jsonError(w, "a cluster can only appear once in a batch", http.StatusBadRequest)
			return
		}
		seen[it.ClusterID] = true
		if it.Wave < 1 || it.Wave > 20 {
			jsonError(w, "wave must be between 1 and 20", http.StatusBadRequest)
			return
		}
	}

	// validate all clusters in parallel
	type result struct {
		current string
		err     error
	}
	results := make([]result, len(req.Items))
	var wg sync.WaitGroup
	for i, it := range req.Items {
		wg.Add(1)
		go func(i int, clusterID, target string) {
			defer wg.Done()
			c, err := jobs.Validate(r.Context(), h.store, h.inv, &jobs.Request{
				ClusterID: clusterID, Strategy: req.Strategy, TargetVersion: target, Options: optsJSON,
			})
			if err != nil {
				results[i] = result{err: err}
				return
			}
			results[i] = result{current: c.Info.CurrentVersion}
		}(i, it.ClusterID, it.TargetVersion)
	}
	wg.Wait()

	var errs []itemError
	for i, res := range results {
		if res.err != nil {
			errs = append(errs, itemError{ClusterID: req.Items[i].ClusterID, Error: res.err.Error()})
		}
	}
	if len(errs) > 0 {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"error":       fmt.Sprintf("%d cluster(s) cannot be upgraded as requested", len(errs)),
			"item_errors": errs,
		})
		return
	}

	stop := true
	if req.StopOnFailure != nil {
		stop = *req.StopOnFailure
	}
	b := &store.UpgradeBatch{
		ID:            uuid.NewString(),
		Name:          req.Name,
		Status:        store.BatchPendingApproval,
		Strategy:      req.Strategy,
		Options:       string(optsJSON),
		StopOnFailure: stop,
		WaveApproval:  req.WaveApproval,
		MaxParallel:   req.MaxParallel,
		CreatedBy:     auth.GetUsername(r),
	}
	pos := map[int]int{}
	for i, it := range req.Items {
		b.Items = append(b.Items, store.UpgradeBatchItem{
			ID:             uuid.NewString(),
			BatchID:        b.ID,
			ClusterID:      it.ClusterID,
			Wave:           it.Wave,
			Position:       pos[it.Wave],
			CurrentVersion: results[i].current,
			TargetVersion:  it.TargetVersion,
			Status:         store.ItemWaiting,
		})
		pos[it.Wave]++
	}
	if err := h.store.CreateBatch(b); err != nil {
		jsonError(w, "db error: "+err.Error(), http.StatusInternalServerError)
		return
	}
	b, _ = h.store.GetBatch(b.ID)
	h.runner.Notify(notify.Event{
		Type: notify.BatchPendingApproval, Severity: notify.SeverityWarning,
		Title: "Batch upgrade waits for approval: " + b.Name, Link: "/batches/" + b.ID,
		Text:   fmt.Sprintf("%s planned %d cluster(s) in %d wave(s).", b.CreatedBy, len(b.Items), len(batch.Waves(b.Items))),
		Fields: map[string]string{"Batch": b.Name, "Created by": b.CreatedBy},
	})
	w.WriteHeader(http.StatusCreated)
	jsonOK(w, h.respond(b))
}

// ── lifecycle ────────────────────────────────────────────────────────────────

func (h *BatchHandler) Approve(w http.ResponseWriter, r *http.Request) {
	var req approvalRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonError(w, "invalid request", http.StatusBadRequest)
		return
	}
	h.runner.Lock()
	defer h.runner.Unlock()
	b, err := h.store.GetBatch(chi.URLParam(r, "id"))
	if err != nil {
		jsonError(w, "not found", http.StatusNotFound)
		return
	}
	if b.Status != store.BatchPendingApproval {
		jsonError(w, "batch is not waiting for approval", http.StatusBadRequest)
		return
	}
	now := time.Now()
	b.ApprovedBy, b.ApprovalComment, b.ApprovedAt = auth.GetUsername(r), req.Comment, &now
	status := store.BatchRejected
	if req.Action == "approve" {
		status = store.BatchRunning
	} else {
		for i := range b.Items {
			b.Items[i].Status, b.Items[i].Message = store.ItemSkipped, "batch rejected"
			_ = h.store.SaveBatchItem(&b.Items[i])
		}
	}
	if err := h.store.SetBatchStatus(b, status, ""); err != nil {
		jsonError(w, "db error", http.StatusInternalServerError)
		return
	}
	jsonOK(w, h.respond(b))
}

// Continue starts the next wave of a batch paused for manual wave approval.
func (h *BatchHandler) Continue(w http.ResponseWriter, r *http.Request) {
	h.runner.Lock()
	defer h.runner.Unlock()
	b, err := h.store.GetBatch(chi.URLParam(r, "id"))
	if err != nil {
		jsonError(w, "not found", http.StatusNotFound)
		return
	}
	if b.Status != store.BatchPaused {
		jsonError(w, "batch is not paused", http.StatusBadRequest)
		return
	}
	if err := h.store.SetBatchStatus(b, store.BatchRunning, ""); err != nil {
		jsonError(w, "db error", http.StatusInternalServerError)
		return
	}
	jsonOK(w, h.respond(b))
}

func (h *BatchHandler) Cancel(w http.ResponseWriter, r *http.Request) {
	b, err := h.store.GetBatch(chi.URLParam(r, "id"))
	if err != nil {
		jsonError(w, "not found", http.StatusNotFound)
		return
	}
	switch b.Status {
	case store.BatchPendingApproval, store.BatchRunning, store.BatchPaused:
	default:
		jsonError(w, "batch is already finished", http.StatusBadRequest)
		return
	}
	if err := h.runner.Cancel(b, auth.GetUsername(r)); err != nil {
		jsonError(w, "db error", http.StatusInternalServerError)
		return
	}
	b, _ = h.store.GetBatch(b.ID)
	jsonOK(w, h.respond(b))
}

// ── suggestions ──────────────────────────────────────────────────────────────

type clusterSuggestion struct {
	ClusterID      string    `json:"cluster_id"`
	Name           string    `json:"name"`
	Distro         string    `json:"distro"`
	Connected      bool      `json:"connected"`
	CurrentVersion string    `json:"current_version"`
	Supported      bool      `json:"supported"`
	Reason         string    `json:"reason,omitempty"`
	Busy           bool      `json:"busy"`
	Candidates     []string  `json:"candidates"`
	Suggested      string    `json:"suggested"`
	VersionsError  string    `json:"versions_error,omitempty"` // release list unavailable: the target must be typed
	ObservedAt     time.Time `json:"observed_at"`
}

// Suggest lists every cluster with whether it can join a batch and which versions it can go to.
// It reads the inventory cache (?refresh=true reads every cluster live); creating the batch
// and starting each cluster re-validate against live state anyway.
// GET /api/batches/suggest
func (h *BatchHandler) Suggest(w http.ResponseWriter, r *http.Request) {
	clusters, err := h.store.ListClusters()
	if err != nil {
		jsonError(w, "db error", http.StatusInternalServerError)
		return
	}
	live := r.URL.Query().Get("refresh") == "true"
	var cached map[string]inventory.Entry
	if !live {
		ids := make([]string, len(clusters))
		for i, c := range clusters {
			ids[i] = c.ID
		}
		cached = h.inv.GetMany(r.Context(), ids) // one cache round trip for all clusters
	}
	out := make([]clusterSuggestion, len(clusters))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 16)
	for i, c := range clusters {
		wg.Add(1)
		sem <- struct{}{}
		go func(i int, c store.Cluster) {
			defer wg.Done()
			defer func() { <-sem }()
			s := clusterSuggestion{ClusterID: c.ID, Name: c.Name, Distro: c.Distro, Candidates: []string{}}
			defer func() { out[i] = s }()
			ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
			defer cancel()
			var e inventory.Entry
			if live {
				_, _ = h.inv.Fresh(ctx, c.ID)
				e = h.inv.Get(ctx, c.ID)
			} else {
				e = cached[c.ID]
			}
			s.ObservedAt = e.ObservedAt
			if e.Err != "" || e.Info == nil {
				s.Reason = "cannot reach the cluster: " + e.Err
				return
			}
			info := e.Info
			s.Connected, s.Distro, s.CurrentVersion = true, info.Distro, info.CurrentVersion
			if k8s.UpgradeMethod(info.Distro) == "" {
				s.Reason = k8s.UnsupportedReason(info.Distro)
				return
			}
			if info.Rancher != nil && info.Rancher.Provisioned {
				s.Reason = "provisioned by Rancher — upgrade it from Rancher"
				return
			}
			s.Supported = true
			s.Busy, _ = h.store.HasRunningJob(c.ID)
			if s.Busy {
				s.Reason = "an upgrade is already running"
			}
			var verr error
			s.Candidates, verr = k8s.UpgradeCandidates(ctx, info.Distro, info.CurrentVersion)
			if verr != nil {
				s.VersionsError = "release list unavailable (" + verr.Error() + ")"
			}
			if s.Candidates == nil {
				s.Candidates = []string{}
			}
			if len(s.Candidates) > 0 {
				s.Suggested = s.Candidates[0]
			}
		}(i, c)
	}
	wg.Wait()
	jsonOK(w, out)
}
