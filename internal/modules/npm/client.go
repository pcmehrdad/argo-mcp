package npm

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/pcmehrdad/argo-mcp/internal/proxy"
)

const maxBodyBytes = 16 << 20

// client holds one instance's cached JWT for Nginx Proxy Manager (/api/tokens).
type client struct {
	creds Credentials
	http  *http.Client

	tokMu    sync.Mutex
	token    string
	tokenExp time.Time
}

type response struct {
	Status int
	Body   []byte
	URL    string
}

var (
	poolMu sync.Mutex
	pool   = map[string]*client{}
)

func clientFor(c Credentials) (*client, error) {
	poolMu.Lock()
	defer poolMu.Unlock()
	if cl, ok := pool[c.ID]; ok && cl.creds.fingerprint == c.fingerprint {
		return cl, nil
	}
	tr := &http.Transport{
		Proxy:               http.ProxyFromEnvironment,
		TLSHandshakeTimeout: 10 * time.Second,
		IdleConnTimeout:     90 * time.Second,
	}
	if c.TLSInsecure {
		tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: true} //nolint:gosec // LAN self-signed
	}
	if err := proxy.ApplyTransport(tr, c.Proxy); err != nil {
		return nil, err
	}
	cl := &client{creds: c, http: &http.Client{Transport: tr, Timeout: c.Timeout}}
	pool[c.ID] = cl
	return cl, nil
}

func (cl *client) apiURL(p string) string {
	return cl.creds.BaseURL + "/api/" + strings.TrimLeft(p, "/")
}

func (cl *client) send(ctx context.Context, method, rawURL string, body []byte, headers map[string]string) (*response, error) {
	var rdr io.Reader
	if body != nil {
		rdr = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, rawURL, rdr)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "argo-mcp/npm")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	res, err := cl.http.Do(req)
	if err != nil {
		return nil, proxy.RedactError(err, cl.creds.Proxy)
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, maxBodyBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxBodyBytes {
		return nil, fmt.Errorf("response exceeds %d bytes", maxBodyBytes)
	}
	return &response{Status: res.StatusCode, Body: data, URL: res.Request.URL.String()}, nil
}

func (cl *client) accessToken(ctx context.Context, force bool) (string, error) {
	cl.tokMu.Lock()
	defer cl.tokMu.Unlock()
	if !force && cl.token != "" && time.Now().Before(cl.tokenExp) {
		return cl.token, nil
	}
	payload, _ := json.Marshal(map[string]string{
		"identity": cl.creds.Email,
		"secret":   cl.creds.Password,
	})
	res, err := cl.send(ctx, http.MethodPost, cl.apiURL("tokens"), payload, map[string]string{
		"Content-Type": "application/json",
		"Accept":       "application/json",
	})
	if err != nil {
		return "", fmt.Errorf("npm login request: %w", err)
	}
	var tok struct {
		Token   string `json:"token"`
		Expires string `json:"expires"`
	}
	if res.Status >= 400 || json.Unmarshal(res.Body, &tok) != nil || tok.Token == "" {
		return "", fmt.Errorf("npm login failed: HTTP %d %s", res.Status, snippet(res.Body))
	}
	exp := time.Now().Add(time.Hour)
	if tok.Expires != "" {
		if parsed, err := time.Parse(time.RFC3339, tok.Expires); err == nil {
			exp = parsed
		}
	}
	if exp.After(time.Now().Add(2 * time.Minute)) {
		exp = exp.Add(-time.Minute)
	}
	cl.token = tok.Token
	cl.tokenExp = exp
	return cl.token, nil
}

// do sends an authenticated REST request to NPM, refreshing the JWT once on 401.
func (cl *client) do(ctx context.Context, method, rawURL string, body []byte, headers map[string]string) (*response, error) {
	for attempt := 0; ; attempt++ {
		tok, err := cl.accessToken(ctx, attempt > 0)
		if err != nil {
			return nil, err
		}
		h := map[string]string{
			"Authorization": "Bearer " + tok,
			"Accept":        "application/json",
		}
		for k, v := range headers {
			h[k] = v
		}
		res, err := cl.send(ctx, method, rawURL, body, h)
		if err != nil {
			return nil, err
		}
		if res.Status == http.StatusUnauthorized && attempt == 0 {
			continue
		}
		return res, nil
	}
}

func snippet(b []byte) string {
	s := strings.TrimSpace(string(b))
	if len(s) > 300 {
		s = s[:300] + "…"
	}
	return s
}
