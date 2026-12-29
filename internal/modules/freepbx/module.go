// Package freepbx manages FreePBX only through its official API module: OAuth2
// client_credentials (Connectivity → API → Applications → Machine-to-Machine) for GraphQL
// (/admin/api/api/gql) and module REST routes (/admin/api/api/rest/...).
package freepbx

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
	"gopkg.in/yaml.v3"

	"github.com/pcmehrdad/argo-mcp/internal/configstore"
	"github.com/pcmehrdad/argo-mcp/internal/mcputil"
	"github.com/pcmehrdad/argo-mcp/internal/proxy"
)

type Credentials struct {
	ID, Label, BaseURL     string
	ClientID, ClientSecret string
	Scope                  string
	Timeout                time.Duration
	TLSInsecure            bool
	fingerprint            string
	Proxy                  string
}

type Public struct {
	ID         string `json:"id"`
	Label      string `json:"label"`
	Configured bool   `json:"configured"`
	BaseURL    string `json:"baseUrl"`
	Scope      string `json:"scope,omitempty"`
}

type fileDoc struct {
	ID           string `yaml:"id"`
	Enabled      *bool  `yaml:"enabled"`
	Label        string `yaml:"label"`
	BaseURL      string `yaml:"baseUrl"`
	URL          string `yaml:"url"`
	ClientID     string `yaml:"clientId"`
	ClientSecret string `yaml:"clientSecret"`
	Scope        string `yaml:"scope"`
	TimeoutMs    int    `yaml:"timeoutMs"`
	TLSInsecure  *bool  `yaml:"tlsInsecure"`
	Proxy        string `yaml:"proxy"`
}

var cache *configstore.Cache[Credentials]

func Init(configRoot string) {
	cache = configstore.NewCache(filepath.Join(configRoot, "freepbx"), 2*time.Second, loadAll)
}

func loadAll(dir string) ([]Credentials, error) {
	files, err := configstore.ListYAML(dir)
	if err != nil {
		return nil, err
	}
	out := make([]Credentials, 0, len(files))
	seen := map[string]string{}
	for _, path := range files {
		raw, err := os.ReadFile(path)
		if err != nil {
			configstore.SkipWarn("freepbx", path, err)
			continue
		}
		var doc fileDoc
		if err := yaml.Unmarshal(raw, &doc); err != nil {
			configstore.SkipWarn("freepbx", path, fmt.Errorf("yaml: %w", err))
			continue
		}
		if doc.ID == "" {
			configstore.SkipWarn("freepbx", path, fmt.Errorf("id is required"))
			continue
		}
		if prev, ok := seen[doc.ID]; ok {
			configstore.DuplicateIDWarn("freepbx", doc.ID, prev, path)
			continue
		}
		if doc.Enabled != nil && !*doc.Enabled {
			continue
		}
		proxyURL, perr := proxy.Normalize(doc.Proxy)
		if perr != nil {
			configstore.SkipWarn("freepbx", path, perr)
			continue
		}
		base, err := normalizeBase(firstNonEmpty(doc.BaseURL, doc.URL))
		if err != nil {
			configstore.SkipWarn("freepbx", path, err)
			continue
		}
		clientID, secret := strings.TrimSpace(doc.ClientID), strings.TrimSpace(doc.ClientSecret)
		if clientID == "" || secret == "" {
			configstore.SkipWarn("freepbx", path, fmt.Errorf("clientId and clientSecret are required (API module Machine-to-Machine application)"))
			continue
		}
		timeout := doc.TimeoutMs
		if timeout <= 0 {
			timeout = 60_000
		}
		tlsInsecure := false
		if doc.TLSInsecure != nil {
			tlsInsecure = *doc.TLSInsecure
		}
		label := strings.TrimSpace(doc.Label)
		if label == "" {
			label = doc.ID
		}
		c := Credentials{
			ID: doc.ID, Label: label, BaseURL: base,
			ClientID: clientID, ClientSecret: secret, Scope: strings.TrimSpace(doc.Scope),
			Timeout: time.Duration(timeout) * time.Millisecond, TLSInsecure: tlsInsecure,
			Proxy: proxyURL}
		c.fingerprint = fingerprint(c)
		c.Proxy = proxyURL
		seen[doc.ID] = path
		out = append(out, c)
	}
	return out, nil
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

// normalizeBase accepts the panel origin or any URL under /admin (token/gql/rest URLs from the
// API application page) and returns the origin, dropping a default :443/:80 port.
func normalizeBase(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", fmt.Errorf("baseUrl is required (e.g. https://pbx.example.com)")
	}
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", fmt.Errorf("baseUrl must be an http(s) URL")
	}
	host := u.Host
	if (u.Scheme == "https" && u.Port() == "443") || (u.Scheme == "http" && u.Port() == "80") {
		host = u.Hostname()
	}
	path := u.Path
	if i := strings.Index(path, "/admin"); i >= 0 {
		path = path[:i]
	}
	return u.Scheme + "://" + host + strings.TrimRight(path, "/"), nil
}

