package vlogs

import (
	"bufio"
	"context"
	"encoding/base64"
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

const (
	defaultLimit     = 100
	defaultMaxLimit  = 1000
	maxResponseBytes = 8 << 20
)

type Credentials struct {
	ID, Label, BaseURL     string
	Headers                map[string]string
	AccountID, ProjectID   string
	DefaultLimit, MaxLimit int
	Timeout                time.Duration
	TLSInsecure            bool
}

type Public struct {
	ID         string `json:"id"`
	Label      string `json:"label"`
	Configured bool   `json:"configured"`
	BaseURL    string `json:"baseUrl"`
	AccountID  string `json:"accountId,omitempty"`
	ProjectID  string `json:"projectId,omitempty"`
	Auth       string `json:"auth"`
}

type fileDoc struct {
	ID           string            `yaml:"id"`
	Enabled      *bool             `yaml:"enabled"`
	Label        string            `yaml:"label"`
	BaseURL      string            `yaml:"baseUrl"`
	URL          string            `yaml:"url"`
	BearerToken  string            `yaml:"bearerToken"`
	Token        string            `yaml:"token"`
	User         string            `yaml:"user"`
	Username     string            `yaml:"username"`
	Password     string            `yaml:"password"`
	Headers      map[string]string `yaml:"headers"`
	AccountID    string            `yaml:"accountId"`
	ProjectID    string            `yaml:"projectId"`
	DefaultLimit int               `yaml:"defaultLimit"`
	MaxLimit     int               `yaml:"maxLimit"`
	TimeoutMs    int               `yaml:"timeoutMs"`
	TLSInsecure  *bool             `yaml:"tlsInsecure"`
}

var cache *configstore.Cache[Credentials]

func Init(configRoot string) {
	cache = configstore.NewCache(filepath.Join(configRoot, "vlogs"), 2*time.Second, loadAll)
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
			configstore.SkipWarn("vlogs", path, err)
			continue
		}
		var doc fileDoc
		if err := yaml.Unmarshal(raw, &doc); err != nil {
			configstore.SkipWarn("vlogs", path, fmt.Errorf("yaml: %w", err))
			continue
		}
		if doc.ID == "" {
			configstore.SkipWarn("vlogs", path, fmt.Errorf("id is required"))
			continue
		}
		if prev, ok := seen[doc.ID]; ok {
			configstore.DuplicateIDWarn("vlogs", doc.ID, prev, path)
			continue
		}
		if doc.Enabled != nil && !*doc.Enabled {
			continue
		}
		base, err := normalizeBase(firstNonEmpty(doc.BaseURL, doc.URL))
		if err != nil {
			configstore.SkipWarn("vlogs", path, err)
			continue
		}
		headers := map[string]string{}
		for k, v := range doc.Headers {
			headers[k] = v
		}
		user := firstNonEmpty(doc.User, doc.Username)
		if tok := firstNonEmpty(doc.BearerToken, doc.Token); tok != "" {
			headers["Authorization"] = "Bearer " + tok
		} else if user != "" {
			headers["Authorization"] = "Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"+doc.Password))
		}
		timeout := doc.TimeoutMs
		if timeout <= 0 {
			timeout = 60_000
		}
		maxLimit := doc.MaxLimit
		if maxLimit <= 0 {
			maxLimit = defaultMaxLimit
		}
		defLimit := doc.DefaultLimit
		if defLimit <= 0 || defLimit > maxLimit {
			defLimit = min(defaultLimit, maxLimit)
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
			ID: doc.ID, Label: label, BaseURL: base, Headers: headers,
			AccountID: strings.TrimSpace(doc.AccountID), ProjectID: strings.TrimSpace(doc.ProjectID),
			DefaultLimit: defLimit, MaxLimit: maxLimit,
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

// normalizeBase accepts the VictoriaLogs origin (optionally with a vmauth path prefix)
// and strips a trailing /select/logsql if the user pasted a full endpoint.
func normalizeBase(raw string) (string, error) {
	base := strings.TrimRight(strings.TrimSpace(raw), "/")
	if base == "" {
		return "", fmt.Errorf("baseUrl is required (e.g. https://vlogs.example.com)")
	}
	if !strings.HasPrefix(base, "http://") && !strings.HasPrefix(base, "https://") {
		return "", fmt.Errorf("baseUrl must be http(s)")
	}
	base = strings.TrimSuffix(base, "/select/logsql")
	base = strings.TrimSuffix(base, "/select")
	return base, nil
}

func authKind(c Credentials) string {
	a := c.Headers["Authorization"]
	switch {
	case strings.HasPrefix(a, "Bearer "):
		return "bearer"
	case strings.HasPrefix(a, "Basic "):
		return "basic"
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
		out = append(out, Public{
			ID: c.ID, Label: c.Label, Configured: true, BaseURL: c.BaseURL,
			AccountID: c.AccountID, ProjectID: c.ProjectID, Auth: authKind(c),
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
	return Credentials{}, fmt.Errorf("Unknown VictoriaLogs instance: %s. Add configs/mcp/vlogs/%s.yaml", id, id)
}

func requestHeaders(c Credentials, args map[string]any) map[string]string {
	h := make(map[string]string, len(c.Headers)+2)
	for k, v := range c.Headers {
		h[k] = v
	}
	if acc := firstNonEmpty(mcputil.ArgString(args, "account_id"), c.AccountID); acc != "" {
		h["AccountID"] = acc
	}
	if proj := firstNonEmpty(mcputil.ArgString(args, "project_id"), c.ProjectID); proj != "" {
		h["ProjectID"] = proj
	}
	return h
}

func encodeForm(body any) (string, []byte, error) {
	form := url.Values{}
	switch b := body.(type) {
	case map[string]any:
		for k, v := range b {
			if v == nil {
				continue
			}
			switch vv := v.(type) {
			case []any:
				for _, item := range vv {
					form.Add(k, fmt.Sprint(item))
				}
			default:
				form.Set(k, fmt.Sprint(vv))
			}
		}
	case string:
		return "application/x-www-form-urlencoded", []byte(b), nil
	default:
		return "", nil, fmt.Errorf("body must be an object of form fields or a urlencoded string")
	}
	return "application/x-www-form-urlencoded", []byte(form.Encode()), nil
}

// parseJSONLines turns a VictoriaLogs JSON-lines body into rows.
func parseJSONLines(data any) ([]any, error) {
	switch v := data.(type) {
	case nil:
		return []any{}, nil
	case []any:
		return v, nil
	case map[string]any:
		return []any{v}, nil
	case string:
		rows := []any{}
		sc := bufio.NewScanner(strings.NewReader(v))
		sc.Buffer(make([]byte, 0, 64*1024), maxResponseBytes)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line == "" {
				continue
			}
			var row any
			if err := json.Unmarshal([]byte(line), &row); err != nil {
				return nil, fmt.Errorf("unexpected non-JSON line: %.200s", line)
			}
			rows = append(rows, row)
		}
		return rows, sc.Err()
	default:
		return nil, fmt.Errorf("unexpected response type %T", data)
	}
}

func Register(s *server.MCPServer) {
	s.AddTool(mcp.NewTool("vlogs_list_instances",
		mcp.WithDescription("List configured VictoriaLogs instances (ids/labels only). Credentials are never returned."),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		list, err := ListPublic()
		if err != nil {
			return mcputil.TextErr("vlogs_list_instances", nil, err), nil
		}
		return mcputil.TextOK("vlogs_list_instances", map[string]any{"count": len(list)}, map[string]any{"instances": list}), nil
	})

	s.AddTool(mcp.NewTool("vlogs_query",
		mcp.WithDescription("Run a LogsQL query (/select/logsql/query) and return matching log rows. Always scope with a time filter (e.g. `_time:15m error`) or start/end. Rows are capped by limit (default 100, instance max 1000)."),
		mcp.WithString("instance_id", mcp.Required(), mcp.Description("Instance id from vlogs_list_instances")),
		mcp.WithString("query", mcp.Required(), mcp.Description("LogsQL query, e.g. `_time:1h {app=\"api\"} error | fields _time, _msg`")),
		mcp.WithNumber("limit", mcp.Description("Max rows (newest first unless sort_direction=asc)")),
		mcp.WithNumber("offset", mcp.Description("Skip N rows (requires limit)")),
		mcp.WithString("start", mcp.Description("Range start: RFC3339, unix ts, or relative like 1h")),
		mcp.WithString("end", mcp.Description("Range end: RFC3339, unix ts, or now")),
		mcp.WithString("sort_direction", mcp.Description("desc (default) or asc")),
		mcp.WithString("timeout", mcp.Description("Server-side query timeout, e.g. 10s")),
		mcp.WithString("account_id", mcp.Description("Tenant AccountID override")),
		mcp.WithString("project_id", mcp.Description("Tenant ProjectID override")),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args := req.GetArguments()
		instanceID := mcputil.ArgString(args, "instance_id")
		query := mcputil.ArgString(args, "query")
		auditArgs := map[string]any{"instance_id": instanceID, "query": query}
		creds, err := resolve(instanceID)
		if err != nil {
			return mcputil.TextErr("vlogs_query", auditArgs, err), nil
		}
		if strings.TrimSpace(query) == "" {
			return mcputil.TextErr("vlogs_query", auditArgs, fmt.Errorf("query is required")), nil
		}
		limit := mcputil.ArgInt(args, "limit", creds.DefaultLimit)
		if limit <= 0 {
			limit = creds.DefaultLimit
		}
		if limit > creds.MaxLimit {
			limit = creds.MaxLimit
		}
		form := map[string]any{"query": query, "limit": limit}
		if off := mcputil.ArgInt(args, "offset", 0); off > 0 {
			form["offset"] = off
		}
		for _, k := range []string{"start", "end", "sort_direction", "timeout"} {
			if v := mcputil.ArgString(args, k); v != "" {
				form[k] = v
			}
		}
		auditArgs["limit"] = limit
		res, err := upstream.Do(ctx, upstream.Request{
			Method: "POST", BaseURL: creds.BaseURL, Path: "/select/logsql/query", Body: form,
			EncodeBody: encodeForm, Headers: requestHeaders(creds, args),
			Timeout: creds.Timeout, TLSInsecure: creds.TLSInsecure, MaxBodyBytes: maxResponseBytes,
		})
		if err != nil {
			return mcputil.TextErr("vlogs_query", auditArgs, err), nil
		}
		rows, err := parseJSONLines(res.Data)
		if err != nil {
			return mcputil.TextErr("vlogs_query", auditArgs, err), nil
		}
		auditArgs["count"] = len(rows)
		return mcputil.TextOK("vlogs_query", auditArgs, map[string]any{
			"instance_id": instanceID, "query": query, "limit": limit,
			"count": len(rows), "truncated": len(rows) >= limit, "rows": rows,
		}), nil
	})

	s.AddTool(mcp.NewTool("vlogs_api",
		mcp.WithDescription("Call any VictoriaLogs HTTP endpoint (e.g. /select/logsql/hits, /select/logsql/facets, /select/logsql/stats_query, /select/logsql/stats_query_range, /select/logsql/field_names, /select/logsql/field_values, /select/logsql/streams, /select/logsql/stream_field_names). POST bodies are form-encoded. JSON-lines responses are returned as rows. /select/logsql/tail (streaming) is refused."),
		mcp.WithString("instance_id", mcp.Required(), mcp.Description("Instance id from vlogs_list_instances")),
		mcp.WithString("method", mcp.Required(), mcp.Description("GET or POST")),
		mcp.WithString("path", mcp.Required(), mcp.Description("Path relative to baseUrl, e.g. /select/logsql/hits")),
		mcp.WithObject("query", mcp.Description("Query params (query, start, end, step, field, limit, …)")),
		mcp.WithAny("body", mcp.Description("Form fields object or urlencoded string for POST")),
		mcp.WithString("account_id", mcp.Description("Tenant AccountID override")),
		mcp.WithString("project_id", mcp.Description("Tenant ProjectID override")),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args := req.GetArguments()
		instanceID := mcputil.ArgString(args, "instance_id")
		method := mcputil.ArgString(args, "method")
		path := mcputil.ArgString(args, "path")
		auditArgs := map[string]any{"instance_id": instanceID, "method": method, "path": path}
		creds, err := resolve(instanceID)
		if err != nil {
			return mcputil.TextErr("vlogs_api", auditArgs, err), nil
		}
		if strings.Contains(strings.ToLower(path), "/select/logsql/tail") {
			return mcputil.TextErr("vlogs_api", auditArgs, fmt.Errorf("live tail is streaming and not supported; use vlogs_query with a recent _time filter")), nil
		}
		res, err := upstream.Do(ctx, upstream.Request{
			Method: method, BaseURL: creds.BaseURL, Path: path, Query: mcputil.ArgMap(args, "query"),
			Body: args["body"], EncodeBody: encodeForm, Headers: requestHeaders(creds, args),
			Timeout: creds.Timeout, TLSInsecure: creds.TLSInsecure, MaxBodyBytes: maxResponseBytes,
		})
		if err != nil {
			return mcputil.TextErr("vlogs_api", auditArgs, err), nil
		}
		data := res.Data
		if s, ok := data.(string); ok && strings.HasPrefix(strings.TrimSpace(s), "{") {
			if rows, perr := parseJSONLines(s); perr == nil {
				data = map[string]any{"count": len(rows), "rows": rows}
			}
		}
		auditArgs["status"] = res.Status
		return mcputil.TextOK("vlogs_api", auditArgs, map[string]any{
			"instance_id": instanceID, "method": res.Method, "url": res.URL, "status": res.Status, "data": data,
		}), nil
	})
}
