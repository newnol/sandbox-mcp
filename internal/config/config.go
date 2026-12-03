// Package config loads Sandbox MCP server configuration from the environment.
package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config holds all runtime configuration for the Sandbox MCP server.
type Config struct {
	// Token is the bearer token required on every MCP request.
	Token string
	// DisableAuth turns off bearer-token checking (testing only).
	DisableAuth bool

	// Addr is the HTTP listen address (":8080").
	Addr string

	// WorkspaceDir is the default working directory for sessions and commands.
	WorkspaceDir string
	// ArtifactsDir stores uploaded/downloaded artifacts.
	ArtifactsDir string
	// DataDir stores audit logs and task metadata.
	DataDir string

	// DefaultTimeout is the default per-command timeout.
	DefaultTimeout time.Duration
	// MaxTimeout caps user-requested timeouts.
	MaxTimeout time.Duration

	// MaxOutputBytes caps output returned by terminal/file tools.
	MaxOutputBytes int64
	// MaxSessionBufferBytes caps per-session pending output before trimming.
	MaxSessionBufferBytes int64
	// MaxArtifactBytes caps artifact upload/download size.
	MaxArtifactBytes int64

	// SessionIdleTTL reaps idle terminal sessions after this duration.
	SessionIdleTTL time.Duration

	// BlockedPatterns are regex patterns; matching commands are refused.
	BlockedPatterns []string
}

func envStr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func envDur(key string, def time.Duration) time.Duration {
	if v := os.Getenv(key); v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			return d
		}
	}
	return def
}

func envInt64(key string, def int64) int64 {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			return n
		}
	}
	return def
}

func envBool(key string) bool {
	v := strings.ToLower(os.Getenv(key))
	return v == "1" || v == "true" || v == "yes"
}

// Load builds a Config from environment variables, applying defaults.
func Load() (*Config, error) {
	cfg := &Config{
		Token:                 os.Getenv("SANDBOX_TOKEN"),
		DisableAuth:           envBool("SANDBOX_DISABLE_AUTH"),
		Addr:                  envStr("SANDBOX_ADDR", ":8080"),
		WorkspaceDir:          envStr("SANDBOX_WORKSPACE_DIR", "/workspace"),
		ArtifactsDir:          envStr("SANDBOX_ARTIFACTS_DIR", "/artifacts"),
		DataDir:               envStr("SANDBOX_DATA_DIR", "/data"),
		DefaultTimeout:        envDur("SANDBOX_DEFAULT_TIMEOUT", 2*time.Minute),
		MaxTimeout:            envDur("SANDBOX_MAX_TIMEOUT", 15*time.Minute),
		MaxOutputBytes:        envInt64("SANDBOX_MAX_OUTPUT_BYTES", 256*1024),
		MaxSessionBufferBytes: envInt64("SANDBOX_MAX_SESSION_BUFFER_BYTES", 2*1024*1024),
		MaxArtifactBytes:      envInt64("SANDBOX_MAX_ARTIFACT_BYTES", 50*1024*1024),
		SessionIdleTTL:        envDur("SANDBOX_SESSION_IDLE_TTL", 30*time.Minute),
		BlockedPatterns:       parseList(os.Getenv("SANDBOX_BLOCKED_COMMANDS")),
	}
	// Sensible default policy when the operator does not provide one.
	if os.Getenv("SANDBOX_BLOCKED_COMMANDS") == "" {
		cfg.BlockedPatterns = []string{
			`\b(shutdown|reboot|halt|poweroff)\b`,
			`\brm\s+(-[a-zA-Z]+\s+)*/(\s|$)`,
		}
	}
	if !cfg.DisableAuth && cfg.Token == "" {
		return nil, fmt.Errorf("SANDBOX_TOKEN must be set (or set SANDBOX_DISABLE_AUTH=true for testing)")
	}
	return cfg, nil
}

func parseList(s string) []string {
	var out []string
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(part)
		if part != "" {
			out = append(out, part)
		}
	}
	return out
}
