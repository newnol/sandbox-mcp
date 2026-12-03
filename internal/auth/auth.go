// Package auth provides bearer-token middleware for the MCP HTTP endpoint.
package auth

import (
	"crypto/subtle"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Rate limiter for failed authentication attempts: per client IP, at most
// maxFails failures within failWindow; further requests are rejected with
// 429 until the window slides past them.
const (
	maxFails   = 10
	failWindow = time.Minute
)

type failLimiter struct {
	mu    sync.Mutex
	fails map[string][]time.Time
}

func (f *failLimiter) tooMany(ip string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fails == nil {
		f.fails = make(map[string][]time.Time)
		return false
	}
	now := time.Now()
	cutoff := now.Add(-failWindow)
	kept := f.fails[ip][:0]
	for _, t := range f.fails[ip] {
		if t.After(cutoff) {
			kept = append(kept, t)
		}
	}
	f.fails[ip] = kept
	return len(kept) >= maxFails
}

func (f *failLimiter) record(ip string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fails == nil {
		f.fails = make(map[string][]time.Time)
	}
	f.fails[ip] = append(f.fails[ip], time.Now())
}

// Bearer returns middleware that enforces "Authorization: Bearer <token>".
// When token is empty the middleware is a no-op (auth disabled).
func Bearer(token string, logger *slog.Logger, next http.Handler) http.Handler {
	limiter := &failLimiter{}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if token != "" {
			ip, _, _ := net.SplitHostPort(r.RemoteAddr)
			if limiter.tooMany(ip) {
				http.Error(w, `{"error":"too many failed attempts"}`, http.StatusTooManyRequests)
				return
			}
			got := r.Header.Get("Authorization")
			const prefix = "Bearer "
			ok := strings.HasPrefix(got, prefix) &&
				subtle.ConstantTimeCompare([]byte(strings.TrimPrefix(got, prefix)), []byte(token)) == 1
			if !ok {
				limiter.record(ip)
				logger.Warn("unauthorized request", "remote", r.RemoteAddr, "path", r.URL.Path)
				w.Header().Set("WWW-Authenticate", `Bearer realm="sandbox-mcp"`)
				http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}
