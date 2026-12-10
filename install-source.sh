#!/usr/bin/env bash
# Build and run from a fresh source checkout.
set -euo pipefail
command -v git >/dev/null || { echo 'Error: git is required' >&2; exit 1; }
command -v docker >/dev/null || { echo 'Error: Docker is required' >&2; exit 1; }
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
git clone --depth 1 https://github.com/newnol/sandbox-mcp-bridge.git "$tmp/repo"
cd "$tmp/repo"
bash ./install.sh --build
