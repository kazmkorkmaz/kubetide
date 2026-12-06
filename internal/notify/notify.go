// Package notify sends event notifications to Slack, Microsoft Teams, e-mail and generic
// webhooks. Events are emitted where a state change happens (exactly once, on the replica
// that made it) and delivered asynchronously with retries.
package notify

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/smtp"
	"strings"
	"time"

	"github.com/kubetide/kubetide/internal/k8s"
	"github.com/kubetide/kubetide/internal/store"
)

// Event types.
const (
	UpgradePendingApproval = "upgrade.pending_approval"
	UpgradeStarted         = "upgrade.started"
	UpgradeCompleted       = "upgrade.completed"
	UpgradeDegraded        = "upgrade.degraded"
	UpgradeFailed          = "upgrade.failed"
	UpgradeRolledBack      = "upgrade.rolled_back"
	BatchPendingApproval   = "batch.pending_approval"
	BatchWavePaused        = "batch.wave_paused"
	BatchCompleted         = "batch.completed"
	BatchFailed            = "batch.failed"
	ClusterUnreachable     = "cluster.unreachable"
	ClusterRecovered       = "cluster.recovered"
	Test                   = "test"
)

// EventTypes lists the subscribable events with descriptions (for the settings page).
var EventTypes = []struct{ Type, Description string }{
	{UpgradePendingApproval, "An upgrade waits for approval"},
	{UpgradeStarted, "An upgrade started"},
	{UpgradeCompleted, "An upgrade finished and the cluster is healthy"},
	{UpgradeDegraded, "An upgrade finished but health checks found regressions"},
	{UpgradeFailed, "An upgrade failed or was cancelled"},
	{UpgradeRolledBack, "An upgrade was rolled back"},
	{BatchPendingApproval, "A batch upgrade waits for approval"},
	{BatchWavePaused, "A batch paused before its next wave"},
	{BatchCompleted, "A batch upgrade completed"},
	{BatchFailed, "A batch upgrade stopped on failures"},
	{ClusterUnreachable, "A cluster stopped answering"},
	{ClusterRecovered, "An unreachable cluster answers again"},
}

const (
	SeverityInfo     = "info"
	SeverityWarning  = "warning"
	SeverityCritical = "critical"
)

var severityRank = map[string]int{SeverityInfo: 0, SeverityWarning: 1, SeverityCritical: 2}

type Event struct {
	Type     string            `json:"type"`
	Severity string            `json:"severity"`
	Title    string            `json:"title"`
	Text     string            `json:"text"`
	Cluster  string            `json:"cluster,omitempty"`
	Link     string            `json:"link,omitempty"` // absolute URL into Kubetide
	Fields   map[string]string `json:"fields,omitempty"`
	Time     time.Time         `json:"time"`
}

// Channel configs.
type SlackConfig struct {
	WebhookURL string `json:"webhook_url"`
}
type TeamsConfig struct {
	WebhookURL string `json:"webhook_url"` // Teams "Workflows" (Power Automate) incoming webhook
}
type WebhookConfig struct {
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers"`
	Secret  string            `json:"secret"` // HMAC-SHA256 of the body in X-Kubetide-Signature
}
type EmailConfig struct {
	Host     string   `json:"host"`
	Port     int      `json:"port"`
	Username string   `json:"username"`
	Password string   `json:"password"`
	From     string   `json:"from"`
	To       []string `json:"to"`
	TLS      string   `json:"tls"` // starttls (default), tls, none
	// InsecureSkipVerify for internal relays with self-signed certificates.
	InsecureSkipVerify bool `json:"insecure_skip_verify"`
}

// Sink receives events (the engine, batch runner and inventory hold one).
type Sink interface{ Emit(Event) }

type nopSink struct{}

func (nopSink) Emit(Event) {}

// Nop discards events.
var Nop Sink = nopSink{}

type Service struct {
	store   *store.Store
	baseURL func() string
	queue   chan Event
}

func New(s *store.Store, baseURL func() string) *Service {
	return &Service{store: s, baseURL: baseURL, queue: make(chan Event, 1000)}
}

// Emit queues an event; it never blocks the caller.
func (s *Service) Emit(e Event) {
	if e.Time.IsZero() {
		e.Time = time.Now()
	}
	if e.Severity == "" {
		e.Severity = SeverityInfo
	}
	if e.Link != "" && strings.HasPrefix(e.Link, "/") {
		if b := s.baseURL(); b != "" {
			e.Link = strings.TrimRight(b, "/") + e.Link
		} else {
			e.Link = ""
		}
	}
	select {
	case s.queue <- e:
	default:
		log.Printf("notify: queue full, dropped %s", e.Type)
	}
}

func (s *Service) Run(ctx context.Context) {
	for i := 0; i < 4; i++ {
		go func() {
			for {
				select {
				case <-ctx.Done():
					return
				case e := <-s.queue:
					s.dispatch(ctx, e)
				}
			}
		}()
	}
	<-ctx.Done()
}

