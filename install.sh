#!/usr/bin/env bash
# Run with bash; --build is used by install-source.sh.
set -euo pipefail

fail() { printf 'Error: %s\n' "$*" >&2; exit 1; }
command -v docker >/dev/null || fail 'Docker is required: https://docs.docker.com/get-docker/'
command -v curl >/dev/null || fail 'curl is required'
command -v od >/dev/null || fail 'od is required'
mode=${1:-image}
case "$mode" in image|--build) ;; *) fail 'Usage: bash install.sh [--build]' ;; esac
name=${SANDBOX_CONTAINER_NAME:-sandbox-mcp}
port=${SANDBOX_PORT:-8080}
bind_host=${SANDBOX_BIND_HOST:-127.0.0.1}
case "$bind_host" in 127.0.0.1|0.0.0.0) ;; *) fail 'SANDBOX_BIND_HOST must be 127.0.0.1 or 0.0.0.0' ;; esac
if [ "$bind_host" = 0.0.0.0 ]; then
  printf 'Warning: publishing on all IPv4 interfaces; use a trusted network or HTTPS ingress.\n' >&2
fi
[[ "$port" =~ ^[0-9]{1,5}$ ]] && ((10#$port >= 1 && 10#$port <= 65535)) || fail 'SANDBOX_PORT must be between 1 and 65535'
port=$((10#$port))
# A loopback readiness request is meaningful only where the daemon publishes.
if [[ -n "${DOCKER_HOST:-}" && -z "${DOCKER_CONTEXT:-}" ]]; then
  endpoint=$DOCKER_HOST
else
  endpoint=$(docker context inspect --format '{{.Endpoints.docker.Host}}' 2>/dev/null) ||
    fail 'Could not resolve the Docker context for a local readiness check'
fi
case "$endpoint" in
  unix://*|npipe://*) ;;
  *) fail 'Installer requires a local Docker socket context; run it on the Docker host' ;;
esac
docker info >/dev/null 2>&1 || fail 'Docker daemon is unavailable or permission was denied'
if docker inspect "$name" >/dev/null 2>&1; then
  fail "Container '$name' already exists. Inspect it with docker ps -a; remove it explicitly before reinstalling. Volumes are preserved."
fi
state_dir=${SANDBOX_STATE_DIR:-"$HOME/.sandbox-mcp"}
mkdir -p "$state_dir"
chmod 700 "$state_dir"
token_file="$state_dir/token"
umask 077
if [ ! -e "$token_file" ]; then
  token=$(od -An -N32 -tx1 /dev/urandom | tr -d ' \n')
  [ "${#token}" -eq 64 ] || fail 'Could not generate a secure token'
  (set -o noclobber; printf '%s\n' "$token" > "$token_file") || fail 'Could not create token file'
fi
[ -f "$token_file" ] || fail 'Token path is not a regular file'
chmod 600 "$token_file"
IFS= read -r token < "$token_file" || [ -n "$token" ]
[[ "$token" =~ ^[a-f0-9]{64}$ ]] || fail "Invalid token in $token_file; move it aside to generate a new token"
image=${SANDBOX_IMAGE:-ghcr.io/newnol/sandbox-mcp:latest}
if [ "$mode" = --build ]; then
  [ -f Dockerfile ] || fail 'Run --build from the repository root'
  image=sandbox-mcp:local
  docker build -t "$image" .
else
  docker pull "$image"
fi
printf 'Starting %s on %s:%s...\n' "$name" "$bind_host" "$port"
if ! container_id=$(SANDBOX_TOKEN="$token" docker run -d --name "$name" --init --restart unless-stopped \
  --cap-drop ALL --cpus 2 --memory 2g --pids-limit 256 \
  -p "${bind_host}:${port}:8080" -e SANDBOX_TOKEN \
  -v sandbox-workspace:/workspace -v sandbox-artifacts:/artifacts -v sandbox-data:/data \
  "$image"); then
  fail "Docker could not launch '$name'. Check the requested port and 'docker ps -a'. No container or volumes were removed."
fi
[[ "$container_id" =~ ^[a-f0-9]{64}$ ]] || fail "Docker did not return a valid container ID for '$name'; check 'docker ps -a'"
inspect_format='{{.State.Running}}{{range (index .NetworkSettings.Ports "8080/tcp")}}{{printf "\n%s:%s" .HostIp .HostPort}}{{end}}'
expected_health=$'{"status":"ok"}\n200'
probe_args=(-q --noproxy '*' --max-time 2 -fsS --write-out $'\n%{http_code}')
reason='container is not running with the expected port binding'
for ((i=0; i<30; i++)); do
  state=$(docker inspect --format "$inspect_format" "$container_id" 2>/dev/null) || state=''
  if [[ "$state" != true$'\n'* || $'\n'"$state"$'\n' != *$'\n'"${bind_host}:${port}"$'\n'* ]]; then
    reason='container is not running with the expected port binding'
  elif [[ $(docker exec "$container_id" curl "${probe_args[@]}" http://127.0.0.1:8080/healthz 2>/dev/null) != "$expected_health" ]]; then
    reason='health check inside the new container did not succeed'
  elif [[ $(curl "${probe_args[@]}" "http://127.0.0.1:${port}/healthz" 2>/dev/null) != "$expected_health" ]]; then
    reason='health check through the published host port did not succeed'
  else
    printf '\nReady: http://127.0.0.1:%s/mcp\nToken file: %s\n' "$port" "$token_file"
    printf 'Show token: cat "%s"\n' "$token_file"
    printf 'Logs: docker logs -f %s\nStop: docker stop %s\nStart: docker start %s\n' "$name" "$name" "$name"
    exit 0
  fi
  if ((i < 29)); then sleep 2; fi
done
fail "Server did not become ready: $reason. Inspect 'docker logs $container_id' and 'docker port $container_id'. Container and volumes were left in place."
