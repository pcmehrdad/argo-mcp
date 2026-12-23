package vlogs

import (
	"encoding/base64"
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

func TestNormalizeBase(t *testing.T) {
	cases := map[string]string{
		"https://vlogs.example.com":               "https://vlogs.example.com",
		"https://vlogs.example.com/":              "https://vlogs.example.com",
		"https://vlogs.example.com/select/logsql": "https://vlogs.example.com",
		"https://vmauth.example.com/vlogs/select": "https://vmauth.example.com/vlogs",
		"http://192.0.2.5:9428":                   "http://192.0.2.5:9428",
	}
	for in, want := range cases {
		got, err := normalizeBase(in)
		if err != nil {
			t.Fatalf("%q: %v", in, err)
		}
		if got != want {
			t.Fatalf("%q → %q, want %q", in, got, want)
		}
	}
	for _, bad := range []string{"", "vlogs.example.com"} {
		if _, err := normalizeBase(bad); err == nil {
			t.Fatalf("expected error for %q", bad)
		}
	}
}

func TestParseJSONLines(t *testing.T) {
	body := "{\"_time\":\"2026-01-01T00:00:00Z\",\"_msg\":\"a\"}\n\n{\"_time\":\"2026-01-01T00:00:01Z\",\"_msg\":\"b\"}\n"
	rows, err := parseJSONLines(body)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Fatalf("rows=%d", len(rows))
	}
	single, err := parseJSONLines(map[string]any{"_msg": "x"})
	if err != nil || len(single) != 1 {
		t.Fatalf("single=%v err=%v", single, err)
	}
	empty, err := parseJSONLines(nil)
	if err != nil || len(empty) != 0 {
		t.Fatalf("empty=%v err=%v", empty, err)
	}
	if _, err := parseJSONLines("not json\n"); err == nil {
		t.Fatal("non-JSON line must be rejected")
	}
}

func TestEncodeForm(t *testing.T) {
	ct, raw, err := encodeForm(map[string]any{"query": "_time:5m error", "limit": 10, "field": []any{"level", "app"}})
	if err != nil {
		t.Fatal(err)
	}
	if ct != "application/x-www-form-urlencoded" {
		t.Fatal(ct)
	}
	got := string(raw)
	for _, want := range []string{"query=_time%3A5m+error", "limit=10", "field=level", "field=app"} {
		if !strings.Contains(got, want) {
			t.Fatalf("%q missing %q", got, want)
		}
	}
	if _, _, err := encodeForm(42); err == nil {
		t.Fatal("non-form body must be rejected")
	}
}

func TestLoadAll_AuthLimitsAndFilters(t *testing.T) {
	dir := t.TempDir()
	writeYAML(t, dir, "a-open.yaml", "id: vlogs-open\nbaseUrl: http://192.0.2.5:9428/\n")
	writeYAML(t, dir, "b-bearer.yaml", "id: vlogs-bearer\nbaseUrl: https://vlogs.example.com\nbearerToken: tok\naccountId: \"7\"\nprojectId: \"3\"\n")
	writeYAML(t, dir, "c-basic.yaml", "id: vlogs-basic\nurl: https://vlogs.example.com/select/logsql\nusername: reader\npassword: pw\ndefaultLimit: 5000\nmaxLimit: 200\n")
	writeYAML(t, dir, "d-template.example.yaml", "id: vlogs-example\nbaseUrl: https://vlogs.example.com\n")
	writeYAML(t, dir, "e-disabled.yaml", "id: vlogs-off\nenabled: false\nbaseUrl: https://vlogs.example.com\n")
	writeYAML(t, dir, "f-nobase.yaml", "id: vlogs-nobase\n")
	writeYAML(t, dir, "g-duplicate.yaml", "id: vlogs-open\nbaseUrl: https://dup.example.com\n")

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

	open := byID["vlogs-open"]
	if open.BaseURL != "http://192.0.2.5:9428" || authKind(open) != "none" {
		t.Fatalf("open: %+v", open)
	}
	if open.DefaultLimit != defaultLimit || open.MaxLimit != defaultMaxLimit || open.Timeout != 60*time.Second {
		t.Fatalf("defaults: %+v", open)
	}

	bearer := byID["vlogs-bearer"]
	if bearer.Headers["Authorization"] != "Bearer tok" || authKind(bearer) != "bearer" {
		t.Fatalf("bearer: %+v", bearer)
	}
	if h := requestHeaders(bearer, map[string]any{}); h["AccountID"] != "7" || h["ProjectID"] != "3" {
		t.Fatalf("tenant headers: %+v", h)
	}
	if h := requestHeaders(bearer, map[string]any{"account_id": "9"}); h["AccountID"] != "9" {
		t.Fatalf("account_id arg must override config: %+v", h)
	}

	basic := byID["vlogs-basic"]
	wantBasic := "Basic " + base64.StdEncoding.EncodeToString([]byte("reader:pw"))
	if basic.Headers["Authorization"] != wantBasic || basic.BaseURL != "https://vlogs.example.com" {
		t.Fatalf("basic: %+v", basic)
	}
	if basic.MaxLimit != 200 || basic.DefaultLimit != 100 {
		t.Fatalf("defaultLimit above maxLimit must fall back: %+v", basic)
	}
}

func TestListPublic_HidesCredentials(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "vlogs")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeYAML(t, dir, "x.yaml", "id: vlogs-main\nbaseUrl: https://vlogs.example.com\nbearerToken: super-secret-vlogs-token\nheaders:\n  X-Api-Key: super-secret-header\n")
	Init(root)

	list, err := ListPublic()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Auth != "bearer" {
		t.Fatalf("%+v", list)
	}
	raw, _ := json.Marshal(list)
	for _, secret := range []string{"super-secret-vlogs-token", "super-secret-header"} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("secret leaked: %s", raw)
		}
	}
}
