package nama

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
	"gopkg.in/yaml.v3"

	"github.com/pcmehrdad/argo-mcp/internal/configstore"
	"github.com/pcmehrdad/argo-mcp/internal/mcputil"
	"github.com/pcmehrdad/argo-mcp/internal/upstream"
)

const (
	defaultBackup = "https://raw.githubusercontent.com/EternalC0der/30nama/main/watchlist.json"
	defaultUA     = "Mozilla/5.0 (Windows NT 10.0; Win64; x64; rv:84.0) Gecko/20100101 Firefox/84.0"
	defaultAppVer = "1.3.198"
)

type Credentials struct {
	ID, Label, APIKey, UserToken, BaseURL string
	PreferredProtocol                     string
	EndpointBackupURL                     string
	UserAgent, Platform, AppVersion       string
	Timeout                               time.Duration
	TLSInsecure                           bool
}

type Public struct {
	ID         string `json:"id"`
	Label      string `json:"label"`
	Configured bool   `json:"configured"`
	HasToken   bool   `json:"hasUserToken"`
	BaseURL    string `json:"baseUrl,omitempty"`
}

type fileDoc struct {
	ID                string `yaml:"id"`
	Enabled           *bool  `yaml:"enabled"`
	Label             string `yaml:"label"`
	APIKey            string `yaml:"apiKey"`
	APIKey2           string `yaml:"api_key"`
	Token             string `yaml:"token"`
	UserToken         string `yaml:"userToken"`
	UserToken2        string `yaml:"user_token"`
	Session           string `yaml:"session"`
	BaseURL           string `yaml:"baseUrl"`
	EndPointBase      string `yaml:"endPointBase"`
	PreferredProtocol string `yaml:"preferredProtocol"`
	EndpointBackupURL string `yaml:"endpointBackupUrl"`
	BackupEndpoint    string `yaml:"backupEndpoint"`
	UserAgent         string `yaml:"userAgent"`
	Platform          string `yaml:"platform"`
	AppVersion        string `yaml:"appVersion"`
	TimeoutMs         int    `yaml:"timeoutMs"`
	TLSInsecure       *bool  `yaml:"tlsInsecure"`
}

var (
	cache     *configstore.Cache[Credentials]
	baseCache sync.Map
)

func Init(configRoot string) {
	cache = configstore.NewCache(filepath.Join(configRoot, "30nama"), 2*time.Second, func(dir string) ([]Credentials, error) {
		baseCache.Range(func(k, _ any) bool {
			baseCache.Delete(k)
			return true
		})
		return loadAll(dir)
	})
}

func normalizeActionBase(raw string) (string, error) {
	u := strings.TrimRight(strings.TrimSpace(raw), "/")
	if !strings.HasPrefix(strings.ToLower(u), "http://") && !strings.HasPrefix(strings.ToLower(u), "https://") {
		return "", fmt.Errorf("baseUrl must include protocol: %s", raw)
	}
	if strings.HasSuffix(strings.ToLower(u), "/app") && !strings.Contains(strings.ToLower(u), "/api/v1/action") {
		u += "/api/v1/action"
	}
	return u + "/", nil
}

