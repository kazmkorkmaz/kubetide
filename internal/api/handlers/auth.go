package handlers

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/kubetide/kubetide/internal/audit"
	"github.com/kubetide/kubetide/internal/auth"
	"github.com/kubetide/kubetide/internal/config"
)

type AuthHandler struct {
	cfg     *config.Config
	ldap    *auth.LDAP
	oidc    *auth.OIDC
	audit   *audit.Recorder
	limiter *loginLimiter
}

func NewAuthHandler(cfg *config.Config, ldap *auth.LDAP, oidc *auth.OIDC, a *audit.Recorder) *AuthHandler {
	return &AuthHandler{cfg: cfg, ldap: ldap, oidc: oidc, audit: a, limiter: newLoginLimiter()}
}

// Providers tells the login page which sign-in methods exist (public).
func (h *AuthHandler) Providers(w http.ResponseWriter, _ *http.Request) {
	type p struct {
		Enabled bool   `json:"enabled"`
		Label   string `json:"label,omitempty"`
	}
	out := map[string]p{"local": {Enabled: h.cfg.LocalAuth, Label: "Local account"}}
	if h.ldap != nil {
		out["ldap"] = p{Enabled: true, Label: h.ldap.Label()}
	}
	if h.oidc != nil {
		out["oidc"] = p{Enabled: true, Label: h.oidc.Label()}
	}
	jsonOK(w, out)
}

type loginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
	Provider string `json:"provider"` // local | ldap; empty = local, then LDAP
}

func (h *AuthHandler) Login(w http.ResponseWriter, r *http.Request) {
	var req loginRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonError(w, "invalid request", http.StatusBadRequest)
		return
	}
	req.Username = strings.TrimSpace(req.Username)
	key := audit.ClientIP(r) + "|" + strings.ToLower(req.Username)
	if wait := h.limiter.blocked(key); wait > 0 {
		h.audit.Login(r, req.Provider, req.Username, nil, errors.New("too many failed attempts"))
		w.Header().Set("Retry-After", wait.Round(time.Second).String())
		jsonError(w, "too many failed attempts, try again later", http.StatusTooManyRequests)
		return
	}

	var (
		u      *auth.User
		err    = auth.ErrInvalidCredentials
		source = req.Provider
	)
	if (req.Provider == "" || req.Provider == auth.SourceLocal) && h.cfg.LocalAuth {
		u, err = h.localLogin(req.Username, req.Password)
		source = auth.SourceLocal
	}
	if err != nil && (req.Provider == "" || req.Provider == auth.SourceLDAP) && h.ldap != nil {
		source = auth.SourceLDAP
		u, err = h.ldap.Authenticate(req.Username, req.Password)
		if err != nil && !errors.Is(err, auth.ErrInvalidCredentials) && !errors.Is(err, auth.ErrNoRole) {
			log.Printf("ldap login of %q: %v", req.Username, err)
		}
	}
	h.audit.Login(r, source, req.Username, u, err)
	switch {
	case errors.Is(err, auth.ErrNoRole):
		h.limiter.fail(key)
		jsonError(w, err.Error(), http.StatusForbidden)
		return
	case errors.Is(err, auth.ErrInvalidCredentials):
		h.limiter.fail(key)
		jsonError(w, "invalid credentials", http.StatusUnauthorized)
		return
	case err != nil:
		jsonError(w, "the directory could not be reached; try again or contact an administrator", http.StatusBadGateway)
		return
	}
	h.limiter.reset(key)
	h.issue(w, u)
}

func eq(a, b string) bool { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }

func (h *AuthHandler) localLogin(username, password string) (*auth.User, error) {
	if password == "" {
		return nil, auth.ErrInvalidCredentials
	}
	if h.cfg.AdminUser != "" && eq(username, h.cfg.AdminUser) && eq(password, h.cfg.AdminPass) {
		return &auth.User{Username: username, Role: auth.RoleAdmin, Source: auth.SourceLocal}, nil
	}
	if h.cfg.ReadOnlyUser != "" && eq(username, h.cfg.ReadOnlyUser) && eq(password, h.cfg.ReadOnlyPass) {
		return &auth.User{Username: username, Role: auth.RoleReadOnly, Source: auth.SourceLocal}, nil
	}
	return nil, auth.ErrInvalidCredentials
}

