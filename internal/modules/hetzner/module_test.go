package hetzner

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
	writeYAML(t, dir, "a-valid.yaml", "id: hz-main\napiToken: t1\n")
	writeYAML(t, dir, "b-token-alias.yaml", "id: hz-token\ntoken: t2\nbaseUrl: https://api.hetzner.cloud/v1/\n")
	writeYAML(t, dir, "c-template.example.yaml", "id: hz-example\napiToken: change-me\n")
	writeYAML(t, dir, "d-disabled.yaml", "id: hz-off\nenabled: false\napiToken: k\n")
	writeYAML(t, dir, "e-notoken.yaml", "id: hz-notoken\n")
	writeYAML(t, dir, "f-broken.yaml", "id: [\n")
	writeYAML(t, dir, "g-duplicate.yaml", "id: hz-main\napiToken: other\n")

	got, err := loadAll(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("want 2, got %d: %+v", len(got), got)
	}
	byID := map[string]Credentials{}
	for _, c := range got {
		byID[c.ID] = c
	}
	if c := byID["hz-main"]; c.APIToken != "t1" || c.BaseURL != "https://api.hetzner.cloud/v1" || c.Label != "hz-main" {
		t.Fatalf("%+v", c)
	}
	if c := byID["hz-token"]; c.APIToken != "t2" || c.BaseURL != "https://api.hetzner.cloud/v1" {
		t.Fatalf("%+v", c)
	}
	if byID["hz-main"].Timeout != 30*time.Second {
		t.Fatalf("default timeout = %v", byID["hz-main"].Timeout)
	}
}

func TestListPublic_HidesTokens(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "hetzner")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeYAML(t, dir, "x.yaml", "id: hz-main\napiToken: super-secret-hz-token\n")
	Init(root)

	list, err := ListPublic()
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(list)
	if strings.Contains(string(raw), "super-secret-hz-token") {
		t.Fatalf("secret leaked: %s", raw)
	}
}
