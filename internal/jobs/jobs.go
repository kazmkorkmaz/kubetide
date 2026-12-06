// Package jobs validates upgrade requests and creates upgrade jobs. It is shared by the
// single-cluster upgrade API and the multi-cluster batch runner so both apply the same rules.
package jobs

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/kubetide/kubetide/internal/inventory"
	"github.com/kubetide/kubetide/internal/k8s"
	"github.com/kubetide/kubetide/internal/preflight"
	"github.com/kubetide/kubetide/internal/store"
	"github.com/kubetide/kubetide/internal/upgrade"
)

// Error carries the HTTP status a handler should answer with.
type Error struct {
	Code int
	Msg  string
}

func (e *Error) Error() string { return e.Msg }

func fail(code int, format string, a ...interface{}) *Error {
	return &Error{Code: code, Msg: fmt.Sprintf(format, a...)}
}

// Request describes one upgrade of one cluster.
type Request struct {
	ClusterID     string
	Strategy      string
	TargetVersion string
	Options       json.RawMessage
	User          string
	BatchID       string
}

// Checked is the outcome of Validate: everything needed to create the job.
type Checked struct {
	Cluster *store.Cluster
	Client  *k8s.ClusterClient
	Info    *k8s.ClusterInfo
	Method  string
	Options upgrade.Options
}

// Validate applies every rule an upgrade must satisfy, without running pre-flight checks
// or writing anything. It always reads the cluster live (never from the inventory cache):
// a decision to upgrade must be based on the cluster's current state.
func Validate(ctx context.Context, s *store.Store, inv *inventory.Service, req *Request) (*Checked, error) {
	if req.ClusterID == "" || req.TargetVersion == "" {
		return nil, fail(http.StatusBadRequest, "cluster_id and target_version are required")
	}
	if req.Strategy != store.StrategyRolling && req.Strategy != store.StrategyCanary {
		req.Strategy = store.StrategyRolling
	}
	cluster, err := s.GetCluster(req.ClusterID)
	if err != nil {
		return nil, fail(http.StatusNotFound, "cluster not found")
	}
	client, err := inv.Client(cluster.ID)
	if err != nil {
		return nil, fail(http.StatusBadGateway, "cluster %s is not connected", cluster.Name)
	}
	info, err := inv.Fresh(ctx, cluster.ID)
	if err != nil {
		return nil, fail(http.StatusBadGateway, "failed to get cluster info: %v", err)
	}
	method := k8s.UpgradeMethod(info.Distro)
	if method == "" {
		return nil, fail(http.StatusBadRequest, "%s", k8s.UnsupportedReason(info.Distro))
	}
	if info.Rancher != nil && info.Rancher.Provisioned {
		return nil, fail(http.StatusConflict, "this cluster is provisioned by Rancher (%s) — upgrade it from Rancher, otherwise Rancher will revert the version", info.Rancher.ServerURL)
	}
	if k8s.DetectDistro(req.TargetVersion) != info.Distro && info.Distro != k8s.DistroK8s {
		return nil, fail(http.StatusBadRequest, "target %s is not a %s release", req.TargetVersion, info.Distro)
	}
	opts, err := upgrade.ParseOptions(string(req.Options), method, req.Strategy)
	if err != nil {
		return nil, fail(http.StatusBadRequest, "%v", err)
	}
	curMinor, tgtMinor := k8s.ParseMinor(info.CurrentVersion), k8s.ParseMinor(req.TargetVersion)
	if tgtMinor < curMinor || k8s.IsNewerVersion(info.CurrentVersion, req.TargetVersion) {
		return nil, fail(http.StatusBadRequest, "downgrades are not supported (%s → %s)", info.CurrentVersion, req.TargetVersion)
	}
	skipOK := method == k8s.MethodSUC && opts.AllowMinorSkip
	if hop := k8s.MaxMinorHop(info.Distro); tgtMinor-curMinor > hop && !skipOK {
		return nil, fail(http.StatusBadRequest, "%s can only upgrade one minor version at a time (v1.%d → v1.%d); use the Upgrade path tab to step through each minor", method, curMinor, curMinor+1)
	}
	if busy, _ := s.HasRunningJob(cluster.ID); busy {
		return nil, fail(http.StatusConflict, "cluster %s already has an upgrade running", cluster.Name)
	}
	return &Checked{Cluster: cluster, Client: client, Info: info, Method: method, Options: opts}, nil
}

// Create validates the request, runs pre-flight checks and stores a job waiting for approval.
func Create(ctx context.Context, s *store.Store, inv *inventory.Service, req *Request) (*store.UpgradeJob, *preflight.Results, error) {
	c, err := Validate(ctx, s, inv, req)
	if err != nil {
		return nil, nil, err
	}
	pctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	results, err := preflight.Run(pctx, c.Client, c.Cluster.APIEndpoint, c.Info.Distro)
	if err != nil {
		return nil, nil, fail(http.StatusInternalServerError, "preflight error: %v", err)
	}
	resultsJSON, _ := json.Marshal(results.Checks)
	optsJSON, _ := json.Marshal(c.Options)
	job := &store.UpgradeJob{
		ID:               uuid.NewString(),
		ClusterID:        c.Cluster.ID,
		Strategy:         req.Strategy,
		Distro:           c.Info.Distro,
		Method:           c.Method,
		Options:          string(optsJSON),
		CurrentVersion:   c.Info.CurrentVersion,
		TargetVersion:    req.TargetVersion,
		Status:           store.StatusPendingApproval,
		PreflightStatus:  "pass",
		PreflightResults: string(resultsJSON),
		CreatedBy:        req.User,
		BatchID:          req.BatchID,
	}
	if !results.Passed {
		job.PreflightStatus = "fail"
	}
	if err := s.CreateUpgradeJob(job); err != nil {
		return nil, nil, fail(http.StatusInternalServerError, "db error: %v", err)
	}
	return job, results, nil
}

// HTTPStatus maps an error from this package to a status code.
func HTTPStatus(err error) int {
	if e, ok := err.(*Error); ok {
		return e.Code
	}
	return http.StatusInternalServerError
}
