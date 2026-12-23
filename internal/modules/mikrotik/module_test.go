package mikrotik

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
	writeYAML(t, dir, "a-valid.yaml", "id: mt-1\nhost: 192.0.2.1\nport: 8728\nuser: mcp\npassword: p\n")
	writeYAML(t, dir, "b-tls.yaml", "id: mt-tls\nhost: 192.0.2.2\nport: 8729\nuser: mcp\npassword: p\ntls: true\ntlsInsecure: true\n")
	writeYAML(t, dir, "c-template.example.yaml", "id: mt-example\nhost: 127.0.0.1\nport: 8728\nuser: example\npassword: example\n")
	writeYAML(t, dir, "d-disabled.yaml", "id: mt-off\nenabled: false\nhost: 10.0.0.1\nport: 8728\nuser: x\npassword: y\n")
	writeYAML(t, dir, "e-noport.yaml", "id: mt-noport\nhost: 10.0.0.2\nuser: x\npassword: y\n")
	writeYAML(t, dir, "f-nopass.yaml", "id: mt-nopass\nhost: 10.0.0.3\nport: 8728\nuser: x\n")
	writeYAML(t, dir, "g-duplicate.yaml", "id: mt-1\nhost: 192.0.2.9\nport: 8728\nuser: dup\npassword: dup\n")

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
	plain := byID["mt-1"]
	if plain.Host != "192.0.2.1" || plain.User != "mcp" || plain.TLS {
		t.Fatalf("%+v", plain)
	}
	if plain.Timeout != 10*time.Second || plain.Label != "mt-1" {
		t.Fatalf("defaults: %+v", plain)
	}
	tls := byID["mt-tls"]
	if !tls.TLS || !tls.TLSInsecure {
		t.Fatalf("%+v", tls)
	}
}

func TestListPublic_HidesPasswords(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "mikrotik")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeYAML(t, dir, "x.yaml", "id: mt-1\nhost: 192.0.2.1\nport: 8728\nuser: mcp\npassword: super-secret-router-pass\n")
	Init(root)

	list, err := ListPublic()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Host != "192.0.2.1" || list[0].Port != 8728 {
		t.Fatalf("%+v", list)
	}
	raw, _ := json.Marshal(list)
	if strings.Contains(string(raw), "super-secret-router-pass") {
		t.Fatalf("password leaked: %s", raw)
	}
}
