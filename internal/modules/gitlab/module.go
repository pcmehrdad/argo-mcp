package gitlab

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
	ID, Label, Token, AuthStyle, BaseURL string
	Timeout                              time.Duration
}

type Public struct {
	ID         string `json:"id"`
	Label      string `json:"label"`
	Configured bool   `json:"configured"`
	BaseURL    string `json:"baseUrl"`
	AuthStyle  string `json:"authStyle"`
}

type fileDoc struct {
	ID           string `yaml:"id"`
	Enabled      *bool  `yaml:"enabled"`
	Label        string `yaml:"label"`
	Token        string `yaml:"token"`
	APIToken     string `yaml:"apiToken"`
	PrivateToken string `yaml:"privateToken"`
	AuthStyle    string `yaml:"authStyle"`
	BaseURL      string `yaml:"baseUrl"`
	TimeoutMs    int    `yaml:"timeoutMs"`
}

var cache *configstore.Cache[Credentials]

func Init(configRoot string) {
	cache = configstore.NewCache(filepath.Join(configRoot, "gitlab"), 2*time.Second, loadAll)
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
			configstore.SkipWarn("gitlab", path, err)
			continue
		}
		var doc fileDoc
		if err := yaml.Unmarshal(raw, &doc); err != nil {
			configstore.SkipWarn("gitlab", path, fmt.Errorf("yaml: %w", err))
			continue
		}
		if doc.ID == "" {
			configstore.SkipWarn("gitlab", path, fmt.Errorf("id is required"))
			continue
		}
		if prev, ok := seen[doc.ID]; ok {
			configstore.DuplicateIDWarn("gitlab", doc.ID, prev, path)
			continue
		}
		if doc.Enabled != nil && !*doc.Enabled {
			continue
		}
		tok := strings.TrimSpace(doc.Token)
		if tok == "" {
			tok = strings.TrimSpace(doc.APIToken)
		}
		if tok == "" {
			tok = strings.TrimSpace(doc.PrivateToken)
		}
		if tok == "" {
			configstore.SkipWarn("gitlab", path, fmt.Errorf("token is required"))
			continue
		}
		style := strings.ToLower(strings.TrimSpace(doc.AuthStyle))
		if style == "bearer" || style == "authorization" {
			style = "bearer"
		} else {
			style = "private_token"
		}
		timeout := doc.TimeoutMs
		if timeout <= 0 {
			timeout = 30_000
		}
		base := strings.TrimRight(strings.TrimSpace(doc.BaseURL), "/")
		if base == "" {
			base = "https://gitlab.com/api/v4"
		}
		label := strings.TrimSpace(doc.Label)
		if label == "" {
			label = doc.ID
		}
		seen[doc.ID] = path
		out = append(out, Credentials{ID: doc.ID, Label: label, Token: tok, AuthStyle: style, BaseURL: base, Timeout: time.Duration(timeout) * time.Millisecond})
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
		out = append(out, Public{ID: c.ID, Label: c.Label, Configured: true, BaseURL: c.BaseURL, AuthStyle: c.AuthStyle})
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
	return Credentials{}, fmt.Errorf("Unknown GitLab instance: %s. Add configs/mcp/gitlab/%s.yaml", id, id)
}

func Register(s *server.MCPServer) {
	s.AddTool(mcp.NewTool("gitlab_list_instances",
		mcp.WithDescription("List configured GitLab token instances (ids/labels only). Tokens are never returned."),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		list, err := ListPublic()
		if err != nil {
			return mcputil.TextErr("gitlab_list_instances", nil, err), nil
		}
		return mcputil.TextOK("gitlab_list_instances", map[string]any{"count": len(list)}, map[string]any{"instances": list}), nil
	})

	s.AddTool(mcp.NewTool("gitlab_api",
		mcp.WithDescription("Call the GitLab API v4 as the configured token. Returns pagination headers when present."),
		mcp.WithString("instance_id", mcp.Required(), mcp.Description("Instance id from gitlab_list_instances")),
		mcp.WithString("method", mcp.Required(), mcp.Description("HTTP method")),
		mcp.WithString("path", mcp.Required(), mcp.Description("API path relative to /api/v4")),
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
			return mcputil.TextErr("gitlab_api", auditArgs, err), nil
		}
		headers := map[string]string{}
		if creds.AuthStyle == "bearer" {
			headers["Authorization"] = "Bearer " + creds.Token
		} else {
			headers["PRIVATE-TOKEN"] = creds.Token
		}
		res, err := upstream.Do(ctx, upstream.Request{
			Method: method, BaseURL: creds.BaseURL, Path: path, Query: mcputil.ArgMap(args, "query"), Body: args["body"],
			Timeout: creds.Timeout, Headers: headers,
		})
		if err != nil {
			return mcputil.TextErr("gitlab_api", auditArgs, err), nil
		}
		auditArgs["status"] = res.Status
		payload := map[string]any{
			"instance_id": instanceID, "method": res.Method, "url": res.URL, "status": res.Status, "data": res.Data,
		}
		pag := map[string]any{}
		for _, h := range []struct{ k, hk string }{
			{"page", "X-Page"}, {"perPage", "X-Per-Page"}, {"total", "X-Total"},
			{"totalPages", "X-Total-Pages"}, {"nextPage", "X-Next-Page"}, {"prevPage", "X-Prev-Page"}, {"link", "Link"},
		} {
			if v := res.Header.Get(h.hk); v != "" {
				pag[h.k] = v
			}
		}
		if len(pag) > 0 {
			payload["pagination"] = pag
		}
		return mcputil.TextOK("gitlab_api", auditArgs, payload), nil
	})
}
