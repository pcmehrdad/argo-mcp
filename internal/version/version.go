// Package version carries build metadata for the gateway.
//
// All values are injected at link time — the standard Go convention — so a
// binary built from source (no flags) honestly reports "dev":
//
//	go build -ldflags "-X github.com/pcmehrdad/argo-mcp/internal/version.Version=v1.0.0 \
//	  -X github.com/pcmehrdad/argo-mcp/internal/version.Commit=abc1234 \
//	  -X github.com/pcmehrdad/argo-mcp/internal/version.BuildDate=2026-12-23T09:00:00Z"
//
// The MCP server advertises Version, GET /health reports it, and
// `argo-mcp --version` prints the full triplet.
package version

var (
	// Version is the release tag (e.g. "v1.0.0") or "dev" for source builds.
	Version = "dev"
	// Commit is the short git SHA the binary was built from.
	Commit = "none"
	// BuildDate is the UTC build timestamp (RFC3339) or "unknown".
	BuildDate = "unknown"
)
