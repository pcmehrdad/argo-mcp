package oracle

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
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
	ID, Label, UserOcid, TenancyOcid, Fingerprint, Region string
	KeyFile, PrivateKeyPem, CompartmentID                 string
	Timeout                                               time.Duration
	PrivateKey                                            *rsa.PrivateKey
}

type Public struct {
	ID            string `json:"id"`
	Label         string `json:"label"`
	Configured    bool   `json:"configured"`
	Region        string `json:"region"`
	TenancyOcid   string `json:"tenancyOcid"`
	CompartmentID string `json:"compartmentId"`
}

type fileDoc struct {
	ID            string `yaml:"id"`
	Enabled       *bool  `yaml:"enabled"`
	Label         string `yaml:"label"`
	UserOcid      string `yaml:"userOcid"`
	TenancyOcid   string `yaml:"tenancyOcid"`
	Fingerprint   string `yaml:"fingerprint"`
	Region        string `yaml:"region"`
	KeyFile       string `yaml:"keyFile"`
	KeyFile2      string `yaml:"key_file"`
	CompartmentID string `yaml:"compartmentId"`
	TimeoutMs     int    `yaml:"timeoutMs"`
}

var (
	cache   *configstore.Cache[Credentials]
	safeTok = regexp.MustCompile(`(?i)^[a-z0-9-]+$`)
)

func Init(configRoot string) {
	cache = configstore.NewCache(filepath.Join(configRoot, "oracle"), 2*time.Second, loadAll)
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
			configstore.SkipWarn("oracle", path, err)
			continue
		}
		var doc fileDoc
		if err := yaml.Unmarshal(raw, &doc); err != nil {
			configstore.SkipWarn("oracle", path, fmt.Errorf("yaml: %w", err))
			continue
		}
		if doc.ID == "" {
			configstore.SkipWarn("oracle", path, fmt.Errorf("id is required"))
			continue
		}
		if prev, ok := seen[doc.ID]; ok {
			configstore.DuplicateIDWarn("oracle", doc.ID, prev, path)
			continue
		}
		if doc.Enabled != nil && !*doc.Enabled {
			continue
		}
		user := strings.TrimSpace(doc.UserOcid)
		tenancy := strings.TrimSpace(doc.TenancyOcid)
		fp := strings.TrimSpace(doc.Fingerprint)
		region := strings.TrimSpace(doc.Region)
		keyRaw := strings.TrimSpace(doc.KeyFile)
		if keyRaw == "" {
			keyRaw = strings.TrimSpace(doc.KeyFile2)
		}
		switch {
		case user == "":
			configstore.SkipWarn("oracle", path, fmt.Errorf("userOcid is required"))
			continue
		case tenancy == "":
			configstore.SkipWarn("oracle", path, fmt.Errorf("tenancyOcid is required"))
			continue
		case fp == "":
			configstore.SkipWarn("oracle", path, fmt.Errorf("fingerprint is required"))
			continue
		case region == "":
			configstore.SkipWarn("oracle", path, fmt.Errorf("region is required"))
			continue
		case keyRaw == "":
			configstore.SkipWarn("oracle", path, fmt.Errorf("keyFile is required"))
			continue
		}
		keyFile := keyRaw
		if !filepath.IsAbs(keyFile) {
			keyFile = filepath.Join(filepath.Dir(path), keyFile)
		}
		pemBytes, err := os.ReadFile(keyFile)
		if err != nil {
			configstore.SkipWarn("oracle", path, fmt.Errorf("keyFile not found: %s", keyFile))
			continue
		}
		priv, err := parseRSAPrivateKey(pemBytes)
		if err != nil {
			configstore.SkipWarn("oracle", path, fmt.Errorf("%w", err))
			continue
		}
		timeout := doc.TimeoutMs
		if timeout <= 0 {
			timeout = 60_000
		}
		comp := strings.TrimSpace(doc.CompartmentID)
		if comp == "" {
			comp = tenancy
		}
		label := strings.TrimSpace(doc.Label)
		if label == "" {
			label = doc.ID
		}
		seen[doc.ID] = path
		out = append(out, Credentials{
			ID: doc.ID, Label: label, UserOcid: user, TenancyOcid: tenancy, Fingerprint: fp,
			Region: region, KeyFile: keyFile, PrivateKeyPem: string(pemBytes), CompartmentID: comp,
			Timeout: time.Duration(timeout) * time.Millisecond, PrivateKey: priv,
		})
	}
	return out, nil
}

