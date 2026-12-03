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
		Instructions: "A full Linux sandbox. Use execute_command (with session_id for a persistent terminal), filesystem tools and artifact tools to work inside it. The default working directory is /workspace.",
		Logger:       logger,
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
