// Package kuma exposes Uptime Kuma monitoring data: /metrics (Prometheus exposition) and the
// API-router HTTP surface authenticated with an API key or username/password, plus Socket.IO
// events authenticated with username/password or a JWT. Both credential kinds can be set on the
// same instance; each call uses whichever one the target surface accepts.
package kuma

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
	"gopkg.in/yaml.v3"

	"github.com/pcmehrdad/argo-mcp/internal/configstore"
	"github.com/pcmehrdad/argo-mcp/internal/mcputil"
	"github.com/pcmehrdad/argo-mcp/internal/proxy"
	"github.com/pcmehrdad/argo-mcp/internal/upstream"
)

type Credentials struct {
	ID, Label, BaseURL string
	Username, Password string
	APIKey, Token      string
	AllowWrite         bool
	Timeout            time.Duration
	TLSInsecure        bool
	Proxy              string
}

type Public struct {
	ID         string `json:"id"`
	Label      string `json:"label"`
	Configured bool   `json:"configured"`
	BaseURL    string `json:"baseUrl"`
	Auth       string `json:"auth"`
	AllowWrite bool   `json:"allowWrite"`
}

type fileDoc struct {
	ID          string `yaml:"id"`
	Enabled     *bool  `yaml:"enabled"`
	Label       string `yaml:"label"`
	BaseURL     string `yaml:"baseUrl"`
	Username    string `yaml:"username"`
	Password    string `yaml:"password"`
	APIKey      string `yaml:"apiKey"`
	Token       string `yaml:"token"`
	AllowWrite  *bool  `yaml:"allowWrite"`
	TimeoutMs   int    `yaml:"timeoutMs"`
	TLSInsecure *bool  `yaml:"tlsInsecure"`
	Proxy       string `yaml:"proxy"`
}

var cache *configstore.Cache[Credentials]

func Init(configRoot string) {
	cache = configstore.NewCache(filepath.Join(configRoot, "kuma"), 2*time.Second, loadAll)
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
			configstore.SkipWarn("kuma", path, err)
			continue
		}
		var doc fileDoc
		if err := yaml.Unmarshal(raw, &doc); err != nil {
			configstore.SkipWarn("kuma", path, fmt.Errorf("yaml: %w", err))
			continue
		}
		if doc.ID == "" {
			configstore.SkipWarn("kuma", path, fmt.Errorf("id is required"))
			continue
		}
		if prev, ok := seen[doc.ID]; ok {
			configstore.DuplicateIDWarn("kuma", doc.ID, prev, path)
			continue
		}
		if doc.Enabled != nil && !*doc.Enabled {
			continue
		}
		proxyURL, perr := proxy.Normalize(doc.Proxy)
		if perr != nil {
			configstore.SkipWarn("kuma", path, perr)
			continue
		}
		c := Credentials{
			ID: doc.ID, BaseURL: strings.TrimSpace(doc.BaseURL),
			Username: strings.TrimSpace(doc.Username), Password: doc.Password,
			APIKey: strings.TrimSpace(doc.APIKey),
			Token:  strings.TrimSpace(doc.Token),
			Proxy:  proxyURL}
		if doc.AllowWrite != nil {
			c.AllowWrite = *doc.AllowWrite
		}
		if c.BaseURL == "" {
			configstore.SkipWarn("kuma", path, fmt.Errorf("baseUrl is required"))
			continue
		}
		if _, err := url.Parse(c.BaseURL); err != nil {
			configstore.SkipWarn("kuma", path, fmt.Errorf("baseUrl: %w", err))
			continue
		}
		c.BaseURL = strings.TrimRight(c.BaseURL, "/")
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
		c.Proxy = proxyURL
		seen[doc.ID] = path
		out = append(out, c)
	}
	return out, nil
}

func (c Credentials) authLabel() string {
	var parts []string
	if c.APIKey != "" {
		parts = append(parts, "apikey")
	}
	if c.Token != "" {
		parts = append(parts, "jwt")
	}
	if c.Username != "" && c.Password != "" {
		parts = append(parts, "password")
	}
	if len(parts) == 0 {
		return "none"
	}
	return strings.Join(parts, "+")
}

