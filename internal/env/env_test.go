package env_test

import (
	"testing"

	"github.com/pcmehrdad/argo-mcp/internal/env"
)

const strongToken = "0123456789abcdef0123456789abcdef"

func TestLoad_RequiresAuthToken(t *testing.T) {
	t.Setenv("MCP_AUTH_TOKEN", "")
	_, err := env.Load()
	if err == nil {
		t.Fatal("expected error when MCP_AUTH_TOKEN empty")
	}
}

func TestLoad_RejectsWeakToken(t *testing.T) {
	for _, tok := range []string{"secret", "change-me-mcp-token", "short", "password"} {
		t.Setenv("MCP_AUTH_TOKEN", tok)
		if _, err := env.Load(); err == nil {
			t.Fatalf("expected error for weak token %q", tok)
		}
	}
}

func TestLoad_OK(t *testing.T) {
	t.Setenv("MCP_AUTH_TOKEN", strongToken)
	t.Setenv("MCP_PORT", "3100")
	cfg, err := env.Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.AuthToken != strongToken || cfg.Port != 3100 {
		t.Fatalf("%+v", cfg)
	}
}

func TestLoad_AllowedHosts(t *testing.T) {
	t.Setenv("MCP_AUTH_TOKEN", strongToken)
	t.Setenv("MCP_ALLOWED_HOSTS", "mcp.example.com, 127.0.0.1:3100 ,, ")
	cfg, err := env.Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.AllowedHosts) != 2 || cfg.AllowedHosts[0] != "mcp.example.com" || cfg.AllowedHosts[1] != "127.0.0.1:3100" {
		t.Fatalf("allowed hosts = %#v", cfg.AllowedHosts)
	}
}

func TestWeakAuthToken(t *testing.T) {
	if !env.WeakAuthToken("change-me-mcp-token") {
		t.Fatal("placeholder must be weak")
	}
	if !env.WeakAuthToken("short") {
		t.Fatal("short token must be weak")
	}
	if !env.WeakAuthToken("CHANGE-ME") {
		t.Fatal("placeholder check must be case-insensitive")
	}
	if env.WeakAuthToken(strongToken) {
		t.Fatal("long unique token should be ok")
	}
}
