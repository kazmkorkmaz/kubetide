package audit

import (
	"strings"
	"testing"
)

func TestActionFor(t *testing.T) {
	for _, c := range []struct{ m, p, want string }{
		{"POST", "/api/clusters", "clusters.create"},
		{"PUT", "/api/clusters/{id}", "clusters.update"},
		{"DELETE", "/api/clusters/{id}", "clusters.delete"},
		{"POST", "/api/upgrades/{id}/approve", "upgrades.approve"},
		{"POST", "/api/batches/{id}/cancel", "batches.cancel"},
		{"POST", "/api/clusters/{id}/agent/token", "clusters.agent.token"},
		{"PUT", "/api/settings", "settings.update"},
		{"DELETE", "/api/notifications/channels/{id}", "notifications.channels.delete"},
	} {
		if got := ActionFor(c.m, c.p); got != c.want {
			t.Errorf("%s %s: got %s want %s", c.m, c.p, got, c.want)
		}
	}
}

func TestRedact(t *testing.T) {
	out := Redact([]byte(`{"name":"prod","api_endpoint":"https://10.0.0.1:6443","token":"eyJsecret","ca_cert":"PEM",
		"proxy_url":"http://proxy:3128","proxy_password":"pw","config":{"webhook_url":"https://hooks.slack.com/T/B/x","to":["a@b"]}}`))
	for _, leaked := range []string{"eyJsecret", "PEM", `"pw"`, "hooks.slack.com"} {
		if strings.Contains(out, leaked) {
			t.Errorf("secret %s leaked: %s", leaked, out)
		}
	}
	for _, kept := range []string{"prod", "10.0.0.1", "proxy:3128", "a@b"} {
		if !strings.Contains(out, kept) {
			t.Errorf("context %s lost: %s", kept, out)
		}
	}
	if Redact([]byte("not json")) != "" || Redact(nil) != "" {
		t.Error("non-JSON bodies are not stored")
	}
}