func actionBaseFromHost(hostPath, protocol string) string {
	host := strings.TrimSpace(hostPath)
	host = strings.TrimPrefix(strings.TrimPrefix(host, "https://"), "http://")
	host = strings.TrimRight(host, "/")
	return fmt.Sprintf("%s://%s/api/v1/action/", protocol, host)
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
			configstore.SkipWarn("30nama", path, err)
			continue
		}
		var doc fileDoc
		if err := yaml.Unmarshal(raw, &doc); err != nil {
			configstore.SkipWarn("30nama", path, fmt.Errorf("yaml: %w", err))
			continue
		}
		if doc.ID == "" {
			configstore.SkipWarn("30nama", path, fmt.Errorf("id is required"))
			continue
		}
		if prev, ok := seen[doc.ID]; ok {
			configstore.DuplicateIDWarn("30nama", doc.ID, prev, path)
			continue
		}
		if doc.Enabled != nil && !*doc.Enabled {
			continue
		}
		apiKey := strings.TrimSpace(doc.APIKey)
		if apiKey == "" {
			apiKey = strings.TrimSpace(doc.APIKey2)
		}
		if apiKey == "" {
			apiKey = strings.TrimSpace(doc.Token)
		}
		if apiKey == "" {
			configstore.SkipWarn("30nama", path, fmt.Errorf("apiKey is required"))
			continue
		}
		userToken := strings.TrimSpace(doc.UserToken)
		if userToken == "" {
			userToken = strings.TrimSpace(doc.UserToken2)
		}
		if userToken == "" {
			userToken = strings.TrimSpace(doc.Session)
		}
		proto := strings.ToLower(strings.TrimSpace(doc.PreferredProtocol))
		if proto != "http" {
			proto = "https"
		}
		backup := strings.TrimSpace(doc.EndpointBackupURL)
		if backup == "" {
			backup = strings.TrimSpace(doc.BackupEndpoint)
		}
		if backup == "" {
			backup = defaultBackup
		}
		base := ""
		if strings.TrimSpace(doc.BaseURL) != "" {
			base, err = normalizeActionBase(doc.BaseURL)
			if err != nil {
				configstore.SkipWarn("30nama", path, err)
				continue
			}
		} else if strings.TrimSpace(doc.EndPointBase) != "" {
			base = actionBaseFromHost(doc.EndPointBase, proto)
		}
		timeout := doc.TimeoutMs
		if timeout <= 0 {
			timeout = 30_000
		}
		tlsInsecure := false
		if doc.TLSInsecure != nil {
			tlsInsecure = *doc.TLSInsecure
		}
		ua := strings.TrimSpace(doc.UserAgent)
		if ua == "" {
			ua = defaultUA
		}
		platform := strings.TrimSpace(doc.Platform)
		if platform == "" {
			platform = "android"
		}
		appVer := strings.TrimSpace(doc.AppVersion)
		if appVer == "" {
			appVer = defaultAppVer
		}
		label := strings.TrimSpace(doc.Label)
		if label == "" {
			label = doc.ID
		}
		seen[doc.ID] = path
		out = append(out, Credentials{
			ID: doc.ID, Label: label, APIKey: apiKey, UserToken: userToken, BaseURL: base,
			PreferredProtocol: proto, EndpointBackupURL: backup, UserAgent: ua, Platform: platform,
			AppVersion: appVer, Timeout: time.Duration(timeout) * time.Millisecond, TLSInsecure: tlsInsecure,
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
			HasToken: c.UserToken != "", BaseURL: c.BaseURL,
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
	return Credentials{}, fmt.Errorf("Unknown 30nama instance: %s. Add configs/mcp/30nama/%s.yaml", id, id)
}

func fetchBackupHost(backupURL string, timeout time.Duration) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), min(timeout, 15*time.Second))
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, backupURL, nil)
	if err != nil {
		return "", err
	}
	client := &http.Client{Timeout: min(timeout, 15*time.Second)}
	res, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return "", err
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return "", fmt.Errorf("backup fetch HTTP %d", res.StatusCode)
	}
	var doc map[string]any
	if err := json.Unmarshal(b, &doc); err != nil {
		return "", err
	}
	for _, key := range []string{"endPoint", "endpoint", "host", "base"} {
		if v, ok := doc[key].(string); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v), nil
		}
	}
	return "", fmt.Errorf("backup JSON missing endpoint host")
}

func resolvedBase(creds *Credentials) (string, error) {
	if creds.BaseURL != "" {
		return creds.BaseURL, nil
	}
	if v, ok := baseCache.Load(creds.ID); ok {
		return v.(string), nil
	}
	host, err := fetchBackupHost(creds.EndpointBackupURL, creds.Timeout)
	if err != nil {
		return "", err
	}
	base := actionBaseFromHost(host, creds.PreferredProtocol)
	baseCache.Store(creds.ID, base)
	creds.BaseURL = base
	return base, nil
}

func expandActionPath(path string) (string, error) {
	p := strings.TrimSpace(path)
	if p == "" {
		return "", fmt.Errorf("path is required")
	}
	if strings.HasPrefix(strings.ToLower(p), "http://") || strings.HasPrefix(strings.ToLower(p), "https://") {
		return "", fmt.Errorf("Absolute URLs are not allowed; pass a relative action path")
	}
	p = strings.TrimLeft(p, "/")
	p = strings.TrimPrefix(strings.TrimPrefix(p, "api/v1/action/"), "API/v1/action/")
	return p, nil
}

