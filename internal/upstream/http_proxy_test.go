package upstream_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pcmehrdad/argo-mcp/internal/upstream"
)

func TestDo_HTTPProxyReceivesRequest(t *testing.T) {
	var originHits, proxyHits atomic.Int32
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		originHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"via":"origin"}`)
	}))
	defer origin.Close()

	proxySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxyHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"via":"proxy"}`)
	}))
	defer proxySrv.Close()

	res, err := upstream.Do(context.Background(), upstream.Request{
		Method:  "GET",
		BaseURL: origin.URL,
		Path:    "/",
		Timeout: 5 * time.Second,
		Proxy:   proxySrv.URL,
	})
	if err != nil {
		t.Fatal(err)
	}
	m, _ := res.Data.(map[string]any)
	if m["via"] != "proxy" {
		t.Fatalf("response came from origin, not proxy: %#v", res.Data)
	}
	if proxyHits.Load() < 1 {
		t.Fatal("request did not hit the instance proxy")
	}
	if originHits.Load() != 0 {
		t.Fatal("origin was reached without going through the proxy")
	}
}

func TestSharedClient_CacheIsolatesByProxy(t *testing.T) {
	a, err := upstream.SharedClientForTest(false, false, "http://127.0.0.1:18080")
	if err != nil {
		t.Fatal(err)
	}
	b, err := upstream.SharedClientForTest(false, false, "http://127.0.0.1:18081")
	if err != nil {
		t.Fatal(err)
	}
	if a == b {
		t.Fatal("clients that differ only by proxy must not be shared")
	}
	c, err := upstream.SharedClientForTest(false, false, "http://127.0.0.1:18080")
	if err != nil {
		t.Fatal(err)
	}
	if a != c {
		t.Fatal("same proxy should reuse the cached client")
	}
	none, err := upstream.SharedClientForTest(false, false, "")
	if err != nil {
		t.Fatal(err)
	}
	if none == a {
		t.Fatal("empty proxy must not share a proxied client")
	}
}

func TestDo_ProxyPasswordNotInError(t *testing.T) {
	_, err := upstream.Do(context.Background(), upstream.Request{
		Method:  "GET",
		BaseURL: "http://127.0.0.1:1",
		Path:    "/",
		Timeout: 500 * time.Millisecond,
		Proxy:   "http://user:super-secret-pass@127.0.0.1:1",
	})
	if err == nil {
		t.Fatal("expected dial error")
	}
	if strings.Contains(err.Error(), "super-secret-pass") {
		t.Fatalf("password leaked in error: %s", err)
	}
}

func TestDo_RedactDoesNotStripBarePasswordWords(t *testing.T) {
	_, err := upstream.Do(context.Background(), upstream.Request{
		Method:  "GET",
		BaseURL: "http://127.0.0.1:1",
		Path:    "/timeout",
		Timeout: 500 * time.Millisecond,
		Proxy:   "http://user:timeout@127.0.0.1:1",
	})
	if err == nil {
		t.Fatal("expected dial error")
	}
	if !strings.Contains(err.Error(), "timeout") {
		t.Fatalf("error lost the word timeout after redaction: %s", err)
	}
	if strings.Contains(err.Error(), "user:timeout@") {
		t.Fatalf("password leaked in error: %s", err)
	}
}
