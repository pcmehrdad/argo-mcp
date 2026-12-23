package vlogs

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/mark3labs/mcp-go/server"
)

// callTool registers the module against a config pointing at baseURL and runs
// one tools/call, returning the text payload and the isError flag.
func callTool(t *testing.T, baseURL, name string, args map[string]any) (string, bool) {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, "vlogs")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := fmt.Sprintf("id: vlogs-test\nbaseUrl: %s\nbearerToken: tok\naccountId: \"7\"\nmaxLimit: 50\n", baseURL)
	writeYAML(t, dir, "vlogs-test.yaml", cfg)
	Init(root)

	s := server.NewMCPServer("t", "0", server.WithToolCapabilities(true))
	Register(s)
	raw, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]any{"name": name, "arguments": args},
	})
	body, _ := json.Marshal(s.HandleMessage(context.Background(), raw))

	var env struct {
		Result struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
			IsError bool `json:"isError"`
		} `json:"result"`
	}
	if err := json.Unmarshal(body, &env); err != nil || len(env.Result.Content) == 0 {
		t.Fatalf("bad response: %s", body)
	}
	return env.Result.Content[0].Text, env.Result.IsError
}

func TestVlogsQuery_RoundTrip(t *testing.T) {
	var gotPath, gotAuth, gotAccount string
	var gotForm map[string][]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		gotAccount = r.Header.Get("AccountID")
		_ = r.ParseForm()
		gotForm = r.PostForm
		w.Header().Set("Content-Type", "application/stream+json")
		_, _ = fmt.Fprint(w, "{\"_msg\":\"a\"}\n{\"_msg\":\"b\"}\n")
	}))
	defer srv.Close()

	text, isErr := callTool(t, srv.URL, "vlogs_query", map[string]any{
		"instance_id": "vlogs-test", "query": "_time:5m error", "limit": 500,
	})
	if isErr {
		t.Fatalf("tool error: %s", text)
	}
	if gotPath != "/select/logsql/query" || gotAuth != "Bearer tok" || gotAccount != "7" {
		t.Fatalf("path=%q auth=%q account=%q", gotPath, gotAuth, gotAccount)
	}
	if gotForm["query"][0] != "_time:5m error" || gotForm["limit"][0] != "50" {
		t.Fatalf("limit must be clamped to maxLimit: %v", gotForm)
	}

	var out struct {
		Count int   `json:"count"`
		Limit int   `json:"limit"`
		Rows  []any `json:"rows"`
	}
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		t.Fatal(err)
	}
	if out.Count != 2 || len(out.Rows) != 2 || out.Limit != 50 {
		t.Fatalf("%s", text)
	}
}

func TestVlogsAPI_RefusesTail(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatalf("tail must not reach upstream, got %s", r.URL.Path)
	}))
	defer srv.Close()

	text, isErr := callTool(t, srv.URL, "vlogs_api", map[string]any{
		"instance_id": "vlogs-test", "method": "GET", "path": "/select/logsql/tail",
	})
	if !isErr {
		t.Fatalf("expected tool error, got %s", text)
	}
}
