package tunnel

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// Agent runs inside a cluster: it keeps a connection to Kubetide and executes the requests
// it receives against the local API server.
type Agent struct {
	ServerURL string // Kubetide base URL, http(s)://...
	ClusterID string
	Token     string
	Version   string

	APIHost   string            // e.g. https://10.43.0.1:443
	Transport http.RoundTripper // authenticates as the agent's service account

	// Dialer may be replaced (tests).
	Dialer *websocket.Dialer
}

// Run connects and reconnects (with backoff) until ctx ends.
func (a *Agent) Run(ctx context.Context) {
	backoff := time.Second
	for ctx.Err() == nil {
		start := time.Now()
		err := a.session(ctx)
		if ctx.Err() != nil {
			return
		}
		if time.Since(start) > time.Minute {
			backoff = time.Second // the connection was healthy for a while
		}
		log.Printf("agent: connection to %s ended: %v — reconnecting in %s", a.ServerURL, err, backoff)
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		if backoff *= 2; backoff > 30*time.Second {
			backoff = 30 * time.Second
		}
	}
}

func (a *Agent) wsURL() string {
	u := strings.TrimRight(a.ServerURL, "/")
	switch {
	case strings.HasPrefix(u, "https://"):
		u = "wss://" + strings.TrimPrefix(u, "https://")
	case strings.HasPrefix(u, "http://"):
		u = "ws://" + strings.TrimPrefix(u, "http://")
	}
	return u + "/api/agent/connect"
}

func (a *Agent) session(ctx context.Context) error {
	d := a.Dialer
	if d == nil {
		d = &websocket.Dialer{HandshakeTimeout: 15 * time.Second, ReadBufferSize: 64 << 10, WriteBufferSize: 64 << 10, Proxy: http.ProxyFromEnvironment}
	}
	hdr := http.Header{"Authorization": {"Bearer " + a.ClusterID + "." + a.Token}}
	conn, resp, err := d.DialContext(ctx, a.wsURL(), hdr)
	if err != nil {
		if resp != nil {
			return fmt.Errorf("%w (HTTP %d)", err, resp.StatusCode)
		}
		return err
	}
	defer conn.Close()
	conn.SetReadLimit(ChunkSize*2 + MaxRequestBody)
	log.Printf("agent: connected to %s", a.ServerURL)

	var wmu sync.Mutex
	write := func(f Frame) error {
		wmu.Lock()
		defer wmu.Unlock()
		_ = conn.SetWriteDeadline(time.Now().Add(writeWait))
		return conn.WriteJSON(f)
	}
	if err := write(Frame{Type: FrameHello, Version: a.Version}); err != nil {
		return err
	}

	// Kubetide pings every 20 s; silence for longer means the connection is gone
	_ = conn.SetReadDeadline(time.Now().Add(readWait))
	conn.SetPingHandler(func(data string) error {
		_ = conn.SetReadDeadline(time.Now().Add(readWait))
		wmu.Lock()
		defer wmu.Unlock()
		return conn.WriteControl(websocket.PongMessage, []byte(data), time.Now().Add(writeWait))
	})

	sctx, cancelAll := context.WithCancel(ctx)
	defer cancelAll()
	go func() { <-sctx.Done(); _ = conn.Close() }()

	var mu sync.Mutex
	inflight := map[uint64]context.CancelFunc{}
	for {
		var f Frame
		if err := conn.ReadJSON(&f); err != nil {
			return err
		}
		switch f.Type {
		case FrameReq:
			rctx, cancel := context.WithCancel(sctx)
			mu.Lock()
			inflight[f.ID] = cancel
			mu.Unlock()
			go func(f Frame) {
				a.handle(rctx, f, write)
				cancel()
				mu.Lock()
				delete(inflight, f.ID)
				mu.Unlock()
			}(f)
		case FrameCancel:
			mu.Lock()
			if c := inflight[f.ID]; c != nil {
				c()
			}
			mu.Unlock()
		}
	}
}

func (a *Agent) handle(ctx context.Context, f Frame, write func(Frame) error) {
	req, err := http.NewRequestWithContext(ctx, f.Method, strings.TrimRight(a.APIHost, "/")+f.Path, bytes.NewReader(f.Body))
	if err != nil {
		_ = write(Frame{Type: FrameResp, ID: f.ID, Error: err.Error()})
		return
	}
	req.Header = CleanHeader(f.Header)
	resp, err := a.Transport.RoundTrip(req)
	if err != nil {
		_ = write(Frame{Type: FrameResp, ID: f.ID, Error: err.Error()})
		return
	}
	defer resp.Body.Close()
	if err := write(Frame{Type: FrameResp, ID: f.ID, Status: resp.StatusCode, Header: CleanHeader(resp.Header)}); err != nil {
		return
	}
	buf := make([]byte, ChunkSize)
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if err := write(Frame{Type: FrameData, ID: f.ID, Body: append([]byte(nil), buf[:n]...)}); err != nil {
				return
			}
		}
		if rerr != nil {
			end := Frame{Type: FrameEnd, ID: f.ID}
			if !errors.Is(rerr, io.EOF) && ctx.Err() == nil {
				end.Error = rerr.Error()
			}
			_ = write(end)
			return
		}
	}
}
