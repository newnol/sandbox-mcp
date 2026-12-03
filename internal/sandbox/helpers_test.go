package sandbox

import (
	"encoding/base64"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/boxplane/sandbox-mcp/internal/config"
)

var b64Std = base64.StdEncoding

// newTestEngine returns an engine rooted in temp dirs, with production-like
// defaults for the limits.
func newTestEngine(t *testing.T) (*Engine, *config.Config) {
	t.Helper()
	base := t.TempDir()
	cfg := &config.Config{
		Token:                 "test-token",
		WorkspaceDir:          filepath.Join(base, "workspace"),
		ArtifactsDir:          filepath.Join(base, "artifacts"),
		DataDir:               filepath.Join(base, "data"),
		DefaultTimeout:        10 * time.Second,
		MaxTimeout:            30 * time.Second,
		MaxOutputBytes:        64 * 1024,
		MaxSessionBufferBytes: 128 * 1024,
		MaxArtifactBytes:      1024 * 1024,
		SessionIdleTTL:        time.Hour,
	}
	return mustEngine(t, cfg), cfg
}

func mustEngine(t *testing.T, cfg *config.Config) *Engine {
	t.Helper()
	e, err := New(cfg, slog.New(slog.NewTextHandler(&discardWriter{}, nil)))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { _ = e.auditFile.Close(); _ = e.requestsFile.Close() })
	return e
}

type discardWriter struct{}

func (discardWriter) Write(p []byte) (int, error) { return len(p), nil }

func base64Encode(s string) string { return b64Std.EncodeToString([]byte(s)) }

func base64Decode(t *testing.T, s string) string {
	t.Helper()
	b, err := b64Std.DecodeString(s)
	if err != nil {
		t.Fatalf("base64 decode: %v", err)
	}
	return string(b)
}