func rewriteLinks(data any, protocol string) any {
	b, err := json.Marshal(data)
	if err != nil {
		return data
	}
	s := string(b)
	s = strings.ReplaceAll(s, "link://", protocol+"://")
	s = strings.ReplaceAll(s, "linkDownload://", protocol+"://")
	s = strings.ReplaceAll(s, "linkStream://", protocol+"://")
	var out any
	if err := json.Unmarshal([]byte(s), &out); err != nil {
		return data
	}
	return out
}

func callAPI(ctx context.Context, creds Credentials, path string, fields map[string]any, userToken string, requireToken bool) (*upstream.Result, error) {
	base, err := resolvedBase(&creds)
	if err != nil {
		return nil, err
	}
	rel, err := expandActionPath(path)
	if err != nil {
		return nil, err
	}
	session := strings.TrimSpace(userToken)
	if session == "" {
		session = strings.TrimSpace(creds.UserToken)
	}
	if requireToken && session == "" {
		return nil, fmt.Errorf("userToken (c-token) is required for this call — set it in YAML or pass user_token")
	}
	headers := map[string]string{
		"c-api-key":     creds.APIKey,
		"c-useragent":   creds.UserAgent,
		"c-app-version": creds.AppVersion,
		"c-platform":    creds.Platform,
		"Accept":        "application/json, text/plain, */*",
	}
	if session != "" {
		headers["c-token"] = session
	}
	var body any
	if len(fields) > 0 {
		vals := url.Values{}
		for k, v := range fields {
			if v == nil {
				continue
			}
			vals.Set(k, fmt.Sprint(v))
		}
		body = vals.Encode()
	}
	res, err := upstream.Do(ctx, upstream.Request{
		Method: "POST", BaseURL: strings.TrimRight(base, "/"), Path: "/" + rel,
		Headers: headers, Body: body, ContentType: "application/x-www-form-urlencoded",
		Timeout: creds.Timeout, TLSInsecure: creds.TLSInsecure,
		ExpandPath: func(p string) (string, error) {
			if !strings.HasPrefix(p, "/") {
				p = "/" + p
			}
			return p, nil
		},
	})
	if err != nil {
		return nil, err
	}
	res.Data = rewriteLinks(res.Data, creds.PreferredProtocol)
	return res, nil
}

