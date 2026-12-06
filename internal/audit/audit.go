// Package audit records who changed what in Kubetide: every state-changing API call
// (including the ones refused for lack of permission) and every login attempt.
package audit

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/kubetide/kubetide/internal/auth"
	"github.com/kubetide/kubetide/internal/store"
)

type Recorder struct {
	store *store.Store
}

func New(s *store.Store) *Recorder { return &Recorder{store: s} }

// Record stores an event; failures are logged, never returned (auditing must not break
// the action itself).
func (a *Recorder) Record(e *store.AuditEvent) {
	if err := a.store.AddAudit(e); err != nil {
		log.Printf("audit: %v", err)
	}
}

// Login records a login attempt.
func (a *Recorder) Login(r *http.Request, source, username string, u *auth.User, err error) {
	e := &store.AuditEvent{
		User: username, Source: source, Action: "auth.login", Method: r.Method, Path: r.URL.Path,
		Status: http.StatusOK, Success: err == nil, IP: ClientIP(r),
	}
	if u != nil {
		e.Role = u.Role
		if u.Username != "" {
			e.User = u.Username
		}
	}
	if err != nil {
		e.Status, e.Detail = http.StatusUnauthorized, err.Error()
		switch {
		case errors.Is(err, auth.ErrNoRole):
			e.Status = http.StatusForbidden
		case source != auth.SourceOIDC && !errors.Is(err, auth.ErrInvalidCredentials):
			e.Status = http.StatusBadGateway // directory / provider unreachable
		}
	}
	a.Record(e)
}

const maxDetail = 2048

// Middleware records every mutating request after it ran. Put it after authentication and
// before authorization, so refused attempts are recorded too.
func (a *Recorder) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !auth.IsMutation(r) {
			next.ServeHTTP(w, r)
			return
		}
		var body []byte
		if r.Body != nil && strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
			body, _ = io.ReadAll(io.LimitReader(r.Body, 1<<20))
			r.Body = io.NopCloser(bytes.NewReader(body))
		}
		ww := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
		start := time.Now()
		next.ServeHTTP(ww, r)

		status := ww.Status()
		if status == 0 {
			status = http.StatusOK
		}
		pattern := chi.RouteContext(r.Context()).RoutePattern()
		e := &store.AuditEvent{
			Time: start, Method: r.Method, Path: r.URL.Path, Status: status, Success: status < 400,
			Action: ActionFor(r.Method, pattern), IP: ClientIP(r),
			TargetType: targetType(pattern), TargetID: chi.URLParam(r, "id"),
			Detail: Redact(body),
		}
		if u := auth.GetUser(r); u != nil {
			e.User, e.Role, e.Source = u.Username, u.Role, u.Source
		}
		go a.Record(e)
	})
}

// ActionFor names an action after its route: POST /api/upgrades/{id}/approve →
// upgrades.approve, POST /api/clusters → clusters.create.
func ActionFor(method, pattern string) string {
	parts := []string{}
	for _, p := range strings.Split(strings.TrimPrefix(pattern, "/api/"), "/") {
		if p == "" || strings.HasPrefix(p, "{") || p == "*" {
			continue
		}
		parts = append(parts, p)
	}
	if len(parts) == 0 {
		return strings.ToLower(method)
	}
	if len(parts) == 1 {
		verb := map[string]string{http.MethodPost: "create", http.MethodPut: "update", http.MethodPatch: "update", http.MethodDelete: "delete"}[method]
		if verb == "" {
			verb = strings.ToLower(method)
		}
		parts = append(parts, verb)
	} else if method == http.MethodDelete {
		parts = append(parts, "delete")
	} else if method == http.MethodPut || method == http.MethodPatch {
		parts = append(parts, "update")
	}
	return strings.Join(parts, ".")
}

func targetType(pattern string) string {
	p := strings.Split(strings.TrimPrefix(pattern, "/api/"), "/")
	if len(p) == 0 {
		return ""
	}
	return strings.TrimSuffix(p[0], "s")
}

var secretWords = []string{"password", "token", "secret", "cert", "key", "authorization", "credential", "manifest", "webhook", "url"}

func isSecret(k string) bool {
	k = strings.ToLower(k)
	if k == "api_endpoint" || k == "server_url" || k == "proxy_url" || k == "api_base" {
		return false // addresses, kept for context
	}
	for _, w := range secretWords {
		if strings.Contains(k, w) {
			return true
		}
	}
	return false
}

// Redact returns the JSON body with secret-looking fields masked, shortened for storage.
func Redact(body []byte) string {
	if len(bytes.TrimSpace(body)) == 0 {
		return ""
	}
	var v interface{}
	if json.Unmarshal(body, &v) != nil {
		return ""
	}
	v = redact(v)
	b, _ := json.Marshal(v)
	if len(b) > maxDetail {
		return string(b[:maxDetail]) + "…"
	}
	return string(b)
}

func redact(v interface{}) interface{} {
	switch t := v.(type) {
	case map[string]interface{}:
		for k, x := range t {
			if s, ok := x.(string); ok && isSecret(k) {
				if s != "" {
					t[k] = "***"
				}
				continue
			}
			t[k] = redact(x)
		}
	case []interface{}:
		for i := range t {
			t[i] = redact(t[i])
		}
	}
	return v
}

func ClientIP(r *http.Request) string {
	if f := r.Header.Get("X-Forwarded-For"); f != "" {
		return strings.TrimSpace(strings.Split(f, ",")[0])
	}
	if ip := r.Header.Get("X-Real-IP"); ip != "" {
		return ip
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// Prune deletes events older than the retention period, once a day, on the leader only.
func (a *Recorder) Prune(ctx context.Context, retentionDays func() int, leader func() bool) {
	t := time.NewTicker(6 * time.Hour)
	defer t.Stop()
	for {
		if leader() {
			if n := a.store.PruneAudit(time.Now().AddDate(0, 0, -retentionDays())); n > 0 {
				log.Printf("audit: pruned %d events older than %d days", n, retentionDays())
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
