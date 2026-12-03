.PHONY: up down rebuild logs status token smoke

# Start the sandbox (builds the image if needed).
up:
	docker compose up -d --build

# Stop the sandbox.
down:
	docker compose down

# Rebuild from scratch and restart.
rebuild:
	docker compose build --no-cache && docker compose up -d

logs:
	docker compose logs -f --tail 100

status:
	docker compose ps
	@curl -fsS http://localhost:8080/healthz && echo

# Print the current SANDBOX_TOKEN from .env.
token:
	@grep -E '^SANDBOX_TOKEN=' .env 2>/dev/null || echo "no .env — run ./install.sh"

# One-shot MCP handshake + tools/list smoke test (uses .env token).
smoke:
	@TOKEN=$$(grep -E '^SANDBOX_TOKEN=' .env | cut -d= -f2); \
	curl -s -X POST http://localhost:8080/mcp \
	  -H "Authorization: Bearer $$TOKEN" -H 'Content-Type: application/json' \
	  -d '{"jsonrpc":"2.0","id":1,"method":"tools/list"}' | head -c 400; echo
