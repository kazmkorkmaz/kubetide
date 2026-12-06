package tunnel

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/kubetide/kubetide/internal/store"
)

const (
	sessionTouchEvery = 20 * time.Second
	sessionStaleAfter = 60 * time.Second
	internalHeader    = "X-Kubetide-Internal"
	internalPrefix    = "/internal/agent/"
)

// Hub holds the agent connections of this replica and routes requests for agent clusters:
// to the local connection, or — when the agent is connected to another replica — to that
// replica's internal proxy endpoint.
type Hub struct {
	store     *store.Store
	replicaID string
	secret    string
	addrOf    func(replicaID string) (string, error)

	// OnConnect runs (in its own goroutine) when an agent connects.
	OnConnect func(clusterID string)

	mu       sync.RWMutex
	sessions map[string]*Session

	// sessions held by other replicas, refreshed every few seconds (avoids a database query
	// per request and per scheduling round)
	remoteMu sync.RWMutex
	remote   map[string]store.AgentSession

	forward *http.Client
}

func NewHub(s *store.Store, replicaID, internalSecret string, addrOf func(string) (string, error)) *Hub {
	return &Hub{
		store: s, replicaID: replicaID, secret: internalSecret, addrOf: addrOf,
		sessions: map[string]*Session{}, remote: map[string]store.AgentSession{},
		forward: &http.Client{Transport: &http.Transport{MaxIdleConnsPerHost: 64, IdleConnTimeout: 90 * time.Second}},
	}
}

// NewToken returns a new agent token and the hash to store.
func NewToken() (token, hash string) {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	token = hex.EncodeToString(b)
	return token, HashToken(token)
}

func HashToken(token string) string {
	h := sha256.Sum256([]byte(token))
	return hex.EncodeToString(h[:])
}

var upgrader = websocket.Upgrader{
	ReadBufferSize: 64 << 10, WriteBufferSize: 64 << 10,
	CheckOrigin: func(*http.Request) bool { return true }, // agents are not browsers; auth is the token
}

// Connect is the endpoint agents dial: Authorization: Bearer <clusterID>.<token>.
func (h *Hub) Connect(w http.ResponseWriter, r *http.Request) {
	cred := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	clusterID, token, ok := strings.Cut(cred, ".")
	if !ok || clusterID == "" || token == "" {
		http.Error(w, "missing agent credentials", http.StatusUnauthorized)
		return
	}
	c, err := h.store.GetCluster(clusterID)
	if err != nil || c.Mode != "agent" || c.AgentTokenHash == "" ||
		subtle.ConstantTimeCompare([]byte(HashToken(token)), []byte(c.AgentTokenHash)) != 1 {
		http.Error(w, "invalid agent credentials", http.StatusUnauthorized)
		return
	}
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	conn.SetReadLimit(ChunkSize*2 + MaxRequestBody)

	s := newSession(clusterID, conn)
	if fwd := r.Header.Get("X-Forwarded-For"); fwd != "" {
		s.RemoteAddr = strings.TrimSpace(strings.Split(fwd, ",")[0])
	}
	h.mu.Lock()
	old := h.sessions[clusterID]
	h.sessions[clusterID] = s
	h.mu.Unlock()
	if old != nil {
		old.Close() // the agent reconnected; the previous connection is dead
	}
	log.Printf("agent connected: cluster %s (%s) from %s", c.Name, clusterID, s.RemoteAddr)

	go func() {
		// wait briefly for the hello frame so the session record has the agent version
		time.Sleep(500 * time.Millisecond)
		h.record(s)
		if h.OnConnect != nil {
			h.OnConnect(clusterID)
		}
		t := time.NewTicker(sessionTouchEvery)
		defer t.Stop()
		for {
			select {
			case <-s.Done():
				return
			case <-t.C:
				h.store.TouchAgentSession(clusterID, h.replicaID)
			}
		}
	}()

	s.serve() // until the connection ends

	h.mu.Lock()
	if h.sessions[clusterID] == s {
		delete(h.sessions, clusterID)
		h.store.DeleteAgentSession(clusterID, h.replicaID)
	}
	h.mu.Unlock()
	log.Printf("agent disconnected: cluster %s", clusterID)
}

func (h *Hub) record(s *Session) {
	_ = h.store.SaveAgentSession(&store.AgentSession{
		ClusterID: s.ClusterID, ReplicaID: h.replicaID, AgentVersion: s.AgentVersion,
		RemoteAddr: s.RemoteAddr, ConnectedAt: s.ConnectedAt, LastSeen: time.Now(),
	})
}

func (h *Hub) local(clusterID string) *Session {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.sessions[clusterID]
}

// HasLocal reports whether the cluster's agent is connected to this replica.
func (h *Hub) HasLocal(clusterID string) bool { return h.local(clusterID) != nil }

// Status describes a cluster's agent connection (nil when not connected). Connections on
// other replicas are known from a snapshot refreshed every few seconds.
func (h *Hub) Status(clusterID string) *store.AgentSession {
	if s := h.local(clusterID); s != nil {
		return &store.AgentSession{ClusterID: clusterID, ReplicaID: h.replicaID, AgentVersion: s.AgentVersion,
			RemoteAddr: s.RemoteAddr, ConnectedAt: s.ConnectedAt, LastSeen: time.Now()}
	}
	h.remoteMu.RLock()
	a, ok := h.remote[clusterID]
	h.remoteMu.RUnlock()
	if !ok || a.ReplicaID == h.replicaID || time.Since(a.LastSeen) > sessionStaleAfter {
		return nil
	}
	return &a
}