func fingerprint(c Credentials) string {
	b, _ := json.Marshal([]any{c.BaseURL, c.ClientID, c.ClientSecret, c.Scope, c.Timeout, c.TLSInsecure, c.Proxy})
	return string(b)
}

func ListPublic() ([]Public, error) {
	all, err := cache.All()
	if err != nil {
		return nil, err
	}
	out := make([]Public, 0, len(all))
	for _, c := range all {
		out = append(out, Public{ID: c.ID, Label: c.Label, Configured: true, BaseURL: c.BaseURL, Scope: c.Scope})
	}
	return out, nil
}

func resolve(id string) (*client, error) {
	all, err := cache.All()
	if err != nil {
		return nil, err
	}
	for _, c := range all {
		if c.ID == id {
			return clientFor(c), nil
		}
	}
	return nil, fmt.Errorf("Unknown FreePBX instance: %s. Add configs/mcp/freepbx/%s.yaml", id, id)
}

// restPath validates a REST route relative to /admin/api/api/rest.
func restPath(p string) (string, error) {
	p = strings.TrimSpace(p)
	p = strings.TrimPrefix(p, "/admin/api/api")
	p = strings.TrimPrefix(p, "/rest")
	p = strings.TrimLeft(p, "/")
	if p == "" {
		return "", fmt.Errorf("path is required (e.g. core/users)")
	}
	if strings.Contains(p, "..") || strings.ContainsAny(p, "?#") {
		return "", fmt.Errorf("path must be a plain route (put query params in query)")
	}
	return "rest/" + p, nil
}

func decodeBody(b []byte) any {
	var v any
	if err := json.Unmarshal(b, &v); err == nil {
		return v
	}
	return snippet(b)
}

