package mysql

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	drivermysql "github.com/go-sql-driver/mysql"
)

func TestDSNReadOnlySession(t *testing.T) {
	dsn := DSN(Credentials{Host: "h", Port: 3306, Database: "d", Username: "u", Password: "p@ss:w"})
	if !strings.Contains(dsn, "sessionVariables=transaction_read_only%3D1") {
		t.Fatalf("read-only instances must pin the session read-only: %s", dsn)
	}
	if !strings.Contains(dsn, "tls=preferred") || !strings.Contains(dsn, "parseTime=true") {
		t.Fatalf("missing params: %s", dsn)
	}
	parsed, err := drivermysql.ParseDSN(dsn)
	if err != nil {
		t.Fatalf("driver rejects our DSN (%s): %v", dsn, err)
	}
	if parsed.Passwd != "p@ss:w" || parsed.User != "u" || parsed.DBName != "d" {
		t.Fatalf("driver parsed credentials wrong: %+v", parsed)
	}
	if parsed.MultiStatements {
		t.Fatal("MultiStatements must stay disabled")
	}
	rw := DSN(Credentials{Host: "h", Port: 3306, Database: "d", Username: "u", Password: "p", AllowWrite: true})
	if strings.Contains(rw, "transaction_read_only") {
		t.Fatalf("allowWrite instance must not force read-only: %s", rw)
	}
}

func TestLoadAll(t *testing.T) {
	dir := t.TempDir()
	writeFile := func(name, body string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writeFile("ok.yaml", "id: my-a\nhost: h\ndatabase: d\nusername: u\nsslMode: disable\n")
	writeFile("bad.yaml", "id: my-b\n")
	all, err := loadAll(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 1 || all[0].ID != "my-a" {
		t.Fatalf("unexpected result: %+v", all)
	}
	if all[0].Port != 3306 || all[0].MaxRows != 500 {
		t.Fatalf("defaults not applied: %+v", all[0])
	}
	if dsn := DSN(all[0]); !strings.Contains(dsn, "tls=false") {
		t.Fatalf("sslMode=disable must map to tls=false: %s", dsn)
	}
}
