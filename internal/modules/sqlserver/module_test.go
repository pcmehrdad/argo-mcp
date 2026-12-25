package sqlserver

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDSN(t *testing.T) {
	dsn := DSN(Credentials{Host: "h", Port: 1433, Database: "d", Username: "u", Password: "p@ss:w"})
	if !strings.HasPrefix(dsn, "sqlserver://") {
		t.Fatalf("unexpected dsn: %s", dsn)
	}
	if !strings.Contains(dsn, "database=d") || !strings.Contains(dsn, "app+name=argo-mcp") {
		t.Fatalf("missing params: %s", dsn)
	}
	named := DSN(Credentials{Host: "h", Port: 1433, Instance: "SQLEXPRESS", Database: "d", Username: "u"})
	if !strings.Contains(named, "SQLEXPRESS") {
		t.Fatalf("named instance dropped: %s", named)
	}
}

func TestLoadAll(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "ok.yaml"), []byte("id: mssql-a\nhost: h\ndatabase: d\nusername: u\ninstance: SQLEXPRESS\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "bad.yaml"), []byte("id: mssql-b\nhost: h\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	all, err := loadAll(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 1 || all[0].ID != "mssql-a" {
		t.Fatalf("unexpected: %+v", all)
	}
	if all[0].Port != 1433 || all[0].Instance != "SQLEXPRESS" {
		t.Fatalf("defaults lost: %+v", all[0])
	}
}
