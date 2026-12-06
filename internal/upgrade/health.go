package upgrade

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/kubetide/kubetide/internal/health"
	"github.com/kubetide/kubetide/internal/k8s"
)

const (
	healthPollInterval = 15 * time.Second
	healthStableChecks = 2 // consecutive clean checks needed before the cluster counts as healthy
)

// takeSnapshot records nodes and workloads before the upgrade. A failure only disables the
// post-upgrade comparison; it never blocks the upgrade itself.
func (e *Engine) takeSnapshot(ctx context.Context, jobID string, client *k8s.ClusterClient) *health.Snapshot {
	sctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	snap, err := health.Take(sctx, client)
	if err != nil {
		e.log(jobID, "warn", "health", "Could not take the pre-upgrade health snapshot, post-upgrade validation is skipped: "+err.Error())
		_ = e.store.UpdateJobHealth(jobID, health.StatusSkipped, "")
		return nil
	}
	unhealthy := 0
	for _, w := range snap.Workloads {
		if !w.Healthy() {
			unhealthy++
		}
	}
	msg := fmt.Sprintf("Pre-upgrade snapshot: %d node(s), %d workload(s)", len(snap.Nodes), len(snap.Workloads))
	if unhealthy > 0 || len(snap.BrokenPods) > 0 {
		msg += fmt.Sprintf(" — %d workload(s) and %d pod group(s) already unhealthy (ignored by the post-upgrade check)", unhealthy, len(snap.BrokenPods))
	}
	e.log(jobID, "info", "health", msg)
	return snap
}

// validateHealth waits until nothing that was healthy before the upgrade is broken, for
// healthStableChecks consecutive checks. On timeout the job is degraded; with
// HealthFailOnRegression the returned error fails the job.
func (e *Engine) validateHealth(ctx context.Context, jobID string, client *k8s.ClusterClient, before *health.Snapshot, opts Options) error {
	timeout := time.Duration(opts.HealthTimeoutMinutes) * time.Minute
	deadline := time.Now().Add(timeout)
	e.log(jobID, "info", "health", fmt.Sprintf("Validating cluster health against the pre-upgrade snapshot (up to %s)…", timeout))

	var last health.Report
	lastSummary := ""
	clean := 0
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(healthPollInterval):
		}

		sctx, cancel := context.WithTimeout(ctx, 45*time.Second)
		after, err := health.Take(sctx, client)
		cancel()
		if err != nil {
			clean = 0
			if s := "api: " + err.Error(); s != lastSummary {
				e.log(jobID, "warn", "health", "cannot read cluster state: "+err.Error())
				lastSummary = s
			}
		} else {
			last = health.Compare(before, after)
			e.saveHealth(jobID, last, "")
			if len(last.Issues) == 0 {
				clean++
			} else {
				clean = 0
			}
			summary := last.Message
			if len(last.Issues) > 0 {
				summary = fmt.Sprintf("waiting for %d issue(s) to recover: %s", len(last.Issues), last.Summary(4))
			}
			if summary != lastSummary {
				e.log(jobID, "info", "health", summary)
				lastSummary = summary
			}
			if clean >= healthStableChecks {
				e.saveHealth(jobID, last, health.StatusHealthy)
				e.log(jobID, "info", "health", "Health validation passed: "+last.Message)
				return nil
			}
		}

		if time.Now().After(deadline) {
			if last.CheckedAt.IsZero() {
				last = health.Report{Status: health.StatusDegraded, Message: "could not read the cluster state after the upgrade", Issues: []health.Issue{}, PreExisting: []health.Issue{}}
			}
			last.Status = health.StatusDegraded
			if len(last.Issues) > 0 {
				last.Message = fmt.Sprintf("%d problem(s) did not recover within %s", len(last.Issues), timeout)
			}
			e.saveHealth(jobID, last, health.StatusDegraded)
			detail := last.Message
			if s := last.Summary(5); s != "" {
				detail += ": " + s
			}
			if opts.HealthFailOnRegression {
				return fmt.Errorf("post-upgrade health check failed — %s", detail)
			}
			e.log(jobID, "warn", "health", "Cluster upgraded but degraded — "+detail)
			return nil
		}
	}
}

// saveHealth stores the latest report; status overrides the report's own status when set.
func (e *Engine) saveHealth(jobID string, r health.Report, status string) {
	if status != "" {
		r.Status = status
	} else {
		r.Status = "checking"
	}
	b, _ := json.Marshal(r)
	_ = e.store.UpdateJobHealth(jobID, r.Status, string(b))
}
