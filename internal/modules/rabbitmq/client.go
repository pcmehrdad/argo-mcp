package rabbitmq

import (
	"bytes"
	"context"
	"crypto/tls"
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

func (cl *client) do(ctx context.Context, method, rawURL string, body []byte) (*response, error) {
	var rdr io.Reader
	if body != nil {
		rdr = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, rawURL, rdr)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "argo-mcp/rabbitmq")
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if cl.creds.APIToken != "" {
		req.Header.Set("Authorization", "Bearer "+cl.creds.APIToken)
	} else {
		req.SetBasicAuth(cl.creds.Username, cl.creds.Password)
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
