// Package s3aws talks to Amazon S3. Defaults: regional endpoint
// https://s3.<region>.amazonaws.com and virtual-hosted-style URLs.
// Bucket names that contain a dot fall back to path-style, because the
// AWS wildcard certificate does not cover dotted bucket names over TLS.
// GET/HEAD are always allowed. PUT/POST/DELETE need allowWrite: true.
package s3aws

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
	ID, Label, BaseURL          string
	AccessKey, SecretKey, Token string
	Region                      string
	PathStyle                   bool
	AllowWrite                  bool
	Timeout                     time.Duration
	TLSInsecure                 bool
	Proxy                       string
}

type Public struct {
	ID         string `json:"id"`
	Label      string `json:"label"`
	Configured bool   `json:"configured"`
	BaseURL    string `json:"baseUrl"`
	Region     string `json:"region"`
	PathStyle  bool   `json:"pathStyle"`
	AllowWrite bool   `json:"allowWrite"`
}

type fileDoc struct {
	ID           string `yaml:"id"`
	Enabled      *bool  `yaml:"enabled"`
	Label        string `yaml:"label"`
	BaseURL      string `yaml:"baseUrl"`
	AccessKey    string `yaml:"accessKey"`
	SecretKey    string `yaml:"secretKey"`
	SessionToken string `yaml:"sessionToken"`
	Region       string `yaml:"region"`
	PathStyle    *bool  `yaml:"pathStyle"`
	AllowWrite   *bool  `yaml:"allowWrite"`
	TimeoutMs    int    `yaml:"timeoutMs"`
	TLSInsecure  *bool  `yaml:"tlsInsecure"`
	Proxy        string `yaml:"proxy"`
}

var cache *configstore.Cache[Credentials]

func Init(configRoot string) {
	cache = configstore.NewCache(filepath.Join(configRoot, "s3-aws"), 2*time.Second, loadAll)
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
			configstore.SkipWarn("s3-aws", path, err)
			continue
		}
		var doc fileDoc
		if err := yaml.Unmarshal(raw, &doc); err != nil {
			configstore.SkipWarn("s3-aws", path, fmt.Errorf("yaml: %w", err))
			continue
		}
		if doc.ID == "" {
			configstore.SkipWarn("s3-aws", path, fmt.Errorf("id is required"))
			continue
		}
		if prev, ok := seen[doc.ID]; ok {
			configstore.DuplicateIDWarn("s3-aws", doc.ID, prev, path)
			continue
		}
		if doc.Enabled != nil && !*doc.Enabled {
			continue
		}
		proxyURL, perr := proxy.Normalize(doc.Proxy)
		if perr != nil {
			configstore.SkipWarn("s3-aws", path, perr)
			continue
		}
		c := Credentials{
			ID: doc.ID, BaseURL: strings.TrimRight(strings.TrimSpace(doc.BaseURL), "/"),
			AccessKey: strings.TrimSpace(doc.AccessKey), SecretKey: doc.SecretKey,
			Token: strings.TrimSpace(doc.SessionToken), Region: strings.TrimSpace(doc.Region),
			Proxy: proxyURL}
		if c.AccessKey == "" || c.SecretKey == "" {
			configstore.SkipWarn("s3-aws", path, fmt.Errorf("accessKey and secretKey are required"))
			continue
		}
		if c.Region == "" {
			c.Region = "us-east-1"
		}
		if c.BaseURL == "" {
			c.BaseURL = "https://s3." + c.Region + ".amazonaws.com"
		}
		if _, err := url.Parse(c.BaseURL); err != nil {
			configstore.SkipWarn("s3-aws", path, fmt.Errorf("baseUrl: %w", err))
			continue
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
			Region: c.Region, PathStyle: c.PathStyle, AllowWrite: c.AllowWrite,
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
	return Credentials{}, fmt.Errorf("Unknown s3-aws instance: %s. Add configs/mcp/s3-aws/%s.yaml", id, id)
}

// requestURL turns a path-style tool path (/bucket/key) into the URL AWS expects.
// ListBuckets ("/") stays on the regional endpoint. A dotted bucket name uses
// path-style so TLS verification still matches.
func requestURL(c Credentials, path string) (string, error) {
	rel := path
	if rel == "" {
		rel = "/"
	}
	if !strings.HasPrefix(rel, "/") {
		rel = "/" + rel
	}
	base, err := url.Parse(c.BaseURL)
	if err != nil {
		return "", err
	}
	bucket, rest := splitBucket(rel)
	usePath := c.PathStyle || bucket == "" || strings.Contains(bucket, ".")
	if usePath {
		base.Path = rel
		base.RawQuery = ""
		return base.String(), nil
	}
	base.Host = bucket + "." + base.Host
	if rest == "" {
		base.Path = "/"
	} else {
		base.Path = rest
	}
	base.RawQuery = ""
	return base.String(), nil
}

