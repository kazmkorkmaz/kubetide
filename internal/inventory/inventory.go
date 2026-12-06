// Package inventory keeps a continuously refreshed view of every cluster, so pages that only
// display state never call the clusters' API servers per request — with hundreds of clusters
// that would not scale.
//
// Two tiers are refreshed on their own schedules:
//   - summary (nodes, versions, readiness, Rancher): cheap, every Interval (default 30 s)
//   - stats (pods, requests, metrics, warning events, failing pods): expensive, every
//     StatsInterval (default 5 min)
//
// Every cluster gets its own spread-out schedule (no thundering herd), unreachable clusters
// back off exponentially, and with several replicas each cluster is refreshed by exactly one.
//
// Reads:
//   - Get / GetMany: last observation — lists, dashboards, suggestions.
//   - Fresh: a consistent live read that also updates the cache — anything that decides or
//     changes something (validating and starting upgrades, batch waves, the upgrade dialog).
package inventory

import (
	"context"
	"log"
	"math/rand"
	"sort"
	"sync"
	"time"

	"github.com/kubetide/kubetide/internal/k8s"
	"github.com/kubetide/kubetide/internal/notify"
	"github.com/kubetide/kubetide/internal/store"
)

// Stats is the expensive tier: everything that needs listing pods.
type Stats struct {
	PodCount         int                 `json:"pod_count"`
	Pods             k8s.PodPhaseCounts  `json:"pods"`
	Resources        k8s.ResourceTotals  `json:"resources"`
	MetricsAvailable bool                `json:"metrics_available"`
	NamespaceCount   int                 `json:"namespace_count"`
	Workloads        *k8s.WorkloadCounts `json:"workloads,omitempty"`
	ProblemPods      []k8s.PodProblem    `json:"problem_pods"` // at most maxProblemPods
	Events           []k8s.EventSummary  `json:"events"`       // newest maxEvents warnings
	WorkloadRisks    []k8s.WorkloadRisk  `json:"workload_risks"`
	RiskCounts       map[string]int      `json:"risk_counts"`
	SUCInstalled     bool                `json:"suc_installed"`
	// Nodes with pressure conditions (memory, disk, PID).
	PressuredNodes []string `json:"pressured_nodes"`
}

const (
	maxProblemPods = 20
	maxEvents      = 5
	statsSuffix    = "#stats"
)

// Entry is what is known about one cluster.
type Entry struct {
	ClusterID  string           `json:"cluster_id"`
	Info       *k8s.ClusterInfo `json:"info,omitempty"` // last successful summary — kept when a later read fails
	ObservedAt time.Time        `json:"observed_at"`    // time of that read
	Err        string           `json:"error,omitempty"`
	ErrAt      time.Time        `json:"error_at"`
	Failures   int              `json:"failures"` // consecutive failed reads
	Took       time.Duration    `json:"took"`
	Refresher  string           `json:"refresher"` // replica that made the last read

	Stats    *Stats    `json:"stats,omitempty"`
	StatsAt  time.Time `json:"stats_at"`
	StatsErr string    `json:"stats_error,omitempty"`
}

// Stale reports whether the shown state can no longer be trusted as current.
func (e Entry) Stale(interval time.Duration) bool {
	return e.Info == nil || e.Err != "" || time.Since(e.ObservedAt) > 3*interval
}

type Config struct {
	Interval      time.Duration // summary refresh
	StatsInterval time.Duration // stats refresh
	Workers       int           // concurrent summary reads (stats use a quarter)
	MaxBackoff    time.Duration // longest wait between attempts on an unreachable cluster
}

func (c *Config) defaults() {
	if c.Interval < 5*time.Second {
		c.Interval = 30 * time.Second
	}
	if c.StatsInterval < c.Interval {
		c.StatsInterval = 5 * time.Minute
	}
	if c.Workers < 1 {
		c.Workers = 32
	}
	if c.MaxBackoff < c.Interval {
		c.MaxBackoff = 5 * time.Minute
	}
}

type slot struct {
	nextSummary, nextStats time.Time
	busy, statsBusy        bool
	failures               int
}

