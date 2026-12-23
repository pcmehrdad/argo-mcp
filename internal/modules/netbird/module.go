package netbird

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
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
	ID, Label, Token, BaseURL, AuthStyle string
	Timeout                              time.Duration
	TLSInsecure                          bool
}

type Public struct {
	ID         string `json:"id"`
	Label      string `json:"label"`
	Configured bool   `json:"configured"`
	BaseURL    string `json:"baseUrl"`
	AuthStyle  string `json:"authStyle"`
}

type fileDoc struct {
	ID          string `yaml:"id"`
	Enabled     *bool  `yaml:"enabled"`
	Label       string `yaml:"label"`
	BaseURL     string `yaml:"baseUrl"`
	URL         string `yaml:"url"` // alias of baseUrl (management / dashboard origin)
	Token       string `yaml:"token"`
	APIToken    string `yaml:"apiToken"`
	UserToken   string `yaml:"userToken"`
	PAT         string `yaml:"personalAccessToken"`
	AuthStyle   string `yaml:"authStyle"` // token (default PAT) | bearer
	TimeoutMs   int    `yaml:"timeoutMs"`
	TLSInsecure *bool  `yaml:"tlsInsecure"`
}

var cache *configstore.Cache[Credentials]

func Init(configRoot string) {
	cache = configstore.NewCache(filepath.Join(configRoot, "netbird"), 2*time.Second, loadAll)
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
			configstore.SkipWarn("netbird", path, err)
			continue
		}
		var doc fileDoc
		if err := yaml.Unmarshal(raw, &doc); err != nil {
			configstore.SkipWarn("netbird", path, fmt.Errorf("yaml: %w", err))
			continue
		}
		if doc.ID == "" {
			configstore.SkipWarn("netbird", path, fmt.Errorf("id is required"))
			continue
		}
		if prev, ok := seen[doc.ID]; ok {
			configstore.DuplicateIDWarn("netbird", doc.ID, prev, path)
			continue
		}
		if doc.Enabled != nil && !*doc.Enabled {
			continue
		}
		tok := firstNonEmpty(doc.Token, doc.APIToken, doc.UserToken, doc.PAT)
		if tok == "" {
			configstore.SkipWarn("netbird", path, fmt.Errorf("token is required (PAT / userToken)"))
			continue
		}
		base := strings.TrimSpace(doc.BaseURL)
		if base == "" {
			base = strings.TrimSpace(doc.URL)
		}
		base, err = normalizeAPIBase(base)
		if err != nil {
			configstore.SkipWarn("netbird", path, err)
			continue
		}
		style := strings.ToLower(strings.TrimSpace(doc.AuthStyle))
		switch style {
		case "bearer", "authorization":
			style = "bearer"
		default:
			// NetBird PAT docs: Authorization: Token <PAT>
			style = "token"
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
			ID: doc.ID, Label: label, Token: tok, BaseURL: base, AuthStyle: style,
			Timeout: time.Duration(timeout) * time.Millisecond, TLSInsecure: tlsInsecure,
		})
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

// normalizeAPIBase accepts management origin or …/api and returns …/api (no trailing slash).
func normalizeAPIBase(raw string) (string, error) {
	base := strings.TrimRight(strings.TrimSpace(raw), "/")
	if base == "" {
		return "", fmt.Errorf("baseUrl/url is required (e.g. https://netbird.example.com/api)")
	}
	if !strings.HasPrefix(base, "http://") && !strings.HasPrefix(base, "https://") {
		return "", fmt.Errorf("baseUrl must be http(s)")
	}
	if strings.HasSuffix(base, "/api") {
		return base, nil
	}
	return base + "/api", nil
}

func authHeader(creds Credentials) string {
	if creds.AuthStyle == "bearer" {
		return "Bearer " + creds.Token
	}
	return "Token " + creds.Token
}

func ListPublic() ([]Public, error) {
	all, err := cache.All()
	if err != nil {
		return nil, err
	}
	out := make([]Public, 0, len(all))
	for _, c := range all {
		out = append(out, Public{
			ID: c.ID, Label: c.Label, Configured: true, BaseURL: c.BaseURL, AuthStyle: c.AuthStyle,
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
	return Credentials{}, fmt.Errorf("Unknown NetBird instance: %s. Add configs/mcp/netbird/%s.yaml", id, id)
}

func Register(s *server.MCPServer) {
	s.AddTool(mcp.NewTool("netbird_list_instances",
		mcp.WithDescription("List configured NetBird API instances (ids/labels only). Tokens are never returned."),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		list, err := ListPublic()
		if err != nil {
			return mcputil.TextErr("netbird_list_instances", nil, err), nil
		}
		return mcputil.TextOK("netbird_list_instances", map[string]any{"count": len(list)}, map[string]any{"instances": list}), nil
	})

	s.AddTool(mcp.NewTool("netbird_api",
		mcp.WithDescription("Call the NetBird REST API (https://docs.netbird.io/api). Path is relative to /api (e.g. /peers, /users, /groups, /policies, /routes, /networks, /setup-keys, /dns/nameservers). Auth uses the configured PAT (Token by default; Bearer optional)."),
		mcp.WithString("instance_id", mcp.Required(), mcp.Description("Instance id from netbird_list_instances")),
		mcp.WithString("method", mcp.Required(), mcp.Description("HTTP method: GET, POST, PUT, PATCH, DELETE, HEAD")),
		mcp.WithString("path", mcp.Required(), mcp.Description("API path relative to /api, e.g. /peers or /users")),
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
			return mcputil.TextErr("netbird_api", auditArgs, err), nil
		}
		res, err := upstream.Do(ctx, upstream.Request{
			Method: method, BaseURL: creds.BaseURL, Path: path, Query: mcputil.ArgMap(args, "query"), Body: args["body"],
			Timeout: creds.Timeout, TLSInsecure: creds.TLSInsecure,
			Headers: map[string]string{
				"Authorization": authHeader(creds),
				"Accept":        "application/json",
			},
		})
		if err != nil {
			return mcputil.TextErr("netbird_api", auditArgs, err), nil
		}
		auditArgs["status"] = res.Status
		return mcputil.TextOK("netbird_api", auditArgs, map[string]any{
			"instance_id": instanceID, "method": res.Method, "url": res.URL, "status": res.Status, "data": res.Data,
		}), nil
	})
}
