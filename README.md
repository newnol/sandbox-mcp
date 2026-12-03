# Sandbox MCP

Turn a Docker sandbox into an **MCP server**: a remote Linux execution
environment that any MCP-capable AI agent (Mistral Vibe, Claude, Cursor, …)
can drive as a second machine over Streamable HTTP.

The agent is the brain; this container is the hands.

```
Mistral Vibe / any MCP client
        │  MCP over HTTP (Bearer token)
        ▼
┌─────────────────────────────────────┐
│  Sandbox MCP server (Go, single     │
│  binary, runs as PID 1)             │
│                                     │
│  /workspace   ── agent work area    │
│  /artifacts   ── in/out files       │
│  /data        ── audit log          │
└─────────────────────────────────────┘
```

## MCP tools (18)

| Group | Tool | What it does |
|---|---|---|
| Terminal | `execute_command` | Run a bash command. One-shot, persistent session (`session_id`), or background job (`background: true`) |
| | `get_command_output` | Status + output of a job/process |
| | `cancel_command` | Stop a task, or send Ctrl-C to a session |
| Filesystem | `read_file` | Read a text file (offset/limit) |
| | `write_file` | Create/overwrite/append a file |
| | `list_directory` | List a directory |
| | `search_files` | Glob over names and/or grep-like content search |
| Process | `start_process` | Long-running process (dev server, watcher) |
| | `list_processes` | Managed processes with status/runtime |
| | `stop_process` | Stop a managed process |
| Package | `install_package` | apt / pip / npm / go / cargo, auto-detected from project files |
| | `list_packages` | Installed packages (all or per manager) |
| Artifact | `upload_artifact` | Base64 file into `/artifacts` |
| | `download_artifact` | Base64 file out of the sandbox |
| | `list_artifacts` | Artifact listing |
| System | `get_system_info` | OS, kernel, CPU, memory |
| | `get_resource_usage` | cgroup-aware memory/CPU/pids/disk |
| | `get_sandbox_status` | Uptime, sessions, tasks, policy |

Key behaviors:

- **Persistent terminal sessions** — `session_id` reuses an interactive bash
  on a PTY: `cd`, `export`, shell functions and background state survive
  across tool calls. Dead shells (`exit`) are recreated transparently.
- **Async execution** — `background: true` returns a `job_id` immediately;
  poll `get_command_output`. `start_process` for daemons.
- **Persistent workspace** — `/workspace`, `/artifacts`, `/data` are Docker
  volumes: repos, installed packages and audit logs survive restarts.
- **Security** — Bearer-token auth on every request, rate limiting of failed
  attempts (10/min/IP), command blocklist, output caps, timeouts, container
  `cap_drop: ALL` + CPU/memory/pid limits, audit log (JSONL, rotated at
  10 MB) of every command and file write.

### Tool cheatsheet

```jsonc
// one-shot command
{"name":"execute_command","arguments":{"command":"uname -a"}}

// persistent session (cwd + env survive across calls)
{"name":"execute_command","arguments":{"command":"cd app && export MODE=dev && npm test","session_id":"build"}}

// long task as a background job, then poll
{"name":"execute_command","arguments":{"command":"make build","background":true}}   // -> {"job_id":"job-…"}
{"name":"get_command_output","arguments":{"task_id":"job-…"}}

// dev server as a managed process
{"name":"start_process","arguments":{"command":"npm run dev"}}
{"name":"stop_process","arguments":{"task_id":"proc-…"}}

// files
{"name":"write_file","arguments":{"path":"app/main.py","content":"print('hi')\n"}}
{"name":"read_file","arguments":{"path":"app/main.py"}}
{"name":"search_files","arguments":{"pattern":"*.py","path":"/workspace/app"}}
{"name":"search_files","arguments":{"content_pattern":"TODO"}}

// packages: manager auto-detected (package.json → npm, requirements.txt → pip, go.mod → go, else apt)
{"name":"install_package","arguments":{"packages":["ripgrep"]}}

// artifacts (base64 in/out)
{"name":"upload_artifact","arguments":{"name":"notes.md","content_base64":"…"}}
{"name":"download_artifact","arguments":{"path":"uploads/notes.md"}}
```

## Quick start

**Option A — prebuilt image (fastest, no clone needed):**

