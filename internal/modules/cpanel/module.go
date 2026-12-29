// Package cpanel exposes account-scoped cPanel UAPI (/execute/<Module>/<Function>) using
// cPanel API tokens (Authorization: cpanel <user>:<token>).
package cpanel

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
	"github.com/pcmehrdad/argo-mcp/internal/cpanelclient"
	"github.com/pcmehrdad/argo-mcp/internal/mcputil"
	"github.com/pcmehrdad/argo-mcp/internal/proxy"
	"github.com/pcmehrdad/argo-mcp/internal/upstream"
)

type Credentials struct {
	ID, Label, BaseURL, Username, APIToken string
	Timeout                                time.Duration
	TLSInsecure                            bool
	Proxy                                  string
}

type Public struct {
	ID         string `json:"id"`
	Label      string `json:"label"`
	Configured bool   `json:"configured"`
	BaseURL    string `json:"baseUrl"`
	Username   string `json:"username"`
}

type fileDoc struct {
	ID          string `yaml:"id"`
	Enabled     *bool  `yaml:"enabled"`
	Label       string `yaml:"label"`
	BaseURL     string `yaml:"baseUrl"`
	URL         string `yaml:"url"`
	Username    string `yaml:"username"`
	APIToken    string `yaml:"apiToken"`
	Token       string `yaml:"token"`
	TimeoutMs   int    `yaml:"timeoutMs"`
	TLSInsecure *bool  `yaml:"tlsInsecure"`
	Proxy       string `yaml:"proxy"`
}

var cache *configstore.Cache[Credentials]

func Init(configRoot string) {
	cache = configstore.NewCache(filepath.Join(configRoot, "cpanel"), 2*time.Second, loadAll)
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
			configstore.SkipWarn("cpanel", path, err)
			continue
		}
		var doc fileDoc
		if err := yaml.Unmarshal(raw, &doc); err != nil {
			configstore.SkipWarn("cpanel", path, fmt.Errorf("yaml: %w", err))
			continue
		}
		if doc.ID == "" {
			configstore.SkipWarn("cpanel", path, fmt.Errorf("id is required"))
			continue
		}
		if prev, ok := seen[doc.ID]; ok {
			configstore.DuplicateIDWarn("cpanel", doc.ID, prev, path)
			continue
		}
		if doc.Enabled != nil && !*doc.Enabled {
			continue
		}
		proxyURL, perr := proxy.Normalize(doc.Proxy)
		if perr != nil {
			configstore.SkipWarn("cpanel", path, perr)
			continue
		}
		base, err := cpanelclient.NormalizeBase(firstNonEmpty(doc.BaseURL, doc.URL), "/execute")
		if err != nil {
			configstore.SkipWarn("cpanel", path, err)
			continue
		}
		user := strings.TrimSpace(doc.Username)
		tok := firstNonEmpty(doc.APIToken, doc.Token)
		if user == "" || tok == "" {
			configstore.SkipWarn("cpanel", path, fmt.Errorf("username and apiToken are required"))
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
			ID: doc.ID, Label: label, BaseURL: base, Username: user, APIToken: tok,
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

func ListPublic() ([]Public, error) {
	all, err := cache.All()
	if err != nil {
		return nil, err
	}
	out := make([]Public, 0, len(all))
	for _, c := range all {
		out = append(out, Public{
			ID: c.ID, Label: c.Label, Configured: true, BaseURL: c.BaseURL, Username: c.Username,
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
	return Credentials{}, fmt.Errorf("Unknown cPanel instance: %s. Add configs/mcp/cpanel/%s.yaml", id, id)
}

func Register(s *server.MCPServer) {
	s.AddTool(mcp.NewTool("cpanel_api",
		mcp.WithDescription("Call account-scoped cPanel UAPI (/execute/<Module>/<Function>, Authorization: cpanel user:token). Examples: Mysql/list_databases, Mysql/create_database, Email/list_pops, DomainInfo/list_domains, DNS/parse_zone, SSL/list_certs, Cron/list_cron, Fileman/list_files, Quota/get_quota_info."),
		mcp.WithString("instance_id", mcp.Required(), mcp.Description("cPanel id from list_instances(module=\"cpanel\")")),
		mcp.WithString("method", mcp.Description("GET (default) or POST")),
		mcp.WithString("path", mcp.Required(), mcp.Description("UAPI Module/Function, e.g. Mysql/list_databases")),
		mcp.WithObject("query", mcp.Description("Query string parameters")),
		mcp.WithObject("body", mcp.Description("Form parameters for POST")),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args := req.GetArguments()
		id := mcputil.ArgString(args, "instance_id")
		method := strings.ToUpper(strings.TrimSpace(mcputil.ArgString(args, "method")))
		if method == "" {
			method = http.MethodGet
		}
		rawPath := mcputil.ArgString(args, "path")
		auditArgs := map[string]any{"instance_id": id, "method": method, "path": rawPath, "query": args["query"], "body": args["body"]}
		if method != http.MethodGet && method != http.MethodPost {
			return mcputil.TextErr("cpanel_api", auditArgs, fmt.Errorf("method must be GET or POST")), nil
		}
		p, err := cpanelclient.CleanPath(rawPath, "/execute")
		if err != nil {
			return mcputil.TextErr("cpanel_api", auditArgs, err), nil
		}
		creds, err := resolve(id)
		if err != nil {
			return mcputil.TextErr("cpanel_api", auditArgs, err), nil
		}
		uReq := upstream.Request{
			Method: method, BaseURL: creds.BaseURL + "/execute", Path: "/" + p,
			Query: mcputil.ArgMap(args, "query"),
			Headers: map[string]string{
				"Authorization": cpanelclient.UAPIAuth(creds.Username, creds.APIToken),
				"Accept":        "application/json",
			},
			Timeout:     creds.Timeout,
			TLSInsecure: creds.TLSInsecure, Proxy: creds.Proxy}
		if method == http.MethodPost && args["body"] != nil {
			uReq.Body = args["body"]
			uReq.EncodeBody = cpanelclient.EncodeForm
		}
		res, err := upstream.Do(ctx, uReq)
		if err != nil {
			return mcputil.TextErr("cpanel_api", auditArgs, err), nil
		}
		auditArgs["status"] = res.Status
		if err := cpanelclient.CheckUAPIError(res.Data); err != nil {
			return mcputil.TextErr("cpanel_api", auditArgs, err), nil
		}
		return mcputil.TextOK("cpanel_api", auditArgs, map[string]any{
			"instance_id": id, "status": res.Status, "url": res.URL, "method": res.Method, "data": res.Data,
		}), nil
	})
}
