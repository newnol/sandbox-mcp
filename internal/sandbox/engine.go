// Package sandbox implements the execution engine behind the Sandbox MCP
// server: persistent terminal sessions, async jobs, managed processes,
// filesystem operations, artifacts, packages and system introspection.
package sandbox

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"time"

	"github.com/boxplane/sandbox-mcp/internal/config"
)

// Version is the Sandbox MCP server version.
const Version = "0.1.0"

// Engine is the core of the sandbox. All MCP tools delegate to it.
type Engine struct {
	cfg    *config.Config
	logger *slog.Logger
	start  time.Time

	mu       sync.Mutex
	sessions map[string]*Session
	tasks    map[string]*Task

	auditMu    sync.Mutex
	auditFile  *os.File
	requestsMu sync.Mutex
	requestsFile *os.File

	blocked []*regexp.Regexp
}

// New creates an Engine, prepares its directories and compiles the policy.
func New(cfg *config.Config, logger *slog.Logger) (*Engine, error) {
	e := &Engine{
		cfg:      cfg,
		logger:   logger,
		start:    time.Now(),
		sessions: make(map[string]*Session),
		tasks:    make(map[string]*Task),
	}
	for _, dir := range []string{cfg.WorkspaceDir, cfg.ArtifactsDir, cfg.DataDir, e.UploadsDir(), e.TaskOutputDir()} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("create %s: %w", dir, err)
		}
	}
	auditPath := filepath.Join(cfg.DataDir, "audit.jsonl")
	f, err := os.OpenFile(auditPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return nil, fmt.Errorf("open audit log: %w", err)
	}
	e.auditFile = f
	reqPath := filepath.Join(cfg.DataDir, "requests.jsonl")
	rf, err := os.OpenFile(reqPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return nil, fmt.Errorf("open request log: %w", err)
	}
	e.requestsFile = rf
	for _, p := range cfg.BlockedPatterns {
		re, err := regexp.Compile(p)
		if err != nil {
			return nil, fmt.Errorf("blocked command pattern %q: %w", p, err)
		}
		e.blocked = append(e.blocked, re)
	}
	go e.sessionReaper()
	return e, nil
}

// Config exposes the engine configuration (read-only use).
func (e *Engine) Config() *config.Config { return e.cfg }

// Uptime returns how long the sandbox has been running.
func (e *Engine) Uptime() time.Duration { return time.Since(e.start) }

// auditMaxBytes is the size at which the audit log is rotated.
const auditMaxBytes = 10 * 1024 * 1024

// Audit writes a structured audit record to the audit JSONL file and the app log.
func (e *Engine) Audit(action string, detail map[string]any) {
	rec := map[string]any{
		"ts":     time.Now().UTC().Format(time.RFC3339Nano),
		"action": action,
	}
	for k, v := range detail {
		rec[k] = v
	}
	line, err := jsonMarshal(rec)
	if err != nil {
		e.logger.Error("audit marshal", "err", err)
		return
	}
	e.auditMu.Lock()
	defer e.auditMu.Unlock()
	// Rotate before the log grows without bound: keep one previous file.
	if st, err := e.auditFile.Stat(); err == nil && st.Size() >= auditMaxBytes {
		_ = e.auditFile.Close()
		path := filepath.Join(e.cfg.DataDir, "audit.jsonl")
		_ = os.Rename(path, path+".1")
		f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
		if err != nil {
			e.logger.Error("audit rotate", "err", err)
			return
		}
		e.auditFile = f
	}
	if _, err := e.auditFile.Write(append(line, '\n')); err != nil {
		e.logger.Error("audit write", "err", err)
	}
	e.logger.Info("audit", "action", action, "detail", detail)
}

// LogRequest records every MCP HTTP request (remote, JSON-RPC method,
// response status) to /data/requests.jsonl — the diagnostic trail for
// "which calls actually reached the sandbox".
func (e *Engine) LogRequest(remote, rpcMethod string, status int) {
	rec := map[string]any{
		"ts":     time.Now().UTC().Format(time.RFC3339Nano),
		"remote": remote,
		"method": rpcMethod,
		"status": status,
	}
	line, err := jsonMarshal(rec)
	if err != nil {
		return
	}
	e.requestsMu.Lock()
	defer e.requestsMu.Unlock()
	if st, err := e.requestsFile.Stat(); err == nil && st.Size() >= auditMaxBytes {
		_ = e.requestsFile.Close()
		path := filepath.Join(e.cfg.DataDir, "requests.jsonl")
		_ = os.Rename(path, path+".1")
		nf, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
		if err != nil {
			e.requestsFile = nil
			return
		}
		e.requestsFile = nf
	}
	_, _ = e.requestsFile.Write(append(line, '\n'))
}

// CheckPolicy returns an error when the command matches a blocked pattern.
func (e *Engine) CheckPolicy(command string) error {
	for _, re := range e.blocked {
		if re.MatchString(command) {
			return fmt.Errorf("command rejected by sandbox policy (matches pattern %q)", re.String())
		}
	}
	return nil
}

// truncateBytes trims b to at most max bytes from the end and reports whether
// it trimmed anything.
func truncateBytes(b []byte, max int64) ([]byte, bool) {
	if int64(len(b)) <= max {
		return b, false
	}
	return b[int64(len(b))-max:], true
}
