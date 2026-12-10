package main

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/boxplane/sandbox-mcp/internal/config"
	"github.com/boxplane/sandbox-mcp/internal/sandbox"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// authRoundTripper adds the bearer token to every request, like a real
// MCP client configured with static auth.
type authRoundTripper struct {
	token string
	base  http.RoundTripper
}

func (a *authRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) {
	r.Header.Set("Authorization", "Bearer "+a.token)
	return a.base.RoundTrip(r)
}

func newTestServer(t *testing.T) (*httptest.Server, *config.Config) {
	t.Helper()
	base := t.TempDir()
	cfg := &config.Config{
		Token:                 "it-token",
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
	engine, err := sandbox.New(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("engine: %v", err)
	}
	ts := httptest.NewServer(newRootHandler(cfg, engine, slog.New(slog.NewTextHandler(io.Discard, nil))))
	t.Cleanup(ts.Close)
	return ts, cfg
}

func connectClient(t *testing.T, ts *httptest.Server, token string) *mcp.ClientSession {
	t.Helper()
	client := mcp.NewClient(&mcp.Implementation{Name: "integration-test", Version: "1.0"}, nil)
	transport := &mcp.StreamableClientTransport{
		Endpoint: ts.URL + "/mcp",
		HTTPClient: &http.Client{Transport: &authRoundTripper{
			token: token,
			base:  http.DefaultTransport,
		}},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	t.Cleanup(cancel)
	session, err := client.Connect(ctx, transport, nil)
	if err != nil {
		t.Fatalf("client connect (the bootstrap every MCP client does): %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session
}

func callTool(t *testing.T, session *mcp.ClientSession, name string, args map[string]any) any {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("CallTool(%s): %v", name, err)
	}
	if res.IsError {
		t.Fatalf("tool %s returned an error result: %+v", name, res.Content)
	}
	// the SDK puts our typed output in the first text content as JSON
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			var out any
			if err := json.Unmarshal([]byte(tc.Text), &out); err != nil {
				t.Fatalf("tool %s: content is not JSON: %q", name, tc.Text)
			}
			return out
		}
	}
	t.Fatalf("tool %s: no text content", name)
	return nil
}

func callToolObject(t *testing.T, session *mcp.ClientSession, name string, args map[string]any) map[string]any {
	t.Helper()
	out, ok := callTool(t, session, name, args).(map[string]any)
	if !ok {
		t.Fatalf("tool %s: expected a JSON object result", name)
	}
	return out
}

// TestMCPBootstrapAndAllTools is the regression test for the connector
// failures: a real MCP client must be able to bootstrap (stateless) and
// list every tool.
func TestMCPBootstrapAndAllTools(t *testing.T) {
	ts, cfg := newTestServer(t)
	session := connectClient(t, ts, cfg.Token)

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	res, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	want := []string{
		"execute_command", "get_command_output", "cancel_command",
		"read_file", "write_file", "list_directory", "search_files",
		"start_process", "list_processes", "stop_process",
		"install_package", "list_packages",
		"upload_artifact", "download_artifact", "list_artifacts",
		"get_system_info", "get_resource_usage", "get_sandbox_status",
	}
	got := map[string]bool{}
	for _, tool := range res.Tools {
		got[tool.Name] = true
	}
	for _, w := range want {
		if !got[w] {
			t.Errorf("tool %q missing from tools/list", w)
		}
	}
	if len(res.Tools) != len(want) {
		t.Errorf("tools/list returned %d tools, want %d", len(res.Tools), len(want))
	}
}

func TestMCPExecuteCommandRoundtrip(t *testing.T) {
	ts, cfg := newTestServer(t)
	session := connectClient(t, ts, cfg.Token)

	out := callToolObject(t, session, "execute_command", map[string]any{
		"command": "echo integration && pwd",
	})
	if want := "integration\n" + cfg.WorkspaceDir + "\n"; out["output"] != want {
		t.Errorf("unexpected output: %q, want %q", out["output"], want)
	}
	if code, _ := out["exit_code"].(float64); code != 0 {
		t.Errorf("exit_code = %v", out["exit_code"])
	}
	if out["cwd"] != cfg.WorkspaceDir {
		t.Errorf("cwd = %v, want %v", out["cwd"], cfg.WorkspaceDir)
	}
}

func TestMCPFileRoundtrip(t *testing.T) {
	ts, cfg := newTestServer(t)
	session := connectClient(t, ts, cfg.Token)

	callTool(t, session, "write_file", map[string]any{
		"path": "integration/notes.txt", "content": "line1\nline2\n",
	})
	out := callToolObject(t, session, "read_file", map[string]any{"path": "integration/notes.txt"})
	if out["content"] != "line1\nline2\n" {
		t.Errorf("read_file = %v", out["content"])
	}

	// search must find the file by glob
	hitsAny := callTool(t, session, "search_files", map[string]any{"pattern": "*.txt"})
	hits, ok := hitsAny.([]any)
	if !ok || len(hits) == 0 {
		t.Errorf("search_files found nothing: %v", hitsAny)
	}
}

func TestMCPBackgroundJob(t *testing.T) {
	ts, cfg := newTestServer(t)
	session := connectClient(t, ts, cfg.Token)

	started := callToolObject(t, session, "execute_command", map[string]any{
		"command": "echo bg-ok && sleep 0.2 && echo bg-done", "background": true,
	})
	jobID, _ := started["job_id"].(string)
	if jobID == "" {
		t.Fatalf("no job_id: %v", started)
	}

	// poll
	deadline := time.Now().Add(10 * time.Second)
	var status string
	for time.Now().Before(deadline) {
		out := callToolObject(t, session, "get_command_output", map[string]any{"task_id": jobID})
		status, _ = out["status"].(string)
		if status == "succeeded" {
			if !strings.Contains(out["output"].(string), "bg-done") {
				t.Errorf("job output = %v", out["output"])
			}
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("job never succeeded, last status %q", status)
}

func TestMCPUnauthorized(t *testing.T) {
	ts, cfg := newTestServer(t)
	_ = cfg

	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer wrong-token")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("wrong token: got %d, want 401", resp.StatusCode)
	}
}

func TestMCPHealthz(t *testing.T) {
	ts, _ := newTestServer(t)
	resp, err := http.Get(ts.URL + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("healthz: got %d", resp.StatusCode)
	}
}

func TestMCPAdvertisesBackgroundJobWorkflow(t *testing.T) {
	ts, cfg := newTestServer(t)
	session := connectClient(t, ts, cfg.Token)
	init := session.InitializeResult()
	if init == nil {
		t.Fatal("missing initialize result")
	}
	for _, term := range []string{"background", "job_id", "get_command_output", "task_id", "running", "502", "do not automatically retry"} {
		if !strings.Contains(init.Instructions, term) {
			t.Errorf("initialize instructions missing %q", term)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	list, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][]string{
		"execute_command":    {"background", "job_id", "get_command_output"},
		"get_command_output": {"job_id", "task_id", "running"},
	}
	for _, tool := range list.Tools {
		for _, term := range want[tool.Name] {
			if !strings.Contains(tool.Description, term) {
				t.Errorf("%s description missing %q", tool.Name, term)
			}
		}
		delete(want, tool.Name)
	}
	if len(want) != 0 {
		t.Errorf("missing tools: %v", want)
	}
}
