package hetznerrobot

import (
	"net/url"
	"testing"
)

func TestEncodeRobotForm(t *testing.T) {
	enc := encodeRobotForm(map[string]any{
		"ip":    []any{"1.1.1.1", "8.8.8.8"},
		"rules": map[string]any{"input": []any{map[string]any{"name": "a"}}},
		"flag":  true,
	})
	vals, err := url.ParseQuery(enc)
	if err != nil {
		t.Fatal(err)
	}
	if got := vals["ip[]"]; len(got) != 2 {
		t.Fatalf("ip[]=%v", got)
	}
	if vals.Get("rules[input][0][name]") != "a" {
		t.Fatalf("nested=%v", vals)
	}
	if vals.Get("flag") != "true" {
		t.Fatalf("flag=%q", vals.Get("flag"))
	}
}
