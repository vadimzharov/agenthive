// Package version holds the AgentHive build version, stamped at build time
// via -ldflags "-X github.com/vadimzharov/agenthive/internal/version.Version=<v>"
// (see the Dockerfile's VERSION build arg). Release builds get the git tag
// (v0.1.0); dev builds get whatever the builder passes (sha-<shortsha>,
// pr-<n>), and a plain `go build`/`go run` reports "dev".
package version

// Version is overwritten at link time; see the package doc.
var Version = "dev"
