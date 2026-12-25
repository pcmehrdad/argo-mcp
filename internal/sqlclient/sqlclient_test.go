package sqlclient

import (
	"strings"
	"testing"
	"time"
)

func TestClassify(t *testing.T) {
	cases := map[string]string{
		"SELECT 1":                               "SELECT",
		"  with x as (select 1) select * from x": "WITH",
		"-- comment\nSELECT 1":                   "SELECT",
		"/* c */ DELETE FROM t":                  "DELETE",
		"# hash\nshow tables":                    "SHOW",
		"":                                       "",
	}
	for in, want := range cases {
		if got := Classify(in); got != want {
			t.Fatalf("Classify(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestGuardReadOnly(t *testing.T) {
	c := Config{AllowWrite: false}
	for _, q := range []string{"SELECT 1", "WITH a AS (SELECT 1) SELECT * FROM a", "SHOW TABLES", "EXPLAIN SELECT 1"} {
		if kind, err := Guard(q, c.AllowWrite); err != nil || kind != "read" {
			t.Fatalf("Guard(%q) = %q, %v", q, kind, err)
		}
	}
	for _, q := range []string{"DELETE FROM users", "DROP TABLE t", "UPDATE t SET a=1", "CALL proc()", "SET ROLE x"} {
		if _, err := Guard(q, c.AllowWrite); err == nil || !strings.Contains(err.Error(), "refused") {
			t.Fatalf("Guard(%q) should refuse, got %v", q, err)
		}
	}
	if _, err := Guard("SELECT 1; DELETE FROM t", c.AllowWrite); err == nil {
		t.Fatal("multi-statement on read-only must fail")
	}
	if _, err := Guard("", c.AllowWrite); err == nil {
		t.Fatal("empty sql must fail")
	}
}

func TestGuardAllowWrite(t *testing.T) {
	c := Config{AllowWrite: true}
	for _, q := range []string{"DELETE FROM t WHERE id=1", "INSERT INTO t VALUES(1)", "SELECT 1; DELETE FROM t"} {
		if _, err := Guard(q, c.AllowWrite); err != nil {
			t.Fatalf("Guard(%q) with allowWrite = %v", q, err)
		}
	}
}

func TestNormalize(t *testing.T) {
	ts := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	if got := Normalize(ts); got != "2026-12-25T10:00:00Z" {
		t.Fatalf("time = %v", got)
	}
	if got := Normalize([]byte("hello")); got != "hello" {
		t.Fatalf("text bytes = %v", got)
	}
	if got := Normalize([]byte{0xff, 0xfe}); got != "//4=" {
		t.Fatalf("binary bytes = %v", got)
	}
	if got := Normalize(nil); got != nil {
		t.Fatalf("nil = %v", got)
	}
	if got := Normalize(int64(5)); got != int64(5) {
		t.Fatalf("int64 = %v", got)
	}
}
