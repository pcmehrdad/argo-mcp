// Package s3 talks to any S3-compatible endpoint (MinIO, Ceph, Garage, …) with SigV4.
// Read-only by default (GET/HEAD). Mutating methods require allowWrite: true.
package s3

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
	"gopkg.in/yaml.v3"

	"github.com/pcmehrdad/argo-mcp/internal/configstore"
	"github.com/pcmehrdad/argo-mcp/internal/mcputil"
	"github.com/pcmehrdad/argo-mcp/internal/proxy"
	"github.com/pcmehrdad/argo-mcp/internal/s3sig"
)

const maxBody = 8 << 20

type Credentials struct {
	ID, Label, BaseURL   string
	AccessKey, SecretKey string
	Region               string
	PathStyle            bool
	AllowWrite           bool
	Timeout              time.Duration
	TLSInsecure          bool
	Proxy                string
}

type Public struct {
	ID         string `json:"id"`
	Label      string `json:"label"`
	Configured bool   `json:"configured"`
	BaseURL    string `json:"baseUrl"`
	Region     string `json:"region"`
	AllowWrite bool   `json:"allowWrite"`
}

type fileDoc struct {
	ID          string `yaml:"id"`
	Enabled     *bool  `yaml:"enabled"`
	Label       string `yaml:"label"`
	BaseURL     string `yaml:"baseUrl"`
	AccessKey   string `yaml:"accessKey"`
	SecretKey   string `yaml:"secretKey"`
	Region      string `yaml:"region"`
	PathStyle   *bool  `yaml:"pathStyle"`
	AllowWrite  *bool  `yaml:"allowWrite"`
	TimeoutMs   int    `yaml:"timeoutMs"`
	TLSInsecure *bool  `yaml:"tlsInsecure"`
	Proxy       string `yaml:"proxy"`
}

var cache *configstore.Cache[Credentials]

func Init(configRoot string) {
	cache = configstore.NewCache(filepath.Join(configRoot, "s3"), 2*time.Second, loadAll)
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
			configstore.SkipWarn("s3", path, err)
			continue
		}
		var doc fileDoc
		if err := yaml.Unmarshal(raw, &doc); err != nil {
			configstore.SkipWarn("s3", path, fmt.Errorf("yaml: %w", err))
			continue
		}
		if doc.ID == "" {
			configstore.SkipWarn("s3", path, fmt.Errorf("id is required"))
			continue
		}
		if prev, ok := seen[doc.ID]; ok {
			configstore.DuplicateIDWarn("s3", doc.ID, prev, path)
			continue
		}
		if doc.Enabled != nil && !*doc.Enabled {
			continue
		}
		proxyURL, perr := proxy.Normalize(doc.Proxy)
		if perr != nil {
			configstore.SkipWarn("s3", path, perr)
			continue
		}
		c := Credentials{
			ID: doc.ID, BaseURL: strings.TrimRight(strings.TrimSpace(doc.BaseURL), "/"),
			AccessKey: strings.TrimSpace(doc.AccessKey), SecretKey: doc.SecretKey,
			Region: strings.TrimSpace(doc.Region), PathStyle: true,
			Proxy: proxyURL}
		if c.BaseURL == "" || c.AccessKey == "" || c.SecretKey == "" {
			configstore.SkipWarn("s3", path, fmt.Errorf("baseUrl, accessKey and secretKey are required"))
			continue
		}
		if _, err := url.Parse(c.BaseURL); err != nil {
			configstore.SkipWarn("s3", path, fmt.Errorf("baseUrl: %w", err))
			continue
		}
		if c.Region == "" {
			c.Region = "us-east-1"
		}
		if doc.PathStyle != nil {
			c.PathStyle = *doc.PathStyle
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
		seen[doc.ID] = path
		out = append(out, c)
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
			ID: c.ID, Label: c.Label, Configured: true, BaseURL: c.BaseURL,
			Region: c.Region, AllowWrite: c.AllowWrite,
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
	return Credentials{}, fmt.Errorf("Unknown s3 instance: %s. Add configs/mcp/s3/%s.yaml", id, id)
}

type callResult struct {
	Status int
	Header http.Header
	Body   []byte
}

