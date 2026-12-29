package freepbx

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

func fakeAPI(t *testing.T, tokens *int32) *httptest.Server {
	t.Helper()
	var current atomic.Value
	current.Store("")
	mux := http.NewServeMux()
	mux.HandleFunc("/admin/api/api/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.PostForm.Get("grant_type") != "client_credentials" || r.PostForm.Get("client_id") != "cid" || r.PostForm.Get("client_secret") != "sec" {
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprint(w, `{"error":"invalid_client"}`)
			return
		}
		n := atomic.AddInt32(tokens, 1)
		tok := fmt.Sprintf("tok-%d", n)
		current.Store(tok)
		fmt.Fprintf(w, `{"token_type":"Bearer","expires_in":3600,"access_token":%q}`, tok)
	})
	authed := func(r *http.Request) bool {
		return r.Header.Get("Authorization") == "Bearer "+current.Load().(string)
	}
	mux.HandleFunc("/admin/api/api/gql", func(w http.ResponseWriter, r *http.Request) {
		if !authed(r) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var req struct {
			Query     string         `json:"query"`
			Variables map[string]any `json:"variables"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		switch {
		case strings.Contains(req.Query, "__schema"):
			fmt.Fprint(w, `{"data":{"__schema":{
"queryType":{"fields":[{"name":"fetchAllExtensions","description":"all exts","args":[],"type":{"kind":"OBJECT","name":"ExtensionConnection"}},
 {"name":"fetchExtension","description":"one","args":[{"name":"extensionId","type":{"kind":"NON_NULL","ofType":{"kind":"SCALAR","name":"ID"}}}],"type":{"kind":"OBJECT","name":"Extension"}}]},
"mutationType":{"fields":[{"name":"doreload","description":"reload","args":[{"name":"input","type":{"kind":"NON_NULL","ofType":{"kind":"INPUT_OBJECT","name":"doreloadInput"}}}],"type":{"kind":"OBJECT","name":"doreloadPayload"}}]}}}}`)
		case strings.Contains(req.Query, "__type"):
			fmt.Fprint(w, `{"data":{"__type":{"name":"command","kind":"ENUM","enumValues":[{"name":"reload"},{"name":"chown"}]}}}`)
		case strings.Contains(req.Query, "doreload"):
			fmt.Fprint(w, `{"data":{"doreload":{"status":true,"message":"Doreload/apply config has been initiated","transaction_id":"42"}}}`)
		case strings.Contains(req.Query, "fetchApiStatus"):
			fmt.Fprintf(w, `{"data":{"fetchApiStatus":{"status":true,"message":"Executed (txn %v)"}}}`, req.Variables["t"])
		default:
			fmt.Fprint(w, `{"data":{"fetchAllExtensions":{"totalCount":2}}}`)
		}
	})
	mux.HandleFunc("/admin/api/api/rest/", func(w http.ResponseWriter, r *http.Request) {
		if !authed(r) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.URL.Path == "/admin/api/api/rest/core/users" {
			fmt.Fprint(w, `{"201":{"extension":"201","name":"A"}}`)
			return
		}
		w.WriteHeader(http.StatusInternalServerError)
		fmt.Fprint(w, `{"error":{"type":"Slim\\Exception\\HttpNotFoundException","message":"Not found.","code":404}}`)
	})
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	return ts
}

func testClient(t *testing.T, id, base, secret string) *client {
	t.Helper()
	c := Credentials{ID: id, BaseURL: base, ClientID: "cid", ClientSecret: secret, Timeout: 5 * time.Second}
	c.fingerprint = fingerprint(c)
	cl, err := clientFor(c)
	if err != nil {
		t.Fatal(err)
	}
	return cl
}

func TestGraphQLTokenReuseAndRefresh(t *testing.T) {
	var tokens int32
	ts := fakeAPI(t, &tokens)
	cl := testClient(t, "pbx-gql", ts.URL, "sec")
	ctx := context.Background()
	for i := 0; i < 3; i++ {
		env, status, err := cl.graphql(ctx, "{ fetchAllExtensions { totalCount } }", nil)
		if err != nil || status != 200 || env["data"] == nil {
			t.Fatalf("graphql: %v %d %v", err, status, env)
		}
	}
	if tokens != 1 {
		t.Fatalf("token requests = %d, want 1 (cached)", tokens)
	}
	cl.tokMu.Lock()
	cl.token = "stale"
	cl.tokMu.Unlock()
	if _, _, err := cl.graphql(ctx, "{ fetchAllExtensions { totalCount } }", nil); err != nil {
		t.Fatalf("after stale token: %v", err)
	}
	if tokens != 2 {
		t.Fatalf("token requests = %d, want 2 (refresh on 401)", tokens)
	}
}

func TestBadClientSecret(t *testing.T) {
	var tokens int32
	ts := fakeAPI(t, &tokens)
	cl := testClient(t, "pbx-bad", ts.URL, "wrong")
	if _, _, err := cl.graphql(context.Background(), "{ x }", nil); err == nil || !strings.Contains(err.Error(), "token request failed") {
		t.Fatalf("expected token failure, got %v", err)
	}
}

func TestSchemaAndReload(t *testing.T) {
	var tokens int32
	ts := fakeAPI(t, &tokens)
	cl := testClient(t, "pbx-schema", ts.URL, "sec")
	ctx := context.Background()

	root, err := rootFields(ctx, cl, "")
	if err != nil {
		t.Fatal(err)
	}
	qs := root["queries"].([]any)
	if len(qs) != 2 || qs[1] != "fetchExtension(extensionId: ID!): Extension" {
		t.Fatalf("queries = %v", qs)
	}
	if ms := root["mutations"].([]any); ms[0] != "doreload(input: doreloadInput!): doreloadPayload" {
		t.Fatalf("mutations = %v", ms)
	}
	filtered, _ := rootFields(ctx, cl, "fetchext")
	if fq := filtered["queries"].([]any); len(fq) != 1 {
		t.Fatalf("filtered = %v", fq)
	}

	typ, err := describeType(ctx, cl, "command")
	if err != nil || fmt.Sprint(typ["enumValues"]) != "[chown reload]" {
		t.Fatalf("describeType = %v %v", typ, err)
	}

	out, err := reload(ctx, cl)
	if err != nil {
		t.Fatal(err)
	}
	st, _ := out["transaction"].(map[string]any)
	if st == nil || !strings.Contains(fmt.Sprint(st["message"]), "txn 42") {
		t.Fatalf("reload out = %v", out)
	}
}

func TestRestAndErrors(t *testing.T) {
	var tokens int32
	ts := fakeAPI(t, &tokens)
	cl := testClient(t, "pbx-rest", ts.URL, "sec")
	ctx := context.Background()
	p, _ := restPath("/rest/core/users")
	res, err := cl.authed(ctx, http.MethodGet, cl.apiURL(p), nil, nil)
	if err != nil || res.Status != 200 {
		t.Fatalf("rest: %v %+v", err, res)
	}
	p, _ = restPath("core/trunks")
	res, _ = cl.authed(ctx, http.MethodGet, cl.apiURL(p), nil, nil)
	if err := restError(res); !strings.Contains(err.Error(), "REST route not found") {
		t.Fatalf("restError = %v", err)
	}
	if _, err := restPath("../token"); err == nil {
		t.Fatal("traversal must fail")
	}
}

func TestNormalizeBase(t *testing.T) {
	for in, want := range map[string]string{
		"https://pbx.example.com:443/admin/api/api/token": "https://pbx.example.com",
		"https://pbx.example.com/admin/config.php":        "https://pbx.example.com",
		"https://pbx.example.com:8443/":                   "https://pbx.example.com:8443",
		"http://10.0.0.7:80":                              "http://10.0.0.7",
	} {
		got, err := normalizeBase(in)
		if err != nil || got != want {
			t.Fatalf("normalizeBase(%q) = %q, %v", in, got, err)
		}
	}
	if _, err := normalizeBase("pbx.example.com"); err == nil {
		t.Fatal("scheme-less url must fail")
	}
}

func TestLoadAll(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("a.yaml", "id: pbx-1\nbaseUrl: https://pbx.example.com:443/admin/api/api/gql\nclientId: c\nclientSecret: s\n")
	write("b.yaml", "id: pbx-2\nbaseUrl: https://pbx.example.com\n")
	out, err := loadAll(dir)
	if err != nil || len(out) != 1 || out[0].BaseURL != "https://pbx.example.com" {
		t.Fatalf("loadAll = %+v, %v", out, err)
	}
}