// lookup is Status with a database read when the snapshot does not know the session yet
// (an agent that connected to another replica a moment ago).
func (h *Hub) lookup(clusterID string) *store.AgentSession {
	if a := h.Status(clusterID); a != nil {
		return a
	}
	a, err := h.store.GetAgentSession(clusterID)
	if err != nil || a.ReplicaID == h.replicaID || time.Since(a.LastSeen) > sessionStaleAfter {
		return nil
	}
	return a
}

func (h *Hub) refreshRemote() {
	as, err := h.store.ListAgentSessions()
	if err != nil {
		return
	}
	m := make(map[string]store.AgentSession, len(as))
	for _, a := range as {
		m[a.ClusterID] = a
	}
	h.remoteMu.Lock()
	h.remote = m
	h.remoteMu.Unlock()
}

// Disconnect drops the cluster's agent connection on this replica (token rotated or
// cluster deleted). Connections on other replicas fail their next authentication.
func (h *Hub) Disconnect(clusterID string) {
	if s := h.local(clusterID); s != nil {
		s.Close()
	}
}

var ErrNotConnected = errors.New("the cluster's Kubetide agent is not connected")

// Transport routes a cluster's API requests through its agent.
func (h *Hub) Transport(clusterID string) http.RoundTripper {
	return roundTripper(func(req *http.Request) (*http.Response, error) {
		if s := h.local(clusterID); s != nil {
			return s.RoundTrip(req)
		}
		a := h.lookup(clusterID)
		if a == nil {
			return nil, ErrNotConnected
		}
		return h.forwardTo(a.ReplicaID, clusterID, req)
	})
}

type roundTripper func(*http.Request) (*http.Response, error)

func (f roundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// forwardTo sends the request to the replica holding the agent connection.
func (h *Hub) forwardTo(replicaID, clusterID string, req *http.Request) (*http.Response, error) {
	addr, err := h.addrOf(replicaID)
	if err != nil {
		return nil, fmt.Errorf("%w (%v)", ErrNotConnected, err)
	}
	u := strings.TrimRight(addr, "/") + internalPrefix + clusterID + "/proxy" + req.URL.EscapedPath()
	if req.URL.RawQuery != "" {
		u += "?" + req.URL.RawQuery
	}
	out, err := http.NewRequestWithContext(req.Context(), req.Method, u, req.Body)
	if err != nil {
		return nil, err
	}
	out.Header = CleanHeader(req.Header)
	out.Header.Set(internalHeader, h.secret)
	return h.forward.Do(out)
}

// ServeInternal is the endpoint other replicas forward agent requests to:
// /internal/agent/{clusterID}/proxy/<api path>.
func (h *Hub) ServeInternal(w http.ResponseWriter, r *http.Request) {
	if subtle.ConstantTimeCompare([]byte(r.Header.Get(internalHeader)), []byte(h.secret)) != 1 {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	rest := strings.TrimPrefix(r.URL.Path, internalPrefix)
	clusterID, path, ok := strings.Cut(rest, "/proxy")
	if !ok {
		http.NotFound(w, r)
		return
	}
	s := h.local(clusterID)
	if s == nil {
		http.Error(w, ErrNotConnected.Error(), http.StatusBadGateway)
		return
	}
	req, err := http.NewRequestWithContext(r.Context(), r.Method, "http://agent"+path, r.Body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	req.URL.RawQuery = r.URL.RawQuery
	req.Header = CleanHeader(r.Header)
	resp, err := s.RoundTrip(req)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	for k, v := range resp.Header {
		w.Header()[k] = v
	}
	w.WriteHeader(resp.StatusCode)
	flusher, _ := w.(http.Flusher)
	buf := make([]byte, ChunkSize)
	for {
		n, err := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				return
			}
			if flusher != nil {
				flusher.Flush() // watches must not wait for a full buffer
			}
		}
		if err != nil {
			if err != io.EOF {
				log.Printf("tunnel: forwarded response of %s ended: %v", clusterID, err)
			}
			return
		}
	}
}

// Run removes this replica's stale session records (from before a restart), keeps the
// snapshot of other replicas' sessions fresh, and closes all connections at shutdown.
func (h *Hub) Run(ctx context.Context) {
	if as, err := h.store.ListAgentSessions(); err == nil {
		for _, a := range as {
			if a.ReplicaID == h.replicaID && !h.HasLocal(a.ClusterID) {
				h.store.DeleteAgentSession(a.ClusterID, h.replicaID)
			}
		}
	}
	h.refreshRemote()
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for running := true; running; {
		select {
		case <-ctx.Done():
			running = false
		case <-t.C:
			h.refreshRemote()
		}
	}
	h.mu.Lock()
	for id, s := range h.sessions {
		s.Close()
		h.store.DeleteAgentSession(id, h.replicaID)
	}
	h.mu.Unlock()
}
