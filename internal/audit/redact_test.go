package audit_test

import (
	"testing"

	"github.com/pcmehrdad/argo-mcp/internal/audit"
)

func TestRedactArgs_MapKeys(t *testing.T) {
	got := audit.RedactArgs(map[string]any{
		"instance_id": "x",
		"password":    "secret-pass",
		"apiToken":    "tok",
		"nested":      map[string]any{"token": "abc", "ok": 1},
	}).(map[string]any)
	if got["password"] != "[REDACTED]" || got["apiToken"] != "[REDACTED]" {
		t.Fatalf("%#v", got)
	}
	if got["instance_id"] != "x" {
		t.Fatalf("instance_id scrubbed: %#v", got)
	}
	nested := got["nested"].(map[string]any)
	if nested["token"] != "[REDACTED]" || nested["ok"] != 1 {
		t.Fatalf("%#v", nested)
	}
}

func TestRedactArgs_MikroTikWords(t *testing.T) {
	got := audit.RedactArgs(map[string]any{
		"words": []string{"/user/add", "=name=bob", "=password=hunter2"},
		"args":  []string{"=secret=zzz"},
	}).(map[string]any)
	words := got["words"].([]string)
	if words[2] != "=password=[REDACTED]" {
		t.Fatalf("words: %#v", words)
	}
	args := got["args"].([]string)
	if args[0] != "=secret=[REDACTED]" {
		t.Fatalf("args: %#v", args)
	}
}
