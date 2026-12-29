package kubernetes

import (
	"bytes"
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
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"

	"github.com/pcmehrdad/argo-mcp/internal/configstore"
	"github.com/pcmehrdad/argo-mcp/internal/mcputil"
	"github.com/pcmehrdad/argo-mcp/internal/proxy"
	"github.com/pcmehrdad/argo-mcp/internal/upstream"
)

type Credentials struct {
	ID, Label, KubeconfigPath, Context, Namespace string
	Timeout                                       time.Duration
	Insecure                                      bool
	Proxy                                         string
}

type Public struct {
	ID         string `json:"id"`
	Label      string `json:"label"`
	Configured bool   `json:"configured"`
	Context    string `json:"context,omitempty"`
	Namespace  string `json:"namespace,omitempty"`
	Kubeconfig string `json:"kubeconfig"`
}

type fileDoc struct {
	ID          string `yaml:"id"`
	Enabled     *bool  `yaml:"enabled"`
	Label       string `yaml:"label"`
	Kubeconfig  string `yaml:"kubeconfig"`
	Kubeconfig2 string `yaml:"kubeConfig"`
	Context     string `yaml:"context"`
	Namespace   string `yaml:"namespace"`
	TimeoutMs   int    `yaml:"timeoutMs"`
	Insecure    *bool  `yaml:"insecure"`
	TLSInsecure *bool  `yaml:"tlsInsecure"`
	Proxy       string `yaml:"proxy"`
}

var cache *configstore.Cache[Credentials]

type httpCacheEntry struct {
	mu          sync.Mutex
	client      *http.Client
	host        string
	mtime       time.Time
	fingerprint string
}

var (
	httpCacheMu sync.Mutex
	httpCache   = map[string]*httpCacheEntry{}
)

func Init(configRoot string) {
	cache = configstore.NewCache(filepath.Join(configRoot, "kubernetes"), 2*time.Second, loadAll)
}

func credFingerprint(creds Credentials) string {
	return fmt.Sprintf("%s|%s|%s|%t|%s|%s", creds.KubeconfigPath, creds.Context, creds.Namespace, creds.Insecure, creds.Timeout, creds.Proxy)
}

func httpClientFor(creds Credentials) (*http.Client, string, error) {
	st, err := os.Stat(creds.KubeconfigPath)
	if err != nil {
		return nil, "", err
	}
	mtime := st.ModTime()
	fp := credFingerprint(creds)

	httpCacheMu.Lock()
	entry, ok := httpCache[creds.ID]
	if !ok {
		entry = &httpCacheEntry{}
		httpCache[creds.ID] = entry
	}
	httpCacheMu.Unlock()

	entry.mu.Lock()
	defer entry.mu.Unlock()
	if entry.client != nil && entry.mtime.Equal(mtime) && entry.fingerprint == fp {
		return entry.client, entry.host, nil
	}

	cfg, err := restConfig(creds)
	if err != nil {
		return nil, "", err
	}
	transport, err := rest.TransportFor(cfg)
	if err != nil {
		return nil, "", err
	}
	entry.client = &http.Client{Transport: transport, Timeout: creds.Timeout}
	entry.host = strings.TrimRight(cfg.Host, "/")
	entry.mtime = mtime
	entry.fingerprint = fp
	return entry.client, entry.host, nil
}