type Service struct {
	store     *store.Store
	k8sMgr    *k8s.Manager
	cache     Cache
	details   Cache // full detail reads for the cluster page (local, short-lived)
	cfg       Config
	replicaID string

	// Owns decides whether this replica refreshes a cluster in the background (sharding and
	// agent tunnels). Default: everything.
	Owns func(c store.Cluster) bool

	// Events receives cluster reachability changes.
	Events notify.Sink

	mu       sync.Mutex
	inflight map[string]*call

	locks sync.Map // cluster ID → *sync.Mutex, serialises read-modify-write of one entry

	schedMu sync.Mutex
	slots   map[string]*slot

	// replaced in tests
	summaryReader func(clusterID string, consistent bool) (*k8s.ClusterInfo, error)
	detailsReader func(clusterID string) (*k8s.ClusterInfo, error)
}

type call struct {
	done  chan struct{}
	entry Entry
}

func New(s *store.Store, m *k8s.Manager, c Cache, cfg Config, replicaID string) *Service {
	cfg.defaults()
	svc := &Service{
		store: s, k8sMgr: m, cache: c, details: NewMemoryCache(), cfg: cfg, replicaID: replicaID,
		Owns:     func(store.Cluster) bool { return true },
		Events:   notify.Nop,
		inflight: map[string]*call{}, slots: map[string]*slot{},
	}
	svc.summaryReader = svc.readSummary
	svc.detailsReader = svc.readDetails
	return svc
}

func (s *Service) Interval() time.Duration { return s.cfg.Interval }
func (s *Service) Config() Config          { return s.cfg }
func (s *Service) SharedCache() bool       { return s.cache.Shared() }

// ── background scheduling ────────────────────────────────────────────────────

func (s *Service) Run(ctx context.Context) {
	summaryQ := make(chan string, 4096)
	statsQ := make(chan string, 4096)
	statsWorkers := s.cfg.Workers / 4
	if statsWorkers < 2 {
		statsWorkers = 2
	}
	for i := 0; i < s.cfg.Workers; i++ {
		go s.worker(ctx, summaryQ, false)
	}
	for i := 0; i < statsWorkers; i++ {
		go s.worker(ctx, statsQ, true)
	}

	var clusters []store.Cluster
	var listedAt time.Time
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		now := time.Now()
		if now.Sub(listedAt) > 10*time.Second {
			if cs, err := s.store.ListClusters(); err == nil {
				clusters, listedAt = cs, now
			}
		}
		s.schedule(now, clusters, summaryQ, statsQ)
	}
}

func jitter(d time.Duration, frac float64) time.Duration {
	return d + time.Duration((rand.Float64()*2-1)*frac*float64(d))
}

func (s *Service) schedule(now time.Time, clusters []store.Cluster, summaryQ, statsQ chan string) {
	s.schedMu.Lock()
	defer s.schedMu.Unlock()
	seen := make(map[string]bool, len(clusters))
	for _, c := range clusters {
		if !s.Owns(c) {
			continue
		}
		seen[c.ID] = true
		sl, ok := s.slots[c.ID]
		if !ok {
			// spread the first reads so a restart does not hit every cluster at once
			first := time.Duration(rand.Int63n(int64(minDur(s.cfg.Interval, 10*time.Second))))
			sl = &slot{nextSummary: now.Add(first), nextStats: now.Add(first + time.Duration(rand.Int63n(int64(30*time.Second))))}
			s.slots[c.ID] = sl
		}
		if !sl.busy && !now.Before(sl.nextSummary) {
			select {
			case summaryQ <- c.ID:
				sl.busy = true
			default: // workers saturated: try again next tick
			}
		}
		if !sl.statsBusy && sl.failures == 0 && !now.Before(sl.nextStats) {
			select {
			case statsQ <- c.ID:
				sl.statsBusy = true
			default:
			}
		}
	}
	for id := range s.slots {
		if !seen[id] {
			delete(s.slots, id) // deleted, or now refreshed by another replica
		}
	}
}

func minDur(a, b time.Duration) time.Duration {
	if a < b {
		return a
	}
	return b
}

