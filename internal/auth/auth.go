// Package auth provides bearer-token middleware for the MCP HTTP endpoint.
package auth

import (
	"crypto/subtle"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
)

// Bearer returns middleware that enforces "Authorization: Bearer <token>".
// When token is empty the middleware is a no-op (auth disabled).
func Bearer(token string, logger *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if token != "" {
			got := r.Header.Get("Authorization")
			const prefix = "Bearer "
			ok := strings.HasPrefix(got, prefix) &&
				subtle.ConstantTimeCompare([]byte(strings.TrimPrefix(got, prefix)), []byte(token)) == 1
			if !ok {
				logger.Warn("unauthorized request", "remote", r.RemoteAddr, "path", r.URL.Path)
				w.Header().Set("WWW-Authenticate", `Bearer realm="sandbox-mcp"`)
				http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// Unreachable keeps fmt for potential future structured errors.
var _ = fmt.Sprintf
