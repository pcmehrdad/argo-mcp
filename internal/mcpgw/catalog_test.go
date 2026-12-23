package mcpgw_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/pcmehrdad/argo-mcp/internal/contract"
	"github.com/pcmehrdad/argo-mcp/internal/mcpgw"
)

func TestOffline_ToolsListMatchesContract(t *testing.T) {
	s := mcpgw.New(t.TempDir())
	resp := s.HandleMessage(context.Background(), []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	raw, err := json.Marshal(resp)
	if err != nil {
		t.Fatal(err)
	}
	var envelope struct {
		Result struct {
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		} `json:"result"`
		Error any `json:"error"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		t.Fatal(err)
	}
	if envelope.Error != nil {
		t.Fatalf("tools/list error: %s", raw)
	}
	got := map[string]struct{}{}
	for _, tool := range envelope.Result.Tools {
		got[tool.Name] = struct{}{}
	}
	for _, name := range contract.ExpectedToolNames {
		if _, ok := got[name]; !ok {
			t.Errorf("missing registered tool: %s", name)
		}
	}
	for name := range got {
		found := false
		for _, want := range contract.ExpectedToolNames {
			if want == name {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("unexpected registered tool: %s", name)
		}
	}
	if len(got) != len(contract.ExpectedToolNames) {
		t.Fatalf("tool count got=%d want=%d", len(got), len(contract.ExpectedToolNames))
	}
}
