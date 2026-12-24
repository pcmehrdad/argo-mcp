package gateway_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/pcmehrdad/argo-mcp/internal/contract"
	"github.com/pcmehrdad/argo-mcp/internal/mcpgw"
)

// callTool runs one tools/call against a real gateway server with an empty
// config root and returns the decoded text payload.
func callTool(t *testing.T, name string, args map[string]any) map[string]any {
	t.Helper()
	s := mcpgw.New(t.TempDir())
	req := map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "tools/call",
		"params":  map[string]any{"name": name, "arguments": args},
	}
	raw, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	resp := s.HandleMessage(context.Background(), raw)
	body, err := json.Marshal(resp)
	if err != nil {
		t.Fatal(err)
	}

	var envelope struct {
		Result struct {
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
			IsError bool `json:"isError"`
		} `json:"result"`
		Error any `json:"error"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		t.Fatalf("decode %s: %v", body, err)
	}
	if envelope.Error != nil {
		t.Fatalf("%s returned JSON-RPC error: %s", name, body)
	}
	if envelope.Result.IsError {
		t.Fatalf("%s returned tool error: %s", name, body)
	}
	if len(envelope.Result.Content) == 0 {
		t.Fatalf("%s returned no content: %s", name, body)
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(envelope.Result.Content[0].Text), &payload); err != nil {
		t.Fatalf("%s payload is not JSON: %s", name, envelope.Result.Content[0].Text)
	}
	return payload
}

func TestPing(t *testing.T) {
	p := callTool(t, "ping", map[string]any{})
	if p["status"] != "ok" || p["service"] != "argo-mcp" {
		t.Fatalf("%+v", p)
	}
	if _, ok := p["ts"]; !ok {
		t.Fatalf("missing ts: %+v", p)
	}
}

func TestPing_Echo(t *testing.T) {
	p := callTool(t, "ping", map[string]any{"message": "hello"})
	if p["echo"] != "hello" {
		t.Fatalf("%+v", p)
	}
}

func TestListModules_ActiveOnly(t *testing.T) {
	p := callTool(t, "list_modules", map[string]any{})
	raw, _ := json.Marshal(p)
	if strings.Contains(string(raw), "planned") {
		t.Fatalf("list_modules must not advertise planned modules: %s", raw)
	}

	mods, ok := p["modules"].([]any)
	if !ok {
		t.Fatalf("modules missing: %+v", p)
	}
	if len(mods) != len(contract.ActiveModuleIDs) {
		t.Fatalf("want %d modules, got %d", len(contract.ActiveModuleIDs), len(mods))
	}
	seen := map[string]bool{}
	for _, m := range mods {
		row, ok := m.(map[string]any)
		if !ok {
			t.Fatalf("bad module row: %#v", m)
		}
		id, _ := row["id"].(string)
		if id == "" {
			t.Fatalf("module without id: %#v", row)
		}
		if row["status"] != "active" {
			t.Fatalf("%s status = %v (want active)", id, row["status"])
		}
		if seen[id] {
			t.Fatalf("duplicate module id %s", id)
		}
		seen[id] = true
	}
	for _, want := range contract.ActiveModuleIDs {
		if !seen[want] {
			t.Fatalf("missing module %s in %v", want, seen)
		}
	}
}

func TestListInstances_AllAndFiltered(t *testing.T) {
	all := callTool(t, "list_instances", map[string]any{})
	byMod, ok := all["instances"].(map[string]any)
	if !ok {
		t.Fatalf("expected instances map, got %#v", all)
	}
	if len(byMod) != len(contract.ActiveModuleIDs) {
		t.Fatalf("want %d module keys, got %d", len(contract.ActiveModuleIDs), len(byMod))
	}
	for _, id := range contract.ActiveModuleIDs {
		if _, ok := byMod[id]; !ok {
			t.Fatalf("missing module %s in list_instances", id)
		}
	}

	filtered := callTool(t, "list_instances", map[string]any{"module": "hetzner_robot"})
	if filtered["module"] != "hetzner-robot" {
		t.Fatalf("hetzner_robot alias must normalize to hetzner-robot, got %#v", filtered["module"])
	}
	if _, ok := filtered["instances"].([]any); !ok {
		t.Fatalf("filtered instances must be a list, got %#v", filtered["instances"])
	}
}

func TestListInstances_UnknownModuleErrors(t *testing.T) {
	s := mcpgw.New(t.TempDir())
	raw, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]any{"name": "list_instances", "arguments": map[string]any{"module": "nope"}},
	})
	body, _ := json.Marshal(s.HandleMessage(context.Background(), raw))
	var env struct {
		Result struct {
			IsError bool `json:"isError"`
		} `json:"result"`
	}
	if err := json.Unmarshal(body, &env); err != nil || !env.Result.IsError {
		t.Fatalf("expected tool error for unknown module, got %s", body)
	}
}
