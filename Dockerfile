# syntax=docker/dockerfile:1

# ---------- build stage ----------
FROM golang:1.26-bookworm AS build

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/sandbox-mcp .

# ---------- runtime stage ----------
FROM ubuntu:24.04 AS runtime

# Common agent tooling so the sandbox is useful out of the box.
# dbus is pre-installed ON PURPOSE: when a runtime `apt install` pulls it in
# for the first time inside a capability-less container, its postinst tries
# dpkg-statoverride and fails (Operation not permitted), leaving the package
# half-configured and breaking every later apt command. Installing and
# configuring it here, at build time with full capabilities, prevents that.
# Request upgrades for the affected system packages even when the base image
# already has them installed. Fail the build if the Ubuntu package floors
# are not available, rather than publishing an older candidate.
RUN apt-get update -o APT::Update::Error-Mode=any \
    && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
        bash ca-certificates curl wget git openssh-client \
        python3 python3-pip nodejs npm \
        ripgrep jq zip unzip tar xz-utils less procps \
        build-essential pkg-config dbus libc6 libc-bin \
    && for package_floor in libc6=2.39-0ubuntu8.13 libc-bin=2.39-0ubuntu8.13 dbus=1.14.10-4ubuntu4.2; do \
        package="${package_floor%%=*}"; floor="${package_floor#*=}"; \
        installed="$(dpkg-query -W -f='${Version}' "$package")" || exit 1; \
        dpkg --compare-versions "$installed" ge "$floor" || { \
            printf 'Required %s >= %s; installed %s\n' "$package" "$floor" "$installed" >&2; exit 1; \
        }; \
    done \
    && rm -rf /var/lib/apt/lists/*

COPY --from=build /out/sandbox-mcp /usr/local/bin/sandbox-mcp

# Run as root INSIDE the container: with all capabilities dropped this is a
# neutered root (cannot mount, cannot touch the host), and it lets the agent
# install system packages (apt-get) and manage processes without sudo.
# apt normally drops to the _apt user via setgroups(), which a neutered root
# cannot do — disable that sandbox and own the apt dirs as root.
RUN echo 'APT::Sandbox::User "root";' > /etc/apt/apt.conf.d/99-sandbox-mcp \
    && rm -rf /var/cache/apt/archives/partial /var/lib/apt/lists/partial \
    && mkdir -p /var/cache/apt/archives/partial /var/lib/apt/lists/partial \
    && mkdir -p /workspace /artifacts /data

WORKDIR /workspace

EXPOSE 8080
ENV SANDBOX_ADDR=":8080" \
    SANDBOX_WORKSPACE_DIR="/workspace" \
    SANDBOX_ARTIFACTS_DIR="/artifacts" \
    SANDBOX_DATA_DIR="/data"

HEALTHCHECK --interval=30s --timeout=5s --start-period=5s --retries=3 \
    CMD curl -fsS http://localhost:8080/healthz || exit 1

ENTRYPOINT ["/usr/local/bin/sandbox-mcp"]
