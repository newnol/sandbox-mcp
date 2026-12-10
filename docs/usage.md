# Usage and troubleshooting

## Connection and smoke test

The MCP endpoint is `http://127.0.0.1:8080/mcp` by default. The bearer token is stored in `~/.sandbox-mcp/token` by the installer. `/healthz` checks whether the HTTP server responds; it does not verify MCP authentication or tool execution.

The following sends an MCP initialize request. It intentionally reads the token from the local file; do not share the resulting command or logs if they contain secrets.

```bash
TOKEN=$(cat ~/.sandbox-mcp/token)
curl -fsS http://127.0.0.1:8080/mcp \
  -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' \
  -H 'Accept: application/json, text/event-stream' \
  -d '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"curl","version":"1"}}}'
unset TOKEN
```

The server uses stateless Streamable HTTP: it does not issue or require an `Mcp-Session-Id`. A GET to `/mcp` can return 405. An MCP client should perform its normal initialization and list the tools.

## Run long jobs from an agent

The Bridge includes these recommendations in its MCP initialization and tool descriptions. If your client does not use server instructions, add this snippet to the agent's project instructions:

> Use foreground execution for quick commands only. For builds, installs or tests, call `execute_command` with `background: true`, an explicit `timeout_seconds`, and `cwd` or `env` if needed. Keep the returned `job_id`. Poll `get_command_output` with `task_id` equal to that ID and a short delay between polls. Stop when the status changes from `running`; only `succeeded` means success. If you get 502, 504 or a client timeout, do not automatically repeat a command with side effects. Check the job if you have its ID, otherwise verify the expected state without writing before deciding whether to retry.

A background job uses a fresh shell and does not inherit a persistent `session_id`. Transport timeouts and `timeout_seconds` are separate. If a response is lost before the job ID arrives, there is no guarantee that the command did not run. Reconnect clients that cache server instructions or tool descriptions after the Bridge is upgraded.

## Lifecycle

`docker logs sandbox-mcp` shows startup errors. `docker stop sandbox-mcp` stops the service; `docker start sandbox-mcp` restarts the same container. Remove a container only when you intend to recreate it. Workspace, artifact, and log volumes persist; process and shell state do not. Packages installed in the container layer survive a stop/start, but not container replacement.

## Common problems

- **Docker unavailable:** start Docker and verify `docker info` succeeds without permission errors.
- **Container name already exists:** inspect `docker ps -a` and `docker logs sandbox-mcp`; the installer never deletes it automatically.
- **Port already in use:** choose another port, e.g. `SANDBOX_PORT=8081 bash sandbox-mcp-install.sh`, and update the client URL.
- **Image pull fails:** check GHCR access and package visibility. Use the source installer if the image is unavailable and GitHub access is working.
- **401:** confirm the client's token matches the file used when the container was created. A different `SANDBOX_STATE_DIR` changes the token location.
- **429:** repeated failed authentication can trigger rate limiting; correct the token and retry after the rate-limit window.
- **Remote client cannot connect:** localhost is local to the client machine. Establish a private tunnel or HTTPS proxy to the sandbox host; see [security](security.md).
- **Health check fails:** inspect `docker logs sandbox-mcp`, the port mapping, and the Docker daemon. The installer leaves the container in place for investigation.