func ListPublic() ([]Public, error) {
	all, err := cache.All()
	if err != nil {
		return nil, err
	}
	out := make([]Public, 0, len(all))
	for _, c := range all {
		out = append(out, Public{ID: c.ID, Label: c.Label, Configured: true, BaseURL: c.BaseURL, Auth: c.authLabel(), AllowWrite: c.AllowWrite})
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
	return Credentials{}, fmt.Errorf("Unknown kuma instance: %s. Add configs/mcp/kuma/%s.yaml", id, id)
}

// authHeaders lists the basic-auth values to try, in order. Kuma accepts only an API key (as the
// basic-auth password, username ignored) once any API key exists, and plain username:password
// basic auth otherwise — so the API key goes first and the password is the fallback.
func (c Credentials) authHeaders() []string {
	var out []string
	if c.APIKey != "" {
		out = append(out, "Basic "+base64.StdEncoding.EncodeToString([]byte(c.Username+":"+c.APIKey)))
	}
	if c.Username != "" && c.Password != "" {
		out = append(out, "Basic "+base64.StdEncoding.EncodeToString([]byte(c.Username+":"+c.Password)))
	}
	return out
}

func (c Credentials) headers() map[string]string {
	h := map[string]string{"Accept": "application/json"}
	if auths := c.authHeaders(); len(auths) > 0 {
		h["Authorization"] = auths[0]
	}
	return h
}

// get performs an HTTP GET, retrying with the next credential when Kuma answers 401/403.
func (c Credentials) get(ctx context.Context, path string, query map[string]any, accept string) (*upstream.Result, error) {
	auths := c.authHeaders()
	if len(auths) == 0 {
		auths = []string{""}
	}
	var lastErr error
	for _, auth := range auths {
		h := map[string]string{"Accept": accept}
		if auth != "" {
			h["Authorization"] = auth
		}
		res, err := upstream.Do(ctx, upstream.Request{
			Method: "GET", BaseURL: c.BaseURL, Path: path, Query: query, Headers: h,
			Timeout: c.Timeout, TLSInsecure: c.TLSInsecure, Proxy: c.Proxy})
		if err == nil {
			return res, nil
		}
		lastErr = err
		var he *upstream.HTTPError
		if !errors.As(err, &he) || (he.Status != 401 && he.Status != 403) {
			return nil, err
		}
	}
	return nil, lastErr
}

// fetchMetrics pulls /metrics as Prometheus exposition text.
func fetchMetrics(ctx context.Context, c Credentials) (string, error) {
	res, err := c.get(ctx, "/metrics", nil, "application/json")
	if err != nil {
		return "", err
	}
	text, _ := res.Data.(string)
	return text, nil
}

// collectStatus returns the monitor table. source is auto | metrics | socket; auto prefers
// Socket.IO when username/password (or token) is set, because Kuma's /metrics keeps stale series
// for edited monitors (old URL labels with their last status) and omits paused monitors.
func collectStatus(ctx context.Context, c Credentials, source string) ([]map[string]any, string, string, error) {
	hasHTTPAuth := len(c.authHeaders()) > 0
	switch source {
	case "metrics":
		text, err := fetchMetrics(ctx, c)
		if err != nil {
			return nil, "", "", err
		}
		m, v := summarize(parseMetrics(text))
		return m, v, "metrics", nil
	case "socket":
		m, v, err := socketStatus(ctx, c)
		return m, v, "socket", err
	}

	var socketErr error
	if c.hasSocketAuth() {
		m, v, err := socketStatus(ctx, c)
		if err == nil {
			return m, v, "socket", nil
		}
		socketErr = err
	}
	if hasHTTPAuth {
		text, err := fetchMetrics(ctx, c)
		if err == nil {
			m, v := summarize(parseMetrics(text))
			return m, v, "metrics", nil
		}
		if socketErr != nil {
			return nil, "", "", fmt.Errorf("socket: %v; metrics: %w", socketErr, err)
		}
		return nil, "", "", err
	}
	if socketErr != nil {
		return nil, "", "", socketErr
	}
	return nil, "", "", fmt.Errorf("instance has no credentials: set apiKey and/or username+password (or token)")
}

func roundTo(v float64, digits int) float64 {
	p := 1.0
	for i := 0; i < digits; i++ {
		p *= 10
	}
	return float64(int64(v*p+0.5)) / p
}

func Register(s *server.MCPServer) {
	s.AddTool(mcp.NewTool("kuma_status",
		mcp.WithDescription("Summarize Uptime Kuma: overall counts, down/pending/paused monitors, and optionally the full monitor table. Source auto (default) uses Socket.IO when username+password or token is set (live heartbeats, includes paused monitors) and falls back to /metrics (apiKey, then username+password). /metrics can report stale status for edited monitors; such records carry stale_series. Read-only."),
		mcp.WithString("instance_id", mcp.Required(), mcp.Description("kuma id from list_instances(module=\"kuma\")")),
		mcp.WithString("status", mcp.Description("Filter: up | down | pending | maintenance | paused | all (default all)")),
		mcp.WithString("source", mcp.Description("auto | metrics | socket (default auto)")),
		mcp.WithBoolean("include_monitors", mcp.Description("Include the per-monitor array (default true)")),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args := req.GetArguments()
		id := mcputil.ArgString(args, "instance_id")
		source := strings.ToLower(strings.TrimSpace(mcputil.ArgString(args, "source")))
		auditArgs := map[string]any{"instance_id": id, "source": source}
		switch source {
		case "", "auto", "metrics", "socket":
		default:
			return mcputil.TextErr("kuma_status", auditArgs, fmt.Errorf("source must be auto, metrics or socket, got %q", source)), nil
		}
		c, err := resolve(id)
		if err != nil {
			return mcputil.TextErr("kuma_status", auditArgs, err), nil
		}
		monitors, appVersion, usedSource, err := collectStatus(ctx, c, source)
		if err != nil {
			return mcputil.TextErr("kuma_status", auditArgs, err), nil
		}
		filter := strings.ToLower(strings.TrimSpace(mcputil.ArgString(args, "status")))
		include := mcputil.ArgBool(args, "include_monitors", true)

		counts := map[string]int{"up": 0, "down": 0, "pending": 0, "maintenance": 0, "paused": 0, "unknown": 0}
		selected := make([]map[string]any, 0, len(monitors))
		downNames := make([]string, 0, 8)
		for _, m := range monitors {
			st, _ := m["status"].(string)
			if st == "" {
				st = "unknown"
			}
			counts[st]++
			if st == "down" {
				if n, ok := m["name"].(string); ok {
					downNames = append(downNames, n)
				}
			}
			if filter == "" || filter == "all" || filter == st {
				selected = append(selected, m)
			}
		}
		sort.Strings(downNames)
		out := map[string]any{
			"instance_id": id,
			"base_url":    c.BaseURL,
			"source":      usedSource,
			"total":       len(monitors),
			"counts":      counts,
			"down":        downNames,
		}
		if appVersion != "" {
			out["kuma_version"] = appVersion
		}
		if filter != "" && filter != "all" {
			out["filter"] = filter
		}
		if include {
			out["monitors"] = selected
		}
		return mcputil.TextOK("kuma_status", auditArgs, out), nil
	})

	s.AddTool(mcp.NewTool("kuma_api",
		mcp.WithDescription("GET a read-only Uptime Kuma API path on the instance, e.g. /api/badge/5/uptime/24, /api/badge/5/cert-exp, /api/entry-page, /api/info. Only GET is allowed; Kuma 2.x has no REST CRUD for monitors, so monitor create/edit stays in the Kuma UI."),
		mcp.WithString("instance_id", mcp.Required(), mcp.Description("kuma id from list_instances(module=\"kuma\")")),
		mcp.WithString("path", mcp.Required(), mcp.Description("API path beginning with /api/, e.g. /api/badge/5/status")),
		mcp.WithObject("query", mcp.Description("Optional query string parameters")),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args := req.GetArguments()
		id := mcputil.ArgString(args, "instance_id")
		path := strings.TrimSpace(mcputil.ArgString(args, "path"))
		auditArgs := map[string]any{"instance_id": id, "path": path}
		if path == "" {
			return mcputil.TextErr("kuma_api", auditArgs, fmt.Errorf("path is required")), nil
		}
		if !strings.HasPrefix(path, "/") {
			path = "/" + path
		}
		if !strings.HasPrefix(path, "/api/") && path != "/metrics" {
			return mcputil.TextErr("kuma_api", auditArgs, fmt.Errorf("only /api/… (or /metrics) paths are allowed, got %q", path)), nil
		}
		c, err := resolve(id)
		if err != nil {
			return mcputil.TextErr("kuma_api", auditArgs, err), nil
		}
		if strings.HasPrefix(path, "/api/") {
			// Plain REST calls answer JSON; badge endpoints answer SVG.
			res, err := c.get(ctx, path, mcputil.ArgMap(args, "query"), "*/*")
			if err != nil {
				return mcputil.TextErr("kuma_api", auditArgs, err), nil
			}
			body := res.Data
			if text, ok := res.Data.(string); ok && strings.HasPrefix(strings.TrimSpace(text), "<svg") {
				body = map[string]any{"content_type": "svg", "length": len(text), "body": truncate(text, 2000)}
			}
			return mcputil.TextOK("kuma_api", auditArgs, map[string]any{
				"instance_id": id, "path": path, "status": res.Status, "data": body,
			}), nil
		}
		text, err := fetchMetrics(ctx, c)
		if err != nil {
			return mcputil.TextErr("kuma_api", auditArgs, err), nil
		}
		monitors, appVersion := summarize(parseMetrics(text))
		return mcputil.TextOK("kuma_api", auditArgs, map[string]any{
			"instance_id": id, "path": "/metrics", "kuma_version": appVersion,
			"monitors": len(monitors), "data": monitors,
		}), nil
	})

	s.AddTool(mcp.NewTool("kuma_socket",
		mcp.WithDescription("Call an Uptime Kuma Socket.IO event (requires username+password or JWT token in instance YAML; an apiKey alone only covers /metrics and /api). Read-only events (getMonitorList, getMonitor, getMaintenanceList, getNotificationList, getTagList, getStatusPage, …) always work; getMonitorList/getMaintenanceList also return the pushed monitorList/maintenanceList payload. Mutating events (pauseMonitor, resumeMonitor, add, editMonitor, deleteMonitor, …) require allowWrite: true."),
		mcp.WithString("instance_id", mcp.Required(), mcp.Description("kuma id from list_instances(module=\"kuma\")")),
		mcp.WithString("event", mcp.Required(), mcp.Description("Socket.IO event name, e.g. getMonitor, pauseMonitor, resumeMonitor")),
		mcp.WithArray("args", mcp.Description("Positional event arguments, e.g. [52] for pauseMonitor")),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args := req.GetArguments()
		id := mcputil.ArgString(args, "instance_id")
		event := strings.TrimSpace(mcputil.ArgString(args, "event"))
		evArgs, err := mcputil.ArgAnySlice(args, "args")
		auditArgs := map[string]any{"instance_id": id, "event": event, "args": evArgs}
		if err != nil {
			return mcputil.TextErr("kuma_socket", auditArgs, err), nil
		}
		if event == "" {
			return mcputil.TextErr("kuma_socket", auditArgs, fmt.Errorf("event is required")), nil
		}
		c, err := resolve(id)
		if err != nil {
			return mcputil.TextErr("kuma_socket", auditArgs, err), nil
		}
		if !isReadOnlyEvent(event) && !c.AllowWrite {
			return mcputil.TextErr("kuma_socket", auditArgs, fmt.Errorf("mutating event %q refused: instance is read-only (set allowWrite: true in the instance YAML)", event)), nil
		}
		res, err := socketCall(ctx, c, event, evArgs)
		if err != nil {
			return mcputil.TextErr("kuma_socket", auditArgs, err), nil
		}
		return mcputil.TextOK("kuma_socket", auditArgs, map[string]any{
			"instance_id": id, "event": event, "data": res,
		}), nil
	})
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "… (" + strconv.Itoa(len(s)) + " bytes)"
}
