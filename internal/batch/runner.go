// Package batch drives multi-cluster upgrades. A batch is split into waves; every cluster of
// a wave is upgraded in parallel through a normal upgrade job, and the next wave starts only
// when the current one has finished.
package batch

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/kubetide/kubetide/internal/health"
	"github.com/kubetide/kubetide/internal/inventory"
	"github.com/kubetide/kubetide/internal/jobs"
	"github.com/kubetide/kubetide/internal/notify"
	"github.com/kubetide/kubetide/internal/store"
	"github.com/kubetide/kubetide/internal/upgrade"
)

type Runner struct {
	store  *store.Store
	inv    *inventory.Service
	engine *upgrade.Engine
	mu     sync.Mutex // one tick or API mutation at a time

	// Leader reports whether this replica drives batches (one replica at a time holds the
	// lease). Default: always.
	Leader func() bool

	// Events receives batch notifications.
	Events notify.Sink
}

// setStatus moves the batch to a final or paused state and notifies about it.
func (r *Runner) setStatus(b *store.UpgradeBatch, status, msg string) error {
	if err := r.store.SetBatchStatus(b, status, msg); err != nil {
		return err
	}
	ev := notify.Event{Link: "/batches/" + b.ID, Fields: map[string]string{"Batch": b.Name, "Clusters": fmt.Sprint(len(b.Items))}}
	switch status {
	case store.BatchCompleted:
		ev.Type, ev.Severity, ev.Title, ev.Text = notify.BatchCompleted, notify.SeverityInfo, "Batch upgrade completed: "+b.Name, "Every cluster of the batch was upgraded."
	case store.BatchFailed:
		ev.Type, ev.Severity, ev.Title, ev.Text = notify.BatchFailed, notify.SeverityCritical, "Batch upgrade stopped: "+b.Name, msg
	case store.BatchPaused:
		ev.Type, ev.Severity, ev.Title = notify.BatchWavePaused, notify.SeverityWarning, "Batch waits for approval of the next wave: "+b.Name
		ev.Text = fmt.Sprintf("Wave %d finished. Review it and continue the batch to start the next wave.", b.CurrentWave)
	default:
		return nil
	}
	r.events().Emit(ev)
	return nil
}

// Notify emits an event through the runner's sink.
func (r *Runner) Notify(e notify.Event) { r.events().Emit(e) }

func (r *Runner) events() notify.Sink {
	if r.Events == nil {
		return notify.Nop
	}
	return r.Events
}

func NewRunner(s *store.Store, inv *inventory.Service, e *upgrade.Engine) *Runner {
	return &Runner{store: s, inv: inv, engine: e}
}

func (r *Runner) Run(ctx context.Context) {
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			r.tick(ctx)
		}
	}
}

