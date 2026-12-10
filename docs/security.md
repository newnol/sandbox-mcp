# Security and deployment

Sandbox MCP exposes command execution. Possession of the bearer token grants broad access to the server's execution environment, files, network and any credentials or mounted resources available to it. Treat the token like a password; anyone with Docker daemon access can also inspect container environment variables.

The installer binds the HTTP port to loopback, drops all Linux capabilities, sets resource limits, and does not mount the Docker socket. A container still shares the host kernel; this is not a guarantee against escape, hostile workloads, network access or resource exhaustion. Run untrusted workloads only with additional isolation appropriate to your threat model. The regex command denylist is a convenience feature and can be bypassed.

For remote access, use a private authenticated tunnel or HTTPS reverse proxy with network restrictions. Protect the token in transit and at rest; do not commit it or paste it into shared logs. Rotate a compromised token by stopping and removing the container, securely moving or deleting its token file, then rerunning the installer and updating client configurations. Existing volumes are preserved. Restrict access to the unauthenticated `/healthz` endpoint too.

`/data/audit.jsonl` and `/data/requests.jsonl` may contain sensitive command, path, request or operational details; restrict access and apply retention policies. The `/data` volume persists across container replacement. Files outside the three named volumes and in-memory shell sessions are not guaranteed to persist. Do not assume a specific completeness guarantee for auditing.

To report a potential vulnerability, use [GitHub private vulnerability reporting](https://github.com/newnol/sandbox-mcp-bridge/security) if enabled. If it is unavailable, contact the maintainer privately through a verified channel before opening a public issue. Do not publish credentials or exploitable details in public issues.
