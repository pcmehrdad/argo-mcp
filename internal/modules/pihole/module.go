// Package pihole talks to the Pi-hole v6 REST API (/api). Login is
// POST /api/auth with the app password; later calls send X-FTL-SID.
// GET is always allowed. Mutating methods need allowWrite: true.
package pihole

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
	Password           string
	AllowWrite         bool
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
	AllowWrite bool   `json:"allowWrite"`
}

type fileDoc struct {
	ID          string `yaml:"id"`
	Enabled     *bool  `yaml:"enabled"`
	Label       string `yaml:"label"`
	BaseURL     string `yaml:"baseUrl"`
	AppPassword string `yaml:"appPassword"`
	APIToken    string `yaml:"apiToken"`
	Password    string `yaml:"password"`
	AllowWrite  *bool  `yaml:"allowWrite"`
	TimeoutMs   int    `yaml:"timeoutMs"`
	TLSInsecure *bool  `yaml:"tlsInsecure"`
	Proxy       string `yaml:"proxy"`
}

var cache *configstore.Cache[Credentials]

func Init(configRoot string) {
	cache = configstore.NewCache(filepath.Join(configRoot, "pihole"), 2*time.Second, loadAll)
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
			configstore.SkipWarn("pihole", path, err)
			continue
		}
		var doc fileDoc
		if err := yaml.Unmarshal(raw, &doc); err != nil {
			configstore.SkipWarn("pihole", path, fmt.Errorf("yaml: %w", err))
			continue
		}
		if doc.ID == "" {
			configstore.SkipWarn("pihole", path, fmt.Errorf("id is required"))
			continue
		}
		if prev, ok := seen[doc.ID]; ok {
			configstore.DuplicateIDWarn("pihole", doc.ID, prev, path)
			continue
		}
		if doc.Enabled != nil && !*doc.Enabled {
			continue
		}
		proxyURL, perr := proxy.Normalize(doc.Proxy)
		if perr != nil {
			configstore.SkipWarn("pihole", path, perr)
			continue
		}
		base, err := normalizeBaseURL(doc.BaseURL)
		if err != nil {
			configstore.SkipWarn("pihole", path, err)
			continue
		}
		pass := first(doc.AppPassword, doc.APIToken, doc.Password)
		if pass == "" {
			configstore.SkipWarn("pihole", path, fmt.Errorf("appPassword (or apiToken) is required"))
			continue
		}
		c := Credentials{ID: doc.ID, BaseURL: base, Password: pass, Proxy: proxyURL}
		if doc.AllowWrite != nil {
			c.AllowWrite = *doc.AllowWrite
		}
		if doc.Label != "" {
			c.Label = strings.TrimSpace(doc.Label)
		} else {
			c.Label = doc.ID
		}
		c.Timeout = time.Duration(doc.TimeoutMs) * time.Millisecond
		if c.Timeout <= 0 {
			c.Timeout = 10 * time.Second
		}
		if doc.TLSInsecure != nil {
			c.TLSInsecure = *doc.TLSInsecure
		}
		c.fingerprint = strings.Join([]string{c.BaseURL, c.Password, fmt.Sprint(c.AllowWrite), c.Timeout.String(), fmt.Sprint(c.TLSInsecure), c.Proxy}, "|")
		seen[doc.ID] = path
		out = append(out, c)
	}
	return out, nil
}

func normalizeBaseURL(raw string) (string, error) {
	raw = strings.TrimRight(strings.TrimSpace(raw), "/")
	if raw == "" {
		return "", fmt.Errorf("baseUrl is required")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", fmt.Errorf("baseUrl must be an absolute URL")
	}
	if strings.HasSuffix(raw, "/api") {
		raw = strings.TrimSuffix(raw, "/api")
	}
	return raw, nil
}

