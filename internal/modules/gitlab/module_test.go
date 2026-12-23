package gitlab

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

func TestLoadAll_AuthStyleAliasesAndFilters(t *testing.T) {
	dir := t.TempDir()
	writeYAML(t, dir, "a-default.yaml", "id: gitlab-main\nbaseUrl: https://gitlab.example.com/api/v4\ntoken: t1\n")
	writeYAML(t, dir, "b-bearer.yaml", "id: gitlab-bearer\nbaseUrl: https://gitlab.example.com/api/v4\ntoken: t2\nauthStyle: authorization\n")
	writeYAML(t, dir, "c-private.yaml", "id: gitlab-private\nbaseUrl: https://gitlab.example.com/api/v4\nprivateToken: t3\n")
	writeYAML(t, dir, "d-template.example.yaml", "id: gitlab-example\ntoken: change-me\n")
	writeYAML(t, dir, "e-disabled.yaml", "id: gitlab-off\nenabled: false\nbaseUrl: https://x/api/v4\ntoken: t\n")
	writeYAML(t, dir, "f-notoken.yaml", "id: gitlab-notoken\nbaseUrl: https://x/api/v4\n")
	writeYAML(t, dir, "g-duplicate.yaml", "id: gitlab-main\nbaseUrl: https://dup/api/v4\ntoken: other\n")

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
	if c := byID["gitlab-main"]; c.AuthStyle != "private_token" || c.Token != "t1" {
		t.Fatalf("default style: %+v", c)
	}
	if c := byID["gitlab-bearer"]; c.AuthStyle != "bearer" {
		t.Fatalf("authorization must collapse to bearer: %+v", c)
	}
	if c := byID["gitlab-private"]; c.Token != "t3" {
		t.Fatalf("privateToken alias: %+v", c)
	}
	if byID["gitlab-main"].BaseURL != "https://gitlab.example.com/api/v4" {
		t.Fatal("duplicate must keep first file")
	}
	if byID["gitlab-main"].Timeout != 30*time.Second {
		t.Fatalf("default timeout = %v", byID["gitlab-main"].Timeout)
	}
}

func TestLoadAll_DefaultBaseURL(t *testing.T) {
	dir := t.TempDir()
	writeYAML(t, dir, "x.yaml", "id: gitlab-com\ntoken: t\n")
	got, err := loadAll(dir)
	if err != nil || len(got) != 1 {
		t.Fatalf("%v %v", got, err)
	}
	if got[0].BaseURL != "https://gitlab.com/api/v4" {
		t.Fatalf("default base = %q", got[0].BaseURL)
	}
}

func TestListPublic_HidesTokens(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "gitlab")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeYAML(t, dir, "x.yaml", "id: gitlab-main\nbaseUrl: https://gitlab.example.com/api/v4\ntoken: super-secret-gitlab-token\n")
	Init(root)

	list, err := ListPublic()
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(list)
	if strings.Contains(string(raw), "super-secret-gitlab-token") {
		t.Fatalf("secret leaked: %s", raw)
	}
}
