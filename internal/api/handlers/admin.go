package handlers

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/kubetide/kubetide/internal/auth"
	"github.com/kubetide/kubetide/internal/intel"
	"github.com/kubetide/kubetide/internal/inventory"
	"github.com/kubetide/kubetide/internal/notify"
	"github.com/kubetide/kubetide/internal/releases"
	"github.com/kubetide/kubetide/internal/settings"
	"github.com/kubetide/kubetide/internal/store"
)

// ── settings ─────────────────────────────────────────────────────────────────

type SettingsHandler struct {
	settings *settings.Service
	releases *releases.Service
}

func NewSettingsHandler(s *settings.Service, r *releases.Service) *SettingsHandler {
	return &SettingsHandler{settings: s, releases: r}
}

const masked = "********"

// Get returns the settings with secrets masked.
func (h *SettingsHandler) Get(w http.ResponseWriter, _ *http.Request) {
	a := h.settings.Get()
	if a.Proxy.Password != "" {
		a.Proxy.Password = masked
	}
	if a.Releases.Token != "" {
		a.Releases.Token = masked
	}
	jsonOK(w, a)
}

// Put replaces the settings; masked secrets keep their stored value.
func (h *SettingsHandler) Put(w http.ResponseWriter, r *http.Request) {
	var a settings.All
	if err := json.NewDecoder(r.Body).Decode(&a); err != nil {
		jsonError(w, "invalid request", http.StatusBadRequest)
		return
	}
	cur := h.settings.Get()
	if a.Proxy.Password == masked {
		a.Proxy.Password = cur.Proxy.Password
	}
	if a.Releases.Token == masked {
		a.Releases.Token = cur.Releases.Token
	}
	for d, vs := range a.Releases.ManualVersions {
		clean := []string{}
		for _, v := range vs {
			if v = strings.TrimSpace(v); v != "" {
				clean = append(clean, v)
			}
		}
		a.Releases.ManualVersions[d] = clean
	}
	if err := h.settings.Update(a, auth.GetUsername(r)); err != nil {
		jsonError(w, err.Error(), http.StatusBadRequest)
		return
	}
	h.Get(w, r)
}

func (h *SettingsHandler) Releases(w http.ResponseWriter, _ *http.Request) {
	jsonOK(w, h.releases.Summary())
}

