package tunnel

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

var ErrClosed = errors.New("agent disconnected")

const (
	pingEvery  = 20 * time.Second
	readWait   = 60 * time.Second
	writeWait  = 30 * time.Second
	streamBuf  = 256              // data frames buffered per response before the stream is aborted
	streamWait = 30 * time.Second // how long a slow reader may hold back the connection
)

// Session is the server side of one agent connection.
type Session struct {
	ClusterID    string
	AgentVersion string
	RemoteAddr   string
	ConnectedAt  time.Time

	conn *websocket.Conn
	wmu  sync.Mutex

	mu      sync.Mutex
	next    uint64
	streams map[uint64]*stream

	done      chan struct{}
	closeOnce sync.Once
}

type stream struct {
	resp   chan Frame
	chunks chan []byte

	mu  sync.Mutex
	err error // why the body ended (nil = io.EOF)
	fin bool
}

func newSession(clusterID string, conn *websocket.Conn) *Session {
	return &Session{
		ClusterID: clusterID, RemoteAddr: conn.RemoteAddr().String(), ConnectedAt: time.Now(),
		conn: conn, streams: map[uint64]*stream{}, done: make(chan struct{}),
	}
}

// Done is closed when the connection ends.
func (s *Session) Done() <-chan struct{} { return s.done }

func (s *Session) write(f Frame) error {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	_ = s.conn.SetWriteDeadline(time.Now().Add(writeWait))
	return s.conn.WriteJSON(f)
}

func (s *Session) Close() {
	s.closeOnce.Do(func() {
		close(s.done)
		_ = s.conn.Close()
		s.mu.Lock()
		for id, st := range s.streams {
			st.finish(ErrClosed)
			delete(s.streams, id)
		}
		s.mu.Unlock()
	})
}

// serve reads frames until the connection ends. hello is called with the first frame.
func (s *Session) serve() {
	defer s.Close()
	_ = s.conn.SetReadDeadline(time.Now().Add(readWait))
	s.conn.SetPongHandler(func(string) error { return s.conn.SetReadDeadline(time.Now().Add(readWait)) })
	go func() {
		t := time.NewTicker(pingEvery)
		defer t.Stop()
		for {
			select {
			case <-s.done:
				return
			case <-t.C:
				s.wmu.Lock()
				err := s.conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(writeWait))
				s.wmu.Unlock()
				if err != nil {
					s.Close()
					return
				}
			}
		}
	}()

	for {
		var f Frame
		if err := s.conn.ReadJSON(&f); err != nil {
			return
		}
		_ = s.conn.SetReadDeadline(time.Now().Add(readWait))
		switch f.Type {
		case FrameHello:
			s.AgentVersion = f.Version
		case FrameResp:
			if st := s.get(f.ID); st != nil {
				select {
				case st.resp <- f:
				default:
				}
			}
		case FrameData:
			st := s.get(f.ID)
			if st == nil {
				continue
			}
			select {
			case st.chunks <- f.Body:
			default:
				// the reader is behind: wait a little, then give up on this stream rather than
				// stalling every other request on the connection
				select {
				case st.chunks <- f.Body:
				case <-time.After(streamWait):
					s.abort(f.ID, errors.New("tunnel: response reader too slow"))
				}
			}
		case FrameEnd:
			if st := s.remove(f.ID); st != nil {
				var err error
				if f.Error != "" {
					err = errors.New(f.Error)
				}
				st.finish(err)
			}
		}
	}
}

func (s *Session) get(id uint64) *stream {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.streams[id]
}

func (s *Session) remove(id uint64) *stream {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.streams[id]
	delete(s.streams, id)
	return st
}

func (s *Session) abort(id uint64, err error) {
	if st := s.remove(id); st != nil {
		st.finish(err)
		_ = s.write(Frame{Type: FrameCancel, ID: id})
	}
}

func (st *stream) finish(err error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.fin {
		return
	}
	st.fin, st.err = true, err
	close(st.chunks)
}

// RoundTrip sends one HTTP request through the agent.
func (s *Session) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Header.Get("Upgrade") != "" {
		return nil, fmt.Errorf("tunnel: protocol upgrades (exec, port-forward) are not supported through the agent")
	}
	var body []byte
	if req.Body != nil {
		b, err := io.ReadAll(io.LimitReader(req.Body, MaxRequestBody+1))
		_ = req.Body.Close()
		if err != nil {
			return nil, err
		}
		if len(b) > MaxRequestBody {
			return nil, fmt.Errorf("tunnel: request body larger than %d bytes", MaxRequestBody)
		}
		body = b
	}

	st := &stream{resp: make(chan Frame, 1), chunks: make(chan []byte, streamBuf)}
	s.mu.Lock()
	select {
	case <-s.done:
		s.mu.Unlock()
		return nil, ErrClosed
	default:
	}
	s.next++
	id := s.next
	s.streams[id] = st
	s.mu.Unlock()

	path := req.URL.EscapedPath()
	if req.URL.RawQuery != "" {
		path += "?" + req.URL.RawQuery
	}
	if err := s.write(Frame{Type: FrameReq, ID: id, Method: req.Method, Path: path, Header: CleanHeader(req.Header), Body: body}); err != nil {
		s.remove(id)
		s.Close()
		return nil, ErrClosed
	}

	ctx := req.Context()
	var f Frame
	select {
	case f = <-st.resp:
	case <-ctx.Done():
		s.abort(id, ctx.Err())
		return nil, ctx.Err()
	case <-s.done:
		return nil, ErrClosed
	}
	if f.Error != "" {
		s.remove(id)
		return nil, fmt.Errorf("agent: %s", f.Error)
	}

	b := &body_{s: s, id: id, st: st}
	// a caller that cancels mid-body (stopped watch) frees the agent side too
	b.stop = context.AfterFunc(ctx, func() { s.abort(id, ctx.Err()) })
	return &http.Response{
		Status: fmt.Sprintf("%d %s", f.Status, http.StatusText(f.Status)), StatusCode: f.Status,
		Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1,
		Header: f.Header, Body: b, ContentLength: -1, Request: req,
	}, nil
}

// body_ streams a response's data frames.
type body_ struct {
	s    *Session
	id   uint64
	st   *stream
	buf  bytes.Reader
	stop func() bool
	once sync.Once
}

func (b *body_) Read(p []byte) (int, error) {
	for b.buf.Len() == 0 {
		chunk, ok := <-b.st.chunks
		if !ok {
			b.st.mu.Lock()
			err := b.st.err
			b.st.mu.Unlock()
			if err == nil {
				err = io.EOF
			}
			return 0, err
		}
		b.buf.Reset(chunk)
	}
	return b.buf.Read(p)
}

func (b *body_) Close() error {
	b.once.Do(func() {
		b.stop()
		b.s.abort(b.id, errors.New("closed")) // no-op if the body already ended
	})
	return nil
}
