// Package releases keeps the k3s / RKE2 release lists up to date without reaching the
// internet on every request: one replica checks on the configured schedule (or when an admin
// asks), stores the result in the database, and every replica serves it from memory.
// Offline (air-gapped) installations use an admin-maintained list instead.
package releases

import (
	"context"
	"log"
	"sync"
	"time"

	"github.com/kubetide/kubetide/internal/k8s"
	"github.com/kubetide/kubetide/internal/settings"
	"github.com/kubetide/kubetide/internal/store"
)

const keyStatus = "releases.status"

// DistroStatus is the outcome of the last check for one distro.
type DistroStatus struct {
	Versions  []string  `json:"versions"`
	FetchedAt time.Time `json:"fetched_at"` // last successful fetch
	Error     string    `json:"error,omitempty"`
	ErrorAt   time.Time `json:"error_at,omitempty"`
}

type Status struct {
	Distros   map[string]*DistroStatus `json:"distros"`
	LastCheck time.Time                `json:"last_check"`
	CheckedBy string                   `json:"checked_by"`
}

// Summary is what the settings page shows.
type Summary struct {
	Mode      string                   `json:"mode"`
	Interval  string                   `json:"interval"`
	LastCheck time.Time                `json:"last_check"`
	NextCheck *time.Time               `json:"next_check,omitempty"`
	CheckedBy string                   `json:"checked_by"`
	Distros   map[string]DistroSummary `json:"distros"`
}

type DistroSummary struct {
	Source    string    `json:"source"` // github, manual, fallback
	Count     int       `json:"count"`
	Latest    string    `json:"latest"`
	Stable    string    `json:"stable"`
	FetchedAt time.Time `json:"fetched_at"`
	Error     string    `json:"error,omitempty"`
	ErrorAt   time.Time `json:"error_at,omitempty"`
}

// The distros whose releases are checked (SUC-upgradable ones).
var checked = []string{k8s.DistroK3s, k8s.DistroRKE2}

type Service struct {
	store    *store.Store
	settings *settings.Service
	leader   func() bool

	mu      sync.Mutex
	status  Status
	applied time.Time
}

func New(s *store.Store, set *settings.Service, leader func() bool) *Service {
	svc := &Service{store: s, settings: set, leader: leader}
	svc.load()
	return svc
}

func (s *Service) load() {
	var st Status
	if ok, _ := s.store.GetSetting(keyStatus, &st); ok {
		s.mu.Lock()
		s.status = st
		s.mu.Unlock()
	}
	s.apply()
}

// apply installs the release lists for the current mode into the in-memory cache.
func (s *Service) apply() {
	cfg := s.settings.Get().Releases
	s.mu.Lock()
	defer s.mu.Unlock()
	if cfg.Mode == settings.ReleasesOffline {
		for d, vs := range cfg.ManualVersions {
			if len(vs) > 0 {
				k8s.SetReleases(d, vs, time.Time{}, "manual")
			}
		}
		return
	}
	for d, ds := range s.status.Distros {
		if ds != nil && len(ds.Versions) > 0 {
			k8s.SetReleases(d, ds.Versions, ds.FetchedAt, "github")
		}
	}
}

// Run refreshes from the database (other replicas' checks) and, on the leader, checks on
// schedule.
func (s *Service) Run(ctx context.Context) {
	s.settings.OnChange(func(settings.All) { s.apply() })
	s.tick(ctx)
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.tick(ctx)
		}
	}
}

func (s *Service) tick(ctx context.Context) {
	if v := s.store.SettingVersion(keyStatus); v.After(s.applied) {
		s.applied = v
		s.load()
	}
	cfg := s.settings.Get().Releases
	if cfg.Mode != settings.ReleasesScheduled || !s.leader() {
		return
	}
	s.mu.Lock()
	last := s.status.LastCheck
	s.mu.Unlock()
	if time.Since(last) >= cfg.IntervalDuration() {
		s.Check(ctx, "schedule")
	}
}

// Check fetches the release lists now. In offline mode it does nothing.
func (s *Service) Check(ctx context.Context, by string) Summary {
	cfg := s.settings.Get().Releases
	if cfg.Mode == settings.ReleasesOffline {
		return s.Summary()
	}
	src := k8s.ReleaseSource{APIBase: cfg.APIBase, Token: cfg.Token, Client: k8s.HTTPClient(30 * time.Second)}

	s.mu.Lock()
	st := s.status
	if st.Distros == nil {
		st.Distros = map[string]*DistroStatus{}
	}
	s.mu.Unlock()

	for _, d := range checked {
		cctx, cancel := context.WithTimeout(ctx, 60*time.Second)
		vs, err := k8s.FetchReleases(cctx, src, d)
		cancel()
		prev := st.Distros[d]
		if prev == nil {
			prev = &DistroStatus{}
		}
		next := *prev
		if err != nil {
			next.Error, next.ErrorAt = err.Error(), time.Now()
			log.Printf("releases: %s check failed: %v", d, err)
		} else {
			next.Versions, next.FetchedAt, next.Error, next.ErrorAt = vs, time.Now(), "", time.Time{}
		}
		st.Distros[d] = &next
	}
	st.LastCheck, st.CheckedBy = time.Now(), by
	if err := s.store.PutSetting(keyStatus, st, by); err != nil {
		log.Printf("releases: save: %v", err)
	}
	s.mu.Lock()
	s.status = st
	s.mu.Unlock()
	s.apply()
	return s.Summary()
}

func (s *Service) Summary() Summary {
	cfg := s.settings.Get().Releases
	s.mu.Lock()
	st := s.status
	s.mu.Unlock()
	out := Summary{Mode: cfg.Mode, Interval: cfg.Interval, LastCheck: st.LastCheck, CheckedBy: st.CheckedBy, Distros: map[string]DistroSummary{}}
	if cfg.Mode == settings.ReleasesScheduled {
		n := st.LastCheck.Add(cfg.IntervalDuration())
		if st.LastCheck.IsZero() {
			n = time.Now()
		}
		out.NextCheck = &n
	}
	for _, d := range checked {
		vi := k8s.GetVersionInfo(d)
		vs, _ := k8s.GetAvailableVersions(context.Background(), d)
		ds := DistroSummary{Source: vi.Source, Count: len(vs), Latest: vi.Latest, Stable: vi.Stable, FetchedAt: vi.FetchedAt}
		if x := st.Distros[d]; x != nil {
			ds.Error, ds.ErrorAt = x.Error, x.ErrorAt
		}
		out.Distros[d] = ds
	}
	return out
}