```bash
docker run -d --name sandbox-mcp -p 8080:8080 \
  -e SANDBOX_TOKEN=$(head -c 32 /dev/urandom | od -An -tx1 | tr -d ' \n') \
  -v sandbox-workspace:/workspace \
  -v sandbox-artifacts:/artifacts \
  -v sandbox-data:/data \
  ghcr.io/newnol/sandbox-mcp:latest
```

The token is printed by:

```bash
docker inspect sandbox-mcp --format '{{range .Config.Env}}{{println .}}{{end}}' | grep SANDBOX_TOKEN
```

**Option B — from source, one command** (clones, generates a random token,
builds, starts, and prints the exact command to connect your agent):

```bash
git clone https://github.com/newnol/sandbox-mcp && cd sandbox-mcp && ./install.sh
```

`install.sh` ends with a ready-to-copy line like:

```
vibe mcp add sandbox --url http://localhost:8080/mcp \
  --transport streamable-http --header "Authorization=Bearer <your-token>"
```

Prefer manual steps?

```bash
cp .env.example .env        # then set SANDBOX_TOKEN
docker compose up -d --build
curl http://localhost:8080/healthz   # {"status":"ok"}
```

Day-to-day: `make up` · `make down` · `make logs` · `make status` · `make smoke`

Manual smoke test with curl:

```bash
B=http://localhost:8080/mcp
T='Authorization: Bearer change-me'

# 1. initialize (save the Mcp-Session-Id response header)
curl -sD - -X POST $B -H "$T" -H 'Content-Type: application/json' -d '{
  "jsonrpc":"2.0","id":1,"method":"initialize",
  "params":{"protocolVersion":"2025-06-18","capabilities":{},
            "clientInfo":{"name":"curl","version":"1"}}}'

# 2. notifications/initialized (same Mcp-Session-Id header)

# 3. call a tool
curl -s -X POST $B -H "$T" -H "Mcp-Session-Id: $SID" -H 'Content-Type: application/json' -d '{
  "jsonrpc":"2.0","id":2,"method":"tools/call",
  "params":{"name":"execute_command","arguments":{"command":"uname -a"}}}'
```

## Connect an AI agent

The server speaks **Streamable HTTP** with a static Bearer header. Endpoint:
`http://localhost:8080/mcp` (behind TLS for remote use).

| Client | How |
|---|---|
| **Mistral Vibe (CLI)** | `vibe mcp add sandbox --url http://localhost:8080/mcp --transport streamable-http --header "Authorization=Bearer <token>"` |
| **Mistral Vibe (config)** | JSON block below |
| **Claude Code** | `claude mcp add --transport http sandbox http://localhost:8080/mcp --header "Authorization: Bearer <token>"` |
| **Cursor / generic MCP config** | Same URL + header in the client's `mcp.json` / server settings |
| **curl** | Smoke test above |

Vibe config file form:

```json
{
  "mcpServers": {
    "sandbox": {
      "type": "streamable-http",
      "url": "http://localhost:8080/mcp",
      "headers": { "Authorization": "Bearer <token>" }
    }
  }
}
```

Remote deployments: put the container behind a TLS-terminating proxy (Caddy,
nginx, Cloudflare) and point `url` at the public HTTPS endpoint. Do not
expose the plain-HTTP port directly to the internet.

## Configuration (environment)

| Variable | Default | Meaning |
|---|---|---|
| `SANDBOX_TOKEN` | — (required) | Bearer token for every MCP request |
| `SANDBOX_ADDR` | `:8080` | HTTP listen address |
| `SANDBOX_WORKSPACE_DIR` | `/workspace` | Default cwd, home of sessions |
| `SANDBOX_ARTIFACTS_DIR` | `/artifacts` | Artifact store |
| `SANDBOX_DATA_DIR` | `/data` | Audit log location |
| `SANDBOX_DEFAULT_TIMEOUT` | `2m` | Per-command timeout |
| `SANDBOX_MAX_TIMEOUT` | `15m` | Upper bound on requested timeouts |
| `SANDBOX_MAX_OUTPUT_BYTES` | `262144` | Output cap per tool call |
| `SANDBOX_MAX_ARTIFACT_BYTES` | `52428800` | Upload/download cap |
| `SANDBOX_SESSION_IDLE_TTL` | `30m` | Idle session reaping |
| `SANDBOX_BLOCKED_COMMANDS` | see below | Comma-separated regex blocklist |

Default blocklist: `shutdown|reboot|halt|poweroff` and `rm -rf /`-style
destructive root deletions. Override with `SANDBOX_BLOCKED_COMMANDS`.