func Register(s *server.MCPServer) {
	s.AddTool(mcp.NewTool("30nama_list_instances",
		mcp.WithDescription("List configured 30nama instances (ids/labels only). Secrets are never returned."),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		list, err := ListPublic()
		if err != nil {
			return mcputil.TextErr("30nama_list_instances", nil, err), nil
		}
		return mcputil.TextOK("30nama_list_instances", map[string]any{"count": len(list)}, map[string]any{"instances": list}), nil
	})

	s.AddTool(mcp.NewTool("30nama_search",
		mcp.WithDescription("Search 30nama titles."),
		mcp.WithString("instance_id", mcp.Required()),
		mcp.WithString("query", mcp.Required()),
		mcp.WithNumber("page"),
		mcp.WithString("order_by"),
		mcp.WithString("order"),
		mcp.WithString("user_token"),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args := req.GetArguments()
		instanceID := mcputil.ArgString(args, "instance_id")
		query := mcputil.ArgString(args, "query")
		page := mcputil.ArgInt(args, "page", 1)
		if page < 1 {
			page = 1
		}
		order := mcputil.ArgString(args, "order")
		if order != "asc" {
			order = "desc"
		}
		orderBy := strings.TrimSpace(mcputil.ArgString(args, "order_by"))
		if orderBy == "" {
			orderBy = "imdb"
		}
		auditArgs := map[string]any{"instance_id": instanceID, "query": query, "page": page}
		creds, err := resolve(instanceID)
		if err != nil {
			return mcputil.TextErr("30nama_search", auditArgs, err), nil
		}
		path := fmt.Sprintf("search/page/%d/order/%s/orderby/%s/", page, order, orderBy)
		res, err := callAPI(ctx, creds, path, map[string]any{"query": query}, mcputil.ArgString(args, "user_token"), false)
		if err != nil {
			return mcputil.TextErr("30nama_search", auditArgs, err), nil
		}
		return mcputil.TextOK("30nama_search", auditArgs, map[string]any{
			"instance_id": instanceID, "method": res.Method, "url": res.URL, "status": res.Status, "data": res.Data,
		}), nil
	})

	s.AddTool(mcp.NewTool("30nama_title",
		mcp.WithDescription("Fetch 30nama title details (single/id/{id})."),
		mcp.WithString("instance_id", mcp.Required()),
		mcp.WithString("id", mcp.Required()),
		mcp.WithNumber("page"),
		mcp.WithString("user_token"),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args := req.GetArguments()
		instanceID := mcputil.ArgString(args, "instance_id")
		id := mcputil.ArgString(args, "id")
		page := mcputil.ArgInt(args, "page", 0)
		auditArgs := map[string]any{"instance_id": instanceID, "id": id}
		creds, err := resolve(instanceID)
		if err != nil {
			return mcputil.TextErr("30nama_title", auditArgs, err), nil
		}
		path := "single/id/" + id
		if page > 0 {
			path = fmt.Sprintf("single/id/%s/page/%d", id, page)
		}
		res, err := callAPI(ctx, creds, path, nil, mcputil.ArgString(args, "user_token"), false)
		if err != nil {
			return mcputil.TextErr("30nama_title", auditArgs, err), nil
		}
		return mcputil.TextOK("30nama_title", auditArgs, map[string]any{
			"instance_id": instanceID, "method": res.Method, "url": res.URL, "status": res.Status, "data": res.Data,
		}), nil
	})

	s.AddTool(mcp.NewTool("30nama_downloads",
		mcp.WithDescription("Fetch 30nama download links (needs userToken)."),
		mcp.WithString("instance_id", mcp.Required()),
		mcp.WithString("id", mcp.Required()),
		mcp.WithAny("free_download"),
		mcp.WithString("user_token"),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args := req.GetArguments()
		instanceID := mcputil.ArgString(args, "instance_id")
		id := mcputil.ArgString(args, "id")
		free := "0"
		if v, ok := args["free_download"]; ok && v != nil {
			free = fmt.Sprint(v)
		}
		auditArgs := map[string]any{"instance_id": instanceID, "id": id}
		creds, err := resolve(instanceID)
		if err != nil {
			return mcputil.TextErr("30nama_downloads", auditArgs, err), nil
		}
		res, err := callAPI(ctx, creds, "download/id/"+id, map[string]any{"freeDownload": free}, mcputil.ArgString(args, "user_token"), true)
		if err != nil {
			return mcputil.TextErr("30nama_downloads", auditArgs, err), nil
		}
		return mcputil.TextOK("30nama_downloads", auditArgs, map[string]any{
			"instance_id": instanceID, "method": res.Method, "url": res.URL, "status": res.Status, "data": res.Data,
		}), nil
	})

	s.AddTool(mcp.NewTool("30nama_api",
		mcp.WithDescription("Call any 30nama action path (Postman-style escape hatch)."),
		mcp.WithString("instance_id", mcp.Required()),
		mcp.WithString("path", mcp.Required()),
		mcp.WithObject("fields"),
		mcp.WithString("user_token"),
		mcp.WithBoolean("require_user_token"),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args := req.GetArguments()
		instanceID := mcputil.ArgString(args, "instance_id")
		path := mcputil.ArgString(args, "path")
		auditArgs := map[string]any{"instance_id": instanceID, "path": path}
		creds, err := resolve(instanceID)
		if err != nil {
			return mcputil.TextErr("30nama_api", auditArgs, err), nil
		}
		res, err := callAPI(ctx, creds, path, mcputil.ArgMap(args, "fields"), mcputil.ArgString(args, "user_token"), mcputil.ArgBool(args, "require_user_token", false))
		if err != nil {
			return mcputil.TextErr("30nama_api", auditArgs, err), nil
		}
		return mcputil.TextOK("30nama_api", auditArgs, map[string]any{
			"instance_id": instanceID, "method": res.Method, "url": res.URL, "status": res.Status, "data": res.Data,
		}), nil
	})
}

func min(a, b time.Duration) time.Duration {
	if a < b {
		return a
	}
	return b
}
