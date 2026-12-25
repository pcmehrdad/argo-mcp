package tailscale

import (
	"os"
	"path/filepath"
	"testing"
)

func TestNormalizeBase(t *testing.T) {
	for in, want := range map[string]string{
		"":                                   defaultBaseURL,
		"https://api.tailscale.com":          defaultBaseURL,
		"https://api.tailscale.com/api/v2/":  defaultBaseURL,
		"https://proxy.internal:8443/api/v2": "https://proxy.internal:8443/api/v2",
	} {
		got, err := normalizeBase(in)
		if err != nil || got != want {
			t.Fatalf("normalizeBase(%q) = %q, %v (want %q)", in, got, err, want)
		}
	}
	if _, err := normalizeBase("api.tailscale.com"); err == nil {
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
	write("a.yaml", "id: ts-main\napiToken: tskey-api-123\n")
	write("b.yaml", "id: ts-bad\n")
	write("c.yaml", "id: ts-off\nenabled: false\napiToken: tskey-api-456\n")
	out, err := loadAll(dir)
	if err != nil || len(out) != 1 || out[0].ID != "ts-main" || out[0].BaseURL != defaultBaseURL {
		t.Fatalf("loadAll = %+v, %v", out, err)
	}
}