// Wants reports whether a channel subscribes to the event.
func Wants(c store.NotificationChannel, e Event) bool {
	if !c.Enabled {
		return false
	}
	if severityRank[e.Severity] < severityRank[c.MinSeverity] {
		return false
	}
	var events []string
	_ = json.Unmarshal([]byte(c.Events), &events)
	if len(events) == 0 {
		return true
	}
	for _, t := range events {
		if t == e.Type {
			return true
		}
	}
	return false
}

func (s *Service) dispatch(ctx context.Context, e Event) {
	chans, err := s.store.ListChannels()
	if err != nil {
		return
	}
	for _, c := range chans {
		if !Wants(c, e) {
			continue
		}
		var err error
		for attempt := 0; attempt < 3; attempt++ {
			if err = Send(ctx, c, e); err == nil {
				break
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Duration(attempt+1) * 5 * time.Second):
			}
		}
		if err != nil {
			log.Printf("notify: %s (%s) %s: %v", c.Name, c.Type, e.Type, err)
		}
		s.store.MarkChannel(c.ID, err)
	}
}

// SendTest delivers a test message synchronously and returns the result.
func (s *Service) SendTest(ctx context.Context, c store.NotificationChannel, user string) error {
	e := Event{Type: Test, Severity: SeverityInfo, Title: "Kubetide test notification",
		Text: fmt.Sprintf("This channel works. Sent by %s.", user), Time: time.Now(), Link: "/"}
	if b := s.baseURL(); b != "" {
		e.Link = b
	} else {
		e.Link = ""
	}
	err := Send(ctx, c, e)
	s.store.MarkChannel(c.ID, err)
	return err
}

var httpClient = k8s.HTTPClient(20 * time.Second)

// Send delivers one event to one channel.
func Send(ctx context.Context, c store.NotificationChannel, e Event) error {
	switch c.Type {
	case "slack":
		var cfg SlackConfig
		_ = json.Unmarshal([]byte(c.Config), &cfg)
		return postJSON(ctx, cfg.WebhookURL, slackPayload(e), nil, "")
	case "teams":
		var cfg TeamsConfig
		_ = json.Unmarshal([]byte(c.Config), &cfg)
		return postJSON(ctx, cfg.WebhookURL, teamsPayload(e), nil, "")
	case "webhook":
		var cfg WebhookConfig
		_ = json.Unmarshal([]byte(c.Config), &cfg)
		return postJSON(ctx, cfg.URL, e, cfg.Headers, cfg.Secret)
	case "email":
		var cfg EmailConfig
		_ = json.Unmarshal([]byte(c.Config), &cfg)
		return sendMail(cfg, e)
	}
	return fmt.Errorf("unknown channel type %q", c.Type)
}

var severityColor = map[string]string{SeverityInfo: "#2f81f7", SeverityWarning: "#d29922", SeverityCritical: "#f85149"}
var severityEmoji = map[string]string{SeverityInfo: ":information_source:", SeverityWarning: ":warning:", SeverityCritical: ":rotating_light:"}

func slackPayload(e Event) interface{} {
	lines := []string{fmt.Sprintf("%s *%s*", severityEmoji[e.Severity], e.Title)}
	if e.Text != "" {
		lines = append(lines, e.Text)
	}
	for _, k := range sortedKeys(e.Fields) {
		lines = append(lines, fmt.Sprintf("• *%s:* %s", k, e.Fields[k]))
	}
	if e.Link != "" {
		lines = append(lines, fmt.Sprintf("<%s|Open in Kubetide>", e.Link))
	}
	text := strings.Join(lines, "\n")
	return map[string]interface{}{
		"text": e.Title, // notification preview
		"attachments": []map[string]interface{}{{
			"color":  severityColor[e.Severity],
			"blocks": []map[string]interface{}{{"type": "section", "text": map[string]string{"type": "mrkdwn", "text": text}}},
		}},
	}
}

func teamsPayload(e Event) interface{} {
	facts := []map[string]string{}
	for _, k := range sortedKeys(e.Fields) {
		facts = append(facts, map[string]string{"title": k, "value": e.Fields[k]})
	}
	color := map[string]string{SeverityInfo: "Accent", SeverityWarning: "Warning", SeverityCritical: "Attention"}[e.Severity]
	body := []map[string]interface{}{
		{"type": "TextBlock", "text": e.Title, "weight": "Bolder", "size": "Medium", "color": color, "wrap": true},
	}
	if e.Text != "" {
		body = append(body, map[string]interface{}{"type": "TextBlock", "text": e.Text, "wrap": true})
	}
	if len(facts) > 0 {
		body = append(body, map[string]interface{}{"type": "FactSet", "facts": facts})
	}
	card := map[string]interface{}{
		"$schema": "http://adaptivecards.io/schemas/adaptive-card.json", "type": "AdaptiveCard", "version": "1.4", "body": body,
	}
	if e.Link != "" {
		card["actions"] = []map[string]string{{"type": "Action.OpenUrl", "title": "Open in Kubetide", "url": e.Link}}
	}
	return map[string]interface{}{
		"type":        "message",
		"attachments": []map[string]interface{}{{"contentType": "application/vnd.microsoft.card.adaptive", "content": card}},
	}
}

