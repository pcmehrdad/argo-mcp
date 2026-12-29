package minio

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

	mu    sync.Mutex
	token string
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
	payload, err := json.Marshal(map[string]string{
		"accessKey": cl.creds.AccessKey,
		"secretKey": cl.creds.SecretKey,
	})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cl.creds.BaseURL+"/api/v1/login", bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := cl.http.Do(req)
	if err != nil {
		return proxy.RedactError(err, cl.creds.Proxy)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
	if res.StatusCode != http.StatusNoContent && res.StatusCode != http.StatusOK {
		return fmt.Errorf("minio console login → HTTP %d: %s", res.StatusCode, strings.TrimSpace(string(body)))
	}
	for _, ck := range res.Cookies() {
		if ck.Name == "token" && ck.Value != "" {
			cl.token = ck.Value
			return nil
		}
	}
	return fmt.Errorf("minio console login succeeded but no token cookie was returned")
}

func (cl *client) call(ctx context.Context, method, rawURL string, body []byte) (*response, error) {
	cl.mu.Lock()
	defer cl.mu.Unlock()
	if cl.token == "" {
		if err := cl.login(ctx); err != nil {
			return nil, err
		}
	}
	res, err := cl.do(ctx, method, rawURL, body)
	if err != nil {
		return nil, err
	}
	if res.Status != http.StatusUnauthorized && res.Status != http.StatusForbidden {
		return res, cl.check(method, rawURL, res)
	}
	cl.token = ""
	if err := cl.login(ctx); err != nil {
		return nil, err
	}
	res, err = cl.do(ctx, method, rawURL, body)
	if err != nil {
		return nil, err
	}
	return res, cl.check(method, rawURL, res)
}

func (cl *client) do(ctx context.Context, method, rawURL string, body []byte) (*response, error) {
	var rdr io.Reader
	if body != nil {
		rdr = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, rawURL, rdr)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Cookie", "token="+cl.token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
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

func (cl *client) check(method, rawURL string, res *response) error {
	if res.Status >= 200 && res.Status < 300 {
		return nil
	}
	msg := strings.TrimSpace(string(res.Body))
	if len(msg) > 400 {
		msg = msg[:400]
	}
	return fmt.Errorf("%s %s → HTTP %d: %s", method, rawURL, res.Status, msg)
}
