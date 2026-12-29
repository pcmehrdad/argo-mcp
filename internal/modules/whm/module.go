// Package whm exposes server-scoped WHM API 1 (/json-api/<function>) using WHM API tokens
// (Authorization: whm <user>:<token>) or legacy Remote Access Keys (Authorization: WHM <user>:<hash>).
package whm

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
	ID, Label, BaseURL, Username string
	APIToken, AccessHash         string
	Timeout                      time.Duration
	TLSInsecure                  bool
	Proxy                        string
}

type Public struct {
	ID         string `json:"id"`
	Label      string `json:"label"`
	Configured bool   `json:"configured"`
	BaseURL    string `json:"baseUrl"`
	Username   string `json:"username"`
	Auth       string `json:"auth"`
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
	AccessHash  string `yaml:"accessHash"`
	TimeoutMs   int    `yaml:"timeoutMs"`
	TLSInsecure *bool  `yaml:"tlsInsecure"`
	Proxy       string `yaml:"proxy"`
}

var cache *configstore.Cache[Credentials]

func Init(configRoot string) {
	cache = configstore.NewCache(filepath.Join(configRoot, "whm"), 2*time.Second, loadAll)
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
			configstore.SkipWarn("whm", path, err)
			continue
		}
		var doc fileDoc
		if err := yaml.Unmarshal(raw, &doc); err != nil {
			configstore.SkipWarn("whm", path, fmt.Errorf("yaml: %w", err))
			continue
		}
		if doc.ID == "" {
			configstore.SkipWarn("whm", path, fmt.Errorf("id is required"))
			continue
		}
		if prev, ok := seen[doc.ID]; ok {
			configstore.DuplicateIDWarn("whm", doc.ID, prev, path)
			continue
		}
		if doc.Enabled != nil && !*doc.Enabled {
			continue
		}
		proxyURL, perr := proxy.Normalize(doc.Proxy)
		if perr != nil {
			configstore.SkipWarn("whm", path, perr)
			continue
		}
		base, err := cpanelclient.NormalizeBase(firstNonEmpty(doc.BaseURL, doc.URL), "/json-api")
		if err != nil {
			configstore.SkipWarn("whm", path, err)
			continue
		}
		user := strings.TrimSpace(doc.Username)
		tok := firstNonEmpty(doc.APIToken, doc.Token)
		hash := strings.TrimSpace(doc.AccessHash)
		if user == "" || (tok == "" && hash == "") {
			configstore.SkipWarn("whm", path, fmt.Errorf("username and apiToken (or accessHash) are required"))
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
			ID: doc.ID, Label: label, BaseURL: base, Username: user,
			APIToken: tok, AccessHash: hash,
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

func (c Credentials) authHeader() string {
	if c.APIToken != "" {
		return cpanelclient.WHMTokenAuth(c.Username, c.APIToken)
	}
	return cpanelclient.WHMHashAuth(c.Username, c.AccessHash)
}

func (c Credentials) authKind() string {
	if c.APIToken != "" {
		return "apiToken"
	}
	return "accessHash"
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
			Username: c.Username, Auth: c.authKind(),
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
	return Credentials{}, fmt.Errorf("Unknown WHM instance: %s. Add configs/mcp/whm/%s.yaml", id, id)
}

func Register(s *server.MCPServer) {
	s.AddTool(mcp.NewTool("whm_api",
		mcp.WithDescription("Call server-scoped WHM API 1 (/json-api/<function>, api.version=1 added automatically). Examples: listaccts, accountsummary, createacct, suspendacct, listzones, dumpzone, addzonerecord, restartservice, servicestatus, version."),
		mcp.WithString("instance_id", mcp.Required(), mcp.Description("WHM id from list_instances(module=\"whm\")")),
		mcp.WithString("method", mcp.Description("GET (default) or POST")),
		mcp.WithString("path", mcp.Required(), mcp.Description("WHM API 1 function name, e.g. listaccts or dumpzone")),
		mcp.WithObject("query", mcp.Description("Query string parameters (api.version=1 is added if omitted)")),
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
			return mcputil.TextErr("whm_api", auditArgs, fmt.Errorf("method must be GET or POST")), nil
		}
		p, err := cpanelclient.CleanPath(rawPath, "/json-api")
		if err != nil {
			return mcputil.TextErr("whm_api", auditArgs, err), nil
		}
		creds, err := resolve(id)
		if err != nil {
			return mcputil.TextErr("whm_api", auditArgs, err), nil
		}
		q := map[string]any{}
		for k, v := range mcputil.ArgMap(args, "query") {
			q[k] = v
		}
		if _, ok := q["api.version"]; !ok {
			q["api.version"] = "1"
		}
		uReq := upstream.Request{
			Method: method, BaseURL: creds.BaseURL + "/json-api", Path: "/" + p,
			Query: q,
			Headers: map[string]string{
				"Authorization": creds.authHeader(),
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
			return mcputil.TextErr("whm_api", auditArgs, err), nil
		}
		auditArgs["status"] = res.Status
		if err := cpanelclient.CheckWHMError(res.Data); err != nil {
			return mcputil.TextErr("whm_api", auditArgs, err), nil
		}
		return mcputil.TextOK("whm_api", auditArgs, map[string]any{
			"instance_id": id, "status": res.Status, "url": res.URL, "method": res.Method, "data": res.Data,
		}), nil
	})
}
