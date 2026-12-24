package contract_test

import (
	"encoding/json"
	"sort"
	"strings"
	"testing"

	"github.com/pcmehrdad/argo-mcp/internal/contract"
	"github.com/pcmehrdad/argo-mcp/internal/version"
)

func TestExpectedToolCatalog_UniqueAndComplete(t *testing.T) {
	seen := map[string]struct{}{}
	for _, name := range contract.ExpectedToolNames {
		if name == "" {
			t.Fatal("empty tool name")
		}
		if _, ok := seen[name]; ok {
			t.Fatalf("duplicate tool: %s", name)
		}
		seen[name] = struct{}{}
	}
	if len(contract.ExpectedToolNames) != 27 {
		t.Fatalf("expected 27 tools, got %d", len(contract.ExpectedToolNames))
	}
}

func TestHealthBody_JSONShape(t *testing.T) {
	raw, err := json.Marshal(contract.HealthBody{
		Status:  contract.HealthStatus,
		Service: contract.HealthService,
		Version: version.Version,
		MCP:     contract.HealthMCPPath,
	})
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"status", "service", "version", "mcp"} {
		if _, ok := m[key]; !ok {
			t.Fatalf("missing health key %q", key)
		}
	}
	if m["status"] != "ok" || m["service"] != "argo-mcp" || m["mcp"] != "/mcp" {
		t.Fatalf("unexpected health payload: %s", raw)
	}
	if m["version"] != version.Version {
		t.Fatalf("health version = %v, want %s", m["version"], version.Version)
	}
}

func TestVersion_Shape(t *testing.T) {
	if version.Version == "" {
		t.Fatal("Version must never be empty")
	}
	if strings.HasPrefix(version.Version, "v") {
		t.Fatalf("Version must not carry the git tag prefix (ldflags strips it via goreleaser {{.Version}}), got %q", version.Version)
	}
	if version.Commit == "" || version.BuildDate == "" {
		t.Fatalf("Commit and BuildDate must be set (defaults allowed): %q %q", version.Commit, version.BuildDate)
	}
}

func TestPingResult_EchoNull(t *testing.T) {
	raw, err := json.Marshal(contract.PingResult{
		Status:  "ok",
		Service: "argo-mcp",
		Echo:    nil,
		TS:      "2026-01-01T00:00:00.000Z",
	})
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	if m["echo"] != nil {
		t.Fatalf("echo must be null when omitted, got %#v", m["echo"])
	}
}

func TestModuleLists_SortedStable(t *testing.T) {
	active := append([]string{}, contract.ActiveModuleIDs...)
	sort.Strings(active)
	if active[0] != "30nama" {
		t.Fatalf("sanity: sorted active modules start with 30nama, got %s", active[0])
	}
	if len(contract.ActiveModuleIDs) != 16 {
		t.Fatalf("want 16 active modules, got %d", len(contract.ActiveModuleIDs))
	}
	seen := map[string]struct{}{}
	for _, id := range contract.ActiveModuleIDs {
		if _, dup := seen[id]; dup {
			t.Fatalf("duplicate active module id %q", id)
		}
		seen[id] = struct{}{}
	}
}

func TestToolTextContent_TypeIsText(t *testing.T) {
	c := contract.ToolTextContent{Type: "text", Text: `{"ok":true}`}
	raw, _ := json.Marshal(c)
	var m map[string]string
	_ = json.Unmarshal(raw, &m)
	if m["type"] != "text" {
		t.Fatalf("MCP content type must be text, got %q", m["type"])
	}
}
