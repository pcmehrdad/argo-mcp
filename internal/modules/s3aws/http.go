package s3aws

import (
	"crypto/tls"
	"net"
	"net/http"
	"time"

	"github.com/pcmehrdad/argo-mcp/internal/proxy"
)

func httpClient(c Credentials) *http.Client {
	tr := &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{
			Timeout:   10 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		TLSHandshakeTimeout: 10 * time.Second,
	}
	if c.TLSInsecure {
		tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: true} //nolint:gosec // instance opt-in
	}
	_ = proxy.ApplyTransport(tr, c.Proxy)
	return &http.Client{Timeout: c.Timeout, Transport: tr}
}
