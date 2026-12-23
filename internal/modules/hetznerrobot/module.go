package hetznerrobot

import (
	"context"
	"encoding/base64"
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
	ID, Label, User, Password, BaseURL string
	Timeout                            time.Duration
}

type Public struct {
	ID         string `json:"id"`
	Label      string `json:"label"`
	Configured bool   `json:"configured"`
	User       string `json:"user"`
	BaseURL    string `json:"baseUrl"`
}

type fileDoc struct {
	ID        string `yaml:"id"`
	Enabled   *bool  `yaml:"enabled"`
	Label     string `yaml:"label"`
	User      string `yaml:"user"`
	Username  string `yaml:"username"`
	Password  string `yaml:"password"`
	BaseURL   string `yaml:"baseUrl"`
	TimeoutMs int    `yaml:"timeoutMs"`
}

var cache *configstore.Cache[Credentials]

func Init(configRoot string) {
	cache = configstore.NewCache(filepath.Join(configRoot, "hetzner-robot"), 2*time.Second, loadAll)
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
			configstore.SkipWarn("hetzner-robot", path, err)
			continue
		}
		var doc fileDoc
		if err := yaml.Unmarshal(raw, &doc); err != nil {
			configstore.SkipWarn("hetzner-robot", path, fmt.Errorf("yaml: %w", err))
			continue
		}
		if doc.ID == "" {
			configstore.SkipWarn("hetzner-robot", path, fmt.Errorf("id is required"))
			continue
		}
		if prev, ok := seen[doc.ID]; ok {
			configstore.DuplicateIDWarn("hetzner-robot", doc.ID, prev, path)
			continue
		}
		if doc.Enabled != nil && !*doc.Enabled {
			continue
		}
		user := strings.TrimSpace(doc.User)
		if user == "" {
			user = strings.TrimSpace(doc.Username)
		}
		if user == "" || doc.Password == "" {
			configstore.SkipWarn("hetzner-robot", path, fmt.Errorf("user and password are required"))
			continue
		}
		timeout := doc.TimeoutMs
		if timeout <= 0 {
			timeout = 30_000
		}
		base := strings.TrimRight(strings.TrimSpace(doc.BaseURL), "/")
		if base == "" {
			base = "https://robot-ws.your-server.de"
		}
		if !strings.HasPrefix(base, "https://") {
			configstore.SkipWarn("hetzner-robot", path, fmt.Errorf("baseUrl must be https://"))
			continue
		}
		label := strings.TrimSpace(doc.Label)
		if label == "" {
			label = doc.ID
		}
		seen[doc.ID] = path
		out = append(out, Credentials{
			ID: doc.ID, Label: label, User: user, Password: string(doc.Password),
			BaseURL: base, Timeout: time.Duration(timeout) * time.Millisecond,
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
		out = append(out, Public{ID: c.ID, Label: c.Label, Configured: true, User: c.User, BaseURL: c.BaseURL})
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
	return Credentials{}, fmt.Errorf("Unknown Hetzner Robot instance: %s. Add configs/mcp/hetzner-robot/%s.yaml", id, id)
}

func encodeRobotForm(body map[string]any) string {
	params := url.Values{}
	var appendForm func(key string, value any)
	appendForm = func(key string, value any) {
		if value == nil {
			return
		}
		switch v := value.(type) {
		case string, float64, bool, int, int64:
			params.Add(key, fmt.Sprint(v))
		case []any:
			for i, item := range v {
				if m, ok := item.(map[string]any); ok {
					appendForm(fmt.Sprintf("%s[%d]", key, i), m)
				} else {
					appendForm(key+"[]", item)
				}
			}
		case map[string]any:
			for child, childVal := range v {
				appendForm(fmt.Sprintf("%s[%s]", key, child), childVal)
			}
		default:
			params.Add(key, fmt.Sprint(v))
		}
	}
	for k, v := range body {
		appendForm(k, v)
	}
	return params.Encode()
}

func Register(s *server.MCPServer) {
	s.AddTool(mcp.NewTool("hetzner_robot_list_instances",
		mcp.WithDescription("List configured Hetzner Robot webservice users (ids/labels only). Passwords are never returned."),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		list, err := ListPublic()
		if err != nil {
			return mcputil.TextErr("hetzner_robot_list_instances", nil, err), nil
		}
		return mcputil.TextOK("hetzner_robot_list_instances", map[string]any{"count": len(list)}, map[string]any{"instances": list}), nil
	})

	s.AddTool(mcp.NewTool("hetzner_robot_api",
		mcp.WithDescription("Call Hetzner Robot WS as the configured user. Bodies are form-urlencoded. Do not retry HTTP 401."),
		mcp.WithString("instance_id", mcp.Required(), mcp.Description("Instance id from hetzner_robot_list_instances")),
		mcp.WithString("method", mcp.Required(), mcp.Description("HTTP method: GET, POST, PUT, DELETE, HEAD")),
		mcp.WithString("path", mcp.Required(), mcp.Description("API path")),
		mcp.WithObject("query", mcp.Description("Query filters")),
		mcp.WithAny("body", mcp.Description("Form body object or raw urlencoded string")),
		mcp.WithString("format", mcp.Description("json (default) or yaml")),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args := req.GetArguments()
		instanceID := mcputil.ArgString(args, "instance_id")
		method := strings.ToUpper(mcputil.ArgString(args, "method"))
		path := mcputil.ArgString(args, "path")
		format := strings.ToLower(mcputil.ArgString(args, "format"))
		auditArgs := map[string]any{"instance_id": instanceID, "method": method, "path": path}
		if method == "PATCH" {
			return mcputil.TextErr("hetzner_robot_api", auditArgs, fmt.Errorf("unsupported HTTP method: PATCH (use GET/POST/PUT/DELETE/HEAD)")), nil
		}
		creds, err := resolve(instanceID)
		if err != nil {
			return mcputil.TextErr("hetzner_robot_api", auditArgs, err), nil
		}
		accept := "application/json"
		if format == "yaml" {
			accept = "application/yaml, text/yaml, text/plain"
		}
		auth := "Basic " + base64.StdEncoding.EncodeToString([]byte(creds.User+":"+creds.Password))
		query := mcputil.ArgMap(args, "query")
		res, err := upstream.Do(ctx, upstream.Request{
			Method: method, BaseURL: creds.BaseURL, Path: path, Query: query,
			Timeout: creds.Timeout,
			Headers: map[string]string{"Authorization": auth, "Accept": accept},
			ExpandPath: func(p string) (string, error) {
				rel, err := upstream.DefaultExpandPath(p, creds.BaseURL)
				if err != nil {
					return "", err
				}
				if format == "yaml" && !strings.HasSuffix(rel, ".yaml") {
					// append before query if present
					if i := strings.Index(rel, "?"); i >= 0 {
						rel = rel[:i] + ".yaml" + rel[i:]
					} else {
						rel += ".yaml"
					}
				}
				return rel, nil
			},
			EncodeBody: func(body any) (string, []byte, error) {
				switch b := body.(type) {
				case string:
					return "application/x-www-form-urlencoded", []byte(b), nil
				case map[string]any:
					enc := encodeRobotForm(b)
					return "application/x-www-form-urlencoded", []byte(enc), nil
				default:
					return "", nil, fmt.Errorf("body must be an object or a raw application/x-www-form-urlencoded string")
				}
			},
			Body: args["body"],
		})
		if err != nil {
			if he, ok := err.(*upstream.HTTPError); ok && he.Status == 401 {
				err = fmt.Errorf("%s (auth failed — do not retry; 3 failures block this IP for 10 minutes)", he.Error())
			}
			return mcputil.TextErr("hetzner_robot_api", auditArgs, err), nil
		}
		auditArgs["status"] = res.Status
		return mcputil.TextOK("hetzner_robot_api", auditArgs, map[string]any{
			"instance_id": instanceID, "method": res.Method, "url": res.URL, "status": res.Status, "data": res.Data,
		}), nil
	})
}
