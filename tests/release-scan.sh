#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
d=$(mktemp -d)
trap 'rm -rf "$d"' EXIT
cat > "$d/clean.json" <<'JSON'
{"distro":{"name":"ubuntu","version":"24.04"},"descriptor":{"db":{"status":{"valid":true}}},"matches":[]}
JSON
jq '.matches += [
  {"artifact":{"type":"deb","name":"libc6","version":"2.39-0ubuntu8.12"},"vulnerability":{"id":"CVE-2026-136270","severity":"High","fix":{"state":"fixed","versions":["2.39-0ubuntu8.13"]}}}
]' "$d/clean.json" > "$d/vulnerable.json"
jq '.matches += [
  {"artifact":{"type":"deb","name":"example"},"vulnerability":{"id":"CVE-EXAMPLE","severity":"High","fix":{"state":"not-fixed"}}},
  {"artifact":{"type":"npm","name":"example"},"vulnerability":{"id":"CVE-EXAMPLE","severity":"Critical","fix":{"state":"fixed"}}}
]' "$d/clean.json" > "$d/outside-gate.json"
jq '.distro.version="22.04"' "$d/clean.json" > "$d/wrong-distro.json"
jq '.descriptor.db.status.valid=false' "$d/clean.json" > "$d/invalid-db.json"
bash scripts/check-release-scan.sh "$d/clean.json"
bash scripts/check-release-scan.sh "$d/outside-gate.json"
for f in vulnerable wrong-distro invalid-db; do
  if bash scripts/check-release-scan.sh "$d/$f.json"; then
    echo "incorrectly accepted $f" >&2
    exit 1
  fi
done
echo 'Release gate: 5 cases passed.'
