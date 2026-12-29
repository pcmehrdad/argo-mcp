package pgsql

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeCfg(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestLoadAll(t *testing.T) {
	dir := t.TempDir()
	writeCfg(t, dir, "a.yaml", `
id: pg-a
host: db.internal
database: appdb
username: reader
password: "p@ss:w/rd"
`)
	writeCfg(t, dir, "b.yaml", `
id: pg-a
host: dup.internal
database: dup
username: dup
`)
	writeCfg(t, dir, "c.yaml", `
id: pg-disabled
enabled: false
host: x
database: y
username: z
`)
	writeCfg(t, dir, "d.yaml", `
id: pg-bad
username: only-user
`)
	writeCfg(t, dir, "e.yaml", `
id: pg-custom
dsn: "postgres://u:p@h:5433/d?sslmode=disable"
allowWrite: true
maxRows: 50
queryTimeoutMs: 1500
`)

	all, err := loadAll(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 2 {
		t.Fatalf("want 2 usable configs, got %d (%+v)", len(all), all)
	}
	a := all[0]
	if a.ID != "pg-a" || a.Port != 5432 || a.Label != "pg-a" {
		t.Fatalf("defaults not applied: %+v", a)
	}
	if a.QueryTimeout != 30*time.Second || a.MaxRows != 500 || a.AllowWrite {
		t.Fatalf("policy defaults wrong: %+v", a)
	}
	c := all[1]
	if c.ID != "pg-custom" || !c.AllowWrite || c.MaxRows != 50 || c.QueryTimeout != 1500*time.Millisecond {
		t.Fatalf("custom config wrong: %+v", c)
	}
}

func TestDSNEncodesPassword(t *testing.T) {
	dsn := DSN(Credentials{Host: "h", Port: 5432, Database: "d", Username: "u", Password: "p@ss:w/rd#1"})
	if !strings.HasPrefix(dsn, "postgres://") {
		t.Fatalf("unexpected dsn: %s", dsn)
	}
	if strings.Contains(dsn, "p@ss:w/rd#1") {
		t.Fatalf("password must be percent-encoded: %s", dsn)
	}
	if !strings.Contains(dsn, "sslmode=prefer") || !strings.Contains(dsn, "application_name=argo-mcp") {
		t.Fatalf("missing params: %s", dsn)
	}
	if !strings.Contains(dsn, "default_transaction_read_only=on") {
		t.Fatalf("read-only instances must pin the session read-only: %s", dsn)
	}
	rw := DSN(Credentials{Host: "h", Port: 5432, Database: "d", Username: "u", Password: "p", AllowWrite: true})
	if strings.Contains(rw, "default_transaction_read_only") {
		t.Fatalf("allowWrite instance must not force read-only: %s", rw)
	}
	if got := DSN(Credentials{DSNOverride: "postgres://x"}); got != "postgres://x" {
		t.Fatalf("dsn override ignored: %s", got)
	}
}

func TestLoadAllMissingDir(t *testing.T) {
	all, err := loadAll(filepath.Join(t.TempDir(), "nope"))
	if err != nil {
		t.Fatalf("missing dir must not error: %v", err)
	}
	if len(all) != 0 {
		t.Fatalf("want empty, got %d", len(all))
	}
}
