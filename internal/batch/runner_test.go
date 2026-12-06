package batch

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/google/uuid"
	"github.com/kubetide/kubetide/internal/health"
	"github.com/kubetide/kubetide/internal/store"
)

// These tests drive the wave state machine with items whose jobs already exist, so no
// cluster is needed: step() only syncs running items and decides what happens next.

func newStore(t *testing.T) *store.Store {
	t.Helper()
	s, err := store.New(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

type itemSpec struct {
	wave      int
	jobStatus string // "" = not started (item waiting)
	health    string
}

func makeBatch(t *testing.T, s *store.Store, approval string, stop bool, specs ...itemSpec) *store.UpgradeBatch {
	t.Helper()
	b := &store.UpgradeBatch{ID: uuid.NewString(), Name: "t", Status: store.BatchRunning, StopOnFailure: stop, WaveApproval: approval}
	for i, sp := range specs {
		c := &store.Cluster{ID: uuid.NewString(), Name: uuid.NewString(), APIEndpoint: "https://x"}
		if err := s.CreateCluster(c); err != nil {
			t.Fatal(err)
		}
		it := store.UpgradeBatchItem{ID: uuid.NewString(), BatchID: b.ID, ClusterID: c.ID, Wave: sp.wave, Position: i, Status: store.ItemWaiting, TargetVersion: "v1.30.1+k3s1"}
		if sp.jobStatus != "" {
			j := &store.UpgradeJob{ID: uuid.NewString(), ClusterID: c.ID, Strategy: "rolling", TargetVersion: "v1.30.1+k3s1", Status: sp.jobStatus, HealthStatus: sp.health, BatchID: b.ID}
			if sp.health == health.StatusDegraded {
				j.HealthReport = `{"message":"2 problem(s) did not recover"}`
			}
			if err := s.CreateUpgradeJob(j); err != nil {
				t.Fatal(err)
			}
			it.JobID, it.Status = j.ID, store.ItemRunning
		}
		b.Items = append(b.Items, it)
	}
	if err := s.CreateBatch(b); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetBatch(b.ID)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func step(t *testing.T, s *store.Store, b *store.UpgradeBatch) *store.UpgradeBatch {
	t.Helper()
	r := NewRunner(s, nil, nil)
	if err := r.step(context.Background(), b); err != nil {
		t.Fatal(err)
	}
	got, _ := s.GetBatch(b.ID)
	return got
}

func TestManualApprovalPausesBeforeNextWave(t *testing.T) {
	s := newStore(t)
	b := makeBatch(t, s, "manual", true,
		itemSpec{wave: 1, jobStatus: store.StatusCompleted, health: health.StatusHealthy},
		itemSpec{wave: 3})
	b = step(t, s, b)
	if b.Status != store.BatchPaused || b.CurrentWave != 3 {
		t.Fatalf("want paused at wave 3, got %s wave %d", b.Status, b.CurrentWave)
	}
	if b.Items[0].Status != store.ItemCompleted || b.Items[1].Status != store.ItemWaiting {
		t.Fatalf("items: %s %s", b.Items[0].Status, b.Items[1].Status)
	}
}

func TestWaveStillRunningDoesNotAdvance(t *testing.T) {
	s := newStore(t)
	b := makeBatch(t, s, "auto", true,
		itemSpec{wave: 1, jobStatus: store.StatusCompleted, health: health.StatusHealthy},
		itemSpec{wave: 1, jobStatus: store.StatusInProgress},
		itemSpec{wave: 2})
	b = step(t, s, b)
	if b.Status != store.BatchRunning || b.CurrentWave != 1 {
		t.Fatalf("want running wave 1, got %s wave %d", b.Status, b.CurrentWave)
	}
}

func TestStopOnFailureSkipsLaterWaves(t *testing.T) {
	s := newStore(t)
	b := makeBatch(t, s, "auto", true,
		itemSpec{wave: 1, jobStatus: store.StatusFailed},
		itemSpec{wave: 1, jobStatus: store.StatusCompleted, health: health.StatusHealthy},
		itemSpec{wave: 2})
	b = step(t, s, b)
	if b.Status != store.BatchFailed {
		t.Fatalf("want failed, got %s", b.Status)
	}
	if b.Items[2].Status != store.ItemSkipped {
		t.Fatalf("wave 2 item should be skipped, got %s", b.Items[2].Status)
	}
}

func TestDegradedCountsAsFailure(t *testing.T) {
	s := newStore(t)
	b := makeBatch(t, s, "auto", true,
		itemSpec{wave: 1, jobStatus: store.StatusCompleted, health: health.StatusDegraded},
		itemSpec{wave: 2})
	b = step(t, s, b)
	if b.Items[0].Status != store.ItemDegraded || b.Status != store.BatchFailed {
		t.Fatalf("want degraded item + failed batch, got %s / %s", b.Items[0].Status, b.Status)
	}
}

func TestContinuePastFailureThenComplete(t *testing.T) {
	s := newStore(t)
	b := makeBatch(t, s, "auto", false,
		itemSpec{wave: 1, jobStatus: store.StatusFailed},
		itemSpec{wave: 1, jobStatus: store.StatusCompleted, health: health.StatusHealthy})
	b = step(t, s, b)
	if b.Status != store.BatchFailed || b.ErrorMessage == "" {
		t.Fatalf("last wave with a failure should end failed with a summary, got %s %q", b.Status, b.ErrorMessage)
	}

	s2 := newStore(t)
	b2 := makeBatch(t, s2, "auto", true,
		itemSpec{wave: 1, jobStatus: store.StatusCompleted, health: health.StatusHealthy})
	b2 = step(t, s2, b2)
	if b2.Status != store.BatchCompleted || b2.CompletedAt == nil {
		t.Fatalf("want completed, got %s", b2.Status)
	}
}

func TestMaxParallelHoldsBackWaitingClusters(t *testing.T) {
	s := newStore(t)
	b := makeBatch(t, s, "auto", true,
		itemSpec{wave: 1, jobStatus: store.StatusInProgress},
		itemSpec{wave: 1}, // waiting: must not start while the one slot is taken
	)
	b.MaxParallel = 1
	// starting an item would need the inventory (nil here) — so this also proves nothing started
	got := step(t, s, b)
	if got.Items[1].Status != store.ItemWaiting || got.Status != store.BatchRunning {
		t.Fatalf("second cluster must wait for a free slot: %s / %s", got.Items[1].Status, got.Status)
	}
}