func do(ctx context.Context, c Credentials, method, path string, query map[string]any, body []byte, contentType string) (*callResult, error) {
	method = strings.ToUpper(strings.TrimSpace(method))
	if method == "" {
		method = http.MethodGet
	}
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodPut, http.MethodPost, http.MethodDelete:
	default:
		return nil, fmt.Errorf("unsupported method %s", method)
	}
	if method != http.MethodGet && method != http.MethodHead && !c.AllowWrite {
		return nil, fmt.Errorf("%s refused: instance is read-only (set allowWrite: true in the instance YAML)", method)
	}

	u, err := url.Parse(c.BaseURL)
	if err != nil {
		return nil, err
	}
	if !c.PathStyle {
		return nil, fmt.Errorf("pathStyle: false is not supported yet; use path-style (the MinIO default)")
	}
	rel := path
	if rel == "" {
		rel = "/"
	}
	if !strings.HasPrefix(rel, "/") {
		rel = "/" + rel
	}
	u.Path = rel
	u.RawQuery = encodeQuery(query)

	req, err := http.NewRequestWithContext(ctx, method, u.String(), bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	s3sig.Sign(req, c.AccessKey, c.SecretKey, c.Region, "s3", body, time.Now())

	client, err := httpClient(c)
	if err != nil {
		return nil, err
	}
	res, err := client.Do(req)
	if err != nil {
		return nil, proxy.RedactError(err, c.Proxy)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxBody+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > maxBody {
		return nil, fmt.Errorf("response exceeds %d bytes", maxBody)
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return nil, fmt.Errorf("%s %s → HTTP %d: %s", method, rel, res.StatusCode, summarizeErr(raw))
	}
	return &callResult{Status: res.StatusCode, Header: res.Header.Clone(), Body: raw}, nil
}

func encodeQuery(query map[string]any) string {
	if len(query) == 0 {
		return ""
	}
	q := url.Values{}
	for k, v := range query {
		if v == nil {
			continue
		}
		q.Set(k, fmt.Sprint(v))
	}
	return s3sig.CanonicalQuery(q)
}

func summarizeErr(raw []byte) string {
	s := strings.TrimSpace(string(raw))
	if s == "" {
		return "empty body"
	}
	if len(s) > 400 {
		s = s[:400]
	}
	return s
}

type listBucketsXML struct {
	Owner struct {
		ID          string `xml:"ID"`
		DisplayName string `xml:"DisplayName"`
	} `xml:"Owner"`
	Buckets struct {
		Bucket []struct {
			Name         string `xml:"Name"`
			CreationDate string `xml:"CreationDate"`
		} `xml:"Bucket"`
	} `xml:"Buckets"`
}

func parseBuckets(raw []byte) ([]map[string]any, map[string]string, error) {
	var doc listBucketsXML
	if err := xml.Unmarshal(raw, &doc); err != nil {
		return nil, nil, err
	}
	out := make([]map[string]any, 0, len(doc.Buckets.Bucket))
	for _, b := range doc.Buckets.Bucket {
		out = append(out, map[string]any{"name": b.Name, "created": b.CreationDate})
	}
	owner := map[string]string{"id": doc.Owner.ID, "display_name": doc.Owner.DisplayName}
	return out, owner, nil
}

type listBucketXML struct {
	Name                  string `xml:"Name"`
	Prefix                string `xml:"Prefix"`
	KeyCount              int    `xml:"KeyCount"`
	MaxKeys               int    `xml:"MaxKeys"`
	IsTruncated           bool   `xml:"IsTruncated"`
	NextContinuationToken string `xml:"NextContinuationToken"`
	Contents              []struct {
		Key          string `xml:"Key"`
		LastModified string `xml:"LastModified"`
		ETag         string `xml:"ETag"`
		Size         int64  `xml:"Size"`
		StorageClass string `xml:"StorageClass"`
	} `xml:"Contents"`
	CommonPrefixes []struct {
		Prefix string `xml:"Prefix"`
	} `xml:"CommonPrefixes"`
}

func parseListBucket(raw []byte) (map[string]any, bool) {
	var doc listBucketXML
	if err := xml.Unmarshal(raw, &doc); err != nil || doc.Name == "" {
		return nil, false
	}
	objects := make([]map[string]any, 0, len(doc.Contents))
	for _, o := range doc.Contents {
		objects = append(objects, map[string]any{
			"key": o.Key, "size": o.Size, "modified": o.LastModified,
			"etag": o.ETag, "storage_class": o.StorageClass,
		})
	}
	prefixes := make([]string, 0, len(doc.CommonPrefixes))
	for _, p := range doc.CommonPrefixes {
		prefixes = append(prefixes, p.Prefix)
	}
	out := map[string]any{
		"bucket": doc.Name, "prefix": doc.Prefix, "key_count": doc.KeyCount,
		"max_keys": doc.MaxKeys, "truncated": doc.IsTruncated,
		"objects": objects, "common_prefixes": prefixes,
	}
	if doc.NextContinuationToken != "" {
		out["next_continuation_token"] = doc.NextContinuationToken
	}
	return out, true
}

func decodeBody(ct string, raw []byte) any {
	if len(raw) == 0 {
		return nil
	}
	lct := strings.ToLower(ct)
	trim := bytes.TrimSpace(raw)
	if strings.Contains(lct, "json") || (len(trim) > 0 && (trim[0] == '{' || trim[0] == '[')) {
		var v any
		if json.Unmarshal(raw, &v) == nil {
			return v
		}
	}
	if strings.Contains(lct, "xml") || (len(trim) > 0 && trim[0] == '<') {
		if buckets, owner, err := parseBuckets(raw); err == nil && (len(buckets) > 0 || owner["id"] != "") {
			return map[string]any{"owner": owner, "buckets": buckets}
		}
		if listed, ok := parseListBucket(raw); ok {
			return listed
		}
		return string(raw)
	}
	if utf8.Valid(raw) && !bytes.Contains(raw, []byte{0}) {
		s := string(raw)
		if len(s) > 4000 {
			return map[string]any{"truncated": true, "bytes": len(raw), "text": s[:4000]}
		}
		return s
	}
	return map[string]any{"binary": true, "bytes": len(raw), "content_type": ct}
}

func Register(s *server.MCPServer) {
	s.AddTool(mcp.NewTool("s3_ls_buckets",
		mcp.WithDescription("List buckets on a MinIO/S3 instance (S3 ListBuckets). Read-only."),
		mcp.WithString("instance_id", mcp.Required(), mcp.Description("s3 id from list_instances(module=\"s3\")")),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args := req.GetArguments()
		id := mcputil.ArgString(args, "instance_id")
		auditArgs := map[string]any{"instance_id": id}
		c, err := resolve(id)
		if err != nil {
			return mcputil.TextErr("s3_ls_buckets", auditArgs, err), nil
		}
		res, err := do(ctx, c, http.MethodGet, "/", nil, nil, "")
		if err != nil {
			return mcputil.TextErr("s3_ls_buckets", auditArgs, err), nil
		}
		buckets, owner, err := parseBuckets(res.Body)
		if err != nil {
			return mcputil.TextErr("s3_ls_buckets", auditArgs, err), nil
		}
		return mcputil.TextOK("s3_ls_buckets", auditArgs, map[string]any{
			"instance_id": id, "count": len(buckets), "owner": owner, "buckets": buckets,
		}), nil
	})

	s.AddTool(mcp.NewTool("s3_usage",
		mcp.WithDescription("MinIO admin usage: server info, account info and data-usage summary. Needs an access key with admin rights; otherwise the tool reports which admin call was refused."),
		mcp.WithString("instance_id", mcp.Required(), mcp.Description("s3 id from list_instances(module=\"s3\")")),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args := req.GetArguments()
		id := mcputil.ArgString(args, "instance_id")
		auditArgs := map[string]any{"instance_id": id}
		c, err := resolve(id)
		if err != nil {
			return mcputil.TextErr("s3_usage", auditArgs, err), nil
		}
		out := map[string]any{"instance_id": id}
		for _, item := range []struct{ key, path string }{
			{"info", "/minio/admin/v3/info"},
			{"account", "/minio/admin/v3/accountinfo"},
			{"data_usage", "/minio/admin/v3/datausageinfo"},
		} {
			res, err := do(ctx, c, http.MethodGet, item.path, nil, nil, "")
			if err != nil {
				out[item.key] = map[string]any{"ok": false, "error": err.Error()}
				continue
			}
			out[item.key] = decodeBody(res.Header.Get("Content-Type"), res.Body)
		}
		return mcputil.TextOK("s3_usage", auditArgs, out), nil
	})

	s.AddTool(mcp.NewTool("s3_api",
		mcp.WithDescription("Signed S3 or MinIO Admin request. path is path-style, e.g. / for ListBuckets, /bucket?list-type=2 for objects, /minio/admin/v3/info for admin. GET/HEAD always allowed; PUT/POST/DELETE need allowWrite: true. XML list responses are returned as text when they are not ListBuckets."),
		mcp.WithString("instance_id", mcp.Required(), mcp.Description("s3 id from list_instances(module=\"s3\")")),
		mcp.WithString("method", mcp.Description("HTTP method, default GET")),
		mcp.WithString("path", mcp.Required(), mcp.Description("Path beginning with /, e.g. /public")),
		mcp.WithObject("query", mcp.Description("Query parameters, e.g. {\"list-type\":\"2\",\"prefix\":\"logs/\"}")),
		mcp.WithString("body", mcp.Description("Request body (text). Required content type defaults to application/octet-stream for writes.")),
		mcp.WithString("content_type", mcp.Description("Content-Type for a body")),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args := req.GetArguments()
		id := mcputil.ArgString(args, "instance_id")
		method := mcputil.ArgString(args, "method")
		if method == "" {
			method = "GET"
		}
		path := mcputil.ArgString(args, "path")
		auditArgs := map[string]any{"instance_id": id, "method": method, "path": path}
		if strings.TrimSpace(path) == "" {
			return mcputil.TextErr("s3_api", auditArgs, fmt.Errorf("path is required")), nil
		}
		c, err := resolve(id)
		if err != nil {
			return mcputil.TextErr("s3_api", auditArgs, err), nil
		}
		var body []byte
		if b := mcputil.ArgString(args, "body"); b != "" {
			body = []byte(b)
		}
		ct := mcputil.ArgString(args, "content_type")
		if len(body) > 0 && ct == "" {
			ct = "application/octet-stream"
		}
		res, err := do(ctx, c, method, path, mcputil.ArgMap(args, "query"), body, ct)
		if err != nil {
			return mcputil.TextErr("s3_api", auditArgs, err), nil
		}
		return mcputil.TextOK("s3_api", auditArgs, map[string]any{
			"instance_id":  id,
			"method":       strings.ToUpper(method),
			"path":         path,
			"status":       res.Status,
			"content_type": res.Header.Get("Content-Type"),
			"data":         decodeBody(res.Header.Get("Content-Type"), res.Body),
		}), nil
	})
}
