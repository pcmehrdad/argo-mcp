package proxmox

import "testing"

func TestExpandPath(t *testing.T) {
	cases := map[string]string{
		"/nodes":           "/nodes",
		"nodes":            "/nodes",
		"/api2/json/nodes": "/nodes",
		"/api2/json":       "/",
	}
	for in, want := range cases {
		got, err := expandPath(in)
		if err != nil {
			t.Fatalf("%q: %v", in, err)
		}
		if got != want {
			t.Fatalf("%q -> %q want %q", in, got, want)
		}
	}
}
