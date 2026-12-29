// Package minio talks to the MinIO Console API (/api/v1) on the console port
// (default 9001). Login is access key + secret key; the console returns a
// session cookie. GET is always allowed. Mutating methods need allowWrite: true.
// Object bytes stay on the s3 module; this module is the panel: buckets metadata,
// users, policies, groups, service accounts, and admin info.
package minio

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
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
	"github.com/pcmehrdad/argo-mcp/internal/proxy"
)

type Credentials struct {
	ID, Label, BaseURL   string
	AccessKey, SecretKey string
	AllowWrite           bool
	Timeout              time.Duration
	TLSInsecure          bool
	fingerprint          string
	Proxy                string
}

type Public struct {
	ID         string `json:"id"`
	Label      string `json:"label"`
	Configured bool   `json:"configured"`
	BaseURL    string `json:"baseUrl"`
	AccessKey  string `json:"accessKey"`
	AllowWrite bool   `json:"allowWrite"`
}

type fileDoc struct {
	ID          string `yaml:"id"`
	Enabled     *bool  `yaml:"enabled"`
	Label       string `yaml:"label"`
	BaseURL     string `yaml:"baseUrl"`
	AccessKey   string `yaml:"accessKey"`
	Username    string `yaml:"username"`
	SecretKey   string `yaml:"secretKey"`
	Password    string `yaml:"password"`
	AllowWrite  *bool  `yaml:"allowWrite"`
	TimeoutMs   int    `yaml:"timeoutMs"`
	TLSInsecure *bool  `yaml:"tlsInsecure"`
	Proxy       string `yaml:"proxy"`
}

var cache *configstore.Cache[Credentials]

func Init(configRoot string) {
	cache = configstore.NewCache(filepath.Join(configRoot, "minio"), 2*time.Second, loadAll)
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
			configstore.SkipWarn("minio", path, err)
			continue
		}
		var doc fileDoc
		if err := yaml.Unmarshal(raw, &doc); err != nil {
			configstore.SkipWarn("minio", path, fmt.Errorf("yaml: %w", err))
			continue
		}
		if doc.ID == "" {
			configstore.SkipWarn("minio", path, fmt.Errorf("id is required"))
			continue
		}
		if prev, ok := seen[doc.ID]; ok {
			configstore.DuplicateIDWarn("minio", doc.ID, prev, path)
			continue
		}
		if doc.Enabled != nil && !*doc.Enabled {
			continue
		}
		proxyURL, perr := proxy.Normalize(doc.Proxy)
		if perr != nil {
			configstore.SkipWarn("minio", path, perr)
			continue
		}
		c := Credentials{
			ID: doc.ID, BaseURL: strings.TrimRight(strings.TrimSpace(doc.BaseURL), "/"),
			AccessKey: first(doc.AccessKey, doc.Username),
			SecretKey: first(doc.SecretKey, doc.Password),
			Proxy:     proxyURL}
		if c.BaseURL == "" || c.AccessKey == "" || c.SecretKey == "" {
			configstore.SkipWarn("minio", path, fmt.Errorf("baseUrl, accessKey and secretKey are required"))
			continue
		}
		if _, err := url.Parse(c.BaseURL); err != nil {
			configstore.SkipWarn("minio", path, fmt.Errorf("baseUrl: %w", err))
			continue
		}
		if doc.AllowWrite != nil {
			c.AllowWrite = *doc.AllowWrite
		}
		if doc.Label != "" {
			c.Label = strings.TrimSpace(doc.Label)
		} else {
			c.Label = doc.ID
		}
		c.Timeout = time.Duration(doc.TimeoutMs) * time.Millisecond
		if c.Timeout <= 0 {
			c.Timeout = 30 * time.Second
		}
		if doc.TLSInsecure != nil {
			c.TLSInsecure = *doc.TLSInsecure
		}
		c.fingerprint = strings.Join([]string{c.BaseURL, c.AccessKey, c.SecretKey, fmt.Sprint(c.AllowWrite), c.Timeout.String(), fmt.Sprint(c.TLSInsecure), c.Proxy}, "|")
		seen[doc.ID] = path
		out = append(out, c)
	}
	return out, nil
}

func first(vals ...string) string {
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
			ID: c.ID, Label: c.Label, Configured: true, BaseURL: c.BaseURL,
			AccessKey: c.AccessKey, AllowWrite: c.AllowWrite,
		})
	}
	return out, nil
}

