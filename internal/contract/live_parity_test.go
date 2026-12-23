package contract_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/pcmehrdad/argo-mcp/internal/contract"
)

// LIVE_MCP_BASE — e.g. http://127.0.0.1:3100
// LIVE_MCP_TOKEN — optional Bearer for MCP_AUTH_TOKEN
//
// When set, these tests freeze Node (or Go) runtime behavior for silent cutover.
func liveBase(t *testing.T) string {
	t.Helper()
	base := os.Getenv("LIVE_MCP_BASE")
	if base == "" {
		t.Skip("set LIVE_MCP_BASE to run live parity against a running gateway")
	}
	return base
}

func TestLive_Health(t *testing.T) {
	base := liveBase(t)
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Get(base + contract.HealthPath)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		t.Fatalf("health status %d: %s", resp.StatusCode, body)
	}
	var h contract.HealthBody
	if err := json.Unmarshal(body, &h); err != nil {
		t.Fatal(err)
	}
	if h.Status != contract.HealthStatus || h.Service != contract.HealthService || h.MCP != contract.HealthMCPPath {
		t.Fatalf("health mismatch: %+v", h)
	}
}

func TestLive_ToolsList_Catalog(t *testing.T) {
	base := liveBase(t)
	token := os.Getenv("LIVE_MCP_TOKEN")

	reqBody := map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "tools/list",
		"params":  map[string]any{},
	}
	raw, _ := json.Marshal(reqBody)
	req, err := http.NewRequest(http.MethodPost, base+contract.MCPPath, bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		t.Fatalf("tools/list HTTP %d: %s", resp.StatusCode, body)
	}

	names := extractToolNames(t, body)
	if len(names) == 0 {
		t.Fatalf("could not parse tool names from response (SDK framing may differ). body=%s", truncate(body, 800))
	}

	want := map[string]struct{}{}
	for _, n := range contract.ExpectedToolNames {
		want[n] = struct{}{}
	}
	got := map[string]struct{}{}
	for _, n := range names {
		got[n] = struct{}{}
	}
	for n := range want {
		if _, ok := got[n]; !ok {
			t.Errorf("missing tool from live server: %s", n)
		}
	}
	for n := range got {
		if _, ok := want[n]; !ok {
			t.Errorf("unexpected extra tool on live server: %s", n)
		}
	}
}

func extractToolNames(t *testing.T, body []byte) []string {
	t.Helper()
	// Direct JSON-RPC result
	var rpc struct {
		Result struct {
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal(body, &rpc); err == nil && len(rpc.Result.Tools) > 0 {
		out := make([]string, 0, len(rpc.Result.Tools))
		for _, tool := range rpc.Result.Tools {
			out = append(out, tool.Name)
		}
		return out
	}

	// Streamable HTTP may wrap as SSE: data: {...}
	var names []string
	for _, line := range bytes.Split(body, []byte("\n")) {
		line = bytes.TrimSpace(line)
		if !bytes.HasPrefix(line, []byte("data:")) {
			continue
		}
		payload := bytes.TrimSpace(bytes.TrimPrefix(line, []byte("data:")))
		rpc.Result.Tools = nil
		if err := json.Unmarshal(payload, &rpc); err != nil {
			continue
		}
		for _, tool := range rpc.Result.Tools {
			names = append(names, tool.Name)
		}
	}
	return names
}

func truncate(b []byte, n int) string {
	if len(b) <= n {
		return string(b)
	}
	return string(b[:n]) + "…"
}
