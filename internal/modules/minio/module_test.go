package minio

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLoadAllAliases(t *testing.T) {
	dir := t.TempDir()
	body := "id: panel\nbaseUrl: http://192.0.2.1:9001/\nusername: test\npassword: secret\n"
	if err := os.WriteFile(filepath.Join(dir, "a.yaml"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	all, err := loadAll(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 1 || all[0].BaseURL != "http://192.0.2.1:9001" || all[0].AccessKey != "test" || all[0].AllowWrite {
		t.Fatalf("got %+v", all)
	}
}

func TestCleanPath(t *testing.T) {
	got, err := cleanPath("/api/v1/buckets")
	if err != nil || got != "buckets" {
		t.Fatalf("clean = %q %v", got, err)
	}
	if _, err := cleanPath("/buckets?x=1"); err == nil {
		t.Fatal("query in path must fail")
	}
}

func TestCallLoginCookie(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/login", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["accessKey"] != "ak" || body["secretKey"] != "sk" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		http.SetCookie(w, &http.Cookie{Name: "token", Value: "sess", Path: "/"})
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/api/v1/session", func(w http.ResponseWriter, r *http.Request) {
		ck, err := r.Cookie("token")
		if err != nil || ck.Value != "sess" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "ok"})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	cl, err := clientFor(Credentials{
		ID: "t-" + t.Name(), BaseURL: srv.URL, AccessKey: "ak", SecretKey: "sk",
		Timeout: 5 * time.Second, fingerprint: "fp",
	})
	if err != nil {
		t.Fatal(err)
	}
	res, err := cl.call(context.Background(), http.MethodGet, srv.URL+"/api/v1/session", nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != http.StatusOK {
		t.Fatalf("status %d body %s", res.Status, res.Body)
	}
}

func TestClientForRejectsInvalidProxy(t *testing.T) {
	_, err := clientFor(Credentials{
		ID: "t-" + t.Name(), BaseURL: "http://127.0.0.1:9", AccessKey: "ak", SecretKey: "sk",
		Timeout: 5 * time.Second, Proxy: "not-a-proxy", fingerprint: "fp-bad-proxy",
	})
	if err == nil {
		t.Fatal("invalid proxy must fail closed instead of using the environment proxy")
	}
}

func TestListPublicOmitsSecretKey(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "minio")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	body := "id: panel\nbaseUrl: http://192.0.2.1:9001\naccessKey: panel-user\nsecretKey: SUPERSECRET\n"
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
