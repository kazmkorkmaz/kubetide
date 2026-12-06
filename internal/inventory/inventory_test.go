package inventory

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kubetide/kubetide/internal/k8s"
	"github.com/kubetide/kubetide/internal/store"
)

func newTestService(delay time.Duration, calls *int32, consistentCalls *int32) *Service {
	s := New(nil, nil, NewMemoryCache(), Config{Interval: 30 * time.Second}, "r1")
	s.summaryReader = func(id string, consistent bool) (*k8s.ClusterInfo, error) {
		n := atomic.AddInt32(calls, 1)
		if consistent && consistentCalls != nil {
			atomic.AddInt32(consistentCalls, 1)
		}
		time.Sleep(delay)
		return &k8s.ClusterInfo{CurrentVersion: "v1.30.1+k3s1", ReadyCount: int(n)}, nil
	}
	return s
}

func TestGetUsesCacheFreshReadsConsistently(t *testing.T) {
	var calls, consistent int32
	s := newTestService(0, &calls, &consistent)
	ctx := context.Background()

	s.Get(ctx, "a") // nothing cached yet → one read
	s.Get(ctx, "a")
	s.GetMany(ctx, []string{"a"})
	if calls != 1 {
		t.Fatalf("Get should read once and then serve the cache, got %d reads", calls)
	}
	info, err := s.Fresh(ctx, "a")
	if err != nil || calls != 2 || consistent != 1 || info.ReadyCount != 2 {
		t.Fatalf("Fresh must always do a consistent live read: calls=%d consistent=%d err=%v", calls, consistent, err)
	}
	if e := s.Get(ctx, "a"); e.Info.ReadyCount != 2 {
		t.Fatalf("Fresh must update the cache, cached ready count %d", e.Info.ReadyCount)
	}
}

func TestConcurrentReadsAreCoalesced(t *testing.T) {
	var calls int32
	s := newTestService(100*time.Millisecond, &calls, nil)
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); _, _ = s.Fresh(context.Background(), "a") }()
	}
	wg.Wait()
	if calls != 1 {
		t.Fatalf("20 concurrent Fresh calls should share one read, got %d", calls)
	}
}

func TestFailureKeepsLastGoodStateAndBacksOff(t *testing.T) {
	s := New(nil, nil, NewMemoryCache(), Config{Interval: 10 * time.Second, MaxBackoff: time.Minute}, "r1")
	fail := false
	s.summaryReader = func(id string, consistent bool) (*k8s.ClusterInfo, error) {
		if fail {
			return nil, errors.New("connection refused")
		}
		return &k8s.ClusterInfo{CurrentVersion: "v1.30.1+k3s1"}, nil
	}
	ctx := context.Background()
	s.Get(ctx, "a")
	fail = true
	if _, err := s.Fresh(ctx, "a"); err == nil || err.Error() != "connection refused" {
		t.Fatalf("expected the read error, got %v", err)
	}
	e := s.Get(ctx, "a")
	if e.Info == nil || e.Info.CurrentVersion != "v1.30.1+k3s1" || e.Failures != 1 || !e.Stale(s.Interval()) {
		t.Fatalf("last good state must be kept and marked stale: %+v", e)
	}
	if s.backoff(1) != 10*time.Second || s.backoff(3) != 40*time.Second || s.backoff(9) != time.Minute {
		t.Fatalf("unexpected backoff: %v %v %v", s.backoff(1), s.backoff(3), s.backoff(9))
	}
	s.Forget("a")
	if _, ok := s.cache.Get("a"); ok {
		t.Fatal("Forget should drop the entry")
	}
}

func TestScheduleSpreadsAndRespectsOwnership(t *testing.T) {
	s := New(nil, nil, NewMemoryCache(), Config{Interval: 30 * time.Second}, "r1")
	s.Owns = func(c store.Cluster) bool { return c.ID != "theirs" }
	clusters := []store.Cluster{{ID: "a"}, {ID: "b"}, {ID: "theirs"}}
	q, sq := make(chan string, 10), make(chan string, 10)
	now := time.Now()
	s.schedule(now, clusters, q, sq)
	if _, ok := s.slots["theirs"]; ok {
		t.Fatal("clusters owned by another replica must not be scheduled")
	}
	// first reads are spread over at most 10 s
	s.schedule(now.Add(11*time.Second), clusters, q, sq)
	if len(q) != 2 {
		t.Fatalf("both owned clusters should be due within 10 s, queued %d", len(q))
	}
	// a busy cluster is not queued twice
	s.schedule(now.Add(12*time.Second), clusters, q, sq)
	if len(q) != 2 {
		t.Fatalf("busy clusters must not be re-queued, queued %d", len(q))
	}
}

func TestStatsTierIsMerged(t *testing.T) {
	var calls int32
	s := newTestService(0, &calls, nil)
	s.detailsReader = func(id string) (*k8s.ClusterInfo, error) {
		return &k8s.ClusterInfo{PodCount: 42}, nil
	}
	s.refreshStats("a")
	e := s.Get(context.Background(), "a")
	if e.Stats == nil || e.Stats.PodCount != 42 || e.Info == nil {
		t.Fatalf("stats and summary should be merged: %+v", e)
	}
}