func (s *Service) worker(ctx context.Context, q chan string, stats bool) {
	for {
		select {
		case <-ctx.Done():
			return
		case id := <-q:
			if stats {
				s.refreshStats(id)
			} else {
				s.refresh(ctx, id, false)
			}
			s.reschedule(id, stats)
		}
	}
}

// backoff is the wait before the next attempt after n consecutive failures.
func (s *Service) backoff(n int) time.Duration {
	if n < 1 {
		return s.cfg.Interval
	}
	if n > 10 {
		n = 10
	}
	d := s.cfg.Interval << uint(n-1)
	if d > s.cfg.MaxBackoff || d <= 0 {
		d = s.cfg.MaxBackoff
	}
	return d
}

func (s *Service) reschedule(id string, stats bool) {
	e, _ := s.cache.Get(id)
	s.schedMu.Lock()
	defer s.schedMu.Unlock()
	sl, ok := s.slots[id]
	if !ok {
		return
	}
	now := time.Now()
	if stats {
		sl.statsBusy = false
		sl.nextStats = now.Add(jitter(s.cfg.StatsInterval, 0.1))
		return
	}
	sl.busy = false
	if e.Err != "" {
		sl.failures = e.Failures
		sl.nextSummary = now.Add(jitter(s.backoff(e.Failures), 0.2))
		return
	}
	if sl.failures > 0 {
		sl.nextStats = now // back online: refresh stats soon
	}
	sl.failures = 0
	sl.nextSummary = now.Add(jitter(s.cfg.Interval, 0.1))
}

// ── reads ────────────────────────────────────────────────────────────────────

// Get returns the last observation, reading the cluster once if nothing is known yet.
func (s *Service) Get(ctx context.Context, clusterID string) Entry {
	return s.GetMany(ctx, []string{clusterID})[clusterID]
}

// GetMany returns observations for many clusters with one cache round trip; clusters never
// observed are read once (bounded concurrency).
func (s *Service) GetMany(ctx context.Context, ids []string) map[string]Entry {
	out := s.load(ids)
	var missing []string
	for _, id := range ids {
		if e, ok := out[id]; !ok || (e.Info == nil && e.Err == "") {
			missing = append(missing, id)
		}
	}
	if len(missing) > 0 {
		var mu sync.Mutex
		var wg sync.WaitGroup
		sem := make(chan struct{}, 16)
		for _, id := range missing {
			wg.Add(1)
			sem <- struct{}{}
			go func(id string) {
				defer wg.Done()
				defer func() { <-sem }()
				e := s.refresh(ctx, id, false)
				mu.Lock()
				if prev, ok := out[id]; ok {
					e.Stats, e.StatsAt, e.StatsErr = prev.Stats, prev.StatsAt, prev.StatsErr
				}
				out[id] = e
				mu.Unlock()
			}(id)
		}
		wg.Wait()
	}
	return out
}

// load reads summary and stats entries and merges them.
func (s *Service) load(ids []string) map[string]Entry {
	keys := make([]string, 0, len(ids)*2)
	for _, id := range ids {
		keys = append(keys, id, id+statsSuffix)
	}
	raw := s.cache.GetMany(keys)
	out := make(map[string]Entry, len(ids))
	for _, id := range ids {
		e, ok := raw[id]
		st, sok := raw[id+statsSuffix]
		if !ok && !sok {
			continue
		}
		e.ClusterID = id
		if sok {
			e.Stats, e.StatsAt, e.StatsErr = st.Stats, st.StatsAt, st.StatsErr
		}
		out[id] = e
	}
	return out
}

// Fresh performs a consistent live read (never from any cache) and updates the inventory.
// Use it before any decision.
func (s *Service) Fresh(ctx context.Context, clusterID string) (*k8s.ClusterInfo, error) {
	e := s.refresh(ctx, clusterID, true)
	if e.Err != "" {
		return nil, &ReadError{Msg: e.Err}
	}
	return e.Info, nil
}

// Client returns the API client of a registered cluster.
func (s *Service) Client(clusterID string) (*k8s.ClusterClient, error) {
	return s.k8sMgr.GetClient(clusterID)
}

// Forget drops a cluster (deleted or re-pointed at another API server).
func (s *Service) Forget(clusterID string) {
	s.cache.Delete(clusterID)
	s.cache.Delete(clusterID + statsSuffix)
	s.details.Delete(clusterID)
}

