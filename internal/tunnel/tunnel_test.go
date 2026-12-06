package tunnel

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kubetide/kubetide/internal/store"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

// fakeAPI imitates the cluster's API server as seen by the agent.
func fakeAPI(t *testing.T) *httptest.Server {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/nodes", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"kind":"NodeList","apiVersion":"v1","metadata":{},"items":[{"metadata":{"name":"node-a"}},{"metadata":{"name":"node-b"}}]}`)
	})
	mux.HandleFunc("/stream", func(w http.ResponseWriter, r *http.Request) {
		fl := w.(http.Flusher)
		for i := 0; ; i++ {
			if _, err := fmt.Fprintf(w, "line %d\n", i); err != nil {
				return
			}
			fl.Flush()
			select {
			case <-r.Context().Done():
				return
			case <-time.After(20 * time.Millisecond):
			}
		}
	})
	mux.HandleFunc("/echo", func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		fmt.Fprintf(w, "%s %s?%s auth=%q body=%s", r.Method, r.URL.Path, r.URL.RawQuery, r.Header.Get("Authorization"), b)
	})
	s := httptest.NewServer(mux)
	t.Cleanup(s.Close)
	return s
}

type replica struct {
	hub *Hub
	srv *httptest.Server
}

func newReplica(t *testing.T, s *store.Store, id string, addrs map[string]string) *replica {
	h := NewHub(s, id, "secret", func(rid string) (string, error) {
		if a, ok := addrs[rid]; ok {
			return a, nil
		}
		return "", fmt.Errorf("unknown")
	})
	mux := http.NewServeMux()
	mux.HandleFunc("/api/agent/connect", h.Connect)
	mux.HandleFunc("/internal/agent/", h.ServeInternal)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	addrs[id] = srv.URL
	return &replica{hub: h, srv: srv}
}

func setup(t *testing.T) (*store.Store, string, string) {
	s, err := store.New(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	token, hash := NewToken()
	c := &store.Cluster{ID: "c1", Name: "edge", APIEndpoint: "agent://c1", Mode: "agent", AgentTokenHash: hash}
	if err := s.CreateCluster(c); err != nil {
		t.Fatal(err)
	}
	return s, c.ID, token
}

func startAgent(t *testing.T, server, clusterID, token, api string) {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	a := &Agent{ServerURL: server, ClusterID: clusterID, Token: token, Version: "test", APIHost: api, Transport: http.DefaultTransport}
	go a.Run(ctx)
}

func waitConnected(t *testing.T, h *Hub, id string) {
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if a := h.Status(id); a != nil && a.AgentVersion == "test" {
			if _, err := h.store.GetAgentSession(id); err == nil {
				return
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("agent did not connect")
}

func TestClientGoThroughAgentAndAcrossReplicas(t *testing.T) {
	s, id, token := setup(t)
	api := fakeAPI(t)
	addrs := map[string]string{}
	a := newReplica(t, s, "replica-a", addrs)
	b := newReplica(t, s, "replica-b", addrs)
	startAgent(t, a.srv.URL, id, token, api.URL)
	waitConnected(t, a.hub, id)

	for name, r := range map[string]*replica{"local": a, "forwarded": b} {
		cs, err := kubernetes.NewForConfig(&rest.Config{Host: "http://kubetide-agent", Transport: r.hub.Transport(id)})
		if err != nil {
			t.Fatal(err)
		}
		nodes, err := cs.CoreV1().Nodes().List(context.Background(), metav1.ListOptions{})
		if err != nil {
			t.Fatalf("%s: list nodes: %v", name, err)
		}
		if len(nodes.Items) != 2 || nodes.Items[1].Name != "node-b" {
			t.Fatalf("%s: unexpected nodes %+v", name, nodes.Items)
		}
	}

	// method, query and body pass through; Kubetide's credentials never reach the cluster
	req, _ := http.NewRequest("POST", "http://x/echo?a=1&b=2", strings.NewReader("hello"))
	req.Header.Set("Authorization", "Bearer kubetide-secret")
	resp, err := b.hub.Transport(id).RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(body) != `POST /echo?a=1&b=2 auth="" body=hello` {
		t.Fatalf("unexpected echo: %s", body)
	}
}

func TestStreamingAndCancel(t *testing.T) {
	s, id, token := setup(t)
	api := fakeAPI(t)
	a := newReplica(t, s, "replica-a", map[string]string{})
	startAgent(t, a.srv.URL, id, token, api.URL)
	waitConnected(t, a.hub, id)

	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, "GET", "http://x/stream", nil)
	resp, err := a.hub.Transport(id).RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	sc := bufio.NewScanner(resp.Body)
	for i := 0; i < 3; i++ {
		if !sc.Scan() || sc.Text() != fmt.Sprintf("line %d", i) {
			t.Fatalf("stream line %d: %q", i, sc.Text())
		}
	}
	cancel()
	done := make(chan struct{})
	go func() { io.Copy(io.Discard, resp.Body); close(done) }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("cancelling the request must end the streamed body")
	}
	resp.Body.Close()

	sess := a.hub.local(id)
	time.Sleep(100 * time.Millisecond)
	sess.mu.Lock()
	open := len(sess.streams)
	sess.mu.Unlock()
	if open != 0 {
		t.Fatalf("cancelled stream must be released, %d open", open)
	}
}

func TestRejectsBadTokenAndReportsDisconnected(t *testing.T) {
	s, id, _ := setup(t)
	a := newReplica(t, s, "replica-a", map[string]string{})
	req, _ := http.NewRequest("GET", a.srv.URL+"/api/agent/connect", nil)
	req.Header.Set("Authorization", "Bearer "+id+".wrong")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("wrong token must be rejected, got %d", resp.StatusCode)
	}
	r, _ := http.NewRequest("GET", "http://x/api/v1/nodes", nil)
	if _, err := a.hub.Transport(id).RoundTrip(r); err != ErrNotConnected {
		t.Fatalf("expected ErrNotConnected, got %v", err)
	}
}
