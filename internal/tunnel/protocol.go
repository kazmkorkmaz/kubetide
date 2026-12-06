// Package tunnel lets Kubetide reach clusters whose API server it cannot connect to (private
// networks, behind NAT). A small agent inside the cluster dials out to Kubetide over a
// WebSocket; Kubernetes API requests then travel through that connection.
//
// Requests are multiplexed by ID and bodies stream in chunks, so long-running requests
// (watches, log follows) work and several requests share one connection:
//
//	server → agent  req     {id, method, path, header, body}
//	agent  → server resp    {id, status, header}            or {id, error}
//	agent  → server data    {id, body}                      (any number)
//	agent  → server end     {id, error?}
//	server → agent  cancel  {id}                            (caller gave up)
//	agent  → server hello   {version}                       (once, after connecting)
//
// On the server side a Transport (http.RoundTripper) is plugged into the cluster's
// rest.Config, so every client-go call works unchanged.
package tunnel

import (
	"net/http"
	"strings"
)

const (
	FrameHello  = "hello"
	FrameReq    = "req"
	FrameResp   = "resp"
	FrameData   = "data"
	FrameEnd    = "end"
	FrameCancel = "cancel"

	// ChunkSize is the largest body piece in one data frame.
	ChunkSize = 64 << 10
	// MaxRequestBody caps request bodies sent to the agent (Kubernetes objects are small).
	MaxRequestBody = 16 << 20
)

type Frame struct {
	Type    string      `json:"t"`
	ID      uint64      `json:"id,omitempty"`
	Method  string      `json:"m,omitempty"`
	Path    string      `json:"p,omitempty"` // path with raw query
	Header  http.Header `json:"h,omitempty"`
	Body    []byte      `json:"b,omitempty"`
	Status  int         `json:"s,omitempty"`
	Error   string      `json:"e,omitempty"`
	Version string      `json:"v,omitempty"`
}

var hopHeaders = map[string]bool{
	"Connection": true, "Keep-Alive": true, "Proxy-Authenticate": true, "Proxy-Authorization": true,
	"Te": true, "Trailer": true, "Transfer-Encoding": true, "Upgrade": true, "Content-Length": true,
}

// CleanHeader copies h without hop-by-hop headers and credentials (the agent authenticates
// with its own service account).
func CleanHeader(h http.Header) http.Header {
	out := http.Header{}
	for k, v := range h {
		ck := http.CanonicalHeaderKey(k)
		if hopHeaders[ck] || ck == "Authorization" || strings.HasPrefix(ck, "X-Kubetide-") {
			continue
		}
		out[ck] = append([]string(nil), v...)
	}
	return out
}
