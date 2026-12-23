package arvan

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

func TestNormalizeAuth(t *testing.T) {
	cases := map[string]string{
		"11111111-2222-3333-4444-555555555555":  "Apikey 11111111-2222-3333-4444-555555555555",
		"Apikey 11111111-2222-3333-4444-555555": "Apikey 11111111-2222-3333-4444-555555",
		"apikey   abc":                          "Apikey abc",
	}
	for in, want := range cases {
		got, err := normalizeAuth(in)
		if err != nil {
			t.Fatalf("%q: %v", in, err)
		}
		if got != want {
			t.Fatalf("%q → %q, want %q", in, got, want)
		}
	}
	if _, err := normalizeAuth("  "); err == nil {
		t.Fatal("empty key must be rejected")
	}
}

func TestLoadAll_DefaultsAndFilters(t *testing.T) {
	dir := t.TempDir()
	writeYAML(t, dir, "a-valid.yaml", "id: arvan-main\napiKey: 11111111-2222-3333-4444-555555555555\n")
	writeYAML(t, dir, "b-template.example.yaml", "id: arvan-example\napiKey: change-me\n")
	writeYAML(t, dir, "c-disabled.yaml", "id: arvan-off\nenabled: false\napiKey: k\n")
	writeYAML(t, dir, "d-duplicate.yaml", "id: arvan-main\napiKey: other\n")
	writeYAML(t, dir, "e-nokey.yaml", "id: arvan-nokey\n")
	writeYAML(t, dir, "f-broken.yaml", "id: [unclosed\n")
	writeYAML(t, dir, "g-ignored.yml", "id: arvan-yml\napiKey: k\n")

	got, err := loadAll(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("want 1 credential, got %d: %+v", len(got), got)
	}
	c := got[0]
	if c.ID != "arvan-main" {
		t.Fatalf("duplicate handling picked %q, first file must win", c.ID)
	}
	if c.Label != "arvan-main" {
		t.Fatalf("label must default to id, got %q", c.Label)
	}
	if c.Authorization != "Apikey 11111111-2222-3333-4444-555555555555" {
		t.Fatalf("authorization = %q", c.Authorization)
	}
	if c.BaseURL != "https://napi.arvancloud.ir/cdn/4.0" {
		t.Fatalf("default baseUrl = %q", c.BaseURL)
	}
	if c.Timeout != 30*time.Second {
		t.Fatalf("default timeout = %v", c.Timeout)
	}
}

func TestLoadAll_Overrides(t *testing.T) {
	dir := t.TempDir()
	writeYAML(t, dir, "x.yaml", strings.Join([]string{
		"id: arvan-custom",
		"label: Custom CDN",
		`api_key: "Apikey raw-token"`,
		"baseUrl: https://cdn.example.com/api/",
		"timeoutMs: 5000",
	}, "\n"))
	got, err := loadAll(dir)
	if err != nil || len(got) != 1 {
		t.Fatalf("got %v err %v", got, err)
	}
	if got[0].Label != "Custom CDN" || got[0].Authorization != "Apikey raw-token" {
		t.Fatalf("%+v", got[0])
	}
	if got[0].BaseURL != "https://cdn.example.com/api" {
		t.Fatalf("trailing slash must be trimmed, got %q", got[0].BaseURL)
	}
	if got[0].Timeout != 5*time.Second {
		t.Fatalf("timeout = %v", got[0].Timeout)
	}
}

func TestListPublic_HidesSecrets(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "arvan")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeYAML(t, dir, "x.yaml", "id: arvan-main\napiKey: super-secret-arvan-key\n")
	Init(root)

	list, err := ListPublic()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || !list[0].Configured {
		t.Fatalf("%+v", list)
	}
	raw, _ := json.Marshal(list)
	if strings.Contains(string(raw), "super-secret-arvan-key") {
		t.Fatalf("secret leaked into list_instances: %s", raw)
	}
}