func first(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

func ListPublic() ([]Public, error) {
	all, err := cache.All()
	if err != nil {
		return nil, err
	}
	out := make([]Public, 0, len(all))
	for _, c := range all {
		out = append(out, Public{
			ID: c.ID, Label: c.Label, Configured: true, BaseURL: c.BaseURL, AllowWrite: c.AllowWrite,
		})
	}
	return out, nil
}

func resolve(id string) (Credentials, *client, error) {
	all, err := cache.All()
	if err != nil {
		return Credentials{}, nil, err
	}
	for _, c := range all {
		if c.ID == id {
			cl, err := clientFor(c)
			if err != nil {
				return Credentials{}, nil, err
			}
			return c, cl, nil
		}
	}
	return Credentials{}, nil, fmt.Errorf("Unknown pihole instance: %s. Add configs/mcp/pihole/%s.yaml", id, id)
}

func cleanPath(p string) (string, error) {
	p = strings.TrimSpace(p)
	p = strings.TrimPrefix(p, "/api/")
	p = strings.TrimPrefix(p, "/api")
	p = strings.TrimPrefix(p, "/")
	if p == "" {
		return "", fmt.Errorf("path is required (e.g. /queries or /stats/summary)")
	}
	if strings.Contains(p, "..") || strings.ContainsAny(p, "?#") {
		return "", fmt.Errorf("path must be a plain route; put query params in query")
	}
	return p, nil
}

func decodeBody(b []byte) any {
	if len(b) == 0 {
		return nil
	}
	var v any
	if json.Unmarshal(b, &v) == nil {
		return v
	}
	return snippet(b)
}

func Register(s *server.MCPServer) {
	s.AddTool(mcp.NewTool("pihole_api",
		mcp.WithDescription("Call the Pi-hole v6 REST API (/api) after logging in with the instance app password. Path is relative to /api, e.g. /queries (query log), /stats/summary, /stats/top_domains, /stats/top_clients, /domains, /lists, /clients, /groups, /dns/blocking, /info/version. GET is always allowed. POST/PUT/PATCH/DELETE need allowWrite: true."),
		mcp.WithString("instance_id", mcp.Required(), mcp.Description("pihole id from list_instances(module=\"pihole\")")),
		mcp.WithString("method", mcp.Description("HTTP method, default GET")),
		mcp.WithString("path", mcp.Required(), mcp.Description("API path relative to /api, e.g. /queries or /api/stats/summary")),
		mcp.WithObject("query", mcp.Description("Query string parameters, e.g. {\"length\":50}")),
		mcp.WithObject("body", mcp.Description("JSON body for POST/PUT/PATCH")),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args := req.GetArguments()
		id := mcputil.ArgString(args, "instance_id")
		method := strings.ToUpper(strings.TrimSpace(mcputil.ArgString(args, "method")))
		if method == "" {
			method = http.MethodGet
		}
		rawPath := mcputil.ArgString(args, "path")
		auditArgs := map[string]any{"instance_id": id, "method": method, "path": rawPath}
		switch method {
		case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		default:
			return mcputil.TextErr("pihole_api", auditArgs, fmt.Errorf("unsupported method %q", method)), nil
		}
		c, cl, err := resolve(id)
		if err != nil {
			return mcputil.TextErr("pihole_api", auditArgs, err), nil
		}
		if method != http.MethodGet && method != http.MethodHead && !c.AllowWrite {
			return mcputil.TextErr("pihole_api", auditArgs, fmt.Errorf("%s refused: instance is read-only (set allowWrite: true in the instance YAML)", method)), nil
		}
		p, err := cleanPath(rawPath)
		if err != nil {
			return mcputil.TextErr("pihole_api", auditArgs, err), nil
		}
		u := c.BaseURL + "/api/" + p
		if q := mcputil.ArgMap(args, "query"); len(q) > 0 {
			v := url.Values{}
			for k, val := range q {
				v.Set(k, fmt.Sprint(val))
			}
			u += "?" + v.Encode()
		}
		var body []byte
		if b := mcputil.ArgMap(args, "body"); b != nil && method != http.MethodGet && method != http.MethodHead {
			body, err = json.Marshal(b)
			if err != nil {
				return mcputil.TextErr("pihole_api", auditArgs, err), nil
			}
		}
		res, err := cl.do(ctx, method, u, body)
		if err != nil {
			return mcputil.TextErr("pihole_api", auditArgs, err), nil
		}
		if res.Status >= 400 {
			return mcputil.TextErr("pihole_api", auditArgs, fmt.Errorf("HTTP %d: %s", res.Status, snippet(res.Body))), nil
		}
		return mcputil.TextOK("pihole_api", auditArgs, map[string]any{
			"instance_id": id, "method": method, "path": "/api/" + p,
			"status": res.Status, "data": decodeBody(res.Body),
		}), nil
	})
}