func resolve(id string) (Credentials, *client, error) {
	all, err := cache.All()
	if err != nil {
		return Credentials{}, nil, err
	}
	for _, c := range all {
		if c.ID == id {
			cl, err := clientFor(c)
			if err != nil {
				return Credentials{}, nil, err
			}
			return c, cl, nil
		}
	}
	return Credentials{}, nil, fmt.Errorf("Unknown minio instance: %s. Add configs/mcp/minio/%s.yaml", id, id)
}

func cleanPath(p string) (string, error) {
	p = strings.TrimSpace(p)
	p = strings.TrimPrefix(p, "/api/v1/")
	p = strings.TrimPrefix(p, "/api/v1")
	p = strings.TrimPrefix(p, "/")
	if p == "" {
		return "", fmt.Errorf("path is required (e.g. /buckets or /session)")
	}
	if strings.Contains(p, "..") || strings.ContainsAny(p, "?#") {
		return "", fmt.Errorf("path must be a plain route; put query params in query")
	}
	return p, nil
}

func decodeBody(b []byte) any {
	if len(b) == 0 {
		return nil
	}
	var v any
	if json.Unmarshal(b, &v) == nil {
		return v
	}
	s := string(b)
	if len(s) > 2000 {
		return s[:2000]
	}
	return s
}

func Register(s *server.MCPServer) {
	s.AddTool(mcp.NewTool("minio_api",
		mcp.WithDescription("Call the MinIO Console API (/api/v1) after logging in with the instance access key and secret key. Path is relative to /api/v1, e.g. /session, /buckets, /users, /policies, /groups, /service-accounts, /admin/info. GET is always allowed. POST/PUT/PATCH/DELETE need allowWrite: true. Object upload and download belong to the s3 module."),
		mcp.WithString("instance_id", mcp.Required(), mcp.Description("minio id from list_instances(module=\"minio\")")),
		mcp.WithString("method", mcp.Description("HTTP method, default GET")),
		mcp.WithString("path", mcp.Required(), mcp.Description("Console API path, e.g. /buckets or /api/v1/users")),
		mcp.WithObject("query", mcp.Description("Query string parameters")),
		mcp.WithObject("body", mcp.Description("JSON body for POST/PUT/PATCH")),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args := req.GetArguments()
		id := mcputil.ArgString(args, "instance_id")
		method := strings.ToUpper(strings.TrimSpace(mcputil.ArgString(args, "method")))
		if method == "" {
			method = http.MethodGet
		}
		rawPath := mcputil.ArgString(args, "path")
		auditArgs := map[string]any{"instance_id": id, "method": method, "path": rawPath}
		switch method {
		case http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		default:
			return mcputil.TextErr("minio_api", auditArgs, fmt.Errorf("unsupported method %q", method)), nil
		}
		c, cl, err := resolve(id)
		if err != nil {
			return mcputil.TextErr("minio_api", auditArgs, err), nil
		}
		if method != http.MethodGet && method != http.MethodHead && !c.AllowWrite {
			return mcputil.TextErr("minio_api", auditArgs, fmt.Errorf("%s refused: instance is read-only (set allowWrite: true in the instance YAML)", method)), nil
		}
		p, err := cleanPath(rawPath)
		if err != nil {
			return mcputil.TextErr("minio_api", auditArgs, err), nil
		}
		u := c.BaseURL + "/api/v1/" + p
		if q := mcputil.ArgMap(args, "query"); len(q) > 0 {
			v := url.Values{}
			for k, val := range q {
				v.Set(k, fmt.Sprint(val))
			}
			u += "?" + v.Encode()
		}
		var body []byte
		if b := mcputil.ArgMap(args, "body"); b != nil {
			body, err = json.Marshal(b)
			if err != nil {
				return mcputil.TextErr("minio_api", auditArgs, err), nil
			}
		}
		res, err := cl.call(ctx, method, u, body)
		if err != nil {
			return mcputil.TextErr("minio_api", auditArgs, err), nil
		}
		return mcputil.TextOK("minio_api", auditArgs, map[string]any{
			"instance_id": id, "method": method, "path": "/api/v1/" + p,
			"status": res.Status, "data": decodeBody(res.Body),
		}), nil
	})
}
