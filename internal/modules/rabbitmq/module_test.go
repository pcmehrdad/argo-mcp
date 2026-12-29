package rabbitmq

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLoadAllRequiresAuth(t *testing.T) {
	dir := t.TempDir()
	ok := "id: mq\nbaseUrl: http://192.0.2.10:15672/api\nusername: mcp\npassword: secret\n"
	if err := os.WriteFile(filepath.Join(dir, "a.yaml"), []byte(ok), 0o600); err != nil {
		t.Fatal(err)
	}
	all, err := loadAll(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 1 || all[0].BaseURL != "http://192.0.2.10:15672" || all[0].AllowWrite {
		t.Fatalf("got %+v", all)
	}
}

func TestCleanPathKeepsVhostEncoding(t *testing.T) {
	got, err := cleanPath("/api/queues/%2F")
	if err != nil || got != "queues/%2F" {
		t.Fatalf("clean = %q %v", got, err)
	}
	if _, err := cleanPath("/queues?page=1"); err == nil {
		t.Fatal("query in path must fail")
	}
}

func TestCallBasicAuth(t *testing.T) {
	want := "Basic " + base64.StdEncoding.EncodeToString([]byte("mcp:secret"))
	mux := http.NewServeMux()
	mux.HandleFunc("/api/overview", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != want {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"rabbitmq_version":"3.13.7"}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	cl, err := clientFor(Credentials{
		ID: "t-" + t.Name(), BaseURL: srv.URL, Username: "mcp", Password: "secret",
		Timeout: 5 * time.Second, fingerprint: "fp",
	})
	if err != nil {
		t.Fatal(err)
	}
	res, err := cl.do(context.Background(), http.MethodGet, srv.URL+"/api/overview", nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != http.StatusOK {
		t.Fatalf("status %d body %s", res.Status, res.Body)
	}
}

func TestListPublicOmitsSecrets(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "rabbitmq")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	body := "id: mq\nbaseUrl: http://192.0.2.10:15672\nusername: mcp\npassword: SUPERSECRET\napiToken: TOKENSECRET\n"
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
	text := string(raw)
	if strings.Contains(text, "SUPERSECRET") || strings.Contains(text, "TOKENSECRET") {
		t.Fatalf("secret leaked in list_instances payload: %s", raw)
	}
}
