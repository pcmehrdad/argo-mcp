package gitea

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

func TestLoadAll_AuthStyleAndFilters(t *testing.T) {
	dir := t.TempDir()
	writeYAML(t, dir, "a-token.yaml", "id: gitea-main\nbaseUrl: https://gitea.example.com/api/v1\ntoken: t1\n")
	writeYAML(t, dir, "b-bearer.yaml", "id: gitea-bearer\nbaseUrl: https://gitea.example.com/api/v1\ntoken: t2\nauthStyle: Bearer\n")
	writeYAML(t, dir, "c-apikey.yaml", "id: gitea-apikey\nbaseUrl: https://gitea.example.com/api/v1\napiToken: t3\n")
	writeYAML(t, dir, "d-template.example.yaml", "id: gitea-example\ntoken: change-me\n")
	writeYAML(t, dir, "e-disabled.yaml", "id: gitea-off\nenabled: false\nbaseUrl: https://x/api/v1\ntoken: t\n")
	writeYAML(t, dir, "f-notoken.yaml", "id: gitea-notoken\nbaseUrl: https://x/api/v1\n")
	writeYAML(t, dir, "g-nobase.yaml", "id: gitea-nobase\ntoken: t\n")
	writeYAML(t, dir, "h-duplicate.yaml", "id: gitea-main\nbaseUrl: https://dup/api/v1\ntoken: other\n")

	got, err := loadAll(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("want 3, got %d: %+v", len(got), got)
	}
	byID := map[string]Credentials{}
	for _, c := range got {
		byID[c.ID] = c
	}
	if c := byID["gitea-main"]; c.AuthStyle != "token" || c.Token != "t1" {
		t.Fatalf("default style must be token: %+v", c)
	}
	if c := byID["gitea-bearer"]; c.AuthStyle != "bearer" {
		t.Fatalf("bearer style not normalized: %+v", c)
	}
	if c := byID["gitea-apikey"]; c.Token != "t3" {
		t.Fatalf("apiToken alias not honored: %+v", c)
	}
	if byID["gitea-main"].BaseURL != "https://gitea.example.com/api/v1" {
		t.Fatalf("duplicate must keep first file")
	}
	if byID["gitea-main"].Timeout != 30*time.Second {
		t.Fatalf("default timeout = %v", byID["gitea-main"].Timeout)
	}
}

func TestListPublic_HidesTokens(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "gitea")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeYAML(t, dir, "x.yaml", "id: gitea-main\nbaseUrl: https://gitea.example.com/api/v1\ntoken: super-secret-gitea-token\n")
	Init(root)

	list, err := ListPublic()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].AuthStyle != "token" {
		t.Fatalf("%+v", list)
	}
	raw, _ := json.Marshal(list)
	if strings.Contains(string(raw), "super-secret-gitea-token") {
		t.Fatalf("secret leaked: %s", raw)
	}
}
