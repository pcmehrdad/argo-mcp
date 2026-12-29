package cloudflare

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeYAML(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestLoadAll_DefaultsAndFilters(t *testing.T) {
	dir := t.TempDir()
	writeYAML(t, dir, "a-valid.yaml", "id: cf-main\napiToken: secret-token\n")
	writeYAML(t, dir, "b-template.example.yaml", "id: cf-example\napiToken: change-me\n")
	writeYAML(t, dir, "c-disabled.yaml", "id: cf-off\nenabled: false\napiToken: k\n")
	writeYAML(t, dir, "d-duplicate.yaml", "id: cf-main\napiToken: other\n")
	writeYAML(t, dir, "e-notoken.yaml", "id: cf-nokey\n")
	writeYAML(t, dir, "f-broken.yaml", "id: [\n")

	got, err := loadAll(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("want 1, got %d: %+v", len(got), got)
	}
	c := got[0]
	if c.ID != "cf-main" || c.APIToken != "secret-token" || c.Label != "cf-main" {
		t.Fatalf("%+v", c)
	}
	if c.BaseURL != "https://api.cloudflare.com/client/v4" {
		t.Fatalf("default base = %q", c.BaseURL)
	}
	if c.Timeout != 30*time.Second {
		t.Fatalf("default timeout = %v", c.Timeout)
	}
}

func TestLoadAll_InvalidProxySkipped(t *testing.T) {
	dir := t.TempDir()
	writeYAML(t, dir, "a-valid.yaml", "id: cf-main\napiToken: secret-token\n")
	writeYAML(t, dir, "b-bad-proxy.yaml", "id: cf-bad\napiToken: t\nproxy: socks4://127.0.0.1:1080\n")
	writeYAML(t, dir, "c-ok-proxy.yaml", "id: cf-ok\napiToken: t\nproxy: socks5h://127.0.0.1:1080\n")
	writeYAML(t, dir, "d-empty-proxy.yaml", "id: cf-empty\napiToken: t\nproxy: \"  \"\n")

	got, err := loadAll(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("want 3 loaded instances, got %d: %+v", len(got), got)
	}
	byID := map[string]Credentials{}
	for _, c := range got {
		byID[c.ID] = c
	}
	if _, ok := byID["cf-bad"]; ok {
		t.Fatal("invalid proxy must skip that file")
	}
	if byID["cf-main"].Proxy != "" || byID["cf-empty"].Proxy != "" {
		t.Fatalf("empty proxy must stay unused: %+v", byID)
	}
	if byID["cf-ok"].Proxy != "socks5h://127.0.0.1:1080" {
		t.Fatalf("proxy = %q", byID["cf-ok"].Proxy)
	}
}

func TestLoadAll_AccountsMetadata(t *testing.T) {
	dir := t.TempDir()
	writeYAML(t, dir, "x.yaml", strings.Join([]string{
		"id: cf-all",
		"apiToken: t",
		"accountId: acc-1",
		"accounts:",
		"  - id: acc-1",
		"    label: Named By Label",
		"  - id: acc-2",
		"    name: Named By Name",
		"  - id: acc-3",
		"  - name: no-id-is-dropped",
	}, "\n"))
	got, err := loadAll(dir)
	if err != nil || len(got) != 1 {
		t.Fatalf("%v %v", got, err)
	}
	accs := got[0].Accounts
	if len(accs) != 3 {
		t.Fatalf("want 3 accounts, got %+v", accs)
	}
	if accs[0].Name != "Named By Label" || accs[1].Name != "Named By Name" {
		t.Fatalf("label/name fallback broken: %+v", accs)
	}
	if accs[2].Name != "acc-3" {
		t.Fatalf("name must fall back to id, got %q", accs[2].Name)
	}
}

func TestExpandPath_AccountPlaceholders(t *testing.T) {
	creds := Credentials{BaseURL: "https://api.cloudflare.com/client/v4", AccountID: "cfg-acc"}
	cases := map[string]string{
		"/accounts/{account_id}/dns_records": "/accounts/cfg-acc/dns_records",
		"/accounts/$ACCOUNT_ID/zones":        "/accounts/cfg-acc/zones",
		"/user/tokens":                       "/user/tokens",
	}
	for in, want := range cases {
		got, err := expandPath(creds, in, "")
		if err != nil {
			t.Fatalf("%q: %v", in, err)
		}
		if got != want {
			t.Fatalf("%q → %q, want %q", in, got, want)
		}
	}
	if got, err := expandPath(creds, "/accounts/{accountId}/x", "arg-acc"); err != nil || got != "/accounts/arg-acc/x" {
		t.Fatalf("arg override: %q %v", got, err)
	}
}

func TestListPublic_HidesSecrets(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "cloudflare")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeYAML(t, dir, "x.yaml", "id: cf-main\napiToken: super-secret-cf-token\nproxy: socks5://user:super-secret-proxy@127.0.0.1:1080\n")
	Init(root)

	list, err := ListPublic()
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(list)
	if strings.Contains(string(raw), "super-secret-cf-token") || strings.Contains(string(raw), "super-secret-proxy") || strings.Contains(string(raw), "socks5://") {
		t.Fatalf("secret leaked: %s", raw)
	}
}