func (r *Runner) tick(ctx context.Context) {
	if r.Leader != nil && !r.Leader() {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	batches, err := r.store.ListBatchesByStatus(store.BatchRunning)
	if err != nil {
		return
	}
	for i := range batches {
		if err := r.step(ctx, &batches[i]); err != nil {
			log.Printf("batch %s: %v", batches[i].ID, err)
		}
	}
}

// Waves returns the distinct wave numbers of a batch in order.
func Waves(items []store.UpgradeBatchItem) []int {
	seen := map[int]bool{}
	out := []int{}
	for _, it := range items {
		if !seen[it.Wave] {
			seen[it.Wave] = true
			out = append(out, it.Wave)
		}
	}
	sort.Ints(out)
	return out
}

func nextWave(items []store.UpgradeBatchItem, after int) int {
	for _, w := range Waves(items) {
		if w > after {
			return w
		}
	}
	return 0
}

func isFailure(status string) bool {
	return status == store.ItemFailed || status == store.ItemDegraded
}

func (r *Runner) step(ctx context.Context, b *store.UpgradeBatch) error {
	if b.CurrentWave == 0 {
		b.CurrentWave = nextWave(b.Items, 0)
		if err := r.store.SaveBatch(b); err != nil {
			return err
		}
	}

	// refresh running clusters first, so finished ones free their slot
	running := 0
	for i := range b.Items {
		it := &b.Items[i]
		if it.Wave == b.CurrentWave && it.Status == store.ItemRunning {
			r.sync(it)
			if it.Status == store.ItemRunning {
				running++
			}
		}
	}
	// start waiting clusters of the wave in parallel (pre-flight checks take a while), at
	// most MaxParallel running at once
	free := -1
	if b.MaxParallel > 0 {
		free = b.MaxParallel - running
	}
	var wg sync.WaitGroup
	for i := range b.Items {
		it := &b.Items[i]
		if it.Wave != b.CurrentWave || it.Status != store.ItemWaiting || free == 0 {
			continue
		}
		if free > 0 {
			free--
		}
		wg.Add(1)
		go func() { defer wg.Done(); r.start(ctx, b, it) }()
	}
	wg.Wait()

	pending := false
	for i := range b.Items {
		it := &b.Items[i]
		if it.Wave != b.CurrentWave {
			continue
		}
		if it.Status == store.ItemWaiting || it.Status == store.ItemRunning {
			pending = true
		}
	}
	if pending {
		return nil
	}

	waveFailed := 0
	for _, it := range b.Items {
		if it.Wave == b.CurrentWave && isFailure(it.Status) {
			waveFailed++
		}
	}
	next := nextWave(b.Items, b.CurrentWave)

	if waveFailed > 0 && b.StopOnFailure {
		for i := range b.Items {
			it := &b.Items[i]
			if it.Status == store.ItemWaiting {
				it.Status = store.ItemSkipped
				it.Message = fmt.Sprintf("not started: wave %d had failures", b.CurrentWave)
				_ = r.store.SaveBatchItem(it)
			}
		}
		msg := fmt.Sprintf("wave %d: %d cluster(s) failed or degraded", b.CurrentWave, waveFailed)
		if next != 0 {
			msg += " — later waves were not started"
		}
		return r.setStatus(b, store.BatchFailed, msg)
	}

	if next == 0 {
		failed := 0
		for _, it := range b.Items {
			if isFailure(it.Status) {
				failed++
			}
		}
		if failed > 0 {
			return r.setStatus(b, store.BatchFailed, fmt.Sprintf("%d of %d cluster(s) failed or degraded", failed, len(b.Items)))
		}
		return r.setStatus(b, store.BatchCompleted, "")
	}

	b.CurrentWave = next
	if b.WaveApproval == "manual" {
		return r.setStatus(b, store.BatchPaused, "")
	}
	return r.store.SaveBatch(b)
}

// start creates the cluster's upgrade job (with fresh pre-flight checks) and approves it on
// behalf of the batch approver. A failing pre-flight fails the item instead of starting it.
func (r *Runner) start(ctx context.Context, b *store.UpgradeBatch, it *store.UpgradeBatchItem) {
	finish := func(status, msg string) {
		it.Status, it.Message = status, msg
		_ = r.store.SaveBatchItem(it)
	}
	req := &jobs.Request{
		ClusterID:     it.ClusterID,
		Strategy:      b.Strategy,
		TargetVersion: it.TargetVersion,
		Options:       json.RawMessage(b.Options),
		User:          b.CreatedBy,
		BatchID:       b.ID,
	}
	checked, err := jobs.Validate(ctx, r.store, r.inv, req)
	if err != nil {
		finish(store.ItemFailed, err.Error())
		return
	}
	it.CurrentVersion = checked.Info.CurrentVersion
	if checked.Info.CurrentVersion == it.TargetVersion {
		finish(store.ItemCompleted, "already on "+it.TargetVersion)
		return
	}

	job, results, err := jobs.Create(ctx, r.store, r.inv, req)
	if err != nil {
		finish(store.ItemFailed, err.Error())
		return
	}
	it.JobID = job.ID
	now := time.Now()
	job.ApprovedBy = b.ApprovedBy
	job.ApprovedAt = &now
	if !results.Passed {
		var names []string
		for _, c := range results.Checks {
			if c.Status == "fail" {
				names = append(names, c.Name)
			}
		}
		job.Status = store.StatusRejected
		job.ApprovalComment = fmt.Sprintf("batch %q wave %d: not started, pre-flight failed", b.Name, it.Wave)
		_ = r.store.UpdateUpgradeJob(job)
		finish(store.ItemFailed, "pre-flight failed: "+strings.Join(names, ", "))
		return
	}
	job.Status = store.StatusApproved
	job.ApprovalComment = fmt.Sprintf("batch %q · wave %d", b.Name, it.Wave)
	if err := r.store.UpdateUpgradeJob(job); err != nil {
		finish(store.ItemFailed, "could not approve job: "+err.Error())
		return
	}
	_ = r.store.AppendLog(job.ID, "info", "batch", fmt.Sprintf("Started by batch %q (wave %d), approved by %s", b.Name, it.Wave, b.ApprovedBy))
	finish(store.ItemRunning, "")
}

// sync mirrors the job's outcome onto the item.
func (r *Runner) sync(it *store.UpgradeBatchItem) {
	job, err := r.store.GetUpgradeJob(it.JobID)
	if err != nil {
		it.Status, it.Message = store.ItemFailed, "upgrade job disappeared"
		_ = r.store.SaveBatchItem(it)
		return
	}
	switch job.Status {
	case store.StatusCompleted:
		it.Status, it.Message = store.ItemCompleted, ""
		if job.HealthStatus == health.StatusDegraded {
			it.Status = store.ItemDegraded
			var rep health.Report
			_ = json.Unmarshal([]byte(job.HealthReport), &rep)
			it.Message = "upgraded, but " + rep.Message
		}
	case store.StatusFailed, store.StatusRejected, store.StatusRolledBack, store.StatusRollingBack:
		it.Status, it.Message = store.ItemFailed, job.ErrorMessage
		if it.Message == "" {
			it.Message = "upgrade " + job.Status
		}
	default:
		return
	}
	_ = r.store.SaveBatchItem(it)
}

// Cancel stops a batch: running jobs are cancelled, clusters not started are skipped.
func (r *Runner) Cancel(b *store.UpgradeBatch, user string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range b.Items {
		it := &b.Items[i]
		switch it.Status {
		case store.ItemRunning:
			if it.JobID != "" {
				r.engine.CancelJob(it.JobID)
				if job, err := r.store.GetUpgradeJob(it.JobID); err == nil &&
					(job.Status == store.StatusApproved || job.Status == store.StatusInProgress) {
					_ = r.store.FailJob(it.JobID, "batch cancelled by "+user)
				}
			}
			it.Status, it.Message = store.ItemFailed, "cancelled by "+user
		case store.ItemWaiting:
			it.Status, it.Message = store.ItemSkipped, "batch cancelled"
		default:
			continue
		}
		_ = r.store.SaveBatchItem(it)
	}
	return r.store.SetBatchStatus(b, store.BatchCancelled, "cancelled by "+user)
}

// Lock serialises API mutations (approve / continue) with the background loop.
func (r *Runner) Lock()   { r.mu.Lock() }
func (r *Runner) Unlock() { r.mu.Unlock() }
