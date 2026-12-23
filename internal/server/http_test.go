package server_test

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	mcpserver "github.com/mark3labs/mcp-go/server"

	"github.com/pcmehrdad/argo-mcp/internal/env"
	appserver "github.com/pcmehrdad/argo-mcp/internal/server"
	"github.com/pcmehrdad/argo-mcp/internal/version"
)

func TestReadyAndBearer(t *testing.T) {
	dir := t.TempDir()
	cfg := env.Config{AuthToken: "tok", ConfigDir: dir, Host: "127.0.0.1", Port: 9}
	mcp := mcpserver.NewMCPServer("t", "0")
	srv := appserver.New(cfg, mcp, nil)

	rr := httptest.NewRecorder()
	srv.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/ready", nil))
	if rr.Code != 200 {
		t.Fatalf("ready=%d body=%s", rr.Code, rr.Body.String())
	}
	var ready map[string]any
	_ = json.Unmarshal(rr.Body.Bytes(), &ready)
	if ready["status"] != "ready" {
		t.Fatalf("%v", ready)
	}

	rr2 := httptest.NewRecorder()
	srv.ServeHTTP(rr2, httptest.NewRequest(http.MethodPost, "/mcp", nil))
	if rr2.Code != 401 {
		t.Fatalf("expected 401 without bearer, got %d", rr2.Code)
	}

	req3 := httptest.NewRequest(http.MethodPost, "/mcp", nil)
	req3.Header.Set("Authorization", "Bearer tok")
	rr3 := httptest.NewRecorder()
	srv.ServeHTTP(rr3, req3)
	if rr3.Code == 401 {
		t.Fatal("bearer tok should pass auth gate")
	}
}

func TestReadyMissingConfigDir(t *testing.T) {
	cfg := env.Config{AuthToken: "tok", ConfigDir: t.TempDir() + "/missing", Host: "127.0.0.1", Port: 9}
	srv := appserver.New(cfg, mcpserver.NewMCPServer("t", "0"), nil)
	rr := httptest.NewRecorder()
	srv.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/ready", nil))
	if rr.Code != http.StatusServiceUnavailable {
		t.Fatalf("got %d", rr.Code)
	}
}

func TestHealthReportsVersion(t *testing.T) {
	cfg := env.Config{AuthToken: "tok", ConfigDir: t.TempDir(), Host: "127.0.0.1", Port: 9}
	srv := appserver.New(cfg, mcpserver.NewMCPServer("t", "0"), nil)
	rr := httptest.NewRecorder()
	srv.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/health", nil))
	if rr.Code != 200 {
		t.Fatalf("health=%d", rr.Code)
	}
	var body map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["version"] != version.Version {
		t.Fatalf("version=%v want %s", body["version"], version.Version)
	}
}

// mcpPost sends an MCP POST with the given Host header, pretending the request
// arrived over a loopback connection so DNS-rebinding protection applies.
func mcpPost(t *testing.T, srv http.Handler, host string) int {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	req.RemoteAddr = "127.0.0.1:51234"
	req = req.WithContext(context.WithValue(req.Context(), http.LocalAddrContextKey, &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 3100}))
	req.Host = host
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Authorization", "Bearer tok")
	rr := httptest.NewRecorder()
	srv.ServeHTTP(rr, req)
	return rr.Code
}

func TestMCP_DNSRebindingProtection(t *testing.T) {
	cfg := env.Config{AuthToken: "tok", ConfigDir: t.TempDir(), Host: "127.0.0.1", Port: 9}
	srv := appserver.New(cfg, mcpserver.NewMCPServer("t", "0"), nil)

	if code := mcpPost(t, srv, "localhost:3100"); code == http.StatusForbidden {
		t.Fatal("loopback Host header must be accepted")
	}
	if code := mcpPost(t, srv, "evil.example.com"); code != http.StatusForbidden {
		t.Fatalf("rebinding attempt over loopback must be 403, got %d", code)
	}
}

func TestMCP_AllowedHosts(t *testing.T) {
	cfg := env.Config{
		AuthToken: "tok", ConfigDir: t.TempDir(), Host: "0.0.0.0", Port: 9,
		AllowedHosts: []string{"mcp.example.com"},
	}
	srv := appserver.New(cfg, mcpserver.NewMCPServer("t", "0"), nil)

	if code := mcpPost(t, srv, "mcp.example.com"); code == http.StatusForbidden {
		t.Fatal("allowlisted host must be accepted")
	}
	if code := mcpPost(t, srv, "other.example.com"); code != http.StatusForbidden {
		t.Fatalf("host outside allowlist must be 403, got %d", code)
	}
}
