package whm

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
	write("a.yaml", "id: whm-1\nbaseUrl: https://host.example.com:2087/json-api\nusername: root\napiToken: tok-1\n")
	write("b.yaml", "id: whm-2\nbaseUrl: https://host2.example.com:2087\nusername: root\naccessHash: \"line1\\nline2\"\n")
	write("c.yaml", "id: whm-bad\nbaseUrl: https://host3.example.com:2087\nusername: root\n")
	out, err := loadAll(dir)
	if err != nil || len(out) != 2 {
		t.Fatalf("loadAll = %+v, %v", out, err)
	}
	if out[0].authHeader() != "whm root:tok-1" || out[0].authKind() != "apiToken" {
		t.Fatalf("whm-1 auth = %q (%s)", out[0].authHeader(), out[0].authKind())
	}
	if out[1].authHeader() != "WHM root:line1line2" || out[1].authKind() != "accessHash" {
		t.Fatalf("whm-2 auth = %q (%s)", out[1].authHeader(), out[1].authKind())
	}
}
