// Command sandbox-mcp turns a Docker sandbox into an MCP server: a remote
// Linux execution environment for AI agents over Streamable HTTP.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/boxplane/sandbox-mcp/internal/auth"
	"github.com/boxplane/sandbox-mcp/internal/config"
	"github.com/boxplane/sandbox-mcp/internal/sandbox"
	"github.com/boxplane/sandbox-mcp/internal/tools"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))

	cfg, err := config.Load()
	if err != nil {
		logger.Error("config", "err", err)
		os.Exit(1)
	}

	engine, err := sandbox.New(cfg, logger)
	if err != nil {
		logger.Error("engine", "err", err)
		os.Exit(1)
	}

	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           newRootHandler(cfg, engine, logger),
		ReadHeaderTimeout: 15 * time.Second,
	}

	go func() {
		logger.Info("sandbox-mcp listening", "addr", cfg.Addr, "workspace", cfg.WorkspaceDir, "auth", !cfg.DisableAuth)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("http server", "err", err)
			os.Exit(1)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	<-stop
	logger.Info("shutting down")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = srv.Shutdown(ctx)
}

// newRootHandler wires the full HTTP surface: /mcp (request log → auth →
// MCP) and /healthz. Split from main for testability.
func newRootHandler(cfg *config.Config, engine *sandbox.Engine, logger *slog.Logger) http.Handler {
	server := mcp.NewServer(&mcp.Implementation{
		Name:    "sandbox-mcp",
		Version: sandbox.Version,
	}, &mcp.ServerOptions{
		Instructions: `Use this Linux workspace for commands, files and artifacts; the default working directory is /workspace.

Run only quick commands in the foreground. For builds, installs, tests or commands that might outlast the client or proxy timeout, use execute_command with background=true and an explicit timeout_seconds appropriate to the job. Background jobs use a fresh shell; pass cwd and env explicitly instead of relying on session_id.

Save the returned job_id and poll get_command_output with task_id set to that job_id, waiting 1–2 seconds between polls (back off for long jobs). Continue only while status is running. On succeeded, use the result; on failed, timeout or cancelled, report the outcome and output.

An HTTP 502, 504 or client timeout does not prove the command did not run: do not automatically retry a command with side effects. If you have the job_id, use it to check status. If no job_id is known, verify the expected state with a read-only check before deciding whether to retry.`,
		Logger: logger,
	})
	tools.Register(server, engine)

	// Stateless: no Mcp-Session-Id tracking, no hanging GET stream. Every
	// request is self-contained, which is the most client- and proxy-friendly
	// mode: sandbox state lives in the engine (session_id tool argument),
	// not in the MCP transport session. Stateless servers answer GET with
	// 405, per spec, so proxies that dislike long-lived SSE streams are fine.
	mcpHandler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{
		Stateless: true,
	})

	root := http.NewServeMux()
	// requestLogger wraps auth so rejected requests (401/429) are logged too.
	root.Handle("/mcp", requestLogger(engine, auth.Bearer(cfg.Token, logger, mcpHandler)))
	root.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	})
	return root
}
