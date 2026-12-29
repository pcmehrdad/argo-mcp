// Package tailscale exposes the Tailscale Cloud REST API v2 (https://api.tailscale.com/api/v2)
// using Bearer API tokens (Admin Console → Settings → Keys).
package tailscale

import (
	"context"
	"fmt"
	"net/http"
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
	"github.com/pcmehrdad/argo-mcp/internal/upstream"
)

const defaultBaseURL = "https://api.tailscale.com/api/v2"

type Credentials struct {
	ID, Label, APIToken, BaseURL, Tailnet string
	Timeout                               time.Duration
	Proxy                                 string
}

type Public struct {
	ID         string `json:"id"`
	Label      string `json:"label"`
	Configured bool   `json:"configured"`
	BaseURL    string `json:"baseUrl"`
	Tailnet    string `json:"tailnet,omitempty"`
}

type fileDoc struct {
	ID        string `yaml:"id"`
	Enabled   *bool  `yaml:"enabled"`
	Label     string `yaml:"label"`
	BaseURL   string `yaml:"baseUrl"`
	APIToken  string `yaml:"apiToken"`
	Token     string `yaml:"token"`
	Tailnet   string `yaml:"tailnet"`
	TimeoutMs int    `yaml:"timeoutMs"`
	Proxy     string `yaml:"proxy"`
}

var cache *configstore.Cache[Credentials]

func Init(configRoot string) {
	cache = configstore.NewCache(filepath.Join(configRoot, "tailscale"), 2*time.Second, loadAll)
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
			configstore.SkipWarn("tailscale", path, err)
			continue
		}
		var doc fileDoc
		if err := yaml.Unmarshal(raw, &doc); err != nil {
			configstore.SkipWarn("tailscale", path, fmt.Errorf("yaml: %w", err))
			continue
		}
		if doc.ID == "" {
			configstore.SkipWarn("tailscale", path, fmt.Errorf("id is required"))
			continue
		}
		if prev, ok := seen[doc.ID]; ok {
			configstore.DuplicateIDWarn("tailscale", doc.ID, prev, path)
			continue
		}
		if doc.Enabled != nil && !*doc.Enabled {
			continue
		}
		proxyURL, perr := proxy.Normalize(doc.Proxy)
		if perr != nil {
			configstore.SkipWarn("tailscale", path, perr)
			continue
		}
		tok := firstNonEmpty(doc.APIToken, doc.Token)
		if tok == "" {
			configstore.SkipWarn("tailscale", path, fmt.Errorf("apiToken is required"))
			continue
		}
		base, err := normalizeBase(doc.BaseURL)
		if err != nil {
			configstore.SkipWarn("tailscale", path, err)
			continue
		}
		timeout := doc.TimeoutMs
		if timeout <= 0 {
			timeout = 30_000
		}
		label := strings.TrimSpace(doc.Label)
		if label == "" {
			label = doc.ID
		}
		seen[doc.ID] = path
		out = append(out, Credentials{
			ID: doc.ID, Label: label, APIToken: tok, BaseURL: base,
			Tailnet: strings.TrimSpace(doc.Tailnet),
			Timeout: time.Duration(timeout) * time.Millisecond,
			Proxy:   proxyURL})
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

func normalizeBase(raw string) (string, error) {
	u := strings.TrimSpace(raw)
	if u == "" {
		return defaultBaseURL, nil
	}
	if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
		return "", fmt.Errorf("baseUrl must be http(s)")
	}
	u = strings.TrimRight(u, "/")
	if !strings.HasSuffix(u, "/api/v2") {
		u += "/api/v2"
	}
	return u, nil
}

func ListPublic() ([]Public, error) {
	all, err := cache.All()
	if err != nil {
		return nil, err
	}
	out := make([]Public, 0, len(all))
	for _, c := range all {
		out = append(out, Public{
			ID: c.ID, Label: c.Label, Configured: true, BaseURL: c.BaseURL, Tailnet: c.Tailnet,
		})
	}
	return out, nil
}

func resolve(id string) (Credentials, error) {
	all, err := cache.All()
	if err != nil {
		return Credentials{}, err
	}
	for _, c := range all {
		if c.ID == id {
			return c, nil
		}
	}
	return Credentials{}, fmt.Errorf("Unknown Tailscale instance: %s. Add configs/mcp/tailscale/%s.yaml", id, id)
}

func Register(s *server.MCPServer) {
	s.AddTool(mcp.NewTool("tailscale_api",
		mcp.WithDescription("Call the Tailscale Cloud REST API v2 (https://api.tailscale.com/api/v2). Use '-' as the tailnet for the token's default tailnet. Examples: GET /tailnet/-/devices, GET /tailnet/-/acl, GET /tailnet/-/keys, GET /tailnet/-/dns/nameservers, GET /tailnet/-/dns/preferences, GET /tailnet/-/users, GET /device/{deviceId}/routes."),
		mcp.WithString("instance_id", mcp.Required(), mcp.Description("Tailscale id from list_instances(module=\"tailscale\")")),
		mcp.WithString("method", mcp.Required(), mcp.Description("HTTP method: GET, POST, PUT, PATCH, DELETE")),
		mcp.WithString("path", mcp.Required(), mcp.Description("API path relative to /api/v2, e.g. /tailnet/-/devices")),
		mcp.WithObject("query", mcp.Description("Query string params")),
		mcp.WithObject("body", mcp.Description("JSON request body for POST/PUT/PATCH")),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args := req.GetArguments()
		id := mcputil.ArgString(args, "instance_id")
		method := strings.ToUpper(strings.TrimSpace(mcputil.ArgString(args, "method")))
		path := mcputil.ArgString(args, "path")
		auditArgs := map[string]any{"instance_id": id, "method": method, "path": path, "query": args["query"], "body": args["body"]}
		switch method {
		case http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		default:
			return mcputil.TextErr("tailscale_api", auditArgs, fmt.Errorf("unsupported method %q", method)), nil
		}
		creds, err := resolve(id)
		if err != nil {
			return mcputil.TextErr("tailscale_api", auditArgs, err), nil
		}
		res, err := upstream.Do(ctx, upstream.Request{
			Method: method, BaseURL: creds.BaseURL, Path: path,
			Query: mcputil.ArgMap(args, "query"), Body: args["body"],
			Headers: map[string]string{
				"Authorization": "Bearer " + creds.APIToken,
				"Accept":        "application/json",
			},
			Timeout: creds.Timeout, Proxy: creds.Proxy})
		if err != nil {
			return mcputil.TextErr("tailscale_api", auditArgs, err), nil
		}
		auditArgs["status"] = res.Status
		return mcputil.TextOK("tailscale_api", auditArgs, map[string]any{
			"instance_id": id, "status": res.Status, "url": res.URL, "method": res.Method, "data": res.Data,
		}), nil
	})
}
