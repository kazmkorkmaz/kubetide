package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

// OIDCConfig signs users in through an OpenID Connect provider: Keycloak, Azure AD / Entra
// ID, Okta, Google, Dex, …
type OIDCConfig struct {
	Enabled bool
	Label   string // login button text, e.g. "Keycloak"

	// Issuer is the issuer URL the browser sees (e.g. https://sso.example.com/realms/ops).
	Issuer string
	// DiscoveryURL, when Kubetide reaches the provider under another address than the
	// browser does (containers, split DNS). Empty = Issuer.
	DiscoveryURL string

	ClientID     string
	ClientSecret string
	RedirectURL  string // https://kubetide.example.com/api/auth/oidc/callback
	Scopes       []string

	UsernameClaim string // default preferred_username
	GroupsClaim   string // default groups

	InsecureSkipVerify bool
	CAFile             string

	Groups GroupMapping
}

type OIDC struct {
	cfg    OIDCConfig
	secret []byte // signs the login-state cookie
	client *http.Client

	mu       sync.Mutex
	provider *oidc.Provider
	verifier *oidc.IDTokenVerifier
	oauth    *oauth2.Config
}

func NewOIDC(cfg OIDCConfig, secret string) (*OIDC, error) {
	if cfg.Issuer == "" || cfg.ClientID == "" || cfg.RedirectURL == "" {
		return nil, fmt.Errorf("OIDC needs OIDC_ISSUER, OIDC_CLIENT_ID and OIDC_REDIRECT_URL")
	}
	if cfg.Label == "" {
		cfg.Label = "Single sign-on"
	}
	if len(cfg.Scopes) == 0 {
		cfg.Scopes = []string{oidc.ScopeOpenID, "profile", "email"}
	}
	if cfg.UsernameClaim == "" {
		cfg.UsernameClaim = "preferred_username"
	}
	if cfg.GroupsClaim == "" {
		cfg.GroupsClaim = "groups"
	}
	tc := &tls.Config{InsecureSkipVerify: cfg.InsecureSkipVerify, MinVersion: tls.VersionTLS12} //nolint:gosec // opt-in for test providers
	if cfg.CAFile != "" {
		pem, err := os.ReadFile(cfg.CAFile)
		if err != nil {
			return nil, fmt.Errorf("OIDC CA file: %w", err)
		}
		pool := x509.NewCertPool()
		pool.AppendCertsFromPEM(pem)
		tc.RootCAs = pool
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.TLSClientConfig = tc
	return &OIDC{cfg: cfg, secret: []byte(secret), client: &http.Client{Timeout: 15 * time.Second, Transport: tr}}, nil
}

func (o *OIDC) Label() string { return o.cfg.Label }

// init discovers the provider on first use (it may start after Kubetide).
func (o *OIDC) init(ctx context.Context) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.provider != nil {
		return nil
	}
	ctx = oidc.ClientContext(ctx, o.client)
	discovery := o.cfg.DiscoveryURL
	if discovery == "" {
		discovery = o.cfg.Issuer
	} else {
		// the document is fetched from DiscoveryURL but names the public issuer
		ctx = oidc.InsecureIssuerURLContext(ctx, o.cfg.Issuer)
	}
	p, err := oidc.NewProvider(ctx, discovery)
	if err != nil {
		return fmt.Errorf("OIDC discovery: %w", err)
	}
	o.provider = p
	o.verifier = p.Verifier(&oidc.Config{ClientID: o.cfg.ClientID})
	o.oauth = &oauth2.Config{
		ClientID: o.cfg.ClientID, ClientSecret: o.cfg.ClientSecret, RedirectURL: o.cfg.RedirectURL,
		Endpoint: p.Endpoint(), Scopes: o.cfg.Scopes,
	}
	return nil
}

// loginState travels in a signed, short-lived cookie between login and callback.
type loginState struct {
	State    string `json:"s"`
	Nonce    string `json:"n"`
	Verifier string `json:"v"`
	Redirect string `json:"r"`
	Expires  int64  `json:"e"`
}

const stateCookie = "kubetide_oidc"

func randomString() string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func (o *OIDC) sign(b []byte) string {
	m := hmac.New(sha256.New, o.secret)
	m.Write(b)
	return hex.EncodeToString(m.Sum(nil))
}

