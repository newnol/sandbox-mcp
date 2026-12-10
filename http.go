package main

import (
	"bytes"
	"io"
	"net/http"
	"regexp"

	"github.com/boxplane/sandbox-mcp/internal/sandbox"
)

// rpcMethodRe extracts the JSON-RPC method name from the head of a request
// body (enough for diagnostics; no full unmarshal of large tool payloads).
var rpcMethodRe = regexp.MustCompile(`"method"\s*:\s*"([a-zA-Z_/]+)"`)

// statusRecorder captures the response status for request logging.
type statusRecorder struct {
	http.ResponseWriter
	code int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.code = code
	r.ResponseWriter.WriteHeader(code)
}

// Unwrap preserves optional HTTP capabilities such as SSE flushing through
// http.ResponseController while keeping status logging on the outer writer.
func (r *statusRecorder) Unwrap() http.ResponseWriter {
	return r.ResponseWriter
}

// requestLogger peeks at the JSON-RPC method of each MCP request and records
// remote, method and response status in the sandbox request log.
func requestLogger(engine *sandbox.Engine, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method := ""
		if r.Body != nil {
			head := make([]byte, 4096)
			n, _ := io.ReadFull(r.Body, head)
			r.Body = io.NopCloser(io.MultiReader(bytes.NewReader(head[:n]), r.Body))
			if m := rpcMethodRe.FindSubmatch(head[:n]); m != nil {
				method = string(m[1])
			}
		}
		rec := &statusRecorder{ResponseWriter: w, code: 200}
		next.ServeHTTP(rec, r)
		engine.LogRequest(r.RemoteAddr, method, rec.code)
	})
}

var _ = io.EOF
