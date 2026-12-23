package nama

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

func TestNormalizeActionBase(t *testing.T) {
	cases := map[string]string{
		"https://host.example.com/app":                "https://host.example.com/app/api/v1/action/",
		"https://host.example.com/app/api/v1/action":  "https://host.example.com/app/api/v1/action/",
		"https://host.example.com/app/api/v1/action/": "https://host.example.com/app/api/v1/action/",
	}
	for in, want := range cases {
		got, err := normalizeActionBase(in)
		if err != nil {
			t.Fatalf("%q: %v", in, err)
		}
		if got != want {
			t.Fatalf("%q → %q, want %q", in, got, want)
		}
	}
	if _, err := normalizeActionBase("host.example.com/app"); err == nil {
		t.Fatal("missing protocol must be rejected")
	}
}

func TestActionBaseFromHost(t *testing.T) {
	if got := actionBaseFromHost("203.0.113.20/app", "http"); got != "http://203.0.113.20/app/api/v1/action/" {
		t.Fatalf("%q", got)
	}
	if got := actionBaseFromHost("https://host.example.com/", "https"); got != "https://host.example.com/api/v1/action/" {
		t.Fatalf("scheme must not be duplicated: %q", got)
	}
}

func TestLoadAll_DefaultsAndFilters(t *testing.T) {
	dir := t.TempDir()
	writeYAML(t, dir, "a-valid.yaml", "id: 30nama-main\napiKey: key1\n")
	writeYAML(t, dir, "b-full.yaml", "id: 30nama-full\napiKey: key2\nuserToken: sess2\nbaseUrl: https://host.example.com/app\ntimeoutMs: 5000\n")
	writeYAML(t, dir, "c-template.example.yaml", "id: 30nama-example\napiKey: change-me\n")
	writeYAML(t, dir, "d-disabled.yaml", "id: 30nama-off\nenabled: false\napiKey: k\n")
	writeYAML(t, dir, "e-nokey.yaml", "id: 30nama-nokey\n")
	writeYAML(t, dir, "f-badbase.yaml", "id: 30nama-badbase\napiKey: k\nbaseUrl: no-scheme\n")
	writeYAML(t, dir, "g-duplicate.yaml", "id: 30nama-main\napiKey: other\n")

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
	main := byID["30nama-main"]
	if main.APIKey != "key1" || main.UserToken != "" {
		t.Fatalf("%+v", main)
	}
	if main.PreferredProtocol != "https" || main.EndpointBackupURL != defaultBackup {
		t.Fatalf("defaults: %+v", main)
	}
	if main.Platform != "android" || main.AppVersion != defaultAppVer || main.UserAgent != defaultUA {
		t.Fatalf("defaults: %+v", main)
	}
	if main.Timeout != 30*time.Second || main.TLSInsecure {
		t.Fatalf("defaults: %+v", main)
	}
	full := byID["30nama-full"]
	if full.BaseURL != "https://host.example.com/app/api/v1/action/" || full.UserToken != "sess2" {
		t.Fatalf("%+v", full)
	}
	if full.Timeout != 5*time.Second {
		t.Fatalf("timeout = %v", full.Timeout)
	}
}

func TestListPublic_HidesKeys(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "30nama")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeYAML(t, dir, "x.yaml", "id: 30nama-main\napiKey: super-secret-api-key\nuserToken: super-secret-session\n")
	Init(root)

	list, err := ListPublic()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || !list[0].HasToken {
		t.Fatalf("%+v", list)
	}
	raw, _ := json.Marshal(list)
	for _, secret := range []string{"super-secret-api-key", "super-secret-session"} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("secret leaked: %s", raw)
		}
	}
}
