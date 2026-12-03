package auth

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
)

func okHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("mcp"))
	})
}

func do(t *testing.T, h http.Handler, token string) int {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Code
}

func TestBearerRejectsWrongAndMissingToken(t *testing.T) {
	h := Bearer("secret", slog.New(slog.NewTextHandler(&discard{}, nil)), okHandler())
	for _, tok := range []string{"", "wrong", "secret ", "bearer secret"} {
		if code := do(t, h, tok); code != http.StatusUnauthorized {
			t.Errorf("token %q: got %d, want 401", tok, code)
		}
	}
}

func TestBearerAcceptsRightToken(t *testing.T) {
	h := Bearer("secret", slog.New(slog.NewTextHandler(&discard{}, nil)), okHandler())
	if code := do(t, h, "secret"); code != http.StatusOK {
		t.Errorf("got %d, want 200", code)
	}
}

func TestBearerEmptyTokenDisablesAuth(t *testing.T) {
	h := Bearer("", slog.New(slog.NewTextHandler(&discard{}, nil)), okHandler())
	if code := do(t, h, ""); code != http.StatusOK {
		t.Errorf("auth disabled: got %d, want 200", code)
	}
}

func TestBearerRateLimitsFailures(t *testing.T) {
	h := Bearer("secret", slog.New(slog.NewTextHandler(&discard{}, nil)), okHandler())
	// 10 failures allowed, the 11th is throttled with 429.
	for i := 0; i < 10; i++ {
		if code := do(t, h, "wrong"); code != http.StatusUnauthorized {
			t.Fatalf("fail %d: got %d, want 401", i+1, code)
		}
	}
	if code := do(t, h, "wrong"); code != http.StatusTooManyRequests {
		t.Errorf("11th failure: got %d, want 429", code)
	}
	// the correct token is also blocked while the IP is throttled — that is
	// the documented tradeoff of a per-IP limiter.
	if code := do(t, h, "secret"); code != http.StatusTooManyRequests {
		t.Errorf("valid token while throttled: got %d, want 429", code)
	}
}

type discard struct{}

func (discard) Write(p []byte) (int, error) { return len(p), nil }
