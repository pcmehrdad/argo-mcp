// Package rabbitmq talks to the RabbitMQ Management HTTP API (/api) on the
// management port (default 15672). Auth is HTTP Basic, or a Bearer apiToken.
// GET is always allowed. Mutating methods need allowWrite: true.
// AMQP publish/consume is out of scope for this module.
package rabbitmq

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
	ID, Label, BaseURL string
	Username, Password string
	APIToken           string
	AllowWrite         bool
	Timeout            time.Duration
	TLSInsecure        bool
	fingerprint        string
	Proxy              string
}

type Public struct {
	ID         string `json:"id"`
	Label      string `json:"label"`
	Configured bool   `json:"configured"`
	BaseURL    string `json:"baseUrl"`
	Username   string `json:"username,omitempty"`
	AllowWrite bool   `json:"allowWrite"`
}

type fileDoc struct {
	ID          string `yaml:"id"`
	Enabled     *bool  `yaml:"enabled"`
	Label       string `yaml:"label"`
	BaseURL     string `yaml:"baseUrl"`
	Username    string `yaml:"username"`
	Password    string `yaml:"password"`
	APIToken    string `yaml:"apiToken"`
	AllowWrite  *bool  `yaml:"allowWrite"`
	TimeoutMs   int    `yaml:"timeoutMs"`
	TLSInsecure *bool  `yaml:"tlsInsecure"`
	Proxy       string `yaml:"proxy"`
}

var cache *configstore.Cache[Credentials]

func Init(configRoot string) {
	cache = configstore.NewCache(filepath.Join(configRoot, "rabbitmq"), 2*time.Second, loadAll)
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
			configstore.SkipWarn("rabbitmq", path, err)
			continue
		}
		var doc fileDoc
		if err := yaml.Unmarshal(raw, &doc); err != nil {
			configstore.SkipWarn("rabbitmq", path, fmt.Errorf("yaml: %w", err))
			continue
		}
		if doc.ID == "" {
			configstore.SkipWarn("rabbitmq", path, fmt.Errorf("id is required"))
			continue
		}
		if prev, ok := seen[doc.ID]; ok {
			configstore.DuplicateIDWarn("rabbitmq", doc.ID, prev, path)
			continue
		}
		if doc.Enabled != nil && !*doc.Enabled {
			continue
		}
		proxyURL, perr := proxy.Normalize(doc.Proxy)
		if perr != nil {
			configstore.SkipWarn("rabbitmq", path, perr)
			continue
		}
		base, err := normalizeBaseURL(doc.BaseURL)
		if err != nil {
			configstore.SkipWarn("rabbitmq", path, err)
			continue
		}
		user := strings.TrimSpace(doc.Username)
		pass := strings.TrimSpace(doc.Password)
		token := strings.TrimSpace(doc.APIToken)
		if token == "" && (user == "" || pass == "") {
			configstore.SkipWarn("rabbitmq", path, fmt.Errorf("username+password or apiToken is required"))
			continue
		}
		c := Credentials{ID: doc.ID, BaseURL: base, Username: user, Password: pass, APIToken: token, Proxy: proxyURL}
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
			c.Timeout = 15 * time.Second
		}
		if doc.TLSInsecure != nil {
			c.TLSInsecure = *doc.TLSInsecure
		}
		c.fingerprint = strings.Join([]string{c.BaseURL, c.Username, c.Password, c.APIToken, fmt.Sprint(c.AllowWrite), c.Timeout.String(), fmt.Sprint(c.TLSInsecure), c.Proxy}, "|")
		seen[doc.ID] = path
		out = append(out, c)
	}
	return out, nil
}

func normalizeBaseURL(raw string) (string, error) {
	raw = strings.TrimRight(strings.TrimSpace(raw), "/")
	if raw == "" {
		return "", fmt.Errorf("baseUrl is required")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", fmt.Errorf("baseUrl must be an absolute URL")
	}
	if strings.HasSuffix(raw, "/api") {
		raw = strings.TrimSuffix(raw, "/api")
	}
	return raw, nil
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
			Username: c.Username, AllowWrite: c.AllowWrite,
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
	return Credentials{}, nil, fmt.Errorf("Unknown rabbitmq instance: %s. Add configs/mcp/rabbitmq/%s.yaml", id, id)
}

func cleanPath(p string) (string, error) {
	p = strings.TrimSpace(p)
	p = strings.TrimPrefix(p, "/api/")
	p = strings.TrimPrefix(p, "/api")
	p = strings.TrimPrefix(p, "/")
	if p == "" {
		return "", fmt.Errorf("path is required (e.g. /overview or /queues)")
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
	return snippet(b)
}

func Register(s *server.MCPServer) {
	s.AddTool(mcp.NewTool("rabbitmq_api",
		mcp.WithDescription("Call the RabbitMQ Management HTTP API (/api). Path is relative to /api, e.g. /overview, /queues, /queues/%2F, /exchanges, /bindings, /vhosts, /connections, /channels, /nodes, /users. Encode the default vhost '/' as %2F. GET is always allowed. PUT/POST/PATCH/DELETE need allowWrite: true. This is management, not AMQP publish/consume."),
		mcp.WithString("instance_id", mcp.Required(), mcp.Description("rabbitmq id from list_instances(module=\"rabbitmq\")")),
		mcp.WithString("method", mcp.Description("HTTP method, default GET")),
		mcp.WithString("path", mcp.Required(), mcp.Description("API path relative to /api, e.g. /overview or /queues/%2F")),
		mcp.WithObject("query", mcp.Description("Query string parameters, e.g. {\"page\":1,\"page_size\":100,\"disable_stats\":true}")),
		mcp.WithObject("body", mcp.Description("JSON body for PUT/POST/PATCH")),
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
		case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		default:
			return mcputil.TextErr("rabbitmq_api", auditArgs, fmt.Errorf("unsupported method %q", method)), nil
		}
		c, cl, err := resolve(id)
		if err != nil {
			return mcputil.TextErr("rabbitmq_api", auditArgs, err), nil
		}
		if method != http.MethodGet && method != http.MethodHead && !c.AllowWrite {
			return mcputil.TextErr("rabbitmq_api", auditArgs, fmt.Errorf("%s refused: instance is read-only (set allowWrite: true in the instance YAML)", method)), nil
		}
		p, err := cleanPath(rawPath)
		if err != nil {
			return mcputil.TextErr("rabbitmq_api", auditArgs, err), nil
		}
		u := c.BaseURL + "/api/" + p
		if q := mcputil.ArgMap(args, "query"); len(q) > 0 {
			v := url.Values{}
			for k, val := range q {
				v.Set(k, fmt.Sprint(val))
			}
			u += "?" + v.Encode()
		}
		var body []byte
		if b := mcputil.ArgMap(args, "body"); b != nil && method != http.MethodGet && method != http.MethodHead {
			body, err = json.Marshal(b)
			if err != nil {
				return mcputil.TextErr("rabbitmq_api", auditArgs, err), nil
			}
		}
		res, err := cl.do(ctx, method, u, body)
		if err != nil {
			return mcputil.TextErr("rabbitmq_api", auditArgs, err), nil
		}
		if res.Status >= 400 {
			return mcputil.TextErr("rabbitmq_api", auditArgs, fmt.Errorf("HTTP %d: %s", res.Status, snippet(res.Body))), nil
		}
		return mcputil.TextOK("rabbitmq_api", auditArgs, map[string]any{
			"instance_id": id, "method": method, "path": "/api/" + p,
			"status": res.Status, "data": decodeBody(res.Body),
		}), nil
	})
}
