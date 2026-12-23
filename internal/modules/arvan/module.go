package arvan

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
	"gopkg.in/yaml.v3"

	"github.com/pcmehrdad/argo-mcp/internal/configstore"
	"github.com/pcmehrdad/argo-mcp/internal/mcputil"
	"github.com/pcmehrdad/argo-mcp/internal/upstream"
)

type Credentials struct {
	ID, Label, Authorization, BaseURL string
	Timeout                           time.Duration
}

type Public struct {
	ID         string `json:"id"`
	Label      string `json:"label"`
	Configured bool   `json:"configured"`
	BaseURL    string `json:"baseUrl"`
}

type fileDoc struct {
	ID            string `yaml:"id"`
	Enabled       *bool  `yaml:"enabled"`
	Label         string `yaml:"label"`
	APIKey        string `yaml:"apiKey"`
	APIKey2       string `yaml:"api_key"`
	Authorization string `yaml:"authorization"`
	BaseURL       string `yaml:"baseUrl"`
	TimeoutMs     int    `yaml:"timeoutMs"`
}

var cache *configstore.Cache[Credentials]
var apikeyRe = regexp.MustCompile(`(?i)^apikey\s+`)

func Init(configRoot string) {
	cache = configstore.NewCache(filepath.Join(configRoot, "arvan"), 2*time.Second, loadAll)
}

func normalizeAuth(raw string) (string, error) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return "", fmt.Errorf("apiKey is required")
	}
	if apikeyRe.MatchString(v) {
		return "Apikey " + strings.TrimSpace(apikeyRe.ReplaceAllString(v, "")), nil
	}
	return "Apikey " + v, nil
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
			configstore.SkipWarn("arvan", path, err)
			continue
		}
		var doc fileDoc
		if err := yaml.Unmarshal(raw, &doc); err != nil {
			configstore.SkipWarn("arvan", path, fmt.Errorf("yaml: %w", err))
			continue
		}
		if doc.ID == "" {
			configstore.SkipWarn("arvan", path, fmt.Errorf("id is required"))
			continue
		}
		if prev, ok := seen[doc.ID]; ok {
			configstore.DuplicateIDWarn("arvan", doc.ID, prev, path)
			continue
		}
		if doc.Enabled != nil && !*doc.Enabled {
			continue
		}
		rawKey := strings.TrimSpace(doc.APIKey)
		if rawKey == "" {
			rawKey = strings.TrimSpace(doc.APIKey2)
		}
		if rawKey == "" {
			rawKey = strings.TrimSpace(doc.Authorization)
		}
		auth, err := normalizeAuth(rawKey)
		if err != nil {
			configstore.SkipWarn("arvan", path, fmt.Errorf("%w", err))
			continue
		}
		timeout := doc.TimeoutMs
		if timeout <= 0 {
			timeout = 30_000
		}
		base := strings.TrimRight(strings.TrimSpace(doc.BaseURL), "/")
		if base == "" {
			base = "https://napi.arvancloud.ir/cdn/4.0"
		}
		label := strings.TrimSpace(doc.Label)
		if label == "" {
			label = doc.ID
		}
		seen[doc.ID] = path
		out = append(out, Credentials{ID: doc.ID, Label: label, Authorization: auth, BaseURL: base, Timeout: time.Duration(timeout) * time.Millisecond})
	}
	return out, nil
}

func ListPublic() ([]Public, error) {
	all, err := cache.All()
	if err != nil {
		return nil, err
	}
	out := make([]Public, 0, len(all))
	for _, c := range all {
		out = append(out, Public{ID: c.ID, Label: c.Label, Configured: true, BaseURL: c.BaseURL})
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
	return Credentials{}, fmt.Errorf("Unknown Arvan instance: %s. Add configs/mcp/arvan/%s.yaml", id, id)
}

func Register(s *server.MCPServer) {
	s.AddTool(mcp.NewTool("arvan_list_instances",
		mcp.WithDescription("List configured ArvanCloud API-key instances (ids/labels only). Keys are never returned."),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		list, err := ListPublic()
		if err != nil {
			return mcputil.TextErr("arvan_list_instances", nil, err), nil
		}
		return mcputil.TextOK("arvan_list_instances", map[string]any{"count": len(list)}, map[string]any{"instances": list}), nil
	})

	s.AddTool(mcp.NewTool("arvan_api",
		mcp.WithDescription("Call the ArvanCloud CDN API as the configured key. No gateway endpoint allowlist."),
		mcp.WithString("instance_id", mcp.Required(), mcp.Description("Instance id from arvan_list_instances")),
		mcp.WithString("method", mcp.Required(), mcp.Description("HTTP method")),
		mcp.WithString("path", mcp.Required(), mcp.Description("API path relative to CDN base")),
		mcp.WithObject("query", mcp.Description("Query params")),
		mcp.WithAny("body", mcp.Description("JSON body")),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args := req.GetArguments()
		instanceID := mcputil.ArgString(args, "instance_id")
		method := mcputil.ArgString(args, "method")
		path := mcputil.ArgString(args, "path")
		auditArgs := map[string]any{"instance_id": instanceID, "method": method, "path": path}
		creds, err := resolve(instanceID)
		if err != nil {
			return mcputil.TextErr("arvan_api", auditArgs, err), nil
		}
		res, err := upstream.Do(ctx, upstream.Request{
			Method: method, BaseURL: creds.BaseURL, Path: path, Query: mcputil.ArgMap(args, "query"), Body: args["body"],
			Timeout: creds.Timeout, Headers: map[string]string{"Authorization": creds.Authorization},
		})
		if err != nil {
			return mcputil.TextErr("arvan_api", auditArgs, err), nil
		}
		auditArgs["status"] = res.Status
		return mcputil.TextOK("arvan_api", auditArgs, map[string]any{
			"instance_id": instanceID, "method": res.Method, "url": res.URL, "status": res.Status, "data": res.Data,
		}), nil
	})
}
