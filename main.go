// Command sandbox-mcp turns a Docker sandbox into an MCP server: a remote
// Linux execution environment for AI agents over Streamable HTTP.
package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"regexp"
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

	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           root,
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
