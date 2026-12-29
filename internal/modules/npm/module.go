// Package npm manages Nginx Proxy Manager instances over its REST API (/api) using JWT auth
// (POST /api/tokens with email/password, cached per instance with automatic re-auth on 401).
package npm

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
	ID, Label, BaseURL string
	Email, Password    string
	Timeout            time.Duration
	TLSInsecure        bool
	fingerprint        string
	Proxy              string
}

type Public struct {
	ID         string `json:"id"`
	Label      string `json:"label"`
	Configured bool   `json:"configured"`
	BaseURL    string `json:"baseUrl"`
	Email      string `json:"email"`
}

type fileDoc struct {
	ID          string `yaml:"id"`
	Enabled     *bool  `yaml:"enabled"`
	Label       string `yaml:"label"`
	BaseURL     string `yaml:"baseUrl"`
	URL         string `yaml:"url"`
	Email       string `yaml:"email"`
	Identity    string `yaml:"identity"`
	Password    string `yaml:"password"`
	Secret      string `yaml:"secret"`
	TimeoutMs   int    `yaml:"timeoutMs"`
	TLSInsecure *bool  `yaml:"tlsInsecure"`
	Proxy       string `yaml:"proxy"`
}

var cache *configstore.Cache[Credentials]

func Init(configRoot string) {
	cache = configstore.NewCache(filepath.Join(configRoot, "npm"), 2*time.Second, loadAll)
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
			configstore.SkipWarn("npm", path, err)
			continue
		}
		var doc fileDoc
		if err := yaml.Unmarshal(raw, &doc); err != nil {
			configstore.SkipWarn("npm", path, fmt.Errorf("yaml: %w", err))
			continue
		}
		if doc.ID == "" {
			configstore.SkipWarn("npm", path, fmt.Errorf("id is required"))
			continue
		}
		if prev, ok := seen[doc.ID]; ok {
			configstore.DuplicateIDWarn("npm", doc.ID, prev, path)
			continue
		}
		if doc.Enabled != nil && !*doc.Enabled {
			continue
		}
		proxyURL, perr := proxy.Normalize(doc.Proxy)
		if perr != nil {
			configstore.SkipWarn("npm", path, perr)
			continue
		}
		base, err := normalizeBase(firstNonEmpty(doc.BaseURL, doc.URL))
		if err != nil {
			configstore.SkipWarn("npm", path, err)
			continue
		}
		email := firstNonEmpty(doc.Email, doc.Identity)
		password := firstNonEmpty(doc.Password, doc.Secret)
		if email == "" || password == "" {
			configstore.SkipWarn("npm", path, fmt.Errorf("email and password are required"))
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
			Email: email, Password: password,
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

// normalizeBase accepts the NPM origin (e.g. http://192.0.2.10:81) or one ending in /api.
func normalizeBase(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", fmt.Errorf("baseUrl is required (e.g. http://192.0.2.10:81)")
	}
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", fmt.Errorf("baseUrl must be an http(s) URL")
	}
	p := strings.TrimRight(u.Path, "/")
	p = strings.TrimSuffix(p, "/api")
	return u.Scheme + "://" + u.Host + p, nil
}

func fingerprint(c Credentials) string {
	b, _ := json.Marshal([]any{c.BaseURL, c.Email, c.Password, c.Timeout, c.TLSInsecure, c.Proxy})
	return string(b)
}

func ListPublic() ([]Public, error) {
	all, err := cache.All()
	if err != nil {
		return nil, err
	}
	out := make([]Public, 0, len(all))
	for _, c := range all {
		out = append(out, Public{
			ID: c.ID, Label: c.Label, Configured: true, BaseURL: c.BaseURL, Email: c.Email,
		})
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
	return nil, fmt.Errorf("Unknown NPM instance: %s. Add configs/mcp/npm/%s.yaml", id, id)
}

func cleanPath(p string) (string, error) {
	p = strings.TrimSpace(p)
	p = strings.TrimPrefix(p, "/api/")
	p = strings.TrimPrefix(p, "/api")
	p = strings.TrimLeft(p, "/")
	if p == "" {
		return "", fmt.Errorf("path is required (e.g. /nginx/proxy-hosts)")
	}
	if strings.Contains(p, "..") || strings.ContainsAny(p, "?#") {
		return "", fmt.Errorf("path must be a plain route (put query params in query)")
	}
	return p, nil
}

func decodeBody(b []byte) any {
	if len(b) == 0 {
		return nil
	}
	var v any
	if err := json.Unmarshal(b, &v); err == nil {
		return v
	}
	return snippet(b)
}

func Register(s *server.MCPServer) {
	s.AddTool(mcp.NewTool("npm_api",
		mcp.WithDescription("Call the Nginx Proxy Manager REST API (/api, JWT auth with auto re-login). Path is relative to /api, e.g. /nginx/proxy-hosts, /nginx/proxy-hosts/{id}/enable, /nginx/redirection-hosts, /nginx/streams, /nginx/dead-hosts, /nginx/certificates, /nginx/access-lists, /reports/hosts, /audit-log, /users."),
		mcp.WithString("instance_id", mcp.Required(), mcp.Description("NPM id from list_instances(module=\"npm\")")),
		mcp.WithString("method", mcp.Required(), mcp.Description("HTTP method: GET, POST, PUT, PATCH, DELETE")),
		mcp.WithString("path", mcp.Required(), mcp.Description("API path relative to /api, e.g. /nginx/proxy-hosts")),
		mcp.WithObject("query", mcp.Description("Query string params, e.g. {\"expand\":\"owner,certificate\"}")),
		mcp.WithObject("body", mcp.Description("JSON request body for POST/PUT/PATCH")),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args := req.GetArguments()
		id := mcputil.ArgString(args, "instance_id")
		method := strings.ToUpper(strings.TrimSpace(mcputil.ArgString(args, "method")))
		rawPath := mcputil.ArgString(args, "path")
		auditArgs := map[string]any{"instance_id": id, "method": method, "path": rawPath, "query": args["query"], "body": args["body"]}
		switch method {
		case http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		default:
			return mcputil.TextErr("npm_api", auditArgs, fmt.Errorf("unsupported method %q", method)), nil
		}
		p, err := cleanPath(rawPath)
		if err != nil {
			return mcputil.TextErr("npm_api", auditArgs, err), nil
		}
		cl, err := resolve(id)
		if err != nil {
			return mcputil.TextErr("npm_api", auditArgs, err), nil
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
				return mcputil.TextErr("npm_api", auditArgs, err), nil
			}
			headers["Content-Type"] = "application/json"
		}
		res, err := cl.do(ctx, method, u, body, headers)
		if err != nil {
			return mcputil.TextErr("npm_api", auditArgs, err), nil
		}
		auditArgs["status"] = res.Status
		if res.Status >= 400 {
			return mcputil.TextErr("npm_api", auditArgs, fmt.Errorf("HTTP %d: %s", res.Status, snippet(res.Body))), nil
		}
		return mcputil.TextOK("npm_api", auditArgs, map[string]any{
			"instance_id": id, "status": res.Status, "url": res.URL, "method": method, "data": decodeBody(res.Body),
		}), nil
	})
}