// restError turns FreePBX's Slim error envelope (HTTP 500 for unknown routes) into a readable error.
func restError(res *response) error {
	var env struct {
		Error struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(res.Body, &env) == nil && env.Error.Message != "" {
		if strings.Contains(env.Error.Type, "NotFound") {
			return fmt.Errorf("REST route not found (HTTP %d); no installed module exposes it — use freepbx_gql (see freepbx_schema)", res.Status)
		}
		return fmt.Errorf("HTTP %d: %s (%s)", res.Status, env.Error.Message, env.Error.Type)
	}
	return fmt.Errorf("HTTP %d: %s", res.Status, snippet(res.Body))
}

const instanceDesc = "FreePBX id from list_instances(module=\"freepbx\")"

func Register(s *server.MCPServer) {
	s.AddTool(mcp.NewTool("freepbx_gql",
		mcp.WithDescription("Run a FreePBX GraphQL query or mutation through the official API module (OAuth2). Covers extensions, core users/devices, inbound routes, ring groups, announcements, recordings, music on hold, allow/blacklists, CDRs, voicemail, backups/filestore, firewall, SSL certs, SIP NAT, advanced settings, modules (install/enable/upgrade), doreload and fwconsoleCommand. Use freepbx_schema to discover exact field/argument names first. Mutations are async: they return transaction_id; check with query fetchApiStatus(txnId: <id>) { status message }."),
		mcp.WithString("instance_id", mcp.Required(), mcp.Description(instanceDesc)),
		mcp.WithString("query", mcp.Required(), mcp.Description("GraphQL document, e.g. { fetchAllExtensions { totalCount extension { extensionId user { name } } } }")),
		mcp.WithObject("variables", mcp.Description("GraphQL variables")),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args := req.GetArguments()
		id := mcputil.ArgString(args, "instance_id")
		query := mcputil.ArgString(args, "query")
		auditArgs := map[string]any{"instance_id": id, "query": query, "variables": args["variables"]}
		if strings.TrimSpace(query) == "" {
			return mcputil.TextErr("freepbx_gql", auditArgs, fmt.Errorf("query is required")), nil
		}
		cl, err := resolve(id)
		if err != nil {
			return mcputil.TextErr("freepbx_gql", auditArgs, err), nil
		}
		env, status, err := cl.graphql(ctx, query, mcputil.ArgMap(args, "variables"))
		if err != nil {
			return mcputil.TextErr("freepbx_gql", auditArgs, err), nil
		}
		auditArgs["status"] = status
		if errs, ok := env["errors"].([]any); ok && len(errs) > 0 && env["data"] == nil {
			return mcputil.TextErr("freepbx_gql", auditArgs, fmt.Errorf("GraphQL errors: %s", mustJSON(errs))), nil
		}
		out := map[string]any{"instance_id": id, "data": env["data"]}
		if errs, ok := env["errors"]; ok {
			out["errors"] = errs
		}
		return mcputil.TextOK("freepbx_gql", auditArgs, out), nil
	})

	s.AddTool(mcp.NewTool("freepbx_schema",
		mcp.WithDescription("Discover the FreePBX GraphQL API. Without type: list all query and mutation signatures (filter narrows by name and adds descriptions). With type: show that type's fields, input fields (for mutation inputs, e.g. addExtensionInput) or enum values."),
		mcp.WithString("instance_id", mcp.Required(), mcp.Description(instanceDesc)),
		mcp.WithString("type", mcp.Description("GraphQL type name, e.g. Extension, addExtensionInput, ExtensionPayload")),
		mcp.WithString("filter", mcp.Description("Substring filter for query/mutation names, e.g. extension, ring, backup")),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args := req.GetArguments()
		id := mcputil.ArgString(args, "instance_id")
		typ := strings.TrimSpace(mcputil.ArgString(args, "type"))
		filter := mcputil.ArgString(args, "filter")
		auditArgs := map[string]any{"instance_id": id, "type": typ, "filter": filter}
		cl, err := resolve(id)
		if err != nil {
			return mcputil.TextErr("freepbx_schema", auditArgs, err), nil
		}
		var out map[string]any
		if typ != "" {
			out, err = describeType(ctx, cl, typ)
		} else {
			out, err = rootFields(ctx, cl, filter)
		}
		if err != nil {
			return mcputil.TextErr("freepbx_schema", auditArgs, err), nil
		}
		out["instance_id"] = id
		return mcputil.TextOK("freepbx_schema", auditArgs, out), nil
	})

	s.AddTool(mcp.NewTool("freepbx_reload",
		mcp.WithDescription("Apply Config (GraphQL doreload mutation, same as the GUI 'Apply Config' / fwconsole reload). Run after config mutations. Returns the transaction status."),
		mcp.WithString("instance_id", mcp.Required(), mcp.Description(instanceDesc)),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		id := mcputil.ArgString(req.GetArguments(), "instance_id")
		auditArgs := map[string]any{"instance_id": id}
		cl, err := resolve(id)
		if err != nil {
			return mcputil.TextErr("freepbx_reload", auditArgs, err), nil
		}
		out, err := reload(ctx, cl)
		if err != nil {
			return mcputil.TextErr("freepbx_reload", auditArgs, err), nil
		}
		out["instance_id"] = id
		return mcputil.TextOK("freepbx_reload", auditArgs, out), nil
	})

	s.AddTool(mcp.NewTool("freepbx_rest",
		mcp.WithDescription("Call a FreePBX API-module REST route (/admin/api/api/rest/<path>) with the same OAuth2 token. Only routes registered by installed modules exist (e.g. GET core/users); GraphQL (freepbx_gql) is the primary, broader interface."),
		mcp.WithString("instance_id", mcp.Required(), mcp.Description(instanceDesc)),
		mcp.WithString("method", mcp.Description("GET (default), POST, PUT, PATCH, DELETE")),
		mcp.WithString("path", mcp.Required(), mcp.Description("Route under /rest, e.g. core/users")),
		mcp.WithObject("query", mcp.Description("Query string params")),
		mcp.WithObject("body", mcp.Description("JSON body for POST/PUT/PATCH")),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args := req.GetArguments()
		id := mcputil.ArgString(args, "instance_id")
		method := strings.ToUpper(strings.TrimSpace(mcputil.ArgString(args, "method")))
		if method == "" {
			method = http.MethodGet
		}
		auditArgs := map[string]any{"instance_id": id, "method": method, "path": mcputil.ArgString(args, "path"), "query": args["query"], "body": args["body"]}
		switch method {
		case http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		default:
			return mcputil.TextErr("freepbx_rest", auditArgs, fmt.Errorf("unsupported method %s", method)), nil
		}
		p, err := restPath(mcputil.ArgString(args, "path"))
		if err != nil {
			return mcputil.TextErr("freepbx_rest", auditArgs, err), nil
		}
		cl, err := resolve(id)
		if err != nil {
			return mcputil.TextErr("freepbx_rest", auditArgs, err), nil
		}
		u := cl.apiURL(p)
		if q := mcputil.ArgMap(args, "query"); len(q) > 0 {
			v := url.Values{}
			for k, val := range q {
				v.Set(k, fmt.Sprint(val))
			}
			u += "?" + v.Encode()
		}
		var body []byte
		headers := map[string]string{}
		if b, ok := args["body"]; ok && b != nil && method != http.MethodGet {
			if body, err = json.Marshal(b); err != nil {
				return mcputil.TextErr("freepbx_rest", auditArgs, err), nil
			}
			headers["Content-Type"] = "application/json"
		}
		res, err := cl.authed(ctx, method, u, body, headers)
		if err != nil {
			return mcputil.TextErr("freepbx_rest", auditArgs, err), nil
		}
		auditArgs["status"] = res.Status
		if res.Status >= 400 {
			return mcputil.TextErr("freepbx_rest", auditArgs, restError(res)), nil
		}
		return mcputil.TextOK("freepbx_rest", auditArgs, map[string]any{"instance_id": id, "status": res.Status, "data": decodeBody(res.Body)}), nil
	})
}

func reload(ctx context.Context, cl *client) (map[string]any, error) {
	env, _, err := cl.graphql(ctx, `mutation { doreload(input: {}) { status message transaction_id } }`, nil)
	if err != nil {
		return nil, err
	}
	data, err := gqlData(env)
	if err != nil {
		return nil, err
	}
	res, _ := data["doreload"].(map[string]any)
	out := map[string]any{"doreload": res}
	if res == nil {
		return out, nil
	}
	if ok, _ := res["status"].(bool); !ok {
		return nil, fmt.Errorf("doreload failed: %v", res["message"])
	}
	txn, _ := res["transaction_id"].(string)
	if txn == "" {
		if f, ok := res["transaction_id"].(float64); ok {
			txn = fmt.Sprintf("%d", int64(f))
		}
	}
	if txn == "" {
		return out, nil
	}
	// Reload normally finishes in a few seconds; poll briefly, then hand back the txn id.
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return out, nil
		case <-time.After(2 * time.Second):
		}
		st, err := txnStatus(ctx, cl, txn)
		if err != nil {
			out["statusError"] = err.Error()
			return out, nil
		}
		out["transaction"] = st
		msg := strings.ToLower(fmt.Sprint(st["message"]))
		if !strings.Contains(msg, "process") && !strings.Contains(msg, "progress") {
			return out, nil
		}
	}
	return out, nil
}

func txnStatus(ctx context.Context, cl *client, txn string) (map[string]any, error) {
	env, _, err := cl.graphql(ctx, `query($t: ID!) { fetchApiStatus(txnId: $t) { status message } }`, map[string]any{"t": txn})
	if err != nil {
		return nil, err
	}
	data, err := gqlData(env)
	if err != nil {
		return nil, err
	}
	st, _ := data["fetchApiStatus"].(map[string]any)
	return st, nil
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
