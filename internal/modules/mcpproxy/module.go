// Package mcpproxy exposes tools of external MCP servers (Streamable HTTP) through the gateway.
// Each YAML file under configs/mcp/mcp/ describes one upstream MCP server. Two gateway tools are
// provided: mcp_list_tools (discover upstream tools) and mcp_call (invoke one of them), which keeps
// the gateway's tool catalog small no matter how many upstream servers or tools are attached.
package mcpproxy

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/mark3labs/mcp-go/client"
	"github.com/mark3labs/mcp-go/client/transport"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
	"gopkg.in/yaml.v3"

	"github.com/pcmehrdad/argo-mcp/internal/configstore"
	"github.com/pcmehrdad/argo-mcp/internal/mcputil"
	"github.com/pcmehrdad/argo-mcp/internal/proxy"
	"github.com/pcmehrdad/argo-mcp/internal/version"
)

const (
	maxResultBytes = 8 << 20
	clientName     = "argo-mcp"
)

type Credentials struct {
	ID, Label, URL string
	Headers        map[string]string
	Token          string
	Timeout        time.Duration
	TLSInsecure    bool
	fingerprint    string
	Proxy          string
}

type Public struct {
	ID         string   `json:"id"`
	Label      string   `json:"label"`
	Configured bool     `json:"configured"`
	URL        string   `json:"url"`
	Auth       string   `json:"auth"`
	Headers    []string `json:"headerNames,omitempty"`
}

type fileDoc struct {
	ID          string            `yaml:"id"`
	Enabled     *bool             `yaml:"enabled"`
	Label       string            `yaml:"label"`
	URL         string            `yaml:"url"`
	BaseURL     string            `yaml:"baseUrl"`
	Token       string            `yaml:"token"`
	BearerToken string            `yaml:"bearerToken"`
	Headers     map[string]string `yaml:"headers"`
	TimeoutMs   int               `yaml:"timeoutMs"`
	TLSInsecure *bool             `yaml:"tlsInsecure"`
	Proxy       string            `yaml:"proxy"`
}

var cache *configstore.Cache[Credentials]

func Init(configRoot string) {
	cache = configstore.NewCache(filepath.Join(configRoot, "mcp"), 2*time.Second, loadAll)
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
			configstore.SkipWarn("mcp", path, err)
			continue
		}
		var doc fileDoc
		if err := yaml.Unmarshal(raw, &doc); err != nil {
			configstore.SkipWarn("mcp", path, fmt.Errorf("yaml: %w", err))
			continue
		}
		if doc.ID == "" {
			configstore.SkipWarn("mcp", path, fmt.Errorf("id is required"))
			continue
		}
		if prev, ok := seen[doc.ID]; ok {
			configstore.DuplicateIDWarn("mcp", doc.ID, prev, path)
			continue
		}
		if doc.Enabled != nil && !*doc.Enabled {
			continue
		}
		proxyURL, perr := proxy.Normalize(doc.Proxy)
		if perr != nil {
			configstore.SkipWarn("mcp", path, perr)
			continue
		}
		u, err := normalizeURL(firstNonEmpty(doc.URL, doc.BaseURL))
		if err != nil {
			configstore.SkipWarn("mcp", path, err)
			continue
		}
		headers := make(map[string]string, len(doc.Headers))
		for k, v := range doc.Headers {
			if strings.TrimSpace(k) != "" {
				headers[strings.TrimSpace(k)] = strings.TrimSpace(v)
			}
		}
		token := firstNonEmpty(doc.Token, doc.BearerToken)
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
			ID: doc.ID, Label: label, URL: u, Headers: headers, Token: token,
			Timeout: time.Duration(timeout) * time.Millisecond, TLSInsecure: tlsInsecure,
			Proxy: proxyURL}
		c.fingerprint = fingerprint(c)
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

func normalizeURL(raw string) (string, error) {
	u := strings.TrimSpace(raw)
	if u == "" {
		return "", fmt.Errorf("url is required (upstream Streamable HTTP MCP endpoint, e.g. https://host/mcp)")
	}
	if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
		return "", fmt.Errorf("url must be http(s)")
	}
	return u, nil
}

// fingerprint captures everything that affects the upstream connection, so a config edit
// (new URL, token, headers, TLS flag) forces a reconnect.
func fingerprint(c Credentials) string {
	b, _ := json.Marshal(struct {
		URL         string
		Headers     map[string]string
		Token       string
		TLSInsecure bool
		Timeout     time.Duration
		Proxy       string
	}{c.URL, c.Headers, c.Token, c.TLSInsecure, c.Timeout, c.Proxy})
	return string(b)
}

