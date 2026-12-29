package upstream

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/pcmehrdad/argo-mcp/internal/proxy"
)

const MaxResponseBytes = 32 << 20 // 32 MiB

var AllowedMethods = map[string]struct{}{
	"GET": {}, "POST": {}, "PUT": {}, "PATCH": {}, "DELETE": {}, "HEAD": {},
}

type Result struct {
	Method string
	URL    string
	Status int
	OK     bool
	Data   any
	Header http.Header
}

type Request struct {
	Method      string
	BaseURL     string
	Path        string
	Query       map[string]any
	Headers     map[string]string
	Body        any
	BodyBytes   []byte
	ContentType string
	Timeout     time.Duration
	TLSInsecure bool
	ForceHTTP1  bool
	// Proxy is the per-instance proxy URL. Empty means use environment proxies.
	Proxy        string
	ExpandPath   func(path string) (string, error)
	EncodeBody   func(body any) (contentType string, raw []byte, err error)
	MaxBodyBytes int64 // 0 = MaxResponseBytes
}

func Do(ctx context.Context, req Request) (*Result, error) {
	method := strings.ToUpper(strings.TrimSpace(req.Method))
	if _, ok := AllowedMethods[method]; !ok {
		return nil, fmt.Errorf("unsupported HTTP method: %s (use GET/POST/PUT/PATCH/DELETE/HEAD)", req.Method)
	}

	rel := strings.TrimSpace(req.Path)
	var err error
	if req.ExpandPath != nil {
		rel, err = req.ExpandPath(rel)
		if err != nil {
			return nil, err
		}
	} else {
		rel, err = DefaultExpandPath(rel, req.BaseURL)
		if err != nil {
			return nil, err
		}
	}

	base := strings.TrimRight(req.BaseURL, "/")
	u, err := url.Parse(base + rel)
	if err != nil {
		return nil, err
	}
	if req.Query != nil {
		q := u.Query()
		for k, v := range req.Query {
			appendQuery(q, k, v)
		}
		u.RawQuery = q.Encode()
	}

	var bodyReader io.Reader
	headers := map[string]string{}
	for k, v := range req.Headers {
		headers[k] = v
	}

	headerGet := func(name string) string {
		for k, v := range headers {
			if strings.EqualFold(k, name) {
				return v
			}
		}
		return ""
	}
	headerSet := func(name, value string) {
		for k := range headers {
			if strings.EqualFold(k, name) {
				delete(headers, k)
			}
		}
		headers[name] = value
	}

	switch {
	case req.BodyBytes != nil && method != "GET" && method != "HEAD":
		bodyReader = bytes.NewReader(req.BodyBytes)
		if req.ContentType != "" && headerGet("Content-Type") == "" {
			headerSet("Content-Type", req.ContentType)
		}
	case req.Body != nil && method != "GET" && method != "HEAD":
		var raw []byte
		ct := req.ContentType
		if req.EncodeBody != nil {
			ct, raw, err = req.EncodeBody(req.Body)
			if err != nil {
				return nil, err
			}
		} else {
			switch b := req.Body.(type) {
			case string:
				raw = []byte(b)
				if ct == "" {
					ct = "application/json"
				}
			case []byte:
				raw = b
				if ct == "" {
					ct = "application/json"
				}
			default:
				raw, err = json.Marshal(b)
				if err != nil {
					return nil, err
				}
				if ct == "" {
					ct = "application/json"
				}
			}
		}
		bodyReader = bytes.NewReader(raw)
		if ct != "" && headerGet("Content-Type") == "" {
			headerSet("Content-Type", ct)
		}
	}

	timeout := req.Timeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	httpReq, err := http.NewRequestWithContext(ctx, method, u.String(), bodyReader)
	if err != nil {
		return nil, err
	}
	if headerGet("Accept") == "" {
		headerSet("Accept", "application/json")
	}
	for k, v := range headers {
		httpReq.Header.Set(k, v)
	}

	client, err := sharedClient(req.TLSInsecure, req.ForceHTTP1, req.Proxy)
	if err != nil {
		return nil, err
	}
	res, err := client.Do(httpReq)
	if err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("timeout after %s (%s %s)", timeout, method, u.Path)
		}
		return nil, redactProxyErr(fmt.Errorf("%s %s: %w", method, u.Path, err), req.Proxy)
	}
	defer res.Body.Close()

	limit := req.MaxBodyBytes
	if limit <= 0 {
		limit = MaxResponseBytes
	}

	var text string
	if res.StatusCode == http.StatusNoContent || method == "HEAD" {
		text = ""
	} else {
		b, readErr := io.ReadAll(io.LimitReader(res.Body, limit+1))
		if readErr != nil {
			return nil, readErr
		}
		if int64(len(b)) > limit {
			return nil, fmt.Errorf("%s %s: response exceeds %d bytes", method, u.Path, limit)
		}
		text = string(b)
	}

	var data any = text
	if text == "" {
		data = nil
	} else {
		ct := strings.ToLower(res.Header.Get("Content-Type"))
		if strings.Contains(ct, "application/json") || strings.HasPrefix(text, "{") || strings.HasPrefix(text, "[") {
			var parsed any
			if err := json.Unmarshal([]byte(text), &parsed); err == nil {
				data = parsed
			}
		}
	}

	fullURL := u.Scheme + "://" + u.Host + u.RequestURI()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		errMsg := text
		if errMsg == "" {
			errMsg = res.Status
		}
		if b, mErr := json.Marshal(data); mErr == nil && string(b) != `""` && string(b) != "null" {
			errMsg = string(b)
		}
		if len(errMsg) > 800 {
			errMsg = errMsg[:800]
		}
		return nil, &HTTPError{
			Message: fmt.Sprintf("%s %s → HTTP %d: %s", method, u.RequestURI(), res.StatusCode, errMsg),
			Status:  res.StatusCode,
			Body:    data,
		}
	}

	return &Result{
		Method: method,
		URL:    fullURL,
		Status: res.StatusCode,
		OK:     true,
		Data:   data,
		Header: res.Header.Clone(),
	}, nil
}

