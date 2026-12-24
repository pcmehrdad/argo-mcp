package mcpproxy

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

func newUpstream(t *testing.T, token string) *httptest.Server {
	t.Helper()
	up := server.NewMCPServer("upstream", "1.0.0", server.WithToolCapabilities(true))
	up.AddTool(mcp.NewTool("echo",
		mcp.WithDescription("echo back the text"),
		mcp.WithString("text", mcp.Required()),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return mcp.NewToolResultText("echo:" + req.GetString("text", "")), nil
	})
	h := server.NewStreamableHTTPServer(up, server.WithStateLess(true))
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if token != "" && r.Header.Get("Authorization") != "Bearer "+token {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(ts.Close)
	return ts
}

func TestListAndCallUpstream(t *testing.T) {
	ts := newUpstream(t, "s3cret-token")
	c := Credentials{
		ID: "up-ok", URL: ts.URL, Token: "s3cret-token", Timeout: 5 * time.Second,
	}
	c.fingerprint = fingerprint(c)

	tools, err := listTools(context.Background(), c)
	if err != nil {
		t.Fatalf("listTools: %v", err)
	}
	if len(tools) != 1 || tools[0].Name != "echo" {
		t.Fatalf("unexpected tools: %+v", tools)
	}

	res, err := callTool(context.Background(), c, "echo", map[string]any{"text": "hi"})
	if err != nil {
		t.Fatalf("callTool: %v", err)
	}
	if res.IsError || len(res.Content) == 0 {
		t.Fatalf("unexpected result: %+v", res)
	}
	if tc, ok := res.Content[0].(mcp.TextContent); !ok || tc.Text != "echo:hi" {
		t.Fatalf("unexpected content: %#v", res.Content[0])
	}
}

func TestUpstreamAuthFailure(t *testing.T) {
	ts := newUpstream(t, "right")
	c := Credentials{ID: "up-bad", URL: ts.URL, Token: "wrong", Timeout: 5 * time.Second}
	c.fingerprint = fingerprint(c)
	if _, err := listTools(context.Background(), c); err == nil {
		t.Fatal("expected auth failure")
	}
}

func TestLoadAllYAML(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("ok.yaml", "id: ext-1\nurl: https://mcp.example.com/mcp\ntoken: abc\nheaders:\n  X-Team: ops\n")
	write("nourl.yaml", "id: ext-2\n")
	write("badscheme.yaml", "id: ext-3\nurl: ftp://x\n")
	write("zz-dup.yaml", "id: ext-1\nurl: https://other.example.com/mcp\n")
	write("off.yaml", "id: ext-4\nenabled: false\nurl: https://off.example.com/mcp\n")

	out, err := loadAll(dir)
	if err != nil {
		t.Fatalf("loadAll: %v", err)
	}
	if len(out) != 1 {
		t.Fatalf("expected 1 valid instance, got %d: %+v", len(out), out)
	}
	c := out[0]
	if c.ID != "ext-1" || c.Token != "abc" || c.Headers["X-Team"] != "ops" {
		t.Fatalf("unexpected credentials: %+v", c)
	}
	if c.Timeout != 60*time.Second {
		t.Fatalf("default timeout = %s", c.Timeout)
	}

	pub := Public{ID: c.ID, Auth: authKind(c)}
	if pub.Auth != "bearer" {
		t.Fatalf("auth kind = %s", pub.Auth)
	}
}

func TestNormalizeURL(t *testing.T) {
	if _, err := normalizeURL(""); err == nil {
		t.Fatal("empty url must fail")
	}
	if _, err := normalizeURL("ftp://x"); err == nil {
		t.Fatal("non-http url must fail")
	}
	u, err := normalizeURL(" https://mcp.example.com/mcp ")
	if err != nil || u != "https://mcp.example.com/mcp" {
		t.Fatalf("normalizeURL = %q, %v", u, err)
	}
	if !strings.HasPrefix(u, "https://") {
		t.Fatal("unexpected prefix")
	}
}

func TestFingerprintChangesOnTokenChange(t *testing.T) {
	a := Credentials{URL: "https://x/mcp", Token: "one", Timeout: time.Second}
	b := a
	b.Token = "two"
	if fingerprint(a) == fingerprint(b) {
		t.Fatal("token change must change fingerprint")
	}
}
