package store

import (
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func newTestStore(t *testing.T) *Store {
	t.Helper()
	s, err := New(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestClaimJobOnlyOnce(t *testing.T) {
	s := newTestStore(t)
	c := &Cluster{ID: "c", Name: "c", APIEndpoint: "https://x"}
	_ = s.CreateCluster(c)
	j := &UpgradeJob{ID: "j", ClusterID: "c", Strategy: "rolling", TargetVersion: "v1", Status: StatusApproved}
	if err := s.CreateUpgradeJob(j); err != nil {
		t.Fatal(err)
	}
	var wins int32
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if s.ClaimJob("j", string(rune('a'+i))) {
				atomic.AddInt32(&wins, 1)
			}
		}(i)
	}
	wg.Wait()
	if wins != 1 {
		t.Fatalf("exactly one replica must claim the job, %d did", wins)
	}
	got, _ := s.GetUpgradeJob("j")
	if got.Status != StatusInProgress || got.RunnerID == "" || got.HeartbeatAt == nil {
		t.Fatalf("claimed job: %+v", got)
	}

	// another replica cancels it: the runner sees it on its next heartbeat
	_ = s.UpdateJobStatus("j", StatusFailed)
	if st, _ := s.HeartbeatJob("j", got.RunnerID); st != StatusFailed {
		t.Fatalf("heartbeat should report the new status, got %s", st)
	}
}

func TestOrphanedJobsAreFailed(t *testing.T) {
	s := newTestStore(t)
	_ = s.CreateCluster(&Cluster{ID: "c", Name: "c", APIEndpoint: "https://x"})
	old := time.Now().Add(-10 * time.Minute)
	recent := time.Now()
	for _, j := range []UpgradeJob{
		{ID: "dead", RunnerID: "r2", HeartbeatAt: &old},     // its replica died
		{ID: "alive", RunnerID: "r2", HeartbeatAt: &recent}, // running elsewhere
		{ID: "mine", RunnerID: "r1", HeartbeatAt: &recent},  // ours, from before our restart
	} {
		j.ClusterID, j.Strategy, j.TargetVersion, j.Status = "c", "rolling", "v1", StatusInProgress
		if err := s.CreateUpgradeJob(&j); err != nil {
			t.Fatal(err)
		}
	}
	failed, _ := s.FailOrphanedJobs("", time.Now().Add(-2*time.Minute))
	if len(failed) != 1 || failed[0].ID != "dead" {
		t.Fatalf("periodic recovery must only fail jobs with an expired heartbeat: %+v", failed)
	}
	failed, _ = s.FailOrphanedJobs("r1", time.Now().Add(-2*time.Minute))
	if len(failed) != 1 || failed[0].ID != "mine" {
		t.Fatalf("startup recovery must fail this replica's own jobs: %+v", failed)
	}
	if j, _ := s.GetUpgradeJob("alive"); j.Status != StatusInProgress {
		t.Fatal("a job alive on another replica must not be touched")
	}
}

func TestLease(t *testing.T) {
	s := newTestStore(t)
	if !s.TryLease("l", "a", 50*time.Millisecond) {
		t.Fatal("free lease must be granted")
	}
	if s.TryLease("l", "b", time.Second) {
		t.Fatal("held lease must not be granted to another holder")
	}
	if !s.TryLease("l", "a", 50*time.Millisecond) {
		t.Fatal("holder must be able to renew")
	}
	time.Sleep(80 * time.Millisecond)
	if !s.TryLease("l", "b", time.Second) {
		t.Fatal("expired lease must move to another holder")
	}
}

func TestCopyFromSkipsOrphans(t *testing.T) {
	src := newTestStore(t)
	_ = src.CreateCluster(&Cluster{ID: "c", Name: "c", APIEndpoint: "https://x"})
	for _, j := range []UpgradeJob{{ID: "ok", ClusterID: "c"}, {ID: "orphan", ClusterID: "deleted"}} {
		j.Strategy, j.TargetVersion, j.Status = "rolling", "v1", StatusCompleted
		if err := src.CreateUpgradeJob(&j); err != nil {
			t.Fatal(err)
		}
	}
	_ = src.AppendLog("ok", "info", "engine", "kept")
	_ = src.AppendLog("orphan", "info", "engine", "dropped")

	dst := newTestStore(t)
	counts, err := dst.CopyFrom(src)
	if err != nil {
		t.Fatal(err)
	}
	if counts["clusters"] != 1 || counts["jobs"] != 1 || counts["logs"] != 1 || counts["skipped_orphans"] != 1 {
		t.Fatalf("unexpected counts %v", counts)
	}
	if dst.Empty() {
		t.Fatal("destination should have the cluster")
	}
}
