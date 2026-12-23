package netbird

import "testing"

func TestNormalizeAPIBase(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"https://netbird.example.com", "https://netbird.example.com/api"},
		{"https://netbird.example.com/", "https://netbird.example.com/api"},
		{"https://netbird.example.com/api", "https://netbird.example.com/api"},
		{"https://netbird.example.com/api/", "https://netbird.example.com/api"},
		{"https://api.netbird.io/api", "https://api.netbird.io/api"},
	}
	for _, c := range cases {
		got, err := normalizeAPIBase(c.in)
		if err != nil {
			t.Fatalf("%q: %v", c.in, err)
		}
		if got != c.want {
			t.Fatalf("%q → %q, want %q", c.in, got, c.want)
		}
	}
	if _, err := normalizeAPIBase(""); err == nil {
		t.Fatal("expected error on empty")
	}
}

func TestAuthHeader(t *testing.T) {
	tok := authHeader(Credentials{Token: "nbp_x", AuthStyle: "token"})
	if tok != "Token nbp_x" {
		t.Fatalf("%q", tok)
	}
	br := authHeader(Credentials{Token: "nbp_x", AuthStyle: "bearer"})
	if br != "Bearer nbp_x" {
		t.Fatalf("%q", br)
	}
}
