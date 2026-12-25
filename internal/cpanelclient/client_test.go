package cpanelclient

import (
	"strings"
	"testing"
)

func TestNormalizeBaseAndPath(t *testing.T) {
	got, err := NormalizeBase("https://example.com:2083/execute/", "/execute")
	if err != nil || got != "https://example.com:2083" {
		t.Fatalf("NormalizeBase uapi = %q, %v", got, err)
	}
	got, err = NormalizeBase("https://host.example.com:2087/json-api", "/json-api")
	if err != nil || got != "https://host.example.com:2087" {
		t.Fatalf("NormalizeBase whm = %q, %v", got, err)
	}
	if _, err := NormalizeBase("example.com:2083", "/execute"); err == nil {
		t.Fatal("scheme-less url must fail")
	}
	p, err := CleanPath("/execute/Mysql/list_databases", "/execute")
	if err != nil || p != "Mysql/list_databases" {
		t.Fatalf("CleanPath = %q, %v", p, err)
	}
	if _, err := CleanPath("../etc/passwd", "/execute"); err == nil {
		t.Fatal("traversal must fail")
	}
}

func TestAuthHeaders(t *testing.T) {
	if g := UAPIAuth("u1", "tok"); g != "cpanel u1:tok" {
		t.Fatalf("UAPIAuth = %q", g)
	}
	if g := WHMTokenAuth("root", "tok"); g != "whm root:tok" {
		t.Fatalf("WHMTokenAuth = %q", g)
	}
	if g := WHMHashAuth("root", "abc\ndef\r\n ghi "); g != "WHM root:abcdefghi" {
		t.Fatalf("WHMHashAuth = %q", g)
	}
}

func TestEncodeForm(t *testing.T) {
	ct, b, err := EncodeForm(map[string]any{"name": "db1", "flag": true, "n": float64(5)})
	if err != nil || ct != "application/x-www-form-urlencoded" {
		t.Fatalf("EncodeForm = %q, %q, %v", ct, b, err)
	}
	s := string(b)
	if !strings.Contains(s, "name=db1") || !strings.Contains(s, "flag=1") || !strings.Contains(s, "n=5") {
		t.Fatalf("unexpected form body: %s", s)
	}
}

func TestLogicalErrors(t *testing.T) {
	if err := CheckUAPIError(map[string]any{"status": float64(1), "data": []any{}}); err != nil {
		t.Fatalf("unexpected UAPI err: %v", err)
	}
	if err := CheckUAPIError(map[string]any{"status": float64(0), "errors": []any{"access denied"}}); err == nil || !strings.Contains(err.Error(), "access denied") {
		t.Fatalf("expected UAPI err, got %v", err)
	}
	if err := CheckUAPIError(map[string]any{"result": map[string]any{"status": float64(0), "errors": []any{"bad db"}}}); err == nil || !strings.Contains(err.Error(), "bad db") {
		t.Fatalf("expected wrapped UAPI err, got %v", err)
	}
	if err := CheckWHMError(map[string]any{"metadata": map[string]any{"result": float64(1)}}); err != nil {
		t.Fatalf("unexpected WHM err: %v", err)
	}
	if err := CheckWHMError(map[string]any{"metadata": map[string]any{"result": float64(0), "reason": "no such user"}}); err == nil || !strings.Contains(err.Error(), "no such user") {
		t.Fatalf("expected WHM err, got %v", err)
	}
}