// LoginURL starts a login: it sets the state cookie and returns the provider URL.
func (o *OIDC) LoginURL(w http.ResponseWriter, r *http.Request, redirect string) (string, error) {
	if err := o.init(r.Context()); err != nil {
		return "", err
	}
	if !strings.HasPrefix(redirect, "/") || strings.HasPrefix(redirect, "//") {
		redirect = "/" // only local paths: no open redirect
	}
	st := loginState{State: randomString(), Nonce: randomString(), Verifier: oauth2.GenerateVerifier(), Redirect: redirect, Expires: time.Now().Add(10 * time.Minute).Unix()}
	b, _ := json.Marshal(st)
	val := base64.RawURLEncoding.EncodeToString(b) + "." + o.sign(b)
	http.SetCookie(w, &http.Cookie{
		Name: stateCookie, Value: val, Path: "/api/auth/oidc", MaxAge: 600, HttpOnly: true,
		Secure: strings.HasPrefix(o.cfg.RedirectURL, "https://"), SameSite: http.SameSiteLaxMode,
	})
	return o.oauth.AuthCodeURL(st.State, oidc.Nonce(st.Nonce), oauth2.S256ChallengeOption(st.Verifier)), nil
}

// Callback finishes a login and returns the user and the local path to go back to.
func (o *OIDC) Callback(w http.ResponseWriter, r *http.Request) (*User, string, error) {
	if err := o.init(r.Context()); err != nil {
		return nil, "/", err
	}
	c, err := r.Cookie(stateCookie)
	http.SetCookie(w, &http.Cookie{Name: stateCookie, Value: "", Path: "/api/auth/oidc", MaxAge: -1})
	if err != nil {
		return nil, "/", errors.New("login expired, please try again")
	}
	raw, sig, ok := strings.Cut(c.Value, ".")
	b, derr := base64.RawURLEncoding.DecodeString(raw)
	if !ok || derr != nil || !hmac.Equal([]byte(sig), []byte(o.sign(b))) {
		return nil, "/", errors.New("invalid login state")
	}
	var st loginState
	if json.Unmarshal(b, &st) != nil || time.Now().Unix() > st.Expires {
		return nil, "/", errors.New("login expired, please try again")
	}
	if e := r.URL.Query().Get("error"); e != "" {
		return nil, st.Redirect, fmt.Errorf("%s: %s", e, r.URL.Query().Get("error_description"))
	}
	if r.URL.Query().Get("state") != st.State {
		return nil, st.Redirect, errors.New("login state mismatch")
	}

	ctx := oidc.ClientContext(r.Context(), o.client)
	tok, err := o.oauth.Exchange(ctx, r.URL.Query().Get("code"), oauth2.VerifierOption(st.Verifier))
	if err != nil {
		return nil, st.Redirect, fmt.Errorf("code exchange: %w", err)
	}
	rawID, ok := tok.Extra("id_token").(string)
	if !ok {
		return nil, st.Redirect, errors.New("the provider returned no ID token")
	}
	idt, err := o.verifier.Verify(ctx, rawID)
	if err != nil {
		return nil, st.Redirect, fmt.Errorf("ID token: %w", err)
	}
	if idt.Nonce != st.Nonce {
		return nil, st.Redirect, errors.New("ID token nonce mismatch")
	}
	var claims map[string]interface{}
	if err := idt.Claims(&claims); err != nil {
		return nil, st.Redirect, err
	}
	// groups may only be in the userinfo response
	if _, has := claims[o.cfg.GroupsClaim]; !has {
		if ui, err := o.provider.UserInfo(ctx, oauth2.StaticTokenSource(tok)); err == nil {
			var extra map[string]interface{}
			if ui.Claims(&extra) == nil {
				for k, v := range extra {
					if _, ok := claims[k]; !ok {
						claims[k] = v
					}
				}
			}
		}
	}

	u := &User{
		Username: firstNonEmpty(str(claims[o.cfg.UsernameClaim]), str(claims["email"]), idt.Subject),
		Name:     str(claims["name"]),
		Email:    str(claims["email"]),
		Source:   SourceOIDC,
		Groups:   o.groups(claims),
	}
	if u.Role = o.cfg.Groups.Role(u.Groups); u.Role == "" {
		return u, st.Redirect, ErrNoRole
	}
	return u, st.Redirect, nil
}

// groups collects the groups claim plus Keycloak's realm and client roles, so either groups
// or roles can be mapped to Kubetide roles.
func (o *OIDC) groups(claims map[string]interface{}) []string {
	out := strs(claims[o.cfg.GroupsClaim])
	if ra, ok := claims["realm_access"].(map[string]interface{}); ok {
		out = append(out, strs(ra["roles"])...)
	}
	if res, ok := claims["resource_access"].(map[string]interface{}); ok {
		if c, ok := res[o.cfg.ClientID].(map[string]interface{}); ok {
			out = append(out, strs(c["roles"])...)
		}
	}
	return out
}

func str(v interface{}) string {
	s, _ := v.(string)
	return s
}

func strs(v interface{}) []string {
	switch t := v.(type) {
	case []interface{}:
		out := make([]string, 0, len(t))
		for _, x := range t {
			if s, ok := x.(string); ok {
				out = append(out, s)
			}
		}
		return out
	case string:
		return SplitList(t)
	}
	return nil
}
