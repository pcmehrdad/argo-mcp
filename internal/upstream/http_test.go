package upstream_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/pcmehrdad/argo-mcp/internal/upstream"
)

func TestDo_QuerySliceAndJSON(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query()["tag"]; len(got) != 2 || got[0] != "a" || got[1] != "b" {
			t.Errorf("query tags=%v", r.URL.Query()["tag"])
		}
		w.Header().Set("Content-Type", "Application/JSON; charset=utf-8")
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer srv.Close()

	res, err := upstream.Do(context.Background(), upstream.Request{
		Method:  "GET",
		BaseURL: srv.URL,
		Path:    "/v1/x",
		Query:   map[string]any{"tag": []any{"a", "b"}},
		Timeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	m, ok := res.Data.(map[string]any)
	if !ok || m["ok"] != true {
		t.Fatalf("data=%#v", res.Data)
	}
}

func TestDo_BodyLimit(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write(bytesRepeat('x', 100))
	}))
	defer srv.Close()

	_, err := upstream.Do(context.Background(), upstream.Request{
		Method:       "GET",
		BaseURL:      srv.URL,
		Path:         "/",
		MaxBodyBytes: 50,
		Timeout:      5 * time.Second,
	})
	if err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("expected size error, got %v", err)
	}
}

func TestAppendQueryViaDo_URL(t *testing.T) {
	u, _ := url.Parse("http://example.com/q")
	q := u.Query()
	// smoke that encoding doesn't produce [a b]
	q.Add("x", "a")
	q.Add("x", "b")
	u.RawQuery = q.Encode()
	if strings.Contains(u.RawQuery, "[") {
		t.Fatalf("bad query: %s", u.RawQuery)
	}
}

func bytesRepeat(b byte, n int) []byte {
	out := make([]byte, n)
	for i := range out {
		out[i] = b
	}
	return out
}