func resolvePath(configFile, ref string) string {
	ref = strings.TrimSpace(ref)
	if ref == "" || filepath.IsAbs(ref) {
		return ref
	}
	return filepath.Join(filepath.Dir(configFile), ref)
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
			configstore.SkipWarn("kubernetes", path, err)
			continue
		}
		var doc fileDoc
		if err := yaml.Unmarshal(raw, &doc); err != nil {
			configstore.SkipWarn("kubernetes", path, fmt.Errorf("yaml: %w", err))
			continue
		}
		if doc.ID == "" {
			configstore.SkipWarn("kubernetes", path, fmt.Errorf("id is required"))
			continue
		}
		if prev, ok := seen[doc.ID]; ok {
			configstore.DuplicateIDWarn("kubernetes", doc.ID, prev, path)
			continue
		}
		if doc.Enabled != nil && !*doc.Enabled {
			continue
		}
		proxyURL, perr := proxy.Normalize(doc.Proxy)
		if perr != nil {
			configstore.SkipWarn("kubernetes", path, perr)
			continue
		}
		kc := strings.TrimSpace(doc.Kubeconfig)
		if kc == "" {
			kc = strings.TrimSpace(doc.Kubeconfig2)
		}
		if kc == "" {
			configstore.SkipWarn("kubernetes", path, fmt.Errorf("kubeconfig path is required (copy your kubectl file beside the YAML)"))
			continue
		}
		kcPath := resolvePath(path, kc)
		if _, err := os.Stat(kcPath); err != nil {
			configstore.SkipWarn("kubernetes", path, fmt.Errorf("kubeconfig not found: %s (copy ~/.kube/config here)", kcPath))
			continue
		}
		timeout := doc.TimeoutMs
		if timeout <= 0 {
			timeout = 60_000
		}
		insecure := false
		if doc.Insecure != nil {
			insecure = *doc.Insecure
		}
		if doc.TLSInsecure != nil {
			insecure = *doc.TLSInsecure
		}
		label := strings.TrimSpace(doc.Label)
		if label == "" {
			label = doc.ID
		}
		seen[doc.ID] = path
		out = append(out, Credentials{
			ID: doc.ID, Label: label, KubeconfigPath: kcPath,
			Context: strings.TrimSpace(doc.Context), Namespace: strings.TrimSpace(doc.Namespace),
			Timeout: time.Duration(timeout) * time.Millisecond, Insecure: insecure,
			Proxy: proxyURL})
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
			Context: c.Context, Namespace: c.Namespace,
			Kubeconfig: filepath.Base(c.KubeconfigPath),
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
	return Credentials{}, fmt.Errorf("Unknown Kubernetes instance: %s. Add configs/mcp/kubernetes/%s.yaml", id, id)
}

func restConfig(creds Credentials) (*rest.Config, error) {
	loading := &clientcmd.ClientConfigLoadingRules{ExplicitPath: creds.KubeconfigPath}
	overrides := &clientcmd.ConfigOverrides{}
	if creds.Context != "" {
		overrides.CurrentContext = creds.Context
	}
	if creds.Namespace != "" {
		overrides.Context.Namespace = creds.Namespace
	}
	cfg, err := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(loading, overrides).ClientConfig()
	if err != nil {
		return nil, err
	}
	cfg.Timeout = creds.Timeout
	if creds.Insecure {
		cfg.Insecure = true
		cfg.CAData = nil
		cfg.CAFile = ""
	}
	u, err := proxy.Parse(creds.Proxy)
	if err != nil {
		return nil, err
	}
	if u != nil && u.Scheme == proxy.SchemeSOCKS5 {
		// Go and client-go treat socks5 like socks5h. Dial locally so DNS
		// is resolved here, and disable Proxy so kubeconfig proxy-url cannot
		// send the hostname to the proxy.
		dial, derr := proxy.DialContext(creds.Proxy, creds.Timeout)
		if derr != nil {
			return nil, derr
		}
		cfg.Dial = dial
		cfg.Proxy = func(*http.Request) (*url.URL, error) { return nil, nil }
	} else if pf, perr := proxy.ProxyFunc(creds.Proxy); perr != nil {
		return nil, perr
	} else if pf != nil {
		cfg.Proxy = pf
	}
	return cfg, nil
}

