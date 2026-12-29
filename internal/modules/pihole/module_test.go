package pihole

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

func itoa(n int) string { return fmt.Sprintf("%d", n) }

func TestLoadAllNormalizesAPISuffix(t *testing.T) {
	dir := t.TempDir()
	body := "id: dns\nbaseUrl: http://192.0.2.2/api\napiToken: tok\n"
	if err := os.WriteFile(filepath.Join(dir, "a.yaml"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	all, err := loadAll(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 1 || all[0].BaseURL != "http://192.0.2.2" || all[0].Password != "tok" || all[0].AllowWrite {
		t.Fatalf("got %+v", all)
	}
}

func TestCleanPath(t *testing.T) {
	got, err := cleanPath("/api/stats/summary")
	if err != nil || got != "stats/summary" {
		t.Fatalf("clean = %q %v", got, err)
	}
	if _, err := cleanPath("/queries?length=10"); err == nil {
		t.Fatal("query in path must fail")
	}
}

func TestCallLoginSIDAndReauth(t *testing.T) {
	var logins atomic.Int32
	var current atomic.Value
	current.Store("")
	mux := http.NewServeMux()
	mux.HandleFunc("/api/auth", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["password"] != "app-pw" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"key":"unauthorized","message":"Unauthorized"}}`))
			return
		}
		n := logins.Add(1)
		sid := "sid-" + itoa(int(n))
		current.Store(sid)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"session": map[string]any{"valid": true, "sid": sid, "csrf": "csrf", "validity": 300},
		})
	})
	mux.HandleFunc("/api/stats/summary", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-FTL-SID") != current.Load().(string) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"queries":{"total":3}}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	cl, err := clientFor(Credentials{
		ID: "t-" + t.Name(), BaseURL: srv.URL, Password: "app-pw",
		Timeout: 5 * time.Second, fingerprint: "fp",
	})
	if err != nil {
		t.Fatal(err)
	}
	res, err := cl.do(context.Background(), http.MethodGet, srv.URL+"/api/stats/summary", nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != http.StatusOK {
		t.Fatalf("status %d body %s", res.Status, res.Body)
	}
	current.Store("expired")
	res, err = cl.do(context.Background(), http.MethodGet, srv.URL+"/api/stats/summary", nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != http.StatusOK || logins.Load() != 2 {
		t.Fatalf("reauth status=%d logins=%d body=%s", res.Status, logins.Load(), res.Body)
	}
}

func TestLoginRejectsEmptySID(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/auth", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"session": map[string]any{"valid": true, "sid": "", "validity": 300},
		})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	cl, err := clientFor(Credentials{
		ID: "t-" + t.Name(), BaseURL: srv.URL, Password: "bad",
		Timeout: 5 * time.Second, fingerprint: "fp-empty",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cl.do(context.Background(), http.MethodGet, srv.URL+"/api/queries", nil); err == nil {
		t.Fatal("empty sid must fail login")
	}
}

func TestListPublicOmitsPassword(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "pihole")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	body := "id: dns\nbaseUrl: http://192.0.2.2/api\nappPassword: SUPERSECRET\n"
	if err := os.WriteFile(filepath.Join(dir, "a.yaml"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	Init(root)
	pub, err := ListPublic()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(pub)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "SUPERSECRET") {
		t.Fatalf("secret leaked in list_instances payload: %s", raw)
	}
}
