package headscale

import (
	"os"
	"path/filepath"
	"testing"
)

func TestNormalizeBase(t *testing.T) {
	for in, want := range map[string]string{
		"https://hs.example.com":        "https://hs.example.com/api/v1",
		"https://hs.example.com/":       "https://hs.example.com/api/v1",
		"https://hs.example.com/api/v1": "https://hs.example.com/api/v1",
		"http://10.0.0.5:8080/api/v1/":  "http://10.0.0.5:8080/api/v1",
	} {
		got, err := normalizeBase(in)
		if err != nil || got != want {
			t.Fatalf("normalizeBase(%q) = %q, %v (want %q)", in, got, err, want)
		}
	}
	if _, err := normalizeBase(""); err == nil {
		t.Fatal("empty baseUrl must fail")
	}
	if _, err := normalizeBase("hs.example.com"); err == nil {
		t.Fatal("scheme-less baseUrl must fail")
	}
}

func TestLoadAll(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("a.yaml", "id: hs-main\nbaseUrl: https://hs.example.com\napiToken: key-123\n")
	write("b.yaml", "id: hs-nobase\napiToken: key-123\n")
	write("c.yaml", "id: hs-notok\nbaseUrl: https://hs.example.com\n")
	out, err := loadAll(dir)
	if err != nil || len(out) != 1 || out[0].ID != "hs-main" || out[0].BaseURL != "https://hs.example.com/api/v1" {
		t.Fatalf("loadAll = %+v, %v", out, err)
	}
}
