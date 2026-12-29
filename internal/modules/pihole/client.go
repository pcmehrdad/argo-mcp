package pihole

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

type client struct {
	creds Credentials
	http  *http.Client

	mu      sync.Mutex
	sid     string
	csrf    string
	expires time.Time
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
		tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: true} //nolint:gosec // instance opt-in
	}
	if err := proxy.ApplyTransport(tr, c.Proxy); err != nil {
		return nil, err
	}
	cl := &client{creds: c, http: &http.Client{Transport: tr, Timeout: c.Timeout}}
	pool[c.ID] = cl
	return cl, nil
}

func (cl *client) login(ctx context.Context) error {
	payload, err := json.Marshal(map[string]string{"password": cl.creds.Password})
	if err != nil {
		return err
	}
	res, err := cl.send(ctx, http.MethodPost, cl.creds.BaseURL+"/api/auth", payload, nil)
	if err != nil {
		return fmt.Errorf("pihole login request: %w", err)
	}
	var body struct {
		Session struct {
			Valid    bool   `json:"valid"`
			SID      string `json:"sid"`
			CSRF     string `json:"csrf"`
			Validity int    `json:"validity"`
		} `json:"session"`
		Error *struct {
			Key     string `json:"key"`
			Message string `json:"message"`
		} `json:"error"`
	}
	_ = json.Unmarshal(res.Body, &body)
	if res.Status != http.StatusOK || !body.Session.Valid || strings.TrimSpace(body.Session.SID) == "" {
		msg := snippet(res.Body)
		if body.Error != nil && body.Error.Message != "" {
			msg = body.Error.Message
		}
		return fmt.Errorf("pihole login failed: HTTP %d %s", res.Status, msg)
	}
	ttl := time.Duration(body.Session.Validity) * time.Second
	if ttl <= 0 {
		ttl = 5 * time.Minute
	}
	if ttl > 30*time.Second {
		ttl -= 15 * time.Second
	}
	cl.sid = body.Session.SID
	cl.csrf = body.Session.CSRF
	cl.expires = time.Now().Add(ttl)
	return nil
}

func (cl *client) do(ctx context.Context, method, rawURL string, body []byte) (*response, error) {
	cl.mu.Lock()
	defer cl.mu.Unlock()
	if cl.creds.Password != "" && (cl.sid == "" || time.Now().After(cl.expires)) {
		if err := cl.login(ctx); err != nil {
			return nil, err
		}
	}
	res, err := cl.send(ctx, method, rawURL, body, cl.authHeaders())
	if err != nil {
		return nil, err
	}
	if res.Status != http.StatusUnauthorized || cl.creds.Password == "" {
		return res, nil
	}
	cl.sid = ""
	if err := cl.login(ctx); err != nil {
		return nil, err
	}
	return cl.send(ctx, method, rawURL, body, cl.authHeaders())
}

func (cl *client) authHeaders() map[string]string {
	h := map[string]string{"Accept": "application/json"}
	if cl.sid != "" {
		h["X-FTL-SID"] = cl.sid
	}
	if cl.csrf != "" {
		h["X-FTL-CSRF"] = cl.csrf
	}
	return h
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
	req.Header.Set("User-Agent", "argo-mcp/pihole")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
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
	return &response{Status: res.StatusCode, Body: data, URL: rawURL}, nil
}

func snippet(b []byte) string {
	s := strings.TrimSpace(string(b))
	if len(s) > 300 {
		s = s[:300] + "…"
	}
	return s
}
