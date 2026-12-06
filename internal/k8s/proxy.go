package k8s

import (
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"golang.org/x/net/http/httpproxy"
)

// ProxyConfig is an HTTP(S) proxy. Credentials may be given separately or in the URL.
type ProxyConfig struct {
	URL      string `json:"url"`
	Username string `json:"username"`
	Password string `json:"password"`
	NoProxy  string `json:"no_proxy"` // comma separated hosts, domains (.corp.local), CIDRs, *
}

// ProxyFunc returns the function deciding the proxy per request. An empty URL means direct.
func (p ProxyConfig) ProxyFunc() func(*http.Request) (*url.URL, error) {
	raw := strings.TrimSpace(p.URL)
	if raw == "" {
		return func(*http.Request) (*url.URL, error) { return nil, nil }
	}
	if !strings.Contains(raw, "://") {
		raw = "http://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return func(*http.Request) (*url.URL, error) { return nil, err }
	}
	if p.Username != "" {
		u.User = url.UserPassword(p.Username, p.Password)
	}
	cfg := &httpproxy.Config{HTTPProxy: u.String(), HTTPSProxy: u.String(), NoProxy: p.NoProxy}
	fn := cfg.ProxyFunc()
	return func(r *http.Request) (*url.URL, error) { return fn(r.URL) }
}

// global proxy, swapped when the setting changes; nil = the process environment
// (HTTPS_PROXY / NO_PROXY)
var globalProxy atomic.Pointer[ProxyConfig]

// SetGlobalProxy sets the application-wide proxy (nil: use the environment).
func SetGlobalProxy(p *ProxyConfig) { globalProxy.Store(p) }

// GlobalProxy is the proxy function for outbound calls (release checks, notifications and
// clusters without their own setting). It reads the current setting on every request.
func GlobalProxy(r *http.Request) (*url.URL, error) {
	if p := globalProxy.Load(); p != nil {
		return p.ProxyFunc()(r)
	}
	return http.ProxyFromEnvironment(r)
}

// ClusterProxy returns a cluster's proxy function for its mode: "" follows the global
// setting, "direct" never uses a proxy, "custom" uses own.
func ClusterProxy(mode string, own ProxyConfig) func(*http.Request) (*url.URL, error) {
	switch mode {
	case "direct":
		return func(*http.Request) (*url.URL, error) { return nil, nil }
	case "custom":
		return own.ProxyFunc()
	default:
		return GlobalProxy
	}
}

// HTTPClient is an outbound client that honours the global proxy.
func HTTPClient(timeout time.Duration) *http.Client {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.Proxy = GlobalProxy
	return &http.Client{Timeout: timeout, Transport: t}
}

// ClusterProxyFrom builds a cluster's proxy function from its stored fields.
func ClusterProxyFrom(mode, proxyURL, username, password, noProxy string) func(*http.Request) (*url.URL, error) {
	return ClusterProxy(mode, ProxyConfig{URL: proxyURL, Username: username, Password: password, NoProxy: noProxy})
}
