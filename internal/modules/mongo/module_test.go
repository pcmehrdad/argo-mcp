package mongo

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestURI(t *testing.T) {
	uri := URI(Credentials{Host: "h", Port: 27017, Database: "d", Username: "u", Password: "p@ss"})
	if !strings.HasPrefix(uri, "mongodb://") {
		t.Fatalf("unexpected uri: %s", uri)
	}
	if !strings.Contains(uri, "h:27017") || !strings.Contains(uri, "authSource=d") {
		t.Fatalf("missing parts: %s", uri)
	}
	if strings.Contains(uri, "p@ss@") {
		t.Fatalf("credentials not encoded: %s", uri)
	}
	if got := URI(Credentials{URI: "mongodb+srv://x/y"}); got != "mongodb+srv://x/y" {
		t.Fatalf("uri override ignored: %s", got)
	}
}

func TestWriteOpsRequireAllowWrite(t *testing.T) {
	for op := range writeOps {
		if !writeOps[op] {
			t.Fatalf("op %s marked read", op)
		}
	}
	if writeOps["find"] {
		t.Fatal("find must not be a write op")
	}
}

func TestLoadAll(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("ok.yaml", "id: m-a\nhost: h\ndatabase: d\nusername: u\n")
	write("nodb.yaml", "id: m-b\nusername: u\n")
	write("nouser.yaml", "id: m-c\ndatabase: d\n")
	write("uri.yaml", "id: m-d\nuri: mongodb://h:27017\ndatabase: d\nallowWrite: true\n")
	all, err := loadAll(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 2 {
		t.Fatalf("want 2 valid configs, got %d: %+v", len(all), all)
	}
	if all[0].Port != 27017 || all[0].MaxRows != 500 || all[0].AllowWrite {
		t.Fatalf("defaults wrong: %+v", all[0])
	}
	if !all[1].AllowWrite {
		t.Fatalf("allowWrite must be honoured: %+v", all[1])
	}
}
