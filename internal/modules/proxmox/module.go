package proxmox

import (
	"context"
	"encoding/json"
	"fmt"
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
	"github.com/pcmehrdad/argo-mcp/internal/upstream"
)

type Credentials struct {
	ID, Label, Token, BaseURL, Host string
	Port                            int
	TLSInsecure                     bool
	Timeout                         time.Duration
}

type Public struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Configured  bool   `json:"configured"`
	Host        string `json:"host"`
	Port        int    `json:"port"`
	BaseURL     string `json:"baseUrl"`
	TLSInsecure bool   `json:"tlsInsecure"`
}

type fileDoc struct {
	ID          string `yaml:"id"`
	Enabled     *bool  `yaml:"enabled"`
	Label       string `yaml:"label"`
	Host        string `yaml:"host"`
	Port        int    `yaml:"port"`
	BaseURL     string `yaml:"baseUrl"`
	TokenID     string `yaml:"token_id"`
	TokenID2    string `yaml:"tokenId"`
	Secret      string `yaml:"secret"`
	TLSInsecure *bool  `yaml:"tlsInsecure"`
	TimeoutMs   int    `yaml:"timeoutMs"`
}

var cache *configstore.Cache[Credentials]

func Init(configRoot string) {
	cache = configstore.NewCache(filepath.Join(configRoot, "proxmox"), 2*time.Second, loadAll)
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
			configstore.SkipWarn("proxmox", path, err)
			continue
		}
		var doc fileDoc
		if err := yaml.Unmarshal(raw, &doc); err != nil {
			configstore.SkipWarn("proxmox", path, fmt.Errorf("yaml: %w", err))
			continue
		}
		if doc.ID == "" {
			configstore.SkipWarn("proxmox", path, fmt.Errorf("id is required"))
			continue
		}
		if doc.Enabled != nil && !*doc.Enabled {
			continue
		}
		if prev, ok := seen[doc.ID]; ok {
			configstore.DuplicateIDWarn("proxmox", doc.ID, prev, path)
			continue
		}
		tokenID := strings.TrimSpace(doc.TokenID)
		if tokenID == "" {
			tokenID = strings.TrimSpace(doc.TokenID2)
		}
		secret := strings.TrimSpace(doc.Secret)
		if tokenID == "" || secret == "" {
			configstore.SkipWarn("proxmox", path, fmt.Errorf("token_id and secret are required"))
			continue
		}
		token := tokenID + "=" + secret
		var baseURL, host string
		var port int
		if strings.TrimSpace(doc.BaseURL) != "" {
			baseURL = strings.TrimRight(strings.TrimSpace(doc.BaseURL), "/")
			u, err := url.Parse(baseURL)
			if err != nil {
				configstore.SkipWarn("proxmox", path, fmt.Errorf("bad baseUrl"))
				continue
			}
			host = u.Hostname()
			if u.Port() != "" {
				fmt.Sscanf(u.Port(), "%d", &port)
			} else if u.Scheme == "http" {
				port = 80
			} else {
				port = 443
			}
		} else {
			host = strings.TrimSpace(doc.Host)
			if host == "" {
				configstore.SkipWarn("proxmox", path, fmt.Errorf("host or baseUrl is required"))
				continue
			}
			port = doc.Port
			if port <= 0 {
				port = 8006
			}
			baseURL = fmt.Sprintf("https://%s:%d/api2/json", host, port)
		}
		if !strings.Contains(baseURL, "/api2/json") {
			baseURL = strings.TrimRight(baseURL, "/") + "/api2/json"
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
			ID: doc.ID, Label: label, Token: token, BaseURL: baseURL, Host: host, Port: port,
			TLSInsecure: tlsInsecure, Timeout: time.Duration(timeout) * time.Millisecond,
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
		out = append(out, Public{ID: c.ID, Label: c.Label, Configured: true, Host: c.Host, Port: c.Port, BaseURL: c.BaseURL, TLSInsecure: c.TLSInsecure})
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
	return Credentials{}, fmt.Errorf("Unknown Proxmox instance: %s. Add configs/mcp/proxmox/%s.yaml", id, id)
}

func expandPath(path string) (string, error) {
	p := strings.TrimSpace(path)
	if p == "" {
		return "", fmt.Errorf("path is required")
	}
	if strings.HasPrefix(strings.ToLower(p), "http://") || strings.HasPrefix(strings.ToLower(p), "https://") {
		return "", fmt.Errorf("pass path relative to /api2/json, not a full URL")
	}
	const apiPrefix = "/api2/json"
	if p == apiPrefix || strings.HasPrefix(p, apiPrefix+"/") {
		p = strings.TrimPrefix(p, apiPrefix)
		if p == "" {
			p = "/"
		}
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return p, nil
}

func Register(s *server.MCPServer) {
	s.AddTool(mcp.NewTool("proxmox_list_instances",
		mcp.WithDescription("List configured Proxmox cluster instances (ids/labels only). Tokens are never returned."),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		list, err := ListPublic()
		if err != nil {
			return mcputil.TextErr("proxmox_list_instances", nil, err), nil
		}
		return mcputil.TextOK("proxmox_list_instances", map[string]any{"count": len(list)}, map[string]any{"instances": list}), nil
	})

	s.AddTool(mcp.NewTool("proxmox_api",
		mcp.WithDescription("Call the Proxmox API2/JSON as the configured token. Object bodies default to form-urlencoded."),
		mcp.WithString("instance_id", mcp.Required(), mcp.Description("Instance id from proxmox_list_instances")),
		mcp.WithString("method", mcp.Required(), mcp.Description("HTTP method")),
		mcp.WithString("path", mcp.Required(), mcp.Description("API path relative to /api2/json")),
		mcp.WithObject("query", mcp.Description("Query params")),
		mcp.WithAny("body", mcp.Description("Body for POST/PUT/PATCH")),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args := req.GetArguments()
		instanceID := mcputil.ArgString(args, "instance_id")
		method := mcputil.ArgString(args, "method")
		path := mcputil.ArgString(args, "path")
		auditArgs := map[string]any{"instance_id": instanceID, "method": method, "path": path}
		creds, err := resolve(instanceID)
		if err != nil {
			return mcputil.TextErr("proxmox_api", auditArgs, err), nil
		}
		res, err := upstream.Do(ctx, upstream.Request{
			Method: method, BaseURL: creds.BaseURL, Path: path, Query: mcputil.ArgMap(args, "query"), Body: args["body"],
			Timeout: creds.Timeout, TLSInsecure: creds.TLSInsecure,
			Headers:    map[string]string{"Authorization": "PVEAPIToken=" + creds.Token},
			ExpandPath: expandPath,
			EncodeBody: func(body any) (string, []byte, error) {
				if s, ok := body.(string); ok {
					return "application/json", []byte(s), nil
				}
				m, ok := body.(map[string]any)
				if !ok {
					b, err := json.Marshal(body)
					return "application/json", b, err
				}
				vals := url.Values{}
				for k, v := range m {
					if v == nil {
						continue
					}
					vals.Set(k, fmt.Sprint(v))
				}
				return "application/x-www-form-urlencoded", []byte(vals.Encode()), nil
			},
		})
		if err != nil {
			return mcputil.TextErr("proxmox_api", auditArgs, err), nil
		}
		auditArgs["status"] = res.Status
		return mcputil.TextOK("proxmox_api", auditArgs, map[string]any{
			"instance_id": instanceID, "method": res.Method, "url": res.URL, "status": res.Status, "data": res.Data,
		}), nil
	})
}
