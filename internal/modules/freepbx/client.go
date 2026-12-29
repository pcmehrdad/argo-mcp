package freepbx

import (
	"bytes"
	"context"
	"crypto/tls"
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

const maxBodyBytes = 16 << 20

// client holds one instance's OAuth2 access token for the FreePBX API module.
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

func (cl *client) apiURL(p string) string { return cl.creds.BaseURL + "/admin/api/api/" + p }

func (cl *client) send(ctx context.Context, method, rawURL string, body io.Reader, headers map[string]string) (*response, error) {
	req, err := http.NewRequestWithContext(ctx, method, rawURL, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "argo-mcp/freepbx")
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
	return &response{Status: res.StatusCode, Body: data}, nil
}

func (cl *client) accessToken(ctx context.Context, force bool) (string, error) {
	cl.tokMu.Lock()
	defer cl.tokMu.Unlock()
	if !force && cl.token != "" && time.Now().Before(cl.tokenExp) {
		return cl.token, nil
	}
	form := url.Values{
		"grant_type":    {"client_credentials"},
		"client_id":     {cl.creds.ClientID},
		"client_secret": {cl.creds.ClientSecret},
	}
	if cl.creds.Scope != "" {
		form.Set("scope", cl.creds.Scope)
	}
	res, err := cl.send(ctx, http.MethodPost, cl.apiURL("token"), strings.NewReader(form.Encode()), map[string]string{
		"Content-Type": "application/x-www-form-urlencoded",
		"Accept":       "application/json",
	})
	if err != nil {
		return "", fmt.Errorf("token request: %w", err)
	}
	var tok struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err := json.Unmarshal(res.Body, &tok); err != nil || tok.AccessToken == "" {
		return "", fmt.Errorf("token request failed: HTTP %d %s", res.Status, snippet(res.Body))
	}
	ttl := time.Duration(tok.ExpiresIn) * time.Second
	if ttl <= 2*time.Minute {
		ttl = time.Hour
	}
	cl.token = tok.AccessToken
	cl.tokenExp = time.Now().Add(ttl - time.Minute)
	return cl.token, nil
}

// authed sends an API request with the bearer token, refreshing it once on 401.
func (cl *client) authed(ctx context.Context, method, rawURL string, body []byte, headers map[string]string) (*response, error) {
	for attempt := 0; ; attempt++ {
		tok, err := cl.accessToken(ctx, attempt > 0)
		if err != nil {
			return nil, err
		}
		h := map[string]string{"Authorization": "Bearer " + tok, "Accept": "application/json"}
		for k, v := range headers {
			h[k] = v
		}
		var rdr io.Reader
		if body != nil {
			rdr = bytes.NewReader(body)
		}
		res, err := cl.send(ctx, method, rawURL, rdr, h)
		if err != nil {
			return nil, err
		}
		if res.Status == http.StatusUnauthorized && attempt == 0 {
			continue
		}
		return res, nil
	}
}

// graphql returns the decoded GraphQL envelope ({data, errors}).
func (cl *client) graphql(ctx context.Context, query string, variables map[string]any) (map[string]any, int, error) {
	payload, err := json.Marshal(map[string]any{"query": query, "variables": variables})
	if err != nil {
		return nil, 0, err
	}
	res, err := cl.authed(ctx, http.MethodPost, cl.apiURL("gql"), payload, map[string]string{"Content-Type": "application/json"})
	if err != nil {
		return nil, 0, err
	}
	var env map[string]any
	if err := json.Unmarshal(res.Body, &env); err != nil {
		return nil, res.Status, fmt.Errorf("GraphQL HTTP %d: %s", res.Status, snippet(res.Body))
	}
	return env, res.Status, nil
}

func snippet(b []byte) string {
	s := strings.TrimSpace(string(b))
	if len(s) > 300 {
		s = s[:300] + "…"
	}
	return s
}