func (h *AuthHandler) issue(w http.ResponseWriter, u *auth.User) {
	token, err := auth.GenerateToken(*u, h.cfg.JWTSecret)
	if err != nil {
		jsonError(w, "token generation failed", http.StatusInternalServerError)
		return
	}
	jsonOK(w, map[string]interface{}{"token": token, "user": u, "username": u.Username, "role": u.Role})
}

func (h *AuthHandler) Me(w http.ResponseWriter, r *http.Request) {
	u := auth.GetUser(r)
	jsonOK(w, map[string]interface{}{"username": u.Username, "name": u.Name, "email": u.Email, "role": u.Role, "source": u.Source})
}

// OIDCLogin redirects the browser to the identity provider.
func (h *AuthHandler) OIDCLogin(w http.ResponseWriter, r *http.Request) {
	if h.oidc == nil {
		http.NotFound(w, r)
		return
	}
	target, err := h.oidc.LoginURL(w, r, r.URL.Query().Get("redirect"))
	if err != nil {
		log.Printf("oidc login: %v", err)
		redirectLoginError(w, r, "the identity provider is not reachable")
		return
	}
	http.Redirect(w, r, target, http.StatusFound)
}

// OIDCCallback finishes the provider login and hands the session to the web app in the URL
// fragment (never sent to servers or logged).
func (h *AuthHandler) OIDCCallback(w http.ResponseWriter, r *http.Request) {
	if h.oidc == nil {
		http.NotFound(w, r)
		return
	}
	u, redirect, err := h.oidc.Callback(w, r)
	username := ""
	if u != nil {
		username = u.Username
	}
	h.audit.Login(r, auth.SourceOIDC, username, u, err)
	if err != nil {
		log.Printf("oidc callback: %v", err)
		msg := "sign-in failed: " + err.Error()
		if errors.Is(err, auth.ErrNoRole) {
			msg = err.Error()
		}
		redirectLoginError(w, r, msg)
		return
	}
	token, err := auth.GenerateToken(*u, h.cfg.JWTSecret)
	if err != nil {
		redirectLoginError(w, r, "token generation failed")
		return
	}
	http.Redirect(w, r, "/login#token="+url.QueryEscape(token)+"&redirect="+url.QueryEscape(redirect), http.StatusFound)
}

func redirectLoginError(w http.ResponseWriter, r *http.Request, msg string) {
	http.Redirect(w, r, "/login#error="+url.QueryEscape(msg), http.StatusFound)
}

// loginLimiter slows down password guessing: 10 failures per IP+username lock it for 5 min.
type loginLimiter struct {
	mu sync.Mutex
	m  map[string]*attempts
}

type attempts struct {
	n     int
	first time.Time
	until time.Time
}

const (
	maxFailures   = 10
	failureWindow = 5 * time.Minute
)

func newLoginLimiter() *loginLimiter { return &loginLimiter{m: map[string]*attempts{}} }

func (l *loginLimiter) blocked(key string) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	if a := l.m[key]; a != nil && time.Now().Before(a.until) {
		return time.Until(a.until)
	}
	return 0
}

func (l *loginLimiter) fail(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	for k, a := range l.m { // keep the map small
		if now.Sub(a.first) > failureWindow && now.After(a.until) {
			delete(l.m, k)
		}
	}
	a := l.m[key]
	if a == nil || now.Sub(a.first) > failureWindow {
		a = &attempts{first: now}
		l.m[key] = a
	}
	if a.n++; a.n >= maxFailures {
		a.until = now.Add(failureWindow)
	}
}

func (l *loginLimiter) reset(key string) {
	l.mu.Lock()
	delete(l.m, key)
	l.mu.Unlock()
}
