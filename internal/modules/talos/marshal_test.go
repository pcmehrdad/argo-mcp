package talos

import (
	"testing"
)

type yamlSpec struct {
	raw []byte
}

func (y yamlSpec) MarshalYAMLBytes() ([]byte, error) { return y.raw, nil }

func TestMarshalSpec_YAMLBytes(t *testing.T) {
	got := marshalSpec(yamlSpec{raw: []byte("hostname: node-1\n")})
	m, ok := got.(map[string]any)
	if !ok || m["hostname"] != "node-1" {
		t.Fatalf("got %#v", got)
	}
}

func TestMarshalSpec_JSONStruct(t *testing.T) {
	got := marshalSpec(map[string]any{"ok": true, "n": 2})
	m, ok := got.(map[string]any)
	if !ok || m["ok"] != true {
		t.Fatalf("got %#v", got)
	}
}