func api(ctx context.Context, creds Credentials, method, path string, query map[string]any, body any) (map[string]any, error) {
	method = strings.ToUpper(strings.TrimSpace(method))
	if _, ok := upstream.AllowedMethods[method]; !ok {
		return nil, fmt.Errorf("unsupported HTTP method: %s", method)
	}
	p := strings.TrimSpace(path)
	if p == "" {
		return nil, fmt.Errorf("path is required (e.g. /api/v1/nodes)")
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	if strings.HasPrefix(strings.ToLower(p), "http://") || strings.HasPrefix(strings.ToLower(p), "https://") {
		return nil, fmt.Errorf("pass an API path starting with /api or /apis, not a full URL")
	}

	httpClient, host, err := httpClientFor(creds)
	if err != nil {
		return nil, err
	}

	u := host + p
	if len(query) > 0 {
		q := url.Values{}
		for k, v := range query {
			if v == nil {
				continue
			}
			switch arr := v.(type) {
			case []any:
				for _, item := range arr {
					q.Add(k, fmt.Sprint(item))
				}
			case []string:
				for _, item := range arr {
					q.Add(k, item)
				}
			default:
				q.Set(k, fmt.Sprint(v))
			}
		}
		if enc := q.Encode(); enc != "" {
			u += "?" + enc
		}
	}

	var bodyReader io.Reader
	var contentType string
	if body != nil && method != "GET" && method != "HEAD" {
		switch b := body.(type) {
		case string:
			bodyReader = strings.NewReader(b)
			contentType = "application/json"
		case []byte:
			bodyReader = bytes.NewReader(b)
			contentType = "application/json"
		default:
			raw, err := json.Marshal(b)
			if err != nil {
				return nil, err
			}
			bodyReader = bytes.NewReader(raw)
			contentType = "application/json"
		}
	}

	ctx, cancel := context.WithTimeout(ctx, creds.Timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, u, bodyReader)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}

	res, err := httpClient.Do(req)
	if err != nil {
		return nil, proxy.RedactError(err, creds.Proxy)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, upstream.MaxResponseBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > upstream.MaxResponseBytes {
		return nil, fmt.Errorf("response exceeds %d bytes", upstream.MaxResponseBytes)
	}
	var data any
	if len(raw) == 0 {
		data = nil
	} else if err := json.Unmarshal(raw, &data); err != nil {
		data = string(raw)
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		msg := string(raw)
		if len(msg) > 800 {
			msg = msg[:800]
		}
		return nil, fmt.Errorf("Kubernetes %s %s → HTTP %d: %s", method, p, res.StatusCode, msg)
	}
	return map[string]any{
		"method": method,
		"url":    u,
		"status": res.StatusCode,
		"data":   data,
	}, nil
}

func Register(s *server.MCPServer) {
	s.AddTool(mcp.NewTool("kubernetes_api",
		mcp.WithDescription("Call the Kubernetes API using a copied kubeconfig file. Pass method + path (e.g. GET /api/v1/nodes, GET /apis/apps/v1/namespaces/default/deployments)."),
		mcp.WithString("instance_id", mcp.Required(), mcp.Description("Instance id from list_instances")),
		mcp.WithString("method", mcp.Required(), mcp.Description("HTTP method")),
		mcp.WithString("path", mcp.Required(), mcp.Description("API path starting with /api or /apis")),
		mcp.WithObject("query", mcp.Description("Query params")),
		mcp.WithAny("body", mcp.Description("JSON body for write methods")),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args := req.GetArguments()
		instanceID := mcputil.ArgString(args, "instance_id")
		method := mcputil.ArgString(args, "method")
		path := mcputil.ArgString(args, "path")
		auditArgs := map[string]any{"instance_id": instanceID, "method": method, "path": path}
		creds, err := resolve(instanceID)
		if err != nil {
			return mcputil.TextErr("kubernetes_api", auditArgs, err), nil
		}
		res, err := api(ctx, creds, method, path, mcputil.ArgMap(args, "query"), args["body"])
		if err != nil {
			return mcputil.TextErr("kubernetes_api", auditArgs, err), nil
		}
		auditArgs["status"] = res["status"]
		payload := map[string]any{"instance_id": instanceID}
		for k, v := range res {
			payload[k] = v
		}
		return mcputil.TextOK("kubernetes_api", auditArgs, payload), nil
	})
}
