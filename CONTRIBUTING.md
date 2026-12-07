# Contributing

Issues and pull requests are welcome. For bugs, include the version or commit, OS, Docker version, reproduction steps, expected and actual behavior, and relevant redacted logs. Never include bearer tokens, private data, or credentials. Report security issues privately as described in [security](docs/security.md).

For development, install the Go version declared in `go.mod`, then run `go test ./...` and `go vet ./...`. Linux is needed for Linux-specific PTY tests. For changes to the image or startup, build and test the container with Docker as well. Keep pull requests focused and document user-visible changes.
