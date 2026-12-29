package npm

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func fakeNPM(t *testing.T, logins *int32) *httptest.Server {
	t.Helper()
	var current atomic.Value
	current.Store("")
	mux := http.NewServeMux()
	mux.HandleFunc("/api/tokens", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Identity string `json:"identity"`
			Secret   string `json:"secret"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.Identity != "mcp@example.com" || req.Secret != "pw" {
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprint(w, `{"error":{"code":401,"message":"Invalid email or password"}}`)
			return
		}
		n := atomic.AddInt32(logins, 1)
		tok := fmt.Sprintf("jwt-%d", n)
		current.Store(tok)
		exp := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
		fmt.Fprintf(w, `{"token":%q,"expires":%q}`, tok, exp)
	})
	mux.HandleFunc("/api/nginx/proxy-hosts", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+current.Load().(string) {
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprint(w, `{"error":{"code":401,"message":"Unauthorized"}}`)
			return
		}
		fmt.Fprintf(w, `[{"id":1,"domain_names":["app.example.com"],"expand":%q}]`, r.URL.Query().Get("expand"))
	})
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	return ts
}

func testClient(t *testing.T, id, base, pw string) *client {
	t.Helper()
	c := Credentials{ID: id, BaseURL: base, Email: "mcp@example.com", Password: pw, Timeout: 5 * time.Second}
	c.fingerprint = fingerprint(c)
	cl, err := clientFor(c)
	if err != nil {
		t.Fatal(err)
	}
	return cl
}

func TestLoginReuseAndRefreshOn401(t *testing.T) {
	var logins int32
	ts := fakeNPM(t, &logins)
	cl := testClient(t, "npm-ok", ts.URL, "pw")
	ctx := context.Background()

	for i := 0; i < 3; i++ {
		res, err := cl.do(ctx, http.MethodGet, cl.apiURL("nginx/proxy-hosts")+"?expand=owner", nil, nil)
		if err != nil || res.Status != 200 {
			t.Fatalf("do: %v %+v", err, res)
		}
	}
	if logins != 1 {
		t.Fatalf("logins = %d, want 1 (cached)", logins)
	}
	cl.tokMu.Lock()
	cl.token = "expired"
	cl.tokMu.Unlock()
	res, err := cl.do(ctx, http.MethodGet, cl.apiURL("nginx/proxy-hosts"), nil, nil)
	if err != nil || res.Status != 200 {
		t.Fatalf("after 401 refresh: %v %+v", err, res)
	}
	if logins != 2 {
		t.Fatalf("logins = %d, want 2", logins)
	}
}

func TestBadCredentials(t *testing.T) {
	var logins int32
	ts := fakeNPM(t, &logins)
	cl := testClient(t, "npm-bad", ts.URL, "wrong")
	_, err := cl.do(context.Background(), http.MethodGet, cl.apiURL("nginx/proxy-hosts"), nil, nil)
	if err == nil || !strings.Contains(err.Error(), "npm login failed") {
		t.Fatalf("expected login failure, got %v", err)
	}
}

func TestNormalizeBaseAndPath(t *testing.T) {
	for in, want := range map[string]string{
		"http://192.0.2.10:81":         "http://192.0.2.10:81",
		"http://192.0.2.10:81/":        "http://192.0.2.10:81",
		"http://192.0.2.10:81/api":     "http://192.0.2.10:81",
		"https://npm.example.com/api/": "https://npm.example.com",
	} {
		got, err := normalizeBase(in)
		if err != nil || got != want {
			t.Fatalf("normalizeBase(%q) = %q, %v", in, got, err)
		}
	}
	if p, err := cleanPath("/api/nginx/proxy-hosts"); err != nil || p != "nginx/proxy-hosts" {
		t.Fatalf("cleanPath = %q, %v", p, err)
	}
	if _, err := cleanPath("../tokens"); err == nil {
		t.Fatal("traversal must fail")
	}
}

func TestLoadAll(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("a.yaml", "id: npm-main\nbaseUrl: http://192.0.2.10:81/api\nemail: mcp@example.com\npassword: secret\n")
	write("b.yaml", "id: npm-bad\nbaseUrl: http://192.0.2.10:81\n")
	out, err := loadAll(dir)
	if err != nil || len(out) != 1 || out[0].BaseURL != "http://192.0.2.10:81" {
		t.Fatalf("loadAll = %+v, %v", out, err)
	}
}