// Details returns the full cluster view for the cluster page, re-reading when the cached
// copy is older than maxAge (0 = always). Several open pages share one read.
func (s *Service) Details(ctx context.Context, clusterID string, maxAge time.Duration) (Entry, error) {
	if e, ok := s.details.Get(clusterID); ok && e.Err == "" && maxAge > 0 && time.Since(e.ObservedAt) < maxAge {
		return e, nil
	}
	e := s.do(ctx, "details/"+clusterID, func() Entry {
		start := time.Now()
		info, err := s.detailsReader(clusterID)
		e := Entry{ClusterID: clusterID, Info: info, ObservedAt: time.Now(), Took: time.Since(start), Refresher: s.replicaID}
		if err != nil {
			e.Err, e.ErrAt = err.Error(), time.Now()
			return e
		}
		s.details.Set(e)
		s.cache.Set(Entry{ClusterID: clusterID + statsSuffix, Stats: statsOf(info), StatsAt: e.ObservedAt})
		return e
	})
	if e.Err != "" {
		return e, &ReadError{Msg: e.Err}
	}
	return e, nil
}

type ReadError struct{ Msg string }

func (e *ReadError) Error() string { return e.Msg }

func (s *Service) lock(id string) func() {
	m, _ := s.locks.LoadOrStore(id, &sync.Mutex{})
	mu := m.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

// refresh reads the summary tier and merges it into the entry. consistent=true bypasses the
// API server's watch cache. Concurrent calls of the same kind share one read.
func (s *Service) refresh(ctx context.Context, clusterID string, consistent bool) Entry {
	key := "summary/" + clusterID
	if consistent {
		key = "fresh/" + clusterID
	}
	return s.do(ctx, key, func() Entry {
		start := time.Now()
		info, err := s.summaryReader(clusterID, consistent)
		took := time.Since(start)

		unlock := s.lock(clusterID)
		defer unlock()
		e, _ := s.cache.Get(clusterID)
		prevFailures := e.Failures
		e.ClusterID, e.Took, e.Refresher = clusterID, took, s.replicaID
		if err != nil {
			e.Err, e.ErrAt = err.Error(), time.Now()
			e.Failures++
		} else {
			e.Info, e.ObservedAt, e.Err, e.Failures = info, time.Now(), "", 0
		}
		s.cache.Set(e)
		s.reachability(clusterID, prevFailures, e)
		if err == nil {
			s.syncDistro(clusterID, info)
		}
		return e
	})
}

func (s *Service) refreshStats(clusterID string) {
	s.do(context.Background(), "stats/"+clusterID, func() Entry {
		info, err := s.detailsReader(clusterID)
		st := Entry{ClusterID: clusterID + statsSuffix, StatsAt: time.Now()}
		if err != nil {
			prev, _ := s.cache.Get(clusterID + statsSuffix)
			st.Stats, st.StatsAt, st.StatsErr = prev.Stats, prev.StatsAt, err.Error()
		} else {
			st.Stats = statsOf(info)
		}
		s.cache.Set(st)
		return st
	})
}

func statsOf(info *k8s.ClusterInfo) *Stats {
	st := &Stats{
		PodCount: info.PodCount, Pods: info.Pods, Resources: info.Resources,
		MetricsAvailable: info.MetricsAvailable, NamespaceCount: info.NamespaceCount, Workloads: info.Workloads,
		ProblemPods: info.ProblemPods, Events: info.Events,
		WorkloadRisks: info.WorkloadRisks, RiskCounts: info.RiskCounts, SUCInstalled: info.SUCInstalled,
		PressuredNodes: []string{},
	}
	for _, n := range info.Nodes {
		if n.MemoryPressure || n.DiskPressure || n.PIDPressure {
			st.PressuredNodes = append(st.PressuredNodes, n.Name)
		}
	}
	if st.WorkloadRisks == nil {
		st.WorkloadRisks = []k8s.WorkloadRisk{}
	}
	if len(st.ProblemPods) > maxProblemPods {
		st.ProblemPods = st.ProblemPods[:maxProblemPods]
	}
	if st.ProblemPods == nil {
		st.ProblemPods = []k8s.PodProblem{}
	}
	if len(st.Events) > maxEvents {
		ev := append([]k8s.EventSummary(nil), st.Events...)
		sort.Slice(ev, func(i, j int) bool { return ev[i].LastSeen.After(ev[j].LastSeen) })
		st.Events = ev[:maxEvents]
	}
	if st.Events == nil {
		st.Events = []k8s.EventSummary{}
	}
	return st
}

// do runs fn once per key at a time; concurrent callers with the same key share its result.
func (s *Service) do(ctx context.Context, key string, fn func() Entry) Entry {
	s.mu.Lock()
	if c, ok := s.inflight[key]; ok {
		s.mu.Unlock()
		select {
		case <-c.done:
			return c.entry
		case <-ctx.Done():
			return Entry{Err: ctx.Err().Error(), ErrAt: time.Now()}
		}
	}
	c := &call{done: make(chan struct{})}
	s.inflight[key] = c
	s.mu.Unlock()

	// not tied to the caller's context: a waiter that gives up must not cancel the read for others
	c.entry = fn()

	s.mu.Lock()
	delete(s.inflight, key)
	s.mu.Unlock()
	close(c.done)
	return c.entry
}

// ── cluster reads ────────────────────────────────────────────────────────────

const (
	summaryTimeout = 10 * time.Second
	detailsTimeout = 20 * time.Second
)

func (s *Service) readSummary(clusterID string, consistent bool) (*k8s.ClusterInfo, error) {
	client, err := s.k8sMgr.GetClient(clusterID)
	if err != nil {
		return nil, &ReadError{Msg: "no client registered"}
	}
	ctx, cancel := context.WithTimeout(context.Background(), summaryTimeout)
	defer cancel()
	if consistent {
		return k8s.GetClusterInfo(ctx, client)
	}
	return k8s.GetClusterSummary(ctx, client)
}

func (s *Service) readDetails(clusterID string) (*k8s.ClusterInfo, error) {
	client, err := s.k8sMgr.GetClient(clusterID)
	if err != nil {
		return nil, &ReadError{Msg: "no client registered"}
	}
	ctx, cancel := context.WithTimeout(context.Background(), detailsTimeout)
	defer cancel()
	return k8s.GetClusterDetails(ctx, client)
}

// unreachableAfter consecutive failed reads mark a cluster unreachable (one slow answer is
// not worth a notification).
const unreachableAfter = 3

// reachability notifies when a cluster becomes unreachable or answers again. The entry is
// updated under the cluster's lock, so each transition is seen once.
func (s *Service) reachability(clusterID string, prevFailures int, e Entry) {
	var ev notify.Event
	switch {
	case prevFailures < unreachableAfter && e.Failures == unreachableAfter:
		ev = notify.Event{Type: notify.ClusterUnreachable, Severity: notify.SeverityCritical, Text: e.Err}
	case prevFailures >= unreachableAfter && e.Failures == 0:
		ev = notify.Event{Type: notify.ClusterRecovered, Severity: notify.SeverityInfo, Text: "The cluster answers again."}
	default:
		return
	}
	name := clusterID
	if s.store != nil {
		if c, err := s.store.GetCluster(clusterID); err == nil {
			name = c.Name
		}
	}
	ev.Cluster, ev.Link = name, "/clusters/"+clusterID
	if ev.Type == notify.ClusterUnreachable {
		ev.Title = name + " is unreachable"
	} else {
		ev.Title = name + " is reachable again"
	}
	s.Events.Emit(ev)
}

// syncDistro keeps the stored distro in step with what the nodes report.
func (s *Service) syncDistro(clusterID string, info *k8s.ClusterInfo) {
	detected := k8s.DetectDistro(info.CurrentVersion)
	if detected == k8s.DistroUnknown || s.store == nil {
		return
	}
	if c, err := s.store.GetCluster(clusterID); err == nil && c.Distro != detected {
		c.Distro = detected
		if err := s.store.UpdateCluster(c); err != nil {
			log.Printf("inventory: update distro of %s: %v", c.Name, err)
		}
	}
}
