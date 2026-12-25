package cpanel

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadAll(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("a.yaml", "id: cp-1\nbaseUrl: https://example.com:2083/execute\nusername: userex1\napiToken: tok-1\n")
	write("b.yaml", "id: cp-nouser\nbaseUrl: https://example.com:2083\napiToken: tok-2\n")
	write("c.yaml", "id: cp-off\nenabled: false\nbaseUrl: https://example.com:2083\nusername: u\napiToken: t\n")
	out, err := loadAll(dir)
	if err != nil || len(out) != 1 || out[0].ID != "cp-1" || out[0].BaseURL != "https://example.com:2083" {
		t.Fatalf("loadAll = %+v, %v", out, err)
	}
}