// CheckReleases fetches the release lists now.
func (h *SettingsHandler) CheckReleases(w http.ResponseWriter, r *http.Request) {
	if h.settings.Get().Releases.Mode == settings.ReleasesOffline {
		jsonError(w, "release checks are off (offline mode): edit the version list instead", http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
	defer cancel()
	jsonOK(w, h.releases.Check(ctx, auth.GetUsername(r)))
}

// ── audit ────────────────────────────────────────────────────────────────────

type AuditHandler struct{ store *store.Store }

func NewAuditHandler(s *store.Store) *AuditHandler { return &AuditHandler{store: s} }

// List: GET /api/audit?user=&action=&target=&q=&from=&to=&failed=true&before=<id>&limit=&format=csv
func (h *AuditHandler) List(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	aq := store.AuditQuery{User: q.Get("user"), Action: q.Get("action"), TargetID: q.Get("target"), Text: q.Get("q"), OnlyFailed: q.Get("failed") == "true"}
	if t, err := time.Parse(time.RFC3339, q.Get("from")); err == nil {
		aq.From = t
	}
	if t, err := time.Parse(time.RFC3339, q.Get("to")); err == nil {
		aq.To = t
	}
	if n, err := strconv.Atoi(q.Get("before")); err == nil {
		aq.BeforeID = uint(n)
	}
	aq.Limit, _ = strconv.Atoi(q.Get("limit"))
	csvOut := q.Get("format") == "csv"
	if csvOut && aq.Limit == 0 {
		aq.Limit = 5000
	}
	events, err := h.store.ListAudit(aq)
	if err != nil {
		jsonError(w, "db error", http.StatusInternalServerError)
		return
	}
	if !csvOut {
		jsonOK(w, events)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="kubetide-audit-%s.csv"`, time.Now().Format("20060102-150405")))
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{"id", "time", "user", "role", "source", "action", "target_type", "target_id", "method", "path", "status", "success", "ip", "detail"})
	for _, e := range events {
		_ = cw.Write([]string{strconv.Itoa(int(e.ID)), e.Time.UTC().Format(time.RFC3339), e.User, e.Role, e.Source, e.Action, e.TargetType, e.TargetID,
			e.Method, e.Path, strconv.Itoa(e.Status), strconv.FormatBool(e.Success), e.IP, csvSafe(e.Detail)})
	}
	cw.Flush()
}

// csvSafe stops spreadsheet formula injection.
func csvSafe(s string) string {
	if s != "" && strings.ContainsRune("=+-@", rune(s[0])) {
		return "'" + s
	}
	return s
}

// ── notifications ────────────────────────────────────────────────────────────

type NotificationHandler struct {
	store  *store.Store
	notify *notify.Service
}

func NewNotificationHandler(s *store.Store, n *notify.Service) *NotificationHandler {
	return &NotificationHandler{store: s, notify: n}
}

type channelDTO struct {
	store.NotificationChannel
	Config map[string]interface{} `json:"config"`
	Events []string               `json:"events"`
}

var secretConfigKeys = map[string]bool{"webhook_url": true, "url": true, "password": true, "secret": true, "headers": true}

func toDTO(c store.NotificationChannel, mask bool) channelDTO {
	d := channelDTO{NotificationChannel: c, Config: map[string]interface{}{}, Events: []string{}}
	_ = json.Unmarshal([]byte(c.Config), &d.Config)
	_ = json.Unmarshal([]byte(c.Events), &d.Events)
	if mask {
		for k, v := range d.Config {
			if secretConfigKeys[k] && v != nil && v != "" {
				if k == "webhook_url" || k == "url" {
					d.Config[k] = maskURL(fmt.Sprint(v))
				} else {
					d.Config[k] = masked
				}
			}
		}
	}
	return d
}

// maskURL keeps scheme and host, hides the secret path of webhook URLs.
func maskURL(u string) string {
	i := strings.Index(u, "://")
	if i < 0 {
		return masked
	}
	rest := u[i+3:]
	if j := strings.IndexByte(rest, '/'); j >= 0 {
		return u[:i+3] + rest[:j] + "/" + masked
	}
	return u
}

func (h *NotificationHandler) EventTypes(w http.ResponseWriter, _ *http.Request) {
	out := []map[string]string{}
	for _, e := range notify.EventTypes {
		out = append(out, map[string]string{"type": e.Type, "description": e.Description})
	}
	jsonOK(w, out)
}

func (h *NotificationHandler) List(w http.ResponseWriter, _ *http.Request) {
	cs, err := h.store.ListChannels()
	if err != nil {
		jsonError(w, "db error", http.StatusInternalServerError)
		return
	}
	out := []channelDTO{}
	for _, c := range cs {
		out = append(out, toDTO(c, true))
	}
	jsonOK(w, out)
}

var channelTypes = map[string]bool{"slack": true, "teams": true, "email": true, "webhook": true}

// Save creates (no id) or updates a channel. Masked secrets keep their stored value.
func (h *NotificationHandler) Save(w http.ResponseWriter, r *http.Request) {
	var d channelDTO
	if err := json.NewDecoder(r.Body).Decode(&d); err != nil {
		jsonError(w, "invalid request", http.StatusBadRequest)
		return
	}
	id := chi.URLParam(r, "id")
	c := &store.NotificationChannel{ID: uuid.NewString(), CreatedAt: time.Now()}
	prevCfg := map[string]interface{}{}
	if id != "" {
		existing, err := h.store.GetChannel(id)
		if err != nil {
			jsonError(w, "not found", http.StatusNotFound)
			return
		}
		c = existing
		prevCfg = toDTO(*existing, false).Config
	}
	d.Name = strings.TrimSpace(d.Name)
	if d.Name == "" || !channelTypes[d.Type] {
		jsonError(w, "a name and a type (slack, teams, email, webhook) are required", http.StatusBadRequest)
		return
	}
	for k, v := range d.Config {
		if s, ok := v.(string); ok && (s == masked || strings.HasSuffix(s, "/"+masked)) {
			d.Config[k] = prevCfg[k]
		}
	}
	if err := validateChannel(d.Type, d.Config); err != nil {
		jsonError(w, err.Error(), http.StatusBadRequest)
		return
	}
	if d.MinSeverity == "" {
		d.MinSeverity = notify.SeverityInfo
	}
	cfg, _ := json.Marshal(d.Config)
	evs, _ := json.Marshal(d.Events)
	c.Name, c.Type, c.Config, c.Events, c.MinSeverity, c.Enabled, c.UpdatedAt = d.Name, d.Type, string(cfg), string(evs), d.MinSeverity, d.Enabled, time.Now()
	if err := h.store.SaveChannel(c); err != nil {
		jsonError(w, "db error", http.StatusInternalServerError)
		return
	}
	jsonOK(w, toDTO(*c, true))
}

func validateChannel(typ string, cfg map[string]interface{}) error {
	s := func(k string) string { v, _ := cfg[k].(string); return strings.TrimSpace(v) }
	switch typ {
	case "slack", "teams":
		if !strings.HasPrefix(s("webhook_url"), "https://") {
			return fmt.Errorf("an https webhook URL is required")
		}
	case "webhook":
		if u := s("url"); !strings.HasPrefix(u, "https://") && !strings.HasPrefix(u, "http://") {
			return fmt.Errorf("a webhook URL is required")
		}
	case "email":
		to, _ := cfg["to"].([]interface{})
		if s("host") == "" || s("from") == "" || len(to) == 0 {
			return fmt.Errorf("SMTP host, from address and at least one recipient are required")
		}
	}
	return nil
}

func (h *NotificationHandler) Delete(w http.ResponseWriter, r *http.Request) {
	if err := h.store.DeleteChannel(chi.URLParam(r, "id")); err != nil {
		jsonError(w, "db error", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *NotificationHandler) Test(w http.ResponseWriter, r *http.Request) {
	c, err := h.store.GetChannel(chi.URLParam(r, "id"))
	if err != nil {
		jsonError(w, "not found", http.StatusNotFound)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	if err := h.notify.SendTest(ctx, *c, auth.GetUsername(r)); err != nil {
		jsonError(w, "delivery failed: "+err.Error(), http.StatusBadGateway)
		return
	}
	jsonOK(w, map[string]string{"message": "test notification sent"})
}

// ── intelligence ─────────────────────────────────────────────────────────────

type IntelHandler struct {
	store *store.Store
	inv   *inventory.Service
}

func NewIntelHandler(s *store.Store, inv *inventory.Service) *IntelHandler {
	return &IntelHandler{store: s, inv: inv}
}

// Report: GET /api/intelligence — the fleet assessment, from cached inventory data.
func (h *IntelHandler) Report(w http.ResponseWriter, r *http.Request) {
	clusters, err := h.store.ListClusters()
	if err != nil {
		jsonError(w, "db error", http.StatusInternalServerError)
		return
	}
	ids := make([]string, len(clusters))
	for i, c := range clusters {
		ids[i] = c.ID
	}
	jobs, _ := h.store.ListUpgradeJobs("")
	rep := intel.Assess(r.Context(), intel.Input{
		Clusters: clusters, Entries: h.inv.GetMany(r.Context(), ids), Jobs: jobs, Interval: h.inv.Interval(),
	})
	if id := chi.URLParam(r, "id"); id != "" {
		for _, a := range rep.Clusters {
			if a.ClusterID == id {
				jsonOK(w, a)
				return
			}
		}
		jsonError(w, "not found", http.StatusNotFound)
		return
	}
	jsonOK(w, rep)
}
