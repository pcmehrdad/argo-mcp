package amqp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadAllFromURL(t *testing.T) {
	dir := t.TempDir()
	body := "id: mq\nurl: amqp://mcp:secret@192.0.2.10:5672/app\n"
	if err := os.WriteFile(filepath.Join(dir, "a.yaml"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	all, err := loadAll(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 1 || all[0].Host != "192.0.2.10" || all[0].Port != 5672 || all[0].Vhost != "app" || all[0].AllowWrite {
		t.Fatalf("got %+v", all)
	}
	got := all[0].amqpURL()
	if !strings.HasPrefix(got, "amqp://") || !strings.Contains(got, "192.0.2.10") {
		t.Fatalf("url %s", got)
	}
}

func TestLoadAllHostPortDefaultVhost(t *testing.T) {
	dir := t.TempDir()
	body := "id: mq\nhost: 192.0.2.10\nport: 5672\nusername: mcp\npassword: secret\n"
	if err := os.WriteFile(filepath.Join(dir, "a.yaml"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	all, err := loadAll(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 1 || all[0].Vhost != "/" || all[0].Port != 5672 {
		t.Fatalf("got %+v", all)
	}
}

func TestListPublicOmitsPassword(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "amqp")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	body := "id: mq\nhost: 192.0.2.10\nusername: mcp\npassword: SUPERSECRET\n"
	if err := os.WriteFile(filepath.Join(dir, "a.yaml"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	Init(root)
	pub, err := ListPublic()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(pub)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "SUPERSECRET") {
		t.Fatalf("secret leaked in list_instances payload: %s", raw)
	}
}
