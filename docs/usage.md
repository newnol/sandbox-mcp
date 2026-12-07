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
