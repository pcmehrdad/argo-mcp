package cloudflare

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

type AccountMeta struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type Credentials struct {
	ID        string
	Label     string
	APIToken  string
	AccountID string
	Accounts  []AccountMeta
	BaseURL   string
	Timeout   time.Duration
}

type Public struct {
	ID         string        `json:"id"`
	Label      string        `json:"label"`
	Configured bool          `json:"configured"`
	AccountID  string        `json:"accountId,omitempty"`
	Accounts   []AccountMeta `json:"accounts,omitempty"`
	BaseURL    string        `json:"baseUrl"`
}

type fileDoc struct {
	ID        string `yaml:"id"`
	Enabled   *bool  `yaml:"enabled"`
	Label     string `yaml:"label"`
	APIToken  string `yaml:"apiToken"`
	Token     string `yaml:"token"`
	AccountID string `yaml:"accountId"`
	Accounts  []struct {
		ID    string `yaml:"id"`
		Name  string `yaml:"name"`
		Label string `yaml:"label"`
	} `yaml:"accounts"`
	BaseURL   string `yaml:"baseUrl"`
	TimeoutMs int    `yaml:"timeoutMs"`
}

var cache *configstore.Cache[Credentials]

func Init(configRoot string) {
	cache = configstore.NewCache(filepath.Join(configRoot, "cloudflare"), 2*time.Second, loadAll)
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
			configstore.SkipWarn("cloudflare", path, err)
			continue
		}
		var doc fileDoc
		if err := yaml.Unmarshal(raw, &doc); err != nil {
			configstore.SkipWarn("cloudflare", path, fmt.Errorf("yaml: %w", err))
			continue
		}
		if doc.ID == "" {
			configstore.SkipWarn("cloudflare", path, fmt.Errorf("id is required"))
			continue
		}
		if prev, ok := seen[doc.ID]; ok {
			configstore.DuplicateIDWarn("cloudflare", doc.ID, prev, path)
			continue
		}
		if doc.Enabled != nil && !*doc.Enabled {
			continue
		}
		tok := strings.TrimSpace(doc.APIToken)
		if tok == "" {
			tok = strings.TrimSpace(doc.Token)
		}
		if tok == "" {
			configstore.SkipWarn("cloudflare", path, fmt.Errorf("apiToken is required"))
			continue
		}
		timeout := doc.TimeoutMs
		if timeout <= 0 {
			timeout = 30_000
		}
		base := strings.TrimRight(strings.TrimSpace(doc.BaseURL), "/")
		if base == "" {
			base = "https://api.cloudflare.com/client/v4"
		}
		var accounts []AccountMeta
		for _, a := range doc.Accounts {
			id := strings.TrimSpace(a.ID)
			if id == "" {
				continue
			}
			name := strings.TrimSpace(a.Name)
			if name == "" {
				name = strings.TrimSpace(a.Label)
			}
			if name == "" {
				name = id
			}
			accounts = append(accounts, AccountMeta{ID: id, Name: name})
		}
		label := strings.TrimSpace(doc.Label)
		if label == "" {
			label = doc.ID
		}
		seen[doc.ID] = path
		out = append(out, Credentials{
			ID: doc.ID, Label: label, APIToken: tok,
			AccountID: strings.TrimSpace(doc.AccountID),
			Accounts:  accounts, BaseURL: base, Timeout: time.Duration(timeout) * time.Millisecond,
		})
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
		out = append(out, Public{
			ID: c.ID, Label: c.Label, Configured: true,
			AccountID: c.AccountID, Accounts: c.Accounts, BaseURL: c.BaseURL,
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
	return Credentials{}, fmt.Errorf("Unknown Cloudflare instance: %s. Add configs/mcp/cloudflare/%s.yaml", id, id)
}

func expandPath(creds Credentials, path, accountID string) (string, error) {
	p, err := upstream.DefaultExpandPath(path, creds.BaseURL)
	if err != nil {
		return "", err
	}
	resolved := strings.TrimSpace(accountID)
	if resolved == "" {
		resolved = creds.AccountID
	}
	if resolved != "" {
		p = strings.ReplaceAll(p, "{account_id}", resolved)
		p = strings.ReplaceAll(p, "{accountId}", resolved)
		p = strings.ReplaceAll(p, "$ACCOUNT_ID", resolved)
	}
	return p, nil
}

func api(ctx context.Context, creds Credentials, method, path, accountID string, query map[string]any, body any) (*upstream.Result, error) {
	return upstream.Do(ctx, upstream.Request{
		Method: method, BaseURL: creds.BaseURL, Path: path, Query: query, Body: body,
		Timeout:    creds.Timeout,
		Headers:    map[string]string{"Authorization": "Bearer " + creds.APIToken},
		ExpandPath: func(p string) (string, error) { return expandPath(creds, p, accountID) },
	})
}

func Register(s *server.MCPServer) {
	s.AddTool(mcp.NewTool("cloudflare_list_instances",
		mcp.WithDescription("List configured Cloudflare instances (ids/labels only). API tokens are never returned."),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		list, err := ListPublic()
		if err != nil {
			return mcputil.TextErr("cloudflare_list_instances", nil, err), nil
		}
		return mcputil.TextOK("cloudflare_list_instances", map[string]any{"count": len(list)}, map[string]any{"instances": list}), nil
	})

	s.AddTool(mcp.NewTool("cloudflare_api",
		mcp.WithDescription("Call the Cloudflare API v4 as the configured API token. Pass method + path under /client/v4. Permission is whatever that API token already has."),
		mcp.WithString("instance_id", mcp.Required(), mcp.Description("Instance id from cloudflare_list_instances")),
		mcp.WithString("method", mcp.Required(), mcp.Description("HTTP method: GET, POST, PUT, PATCH, DELETE, HEAD")),
		mcp.WithString("path", mcp.Required(), mcp.Description("API path relative to /client/v4")),
		mcp.WithString("account_id", mcp.Description("Cloudflare account id for {account_id} substitution")),
		mcp.WithObject("query", mcp.Description("Query string params")),
		mcp.WithAny("body", mcp.Description("JSON body for POST/PUT/PATCH")),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args := req.GetArguments()
		instanceID := mcputil.ArgString(args, "instance_id")
		method := mcputil.ArgString(args, "method")
		path := mcputil.ArgString(args, "path")
		accountID := mcputil.ArgString(args, "account_id")
		auditArgs := map[string]any{"instance_id": instanceID, "method": method, "path": path, "account_id": accountID}
		creds, err := resolve(instanceID)
		if err != nil {
			return mcputil.TextErr("cloudflare_api", auditArgs, err), nil
		}
		res, err := api(ctx, creds, method, path, accountID, mcputil.ArgMap(args, "query"), args["body"])
		if err != nil {
			return mcputil.TextErr("cloudflare_api", auditArgs, err), nil
		}
		auditArgs["status"] = res.Status
		return mcputil.TextOK("cloudflare_api", auditArgs, map[string]any{
			"instance_id": instanceID, "method": res.Method, "url": res.URL, "status": res.Status, "data": res.Data,
		}), nil
	})
}