func appendQuery(q url.Values, key string, value any) {
	if value == nil {
		return
	}
	switch v := value.(type) {
	case []any:
		for _, item := range v {
			if item == nil {
				continue
			}
			q.Add(key, fmt.Sprint(item))
		}
	case []string:
		for _, item := range v {
			q.Add(key, item)
		}
	default:
		q.Set(key, fmt.Sprint(v))
	}
}

type HTTPError struct {
	Message string
	Status  int
	Body    any
}

func (e *HTTPError) Error() string { return e.Message }

func DefaultExpandPath(path, baseURL string) (string, error) {
	p := strings.TrimSpace(path)
	if p == "" {
		return "", fmt.Errorf("path is required")
	}
	lower := strings.ToLower(p)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
		base, err := url.Parse(baseURL)
		if err != nil {
			return "", err
		}
		abs, err := url.Parse(p)
		if err != nil {
			return "", err
		}
		if abs.Scheme+"://"+abs.Host != base.Scheme+"://"+base.Host {
			return "", fmt.Errorf("refused absolute URL host %s://%s (expected %s://%s)", abs.Scheme, abs.Host, base.Scheme, base.Host)
		}
		p = abs.Path
		if abs.RawQuery != "" {
			p += "?" + abs.RawQuery
		}
		basePath := strings.TrimRight(base.Path, "/")
		if basePath != "" && (p == basePath || strings.HasPrefix(p, basePath+"/")) {
			p = strings.TrimPrefix(p, basePath)
			if p == "" {
				p = "/"
			}
		}
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return p, nil
}

func sharedClient(tlsInsecure, forceHTTP1 bool, proxyRaw string) (*http.Client, error) {
	norm, err := proxy.Normalize(proxyRaw)
	if err != nil {
		return nil, err
	}
	key := clientKey{tlsInsecure: tlsInsecure, forceHTTP1: forceHTTP1, proxy: norm}
	clientsMu.Lock()
	defer clientsMu.Unlock()
	if c, ok := clients[key]; ok {
		return c, nil
	}
	tr, err := proxy.NewTransport(norm, tlsInsecure, forceHTTP1)
	if err != nil {
		return nil, err
	}
	c := &http.Client{Transport: tr}
	clients[key] = c
	return c, nil
}

func redactProxyErr(err error, proxyRaw string) error {
	if err == nil {
		return nil
	}
	raw := strings.TrimSpace(proxyRaw)
	if raw == "" {
		return err
	}
	msg := err.Error()
	red := proxy.Redact(raw)
	if strings.Contains(msg, raw) {
		msg = strings.ReplaceAll(msg, raw, red)
	}
	if u, perr := proxy.Parse(raw); perr == nil && u != nil && u.User != nil {
		if pass, ok := u.User.Password(); ok && pass != "" && strings.Contains(msg, pass) {
			msg = strings.ReplaceAll(msg, pass, "")
		}
	}
	if msg == err.Error() {
		return err
	}
	return fmt.Errorf("%s", msg)
}

type clientKey struct {
	tlsInsecure bool
	forceHTTP1  bool
	proxy       string
}

var (
	clientsMu sync.Mutex
	clients   = map[clientKey]*http.Client{}
)

// SharedClientForTest returns the cached client identity for cache-isolation tests.
func SharedClientForTest(tlsInsecure, forceHTTP1 bool, proxyRaw string) (*http.Client, error) {
	return sharedClient(tlsInsecure, forceHTTP1, proxyRaw)
}