func splitBucket(rel string) (bucket, rest string) {
	trim := strings.TrimPrefix(rel, "/")
	if trim == "" {
		return "", "/"
	}
	bucket, rest, found := strings.Cut(trim, "/")
	if !found {
		return bucket, ""
	}
	return bucket, "/" + rest
}

type callResult struct {
	Status int
	Header http.Header
	Body   []byte
	URL    string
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

	rawURL, err := requestURL(c, path)
	if err != nil {
		return nil, err
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, err
	}
	u.RawQuery = encodeQuery(query)

	req, err := http.NewRequestWithContext(ctx, method, u.String(), bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if c.Token != "" {
		req.Header.Set("X-Amz-Security-Token", c.Token)
	}
	s3sig.Sign(req, c.AccessKey, c.SecretKey, c.Region, "s3", body, time.Now())

	hc, err := httpClient(c)
	if err != nil {
		return nil, err
	}
	res, err := hc.Do(req)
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
		return nil, fmt.Errorf("%s %s → HTTP %d: %s", method, u.Host+u.Path, res.StatusCode, summarizeErr(raw))
	}
	return &callResult{Status: res.StatusCode, Header: res.Header.Clone(), Body: raw, URL: req.URL.String()}, nil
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
	return out, map[string]string{"id": doc.Owner.ID, "display_name": doc.Owner.DisplayName}, nil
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
	s.AddTool(mcp.NewTool("s3_aws_ls_buckets",
		mcp.WithDescription("List buckets in the AWS account (S3 ListBuckets) on the regional endpoint. Read-only."),
		mcp.WithString("instance_id", mcp.Required(), mcp.Description("s3-aws id from list_instances(module=\"s3-aws\")")),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args := req.GetArguments()
		id := mcputil.ArgString(args, "instance_id")
		auditArgs := map[string]any{"instance_id": id}
		c, err := resolve(id)
		if err != nil {
			return mcputil.TextErr("s3_aws_ls_buckets", auditArgs, err), nil
		}
		res, err := do(ctx, c, http.MethodGet, "/", nil, nil, "")
		if err != nil {
			return mcputil.TextErr("s3_aws_ls_buckets", auditArgs, err), nil
		}
		buckets, owner, err := parseBuckets(res.Body)
		if err != nil {
			return mcputil.TextErr("s3_aws_ls_buckets", auditArgs, err), nil
		}
		return mcputil.TextOK("s3_aws_ls_buckets", auditArgs, map[string]any{
			"instance_id": id, "region": c.Region, "count": len(buckets), "owner": owner, "buckets": buckets,
		}), nil
	})

	s.AddTool(mcp.NewTool("s3_aws_api",
		mcp.WithDescription("Signed Amazon S3 request. Pass a path-style path: / for ListBuckets, /bucket for a bucket, /bucket/key for an object. The module rewrites it to virtual-hosted style (https://bucket.s3.region.amazonaws.com/key) unless pathStyle is true or the bucket name contains a dot. Query examples: {\"list-type\":\"2\",\"prefix\":\"logs/\"}. GET/HEAD always allowed; PUT/POST/DELETE need allowWrite: true."),
		mcp.WithString("instance_id", mcp.Required(), mcp.Description("s3-aws id from list_instances(module=\"s3-aws\")")),
		mcp.WithString("method", mcp.Description("HTTP method, default GET")),
		mcp.WithString("path", mcp.Required(), mcp.Description("Path-style path, e.g. /my-bucket or /my-bucket/logs/a.txt")),
		mcp.WithObject("query", mcp.Description("Query parameters, e.g. {\"list-type\":\"2\"}")),
		mcp.WithString("body", mcp.Description("Request body (text)")),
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
			return mcputil.TextErr("s3_aws_api", auditArgs, fmt.Errorf("path is required")), nil
		}
		c, err := resolve(id)
		if err != nil {
			return mcputil.TextErr("s3_aws_api", auditArgs, err), nil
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
			return mcputil.TextErr("s3_aws_api", auditArgs, err), nil
		}
		return mcputil.TextOK("s3_aws_api", auditArgs, map[string]any{
			"instance_id":  id,
			"method":       strings.ToUpper(method),
			"path":         path,
			"url":          res.URL,
			"status":       res.Status,
			"content_type": res.Header.Get("Content-Type"),
			"data":         decodeBody(res.Header.Get("Content-Type"), res.Body),
		}), nil
	})
}
