#!/usr/bin/env bash
# Run the real installer with fake CLI processes. No Docker daemon or network.
set -euo pipefail
cd "$(dirname "$0")/.."
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
mkdir "$tmp/bin"
cat > "$tmp/bin/docker" <<'MOCK'
#!/usr/bin/env bash
echo "$1" >> "$TRACE"
case "$1" in
  info|pull|build) ;;
  context) echo "${ENDPOINT:-unix:///var/run/docker.sock}" ;;
  inspect)
    if [[ "$2" != --format ]]; then [[ "$SCENARIO" == existing ]]; exit; fi
    [[ "$4" == "$ID" ]] || exit 93
    [[ "$SCENARIO" != stopped ]] || { echo false; exit; }
    echo true
    if [[ "$SCENARIO" == wrong_mapping ]]; then echo '127.0.0.1:9999'; else
      echo "${SANDBOX_BIND_HOST:-127.0.0.1}:${SANDBOX_PORT:-8080}"
    fi
    ;;
  run)
    printf '%s\n' "$@" > "$TRACE.args"
    [[ "${SANDBOX_TOKEN:-}" =~ ^[a-f0-9]{64}$ ]] || exit 91
    [[ "$SCENARIO" != launch_fail ]] || exit 1
    echo "$ID"
    ;;
  exec)
    [[ "$2" == "$ID" ]] || exit 93
    [[ "$SCENARIO" != internal_unready ]] || exit 22
    printf '{"status":"ok"}\n200'
    ;;
  *) exit 99 ;;
esac
MOCK
cat > "$tmp/bin/curl" <<'MOCK'
#!/usr/bin/env bash
echo curl >> "$TRACE"
[[ "$*" == *'--noproxy *'* ]] || exit 95
case "$SCENARIO" in
  host_unready) exit 22 ;;
  wrong_body) printf '{"status":"other"}\n200' ;;
  *) printf '{"status":"ok"}\n200' ;;
esac
MOCK
cat > "$tmp/bin/sleep" <<'MOCK'
#!/bin/sh
exit 0
MOCK
chmod +x "$tmp/bin/"*
export PATH="$tmp/bin:$PATH"
export ID=0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef
unset DOCKER_HOST DOCKER_CONTEXT SANDBOX_TOKEN SANDBOX_IMAGE SANDBOX_CONTAINER_NAME SANDBOX_BIND_HOST SANDBOX_PORT

run_case() {
  export SCENARIO=$1 TRACE="$tmp/$1.trace" SANDBOX_STATE_DIR="$tmp/$1.state"
  if bash install.sh "${2:-image}" > "$TRACE.out" 2>&1; then status=0; else status=$?; fi
  if [[ -f "$SANDBOX_STATE_DIR/token" ]]; then
    token=$(cat "$SANDBOX_STATE_DIR/token")
    ! grep -qF "$token" "$TRACE.out" || return 1
    if [[ -f "$TRACE.args" ]]; then ! grep -qF "$token" "$TRACE.args" || return 1; fi
  fi
}

run_case ready
[[ $status == 0 ]]
grep -qF 'Ready: http://127.0.0.1:8080/mcp' "$TRACE.out"
grep -qxF '127.0.0.1:8080:8080' "$TRACE.args"
grep -qxF 'exec' "$TRACE"
grep -qxF 'curl' "$TRACE"
for scenario in existing launch_fail wrong_mapping stopped internal_unready host_unready wrong_body; do
  run_case "$scenario"
  [[ $status != 0 ]]
  ! grep -qF 'Ready:' "$TRACE.out" || exit 1
  ! grep -Eq '^(rm|stop|volume)$' "$TRACE" || exit 1
  case "$scenario" in
    existing) ! grep -qxF run "$TRACE" || exit 1 ;;
    wrong_mapping|stopped|internal_unready) ! grep -qxF curl "$TRACE" || exit 1 ;;
  esac
done
export ENDPOINT=ssh://example.invalid
run_case remote
[[ $status != 0 ]]
! grep -qxF run "$TRACE" || exit 1
unset ENDPOINT

export SANDBOX_BIND_HOST=0.0.0.0 SANDBOX_PORT=18080
run_case cloud --build
[[ $status == 0 ]]
grep -qxF 'build' "$TRACE"
grep -qxF '0.0.0.0:18080:8080' "$TRACE.args"
grep -qF 'Ready: http://127.0.0.1:18080/mcp' "$TRACE.out"
grep -qF 'Warning: publishing on all IPv4 interfaces' "$TRACE.out"
echo 'Mock installer: ten scenarios passed.'
