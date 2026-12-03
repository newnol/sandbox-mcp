#!/usr/bin/env bash
# Sandbox MCP — one-command local setup.
#
#   git clone https://github.com/newnol/sandbox-mcp && cd sandbox-mcp && ./install.sh
#
# Generates a random SANDBOX_TOKEN (if .env is missing), builds and starts the
# container, waits for it to become healthy, and prints the exact command to
# connect Mistral Vibe (plus a curl smoke test).
set -euo pipefail
cd "$(dirname "$0")"

say() { printf '\033[1;36m▸\033[0m %s\n' "$*"; }

if ! command -v docker >/dev/null; then
  echo "error: docker is required (https://docs.docker.com/get-docker/)" >&2
  exit 1
fi

# 1. Token: reuse .env if present, otherwise generate one.
if [ ! -f .env ]; then
  TOKEN="$(docker run --rm alpine:latest head -c 32 /dev/urandom 2>/dev/null | od -An -tx1 | tr -d ' \n')" \
    || TOKEN="$(head -c 32 /dev/urandom | od -An -tx1 | tr -d ' \n')"
  printf 'SANDBOX_TOKEN=%s\n' "$TOKEN" > .env
  say "Generated .env with a random SANDBOX_TOKEN."
else
  say "Reusing existing .env."
fi

# shellcheck disable=SC1091
. ./.env
: "${SANDBOX_TOKEN:?SANDBOX_TOKEN missing in .env}"

# 2. Build and start.
say "Building and starting the sandbox (first build takes a few minutes)…"
docker compose up -d --build

# 3. Wait for health.
say "Waiting for the server…"
for i in $(seq 1 30); do
  if curl -fsS http://localhost:8080/healthz >/dev/null 2>&1; then
    break
  fi
  [ "$i" = 30 ] && { echo "error: server did not become healthy" >&2; docker compose logs --tail 30; exit 1; }
  sleep 2
done

echo
printf '\033[1;32m✔ Sandbox MCP is running at http://localhost:8080\033[0m\n\n'
printf 'Connect Mistral Vibe — copy this one command:\n\n'
printf '  \033[1mvibe mcp add sandbox --url http://localhost:8080/mcp --transport streamable-http --header "Authorization=Bearer %s"\033[0m\n\n' "$SANDBOX_TOKEN"
printf 'Or any MCP client that speaks Streamable HTTP:\n\n'
printf '  URL:     http://localhost:8080/mcp\n'
printf '  Header:  Authorization: Bearer %s\n\n' "$SANDBOX_TOKEN"
printf 'Smoke test:\n\n'
printf '  curl -s -X POST http://localhost:8080/mcp \\\n'
printf '    -H "Authorization: Bearer %s" -H "Content-Type: application/json" \\\n' "$SANDBOX_TOKEN"
printf '    -d %s\n\n' "'{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"tools/list\"}'"
printf 'Stop any time with:  docker compose down\n'
