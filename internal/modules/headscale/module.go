// Package headscale exposes the Headscale REST API v1 (/api/v1) using Bearer API keys
// created via `headscale apikeys create`.
package headscale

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

type Credentials struct {
	ID, Label, APIToken, BaseURL string
	Timeout                      time.Duration
	TLSInsecure                  bool
	Proxy                        string
}

type Public struct {
	ID         string `json:"id"`
	Label      string `json:"label"`
	Configured bool   `json:"configured"`
	BaseURL    string `json:"baseUrl"`
}

type fileDoc struct {
	ID          string `yaml:"id"`
	Enabled     *bool  `yaml:"enabled"`
	Label       string `yaml:"label"`
	BaseURL     string `yaml:"baseUrl"`
	URL         string `yaml:"url"`
	APIToken    string `yaml:"apiToken"`
	Token       string `yaml:"token"`
	APIKey      string `yaml:"apiKey"`
	TimeoutMs   int    `yaml:"timeoutMs"`
	TLSInsecure *bool  `yaml:"tlsInsecure"`
	Proxy       string `yaml:"proxy"`
}

var cache *configstore.Cache[Credentials]

func Init(configRoot string) {
	cache = configstore.NewCache(filepath.Join(configRoot, "headscale"), 2*time.Second, loadAll)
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
			configstore.SkipWarn("headscale", path, err)
			continue
		}
		var doc fileDoc
		if err := yaml.Unmarshal(raw, &doc); err != nil {
			configstore.SkipWarn("headscale", path, fmt.Errorf("yaml: %w", err))
			continue
		}
		if doc.ID == "" {
			configstore.SkipWarn("headscale", path, fmt.Errorf("id is required"))
			continue
		}
		if prev, ok := seen[doc.ID]; ok {
			configstore.DuplicateIDWarn("headscale", doc.ID, prev, path)
			continue
		}
		if doc.Enabled != nil && !*doc.Enabled {
			continue
		}
		proxyURL, perr := proxy.Normalize(doc.Proxy)
		if perr != nil {
			configstore.SkipWarn("headscale", path, perr)
			continue
		}
		base, err := normalizeBase(firstNonEmpty(doc.BaseURL, doc.URL))
		if err != nil {
			configstore.SkipWarn("headscale", path, err)
			continue
		}
		tok := firstNonEmpty(doc.APIToken, doc.Token, doc.APIKey)
		if tok == "" {
			configstore.SkipWarn("headscale", path, fmt.Errorf("apiToken is required (headscale apikeys create)"))
			continue
		}
		timeout := doc.TimeoutMs
		if timeout <= 0 {
			timeout = 30_000
		}
		tlsInsecure := false
		if doc.TLSInsecure != nil {
			tlsInsecure = *doc.TLSInsecure
		}
		label := strings.TrimSpace(doc.Label)
		if label == "" {
			label = doc.ID
		}
		seen[doc.ID] = path
		out = append(out, Credentials{
			ID: doc.ID, Label: label, APIToken: tok, BaseURL: base,
			Timeout: time.Duration(timeout) * time.Millisecond, TLSInsecure: tlsInsecure,
			Proxy: proxyURL})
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
		return "", fmt.Errorf("baseUrl is required (e.g. https://hs.example.com/api/v1)")
	}
	if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
		return "", fmt.Errorf("baseUrl must be http(s)")
	}
	u = strings.TrimRight(u, "/")
	if !strings.HasSuffix(u, "/api/v1") {
		u += "/api/v1"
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
			ID: c.ID, Label: c.Label, Configured: true, BaseURL: c.BaseURL,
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
	return Credentials{}, fmt.Errorf("Unknown Headscale instance: %s. Add configs/mcp/headscale/%s.yaml", id, id)
}

func Register(s *server.MCPServer) {
	s.AddTool(mcp.NewTool("headscale_api",
		mcp.WithDescription("Call the Headscale REST API v1 (/api/v1, Bearer API key). Examples: GET /user, GET /node, GET /routes, POST /routes/{routeId}/enable, GET /apikey, GET /preauthkey, GET /policy, PUT /policy."),
		mcp.WithString("instance_id", mcp.Required(), mcp.Description("Headscale id from list_instances(module=\"headscale\")")),
		mcp.WithString("method", mcp.Required(), mcp.Description("HTTP method: GET, POST, PUT, PATCH, DELETE")),
		mcp.WithString("path", mcp.Required(), mcp.Description("API path relative to /api/v1, e.g. /node or /user")),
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
			return mcputil.TextErr("headscale_api", auditArgs, fmt.Errorf("unsupported method %q", method)), nil
		}
		creds, err := resolve(id)
		if err != nil {
			return mcputil.TextErr("headscale_api", auditArgs, err), nil
		}
		res, err := upstream.Do(ctx, upstream.Request{
			Method: method, BaseURL: creds.BaseURL, Path: path,
			Query: mcputil.ArgMap(args, "query"), Body: args["body"],
			Headers: map[string]string{
				"Authorization": "Bearer " + creds.APIToken,
				"Accept":        "application/json",
			},
			Timeout:     creds.Timeout,
			TLSInsecure: creds.TLSInsecure, Proxy: creds.Proxy})
		if err != nil {
			return mcputil.TextErr("headscale_api", auditArgs, err), nil
		}
		auditArgs["status"] = res.Status
		return mcputil.TextOK("headscale_api", auditArgs, map[string]any{
			"instance_id": id, "status": res.Status, "url": res.URL, "method": res.Method, "data": res.Data,
		}), nil
	})
}