func parseRSAPrivateKey(pemBytes []byte) (*rsa.PrivateKey, error) {
	block, _ := pem.Decode(pemBytes)
	if block == nil {
		return nil, fmt.Errorf("failed to decode PEM private key")
	}
	if key, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return key, nil
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, err
	}
	key, ok := parsed.(*rsa.PrivateKey)
	if !ok {
		return nil, fmt.Errorf("private key is not RSA")
	}
	return key, nil
}

func ListPublic() ([]Public, error) {
	all, err := cache.All()
	if err != nil {
		return nil, err
	}
	out := make([]Public, 0, len(all))
	for _, c := range all {
		out = append(out, Public{
			ID: c.ID, Label: c.Label, Configured: true, Region: c.Region,
			TenancyOcid: c.TenancyOcid, CompartmentID: c.CompartmentID,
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
	return Credentials{}, fmt.Errorf("Unknown Oracle instance: %s. Add configs/mcp/oracle/%s.yaml", id, id)
}

func expandPlaceholders(value string, creds Credentials, compartmentID string) string {
	comp := strings.TrimSpace(compartmentID)
	if comp == "" {
		comp = creds.CompartmentID
	}
	r := strings.NewReplacer(
		"{compartment_id}", comp, "{compartmentId}", comp, "$COMPARTMENT_ID", comp,
		"{tenancy_id}", creds.TenancyOcid, "{tenancyId}", creds.TenancyOcid, "$TENANCY_ID", creds.TenancyOcid,
	)
	return r.Replace(value)
}

func signHeaders(creds Credentials, method string, u *url.URL, extra map[string]string, body []byte) (http.Header, error) {
	h := http.Header{}
	for k, v := range extra {
		h.Set(k, v)
	}
	date := time.Now().UTC().Format(http.TimeFormat)
	h.Set("date", date)
	h.Set("host", u.Host)

	requestTarget := strings.ToLower(method) + " " + u.RequestURI()
	signingNames := []string{"date", "(request-target)", "host"}

	if body != nil && method != "GET" && method != "HEAD" && method != "DELETE" {
		if h.Get("content-type") == "" {
			h.Set("content-type", "application/json")
		}
		h.Set("content-length", fmt.Sprintf("%d", len(body)))
		sum := sha256.Sum256(body)
		h.Set("x-content-sha256", base64.StdEncoding.EncodeToString(sum[:]))
		signingNames = append(signingNames, "content-length", "content-type", "x-content-sha256")
	}

	var b strings.Builder
	for i, name := range signingNames {
		if i > 0 {
			b.WriteByte('\n')
		}
		lower := strings.ToLower(name)
		var val string
		if lower == "(request-target)" {
			val = requestTarget
		} else {
			val = h.Get(lower)
			if val == "" {
				return nil, fmt.Errorf("Missing header for OCI signature: %s", name)
			}
		}
		b.WriteString(lower)
		b.WriteString(": ")
		b.WriteString(val)
	}
	hashed := sha256.Sum256([]byte(b.String()))
	sig, err := rsa.SignPKCS1v15(rand.Reader, creds.PrivateKey, crypto.SHA256, hashed[:])
	if err != nil {
		return nil, err
	}
	keyID := fmt.Sprintf("%s/%s/%s", creds.TenancyOcid, creds.UserOcid, creds.Fingerprint)
	h.Set("authorization", fmt.Sprintf(
		`Signature version="1",keyId="%s",algorithm="rsa-sha256",headers="%s",signature="%s"`,
		keyID, strings.Join(signingNames, " "), base64.StdEncoding.EncodeToString(sig),
	))
	return h, nil
}

func api(ctx context.Context, creds Credentials, method, service, path string, query map[string]any, body any, compartmentID string) (*upstream.Result, error) {
	method = strings.ToUpper(strings.TrimSpace(method))
	if _, ok := upstream.AllowedMethods[method]; !ok {
		return nil, fmt.Errorf("unsupported HTTP method: %s", method)
	}
	service = strings.ToLower(strings.TrimSpace(service))
	if service == "" {
		service = "iaas"
	}
	if !safeTok.MatchString(service) || !safeTok.MatchString(creds.Region) {
		return nil, fmt.Errorf("invalid service or region")
	}

	p := strings.TrimSpace(path)
	if p == "" {
		return nil, fmt.Errorf("path is required")
	}
	if strings.HasPrefix(strings.ToLower(p), "http://") || strings.HasPrefix(strings.ToLower(p), "https://") {
		return nil, fmt.Errorf("Pass path relative to the service host, not a full URL. Use service=…")
	}
	p = expandPlaceholders(p, creds, compartmentID)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}

	host := fmt.Sprintf("%s.%s.oraclecloud.com", service, strings.ToLower(creds.Region))
	u := &url.URL{Scheme: "https", Host: host, Path: p}
	q := u.Query()
	for k, v := range query {
		if v == nil {
			continue
		}
		q.Set(k, expandPlaceholders(fmt.Sprint(v), creds, compartmentID))
	}
	u.RawQuery = q.Encode()

	var bodyBytes []byte
	switch {
	case body != nil && method != "GET" && method != "HEAD":
		switch b := body.(type) {
		case string:
			bodyBytes = []byte(b)
		case []byte:
			bodyBytes = b
		default:
			var err error
			bodyBytes, err = json.Marshal(b)
			if err != nil {
				return nil, err
			}
		}
	case method == "POST" || method == "PUT" || method == "PATCH":
		bodyBytes = []byte{}
	}

	extra := map[string]string{"Accept": "application/json"}
	h, err := signHeaders(creds, method, u, extra, bodyBytes)
	if err != nil {
		return nil, err
	}
	headers := map[string]string{}
	for k := range h {
		headers[k] = h.Get(k)
	}

	pathWithQuery := u.EscapedPath()
	if u.RawQuery != "" {
		pathWithQuery += "?" + u.RawQuery
	}
	return upstream.Do(ctx, upstream.Request{
		Method: method, BaseURL: "https://" + host, Path: pathWithQuery,
		Headers: headers, BodyBytes: bodyBytes, Timeout: creds.Timeout, ForceHTTP1: true,
		ExpandPath: func(p string) (string, error) { return p, nil },
	})
}

func Register(s *server.MCPServer) {
	s.AddTool(mcp.NewTool("oracle_list_instances",
		mcp.WithDescription("List configured OCI account instances (ids/labels only). Keys are never returned."),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		list, err := ListPublic()
		if err != nil {
			return mcputil.TextErr("oracle_list_instances", nil, err), nil
		}
		return mcputil.TextOK("oracle_list_instances", map[string]any{"count": len(list)}, map[string]any{"instances": list}), nil
	})

	s.AddTool(mcp.NewTool("oracle_api",
		mcp.WithDescription("Call OCI REST with API signing key. Default service=iaas. Placeholders: {compartment_id}/{tenancy_id}."),
		mcp.WithString("instance_id", mcp.Required()),
		mcp.WithString("method", mcp.Required()),
		mcp.WithString("path", mcp.Required()),
		mcp.WithString("service", mcp.Description("OCI service hostname prefix (default iaas)")),
		mcp.WithString("compartment_id"),
		mcp.WithObject("query"),
		mcp.WithAny("body"),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args := req.GetArguments()
		instanceID := mcputil.ArgString(args, "instance_id")
		method := mcputil.ArgString(args, "method")
		path := mcputil.ArgString(args, "path")
		service := mcputil.ArgString(args, "service")
		comp := mcputil.ArgString(args, "compartment_id")
		auditArgs := map[string]any{"instance_id": instanceID, "method": method, "path": path, "service": service}
		creds, err := resolve(instanceID)
		if err != nil {
			return mcputil.TextErr("oracle_api", auditArgs, err), nil
		}
		res, err := api(ctx, creds, method, service, path, mcputil.ArgMap(args, "query"), args["body"], comp)
		if err != nil {
			return mcputil.TextErr("oracle_api", auditArgs, err), nil
		}
		auditArgs["status"] = res.Status
		return mcputil.TextOK("oracle_api", auditArgs, map[string]any{
			"instance_id": instanceID, "method": res.Method, "url": res.URL, "status": res.Status, "data": res.Data,
		}), nil
	})
}