func postJSON(ctx context.Context, url string, payload interface{}, headers map[string]string, secret string) error {
	if url == "" {
		return errors.New("no URL configured")
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "kubetide")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if secret != "" {
		m := hmac.New(sha256.New, []byte(secret))
		m.Write(b)
		req.Header.Set("X-Kubetide-Signature", "sha256="+hex.EncodeToString(m.Sum(nil)))
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("%s answered %s", hostOf(url), resp.Status)
	}
	return nil
}

func hostOf(u string) string {
	u = strings.TrimPrefix(strings.TrimPrefix(u, "https://"), "http://")
	if i := strings.IndexByte(u, '/'); i >= 0 {
		u = u[:i]
	}
	return u
}

func sendMail(cfg EmailConfig, e Event) error {
	if cfg.Host == "" || cfg.From == "" || len(cfg.To) == 0 {
		return errors.New("SMTP host, from and at least one recipient are required")
	}
	if cfg.Port == 0 {
		cfg.Port = map[string]int{"tls": 465, "none": 25}[cfg.TLS]
		if cfg.Port == 0 {
			cfg.Port = 587
		}
	}
	addr := net.JoinHostPort(cfg.Host, fmt.Sprint(cfg.Port))
	tc := &tls.Config{ServerName: cfg.Host, InsecureSkipVerify: cfg.InsecureSkipVerify, MinVersion: tls.VersionTLS12} //nolint:gosec // opt-in for internal relays

	var conn net.Conn
	var err error
	d := &net.Dialer{Timeout: 15 * time.Second}
	if cfg.TLS == "tls" {
		conn, err = tls.DialWithDialer(d, "tcp", addr, tc)
	} else {
		conn, err = d.Dial("tcp", addr)
	}
	if err != nil {
		return fmt.Errorf("SMTP connect: %w", err)
	}
	_ = conn.SetDeadline(time.Now().Add(30 * time.Second))
	c, err := smtp.NewClient(conn, cfg.Host)
	if err != nil {
		conn.Close()
		return fmt.Errorf("SMTP: %w", err)
	}
	defer c.Close()
	if cfg.TLS == "" || cfg.TLS == "starttls" {
		if ok, _ := c.Extension("STARTTLS"); !ok {
			return errors.New("the SMTP server does not offer STARTTLS (set TLS to none to send unencrypted)")
		}
		if err := c.StartTLS(tc); err != nil {
			return fmt.Errorf("SMTP STARTTLS: %w", err)
		}
	}
	if cfg.Username != "" {
		if err := c.Auth(smtp.PlainAuth("", cfg.Username, cfg.Password, cfg.Host)); err != nil {
			return fmt.Errorf("SMTP auth: %w", err)
		}
	}
	if err := c.Mail(cfg.From); err != nil {
		return fmt.Errorf("SMTP MAIL FROM: %w", err)
	}
	for _, to := range cfg.To {
		if err := c.Rcpt(strings.TrimSpace(to)); err != nil {
			return fmt.Errorf("SMTP RCPT %s: %w", to, err)
		}
	}
	w, err := c.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write(mailBody(cfg, e)); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return c.Quit()
}

func mailBody(cfg EmailConfig, e Event) []byte {
	var b strings.Builder
	subject := fmt.Sprintf("[Kubetide] %s", e.Title)
	fmt.Fprintf(&b, "From: %s\r\nTo: %s\r\nSubject: %s\r\nDate: %s\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\n\r\n",
		cfg.From, strings.Join(cfg.To, ", "), mimeHeader(subject), e.Time.Format(time.RFC1123Z))
	fmt.Fprintf(&b, "%s\r\n\r\n", e.Title)
	if e.Text != "" {
		fmt.Fprintf(&b, "%s\r\n\r\n", e.Text)
	}
	for _, k := range sortedKeys(e.Fields) {
		fmt.Fprintf(&b, "%s: %s\r\n", k, e.Fields[k])
	}
	if e.Link != "" {
		fmt.Fprintf(&b, "\r\n%s\r\n", e.Link)
	}
	fmt.Fprintf(&b, "\r\nSeverity: %s · Event: %s\r\n", e.Severity, e.Type)
	return []byte(b.String())
}

// mimeHeader encodes non-ASCII subjects.
func mimeHeader(s string) string {
	for _, r := range s {
		if r > 127 {
			return "=?utf-8?B?" + base64Std(s) + "?="
		}
	}
	return s
}