func authKind(c Credentials) string {
	switch {
	case c.Token != "":
		return "bearer"
	case len(c.Headers) > 0:
		return "headers"
	default:
		return "none"
	}
}

func ListPublic() ([]Public, error) {
	all, err := cache.All()
	if err != nil {
		return nil, err
	}
	out := make([]Public, 0, len(all))
	for _, c := range all {
		names := make([]string, 0, len(c.Headers))
		for k := range c.Headers {
			names = append(names, k)
		}
		sort.Strings(names)
		out = append(out, Public{
			ID: c.ID, Label: c.Label, Configured: true, URL: c.URL,
			Auth: authKind(c), Headers: names,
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
	return Credentials{}, fmt.Errorf("Unknown MCP instance: %s. Add configs/mcp/mcp/%s.yaml", id, id)
}

// ---- upstream connection pool ----

type entry struct {
	mu  sync.Mutex
	cli *client.Client
	fp  string
}

var (
	poolMu sync.Mutex
	pool   = map[string]*entry{}
)

func entryFor(id string) *entry {
	poolMu.Lock()
	defer poolMu.Unlock()
	e, ok := pool[id]
	if !ok {
		e = &entry{}
		pool[id] = e
	}
	return e
}

func newHTTPClient(c Credentials) (*http.Client, error) {
	tr := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: c.Timeout,
		IdleConnTimeout:       90 * time.Second,
	}
	if c.TLSInsecure {
		tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: true} //nolint:gosec // LAN self-signed
	}
	if err := proxy.ApplyTransport(tr, c.Proxy); err != nil {
		return nil, err
	}
	return &http.Client{Transport: tr}, nil
}

// connect returns a live, initialized client for the instance, reusing the pooled one when the
// config fingerprint is unchanged. Caller must hold e.mu.
func connect(ctx context.Context, c Credentials, e *entry) (*client.Client, error) {
	if e.cli != nil && e.fp == c.fingerprint {
		return e.cli, nil
	}
	if e.cli != nil {
		_ = e.cli.Close()
		e.cli = nil
	}
	headers := make(map[string]string, len(c.Headers)+1)
	for k, v := range c.Headers {
		headers[k] = v
	}
	if c.Token != "" {
		headers["Authorization"] = "Bearer " + c.Token
	}
	httpClient, err := newHTTPClient(c)
	if err != nil {
		return nil, err
	}
	cli, err := client.NewStreamableHttpClient(c.URL,
		transport.WithHTTPHeaders(headers),
		transport.WithHTTPBasicClient(httpClient),
	)
	if err != nil {
		return nil, fmt.Errorf("create upstream client: %w", err)
	}
	initCtx, cancel := context.WithTimeout(ctx, c.Timeout)
	defer cancel()
	if err := cli.Start(initCtx); err != nil {
		_ = cli.Close()
		return nil, proxy.RedactError(fmt.Errorf("start upstream transport: %w", err), c.Proxy)
	}
	_, err = cli.Initialize(initCtx, mcp.InitializeRequest{
		Params: mcp.InitializeParams{
			ProtocolVersion: mcp.LATEST_PROTOCOL_VERSION,
			ClientInfo:      mcp.Implementation{Name: clientName, Version: version.Version},
			Capabilities:    mcp.ClientCapabilities{},
		},
	})
	if err != nil {
		_ = cli.Close()
		return nil, proxy.RedactError(fmt.Errorf("initialize upstream MCP: %w", err), c.Proxy)
	}
	e.cli = cli
	e.fp = c.fingerprint
	return cli, nil
}

// invalidate drops the pooled connection so the next call reconnects. Caller must hold e.mu.
func invalidate(e *entry) {
	if e.cli != nil {
		_ = e.cli.Close()
	}
	e.cli = nil
	e.fp = ""
}

// ---- tool handlers ----

func listTools(ctx context.Context, c Credentials) ([]mcp.Tool, error) {
	e := entryFor(c.ID)
	e.mu.Lock()
	defer e.mu.Unlock()
	cli, err := connect(ctx, c, e)
	if err != nil {
		return nil, err
	}
	callCtx, cancel := context.WithTimeout(ctx, c.Timeout)
	defer cancel()
	res, err := cli.ListTools(callCtx, mcp.ListToolsRequest{})
	if err != nil {
		// Discovery is idempotent: reconnect once and retry.
		invalidate(e)
		cli, cerr := connect(ctx, c, e)
		if cerr != nil {
			return nil, err
		}
		res, err = cli.ListTools(callCtx, mcp.ListToolsRequest{})
		if err != nil {
			invalidate(e)
			return nil, err
		}
	}
	return res.Tools, nil
}

// callTool is NOT retried on failure: the upstream tool may have side effects. A failed call
// only drops the pooled connection so the next call reconnects.
func callTool(ctx context.Context, c Credentials, tool string, args map[string]any) (*mcp.CallToolResult, error) {
	e := entryFor(c.ID)
	e.mu.Lock()
	cli, err := connect(ctx, c, e)
	e.mu.Unlock()
	if err != nil {
		return nil, err
	}
	callCtx, cancel := context.WithTimeout(ctx, c.Timeout)
	defer cancel()
	res, err := cli.CallTool(callCtx, mcp.CallToolRequest{
		Params: mcp.CallToolParams{Name: tool, Arguments: args},
	})
	if err != nil {
		e.mu.Lock()
		invalidate(e)
		e.mu.Unlock()
		return nil, err
	}
	return res, nil
}

func Register(s *server.MCPServer) {
	s.AddTool(mcp.NewTool("mcp_list_tools",
		mcp.WithDescription("List tools exposed by an upstream MCP server configured under the mcp module. Returns name, description and inputSchema for each tool. Call this before mcp_call."),
		mcp.WithString("instance_id", mcp.Required(), mcp.Description("Upstream MCP id from list_instances(module=\"mcp\")")),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		instanceID := mcputil.ArgString(req.GetArguments(), "instance_id")
		auditArgs := map[string]any{"instance_id": instanceID}
		creds, err := resolve(instanceID)
		if err != nil {
			return mcputil.TextErr("mcp_list_tools", auditArgs, err), nil
		}
		tools, err := listTools(ctx, creds)
		if err != nil {
			return mcputil.TextErr("mcp_list_tools", auditArgs, err), nil
		}
		out := make([]map[string]any, 0, len(tools))
		for _, t := range tools {
			out = append(out, map[string]any{
				"name":        t.Name,
				"title":       t.Title,
				"description": t.Description,
				"inputSchema": t.InputSchema,
			})
		}
		auditArgs["count"] = len(out)
		return mcputil.TextOK("mcp_list_tools", auditArgs, map[string]any{
			"instance_id": instanceID, "count": len(out), "tools": out,
		}), nil
	})

	s.AddTool(mcp.NewTool("mcp_call",
		mcp.WithDescription("Call a tool on an upstream MCP server (from mcp_list_tools). Pass the upstream tool's arguments as the arguments object. Returns the upstream result including content and isError."),
		mcp.WithString("instance_id", mcp.Required(), mcp.Description("Upstream MCP id from list_instances(module=\"mcp\")")),
		mcp.WithString("tool", mcp.Required(), mcp.Description("Upstream tool name from mcp_list_tools")),
		mcp.WithObject("arguments", mcp.Description("Arguments object matching the tool's inputSchema")),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args := req.GetArguments()
		instanceID := mcputil.ArgString(args, "instance_id")
		tool := strings.TrimSpace(mcputil.ArgString(args, "tool"))
		toolArgs := mcputil.ArgMap(args, "arguments")
		auditArgs := map[string]any{"instance_id": instanceID, "tool": tool, "arguments": toolArgs}
		if tool == "" {
			return mcputil.TextErr("mcp_call", auditArgs, fmt.Errorf("tool is required")), nil
		}
		creds, err := resolve(instanceID)
		if err != nil {
			return mcputil.TextErr("mcp_call", auditArgs, err), nil
		}
		res, err := callTool(ctx, creds, tool, toolArgs)
		if err != nil {
			return mcputil.TextErr("mcp_call", auditArgs, err), nil
		}
		raw, err := json.Marshal(res)
		if err != nil {
			return mcputil.TextErr("mcp_call", auditArgs, fmt.Errorf("encode upstream result: %w", err)), nil
		}
		if len(raw) > maxResultBytes {
			return mcputil.TextErr("mcp_call", auditArgs, fmt.Errorf("upstream result exceeds %d bytes; narrow the tool call", maxResultBytes)), nil
		}
		auditArgs["is_error"] = res.IsError
		return mcputil.TextOK("mcp_call", auditArgs, map[string]any{
			"instance_id": instanceID, "tool": tool, "is_error": res.IsError, "result": res,
		}), nil
	})
}