## Security model

- **Who can connect**: anyone holding `SANDBOX_TOKEN`. The token is a full
  grant: everything inside the container is reachable on purpose — that is
  the product. Failed auth attempts are rate-limited to 10 per minute per IP.
- **The real boundary is the container**: `cap_drop: ALL` leaves even root
  inside with no capabilities (no mounts, no host access), plus 2 CPU / 2 GB
  / 256 pids limits and an `init` reaper. The command blocklist is a
  convenience layer, not the isolation mechanism — a regex denylist on shell
  text can always be bypassed, so treat it as hygiene, not enforcement.
- **Audit trail**: every command, file write, install and artifact transfer
  is appended to `/data/audit.jsonl` (rotated at 10 MB).
- **Token hygiene**: keep `SANDBOX_TOKEN` out of git (`.env` is gitignored),
  and use TLS + a proxy for anything beyond localhost.

## Repository layout

```
main.go + http.go           HTTP server, request log, testable handler wiring
internal/config/            environment config
internal/auth/               Bearer middleware + per-IP rate limiting
internal/sandbox/engine.go  engine core, policy, audit + request logs
internal/sandbox/terminal.go PTY sessions, marker protocol
internal/sandbox/task.go     background jobs, managed processes
internal/sandbox/fsops.go    filesystem + artifact tools
internal/sandbox/packages.go  apt/pip/npm/go/cargo install
internal/sandbox/system.go   sysinfo, cgroup resource usage, status
internal/tools/tools.go      18 MCP tool registrations
Dockerfile                  multi-stage build, ubuntu:24.04 runtime
docker-compose.yml          limits, volumes, healthcheck
```

## Testing

```bash
go test ./...                      # unit + full MCP integration (SDK client over HTTP)
go test ./... -race -count=2        # what CI runs
docker run --rm -v "$PWD":/src -w /src golang:1.26-bookworm go test ./...   # incl. PTY session tests (linux)
```

Coverage: marker protocol parsing, ANSI stripping, policy blocklist,
shell-quoting/injection matrix (CWE-78 regression), filesystem + artifact
traversal, background-job lifecycle and cancellation, the `cmd.Wait` vs
output-drain race, PTY session persistence/recreation (linux), auth
middleware and rate limiting, config defaults — plus an end-to-end MCP
bootstrap (initialize → tools/list → tools/call) with the official SDK
client, which is exactly what every MCP connector does.

CI additionally smoke-tests the published image in a `--cap-drop ALL`
container: handshake, 18 tools, auth gate, and an `install_package` run —
the neutered-root environment where dpkg postinst quirks (the dbus
statoverride failure) surface before users hit them.

Local run without Docker:

```bash
SANDBOX_TOKEN=dev SANDBOX_WORKSPACE_DIR=$PWD/tmp/ws \
  SANDBOX_ARTIFACTS_DIR=$PWD/tmp/art SANDBOX_DATA_DIR=$PWD/tmp/data \
  go run .
```

## Design notes

- **Why the server runs inside the sandbox**: the container *is* the Linux
  machine. The MCP layer (auth, policy, audit) wraps it; no host Docker API
  is exposed to the agent.
- **Marker protocol**: commands sent to a PTY session are suffixed with a
  random `__MCP_DONE_<hex>_rc=<n>_cwd=<path>` marker; the engine reads until
  the marker, so exit codes and `pwd` travel back with every call. Echo and
  CR/LF translation are disabled at session init; residual ANSI sequences
  are stripped.
- **Timeout handling**: a timed-out session command keeps running; its marker
  is skipped on the next call so stale output never pollutes results.
- **Session storage** is in-memory (JSONL audit on disk). SQLite persistence
  for cross-restart sessions is a roadmap item, as is multi-provider support
  (remote Linux hosts, cloud sandboxes) via the same tool interface — the
  Boxplane integration path.

## Roadmap

1. ✅ Phase 1 — Remote execution (terminal, filesystem, auth)
2. ✅ Phase 2 — Stateful sandbox (persistent sessions, jobs, processes)
3. ✅ Phase 3 — Artifact management (upload/download/list)
4. ✅ Phase 4 — Sandbox management (resources, limits, policy, status)
5. ⬜ Phase 5 — Multi-provider (Docker, local Linux, cloud sandboxes)

## License

MIT
