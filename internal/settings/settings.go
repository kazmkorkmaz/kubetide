// Package settings holds the admin-editable application settings. They live in the database
// so every replica sees the same values; each replica re-reads them when they change.
package settings

import (
	"context"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/kubetide/kubetide/internal/k8s"
	"github.com/kubetide/kubetide/internal/store"
)

const (
	KeyProxy    = "proxy"
	KeyReleases = "releases"
	KeyAudit    = "audit"
)

// Proxy is the application-wide outbound proxy: release checks, notifications and every
// cluster whose proxy mode follows the global setting. Disabled: the process environment
// (HTTPS_PROXY / NO_PROXY) applies.
type Proxy struct {
	Enabled bool `json:"enabled"`
	k8s.ProxyConfig
}

// Release check modes.
const (
	ReleasesScheduled = "scheduled" // check on Interval
	ReleasesManual    = "manual"    // only when an admin presses "check now"
	ReleasesOffline   = "offline"   // air-gapped: never reach out, use ManualVersions
)

type Releases struct {
	Mode     string `json:"mode"`
	Interval string `json:"interval"` // Go duration: 1h, 6h, 24h, 168h
	// APIBase serves the GitHub releases API: https://api.github.com or an internal mirror
	// (Artifactory / Nexus GitHub remote, a caching proxy, …).
	APIBase string `json:"api_base"`
	Token   string `json:"token,omitempty"` // optional, raises GitHub's rate limit
	// ManualVersions per distro (k3s, rke2): the release list in offline mode.
	ManualVersions map[string][]string `json:"manual_versions"`
}

func (r Releases) IntervalDuration() time.Duration {
	d, err := time.ParseDuration(r.Interval)
	if err != nil || d < 15*time.Minute {
		return 24 * time.Hour
	}
	return d
}

type Audit struct {
	RetentionDays int `json:"retention_days"`
}

type All struct {
	Proxy    Proxy    `json:"proxy"`
	Releases Releases `json:"releases"`
	Audit    Audit    `json:"audit"`
}

func Defaults() All {
	return All{
		Releases: Releases{Mode: ReleasesScheduled, Interval: "24h", APIBase: "https://api.github.com", ManualVersions: map[string][]string{}},
		Audit:    Audit{RetentionDays: 365},
	}
}

// Validate checks values an admin submitted.
func (a All) Validate() error {
	switch a.Releases.Mode {
	case ReleasesScheduled, ReleasesManual, ReleasesOffline:
	default:
		return fmt.Errorf("releases.mode must be scheduled, manual or offline")
	}
	if a.Releases.Mode == ReleasesScheduled {
		d, err := time.ParseDuration(a.Releases.Interval)
		if err != nil || d < 15*time.Minute {
			return fmt.Errorf("releases.interval must be a duration of at least 15m (e.g. 1h, 24h)")
		}
	}
	if a.Proxy.Enabled && a.Proxy.URL == "" {
		return fmt.Errorf("proxy.url is required when the proxy is enabled")
	}
	if a.Audit.RetentionDays < 1 || a.Audit.RetentionDays > 3650 {
		return fmt.Errorf("audit.retention_days must be between 1 and 3650")
	}
	return nil
}

type Service struct {
	store *store.Store

	mu      sync.RWMutex
	cur     All
	version time.Time

	listeners []func(All)
}

func New(s *store.Store) *Service {
	svc := &Service{store: s, cur: Defaults()}
	svc.reload(true)
	return svc
}

// OnChange registers fn, called now and after every change.
func (s *Service) OnChange(fn func(All)) {
	s.mu.Lock()
	s.listeners = append(s.listeners, fn)
	cur := s.cur
	s.mu.Unlock()
	fn(cur)
}

func (s *Service) Get() All {
	s.mu.RLock()
	defer s.mu.RUnlock()
	c := s.cur
	c.Releases.ManualVersions = copyVersions(c.Releases.ManualVersions)
	return c
}

func copyVersions(m map[string][]string) map[string][]string {
	out := make(map[string][]string, len(m))
	for k, v := range m {
		out[k] = append([]string(nil), v...)
	}
	return out
}

// Update stores new settings (all replicas pick them up).
func (s *Service) Update(a All, user string) error {
	if err := a.Validate(); err != nil {
		return err
	}
	for k, v := range map[string]interface{}{KeyProxy: a.Proxy, KeyReleases: a.Releases, KeyAudit: a.Audit} {
		if err := s.store.PutSetting(k, v, user); err != nil {
			return err
		}
	}
	s.reload(true)
	return nil
}

// Run re-reads the settings when another replica changed them.
func (s *Service) Run(ctx context.Context) {
	t := time.NewTicker(10 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.reload(false)
		}
	}
}

func (s *Service) reload(force bool) {
	v := s.store.SettingVersion(KeyProxy, KeyReleases, KeyAudit)
	s.mu.RLock()
	same := v.Equal(s.version)
	s.mu.RUnlock()
	if same && !force {
		return
	}
	a := Defaults()
	for k, dst := range map[string]interface{}{KeyProxy: &a.Proxy, KeyReleases: &a.Releases, KeyAudit: &a.Audit} {
		if _, err := s.store.GetSetting(k, dst); err != nil {
			log.Printf("settings: %s: %v", k, err)
		}
	}
	if a.Releases.ManualVersions == nil {
		a.Releases.ManualVersions = map[string][]string{}
	}
	if a.Releases.APIBase == "" {
		a.Releases.APIBase = "https://api.github.com"
	}
	s.mu.Lock()
	s.cur, s.version = a, v
	ls := append([]func(All){}, s.listeners...)
	s.mu.Unlock()
	for _, fn := range ls {
		fn(a)
	}
}

// ApplyProxy installs the global proxy setting into the outbound HTTP clients.
func ApplyProxy(a All) {
	if a.Proxy.Enabled {
		p := a.Proxy.ProxyConfig
		k8s.SetGlobalProxy(&p)
	} else {
		k8s.SetGlobalProxy(nil)
	}
}
