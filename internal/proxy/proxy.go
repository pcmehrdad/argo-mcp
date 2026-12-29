// Package proxy parses and applies optional per-instance outbound proxies.
//
// Each YAML instance file may set `proxy`. Missing, empty, or whitespace-only
// means the instance keeps today's behaviour: HTTP clients use
// http.ProxyFromEnvironment and raw dialers connect directly.
// When proxy is set, that instance sends its upstream traffic through that
// proxy only, overriding environment proxies.
//
// Accepted URLs:
//
//	socks5://[user:pass@]host:port
//	socks5h://[user:pass@]host:port
//	http://[user:pass@]host:port
//
// socks5 resolves DNS locally and sends an IP to the proxy. socks5h sends the
// hostname so the proxy resolves it. The two schemes are distinct.
package proxy

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/base64"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	xproxy "golang.org/x/net/proxy"
)

const (
	SchemeSOCKS5  = "socks5"
	SchemeSOCKS5H = "socks5h"
	SchemeHTTP    = "http"

	DefaultTimeout = 30 * time.Second
)

// DialFunc is a context-aware dial function compatible with net.Dialer.DialContext.
type DialFunc func(ctx context.Context, network, address string) (net.Conn, error)

// ContextDialer adapts DialFunc to the DialContext method used by database
// drivers, MongoDB, and SQL Server.
type ContextDialer struct {
	Dial DialFunc
}

func (d ContextDialer) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	if d.Dial == nil {
		return nil, fmt.Errorf("proxy: nil dialer")
	}
	return d.Dial(ctx, network, address)
}

// Parse validates an instance proxy string.
// Empty or whitespace-only input means "no instance proxy" and returns (nil, nil).
func Parse(raw string) (*url.URL, error) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return nil, nil
	}
	u, err := url.Parse(v)
	if err != nil {
		return nil, fmt.Errorf("proxy: invalid URL")
	}
	scheme := strings.ToLower(strings.TrimSpace(u.Scheme))
	switch scheme {
	case SchemeSOCKS5, SchemeSOCKS5H, SchemeHTTP:
	default:
		if scheme == "" {
			return nil, fmt.Errorf("proxy: scheme is required (use socks5, socks5h or http)")
		}
		return nil, fmt.Errorf("proxy: unsupported scheme %q (use socks5, socks5h or http)", scheme)
	}
	if strings.TrimSpace(u.Hostname()) == "" {
		return nil, fmt.Errorf("proxy: host is required")
	}
	port := strings.TrimSpace(u.Port())
	if port == "" {
		return nil, fmt.Errorf("proxy: port is required")
	}
	n, err := strconv.Atoi(port)
	if err != nil || n <= 0 || n > 65535 {
		return nil, fmt.Errorf("proxy: invalid port")
	}
	if strings.TrimSpace(u.Path) != "" && u.Path != "/" {
		return nil, fmt.Errorf("proxy: unexpected path in %q", Redact(v))
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return nil, fmt.Errorf("proxy: unexpected query or fragment in %q", Redact(v))
	}
	if u.User != nil && strings.TrimSpace(u.User.Username()) == "" {
		return nil, fmt.Errorf("proxy: username is required when userinfo is present")
	}
	u.Scheme = scheme
	u.Path = ""
	u.RawPath = ""
	return u, nil
}

// Normalize returns the canonical proxy string ("" when unset).
// Userinfo is preserved exactly as configured.
func Normalize(raw string) (string, error) {
	u, err := Parse(raw)
	if err != nil {
		return "", err
	}
	if u == nil {
		return "", nil
	}
	return canonical(u), nil
}

func canonical(u *url.URL) string {
	var b strings.Builder
	b.WriteString(u.Scheme)
	b.WriteString("://")
	if u.User != nil {
		b.WriteString(u.User.String())
		b.WriteByte('@')
	}
	b.WriteString(u.Host)
	return b.String()
}

// Redact is the only printable form of a proxy URL. Passwords are never included.
// socks5://user:secret@host:1080 -> socks5://user@host:1080
// socks5://host:1080 -> socks5://host:1080
func Redact(raw string) string {
	v := strings.TrimSpace(raw)
	if v == "" {
		return ""
	}
	u, err := url.Parse(v)
	if err != nil {
		return "<invalid proxy>"
	}
	scheme := strings.ToLower(strings.TrimSpace(u.Scheme))
	host := u.Host
	if host == "" {
		host = u.Path
	}
	if u.User == nil {
		if scheme == "" {
			return host
		}
		return scheme + "://" + host
	}
	return scheme + "://" + u.User.Username() + "@" + host
}

// RedactURL is Redact for an already parsed URL.
func RedactURL(u *url.URL) string {
	if u == nil {
		return ""
	}
	return Redact(u.String())
}

// DialContext builds a dialer for one instance.
// Empty proxy returns a plain net.Dialer. socks5/socks5h dial through SOCKS
// (local vs remote DNS). http uses HTTP CONNECT, with Proxy-Authorization when
// userinfo is present.
func DialContext(proxyRaw string, timeout time.Duration) (DialFunc, error) {
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	base := &net.Dialer{Timeout: timeout, KeepAlive: 30 * time.Second}
	u, err := Parse(proxyRaw)
	if err != nil {
		return nil, err
	}
	if u == nil {
		return base.DialContext, nil
	}
	switch u.Scheme {
	case SchemeSOCKS5, SchemeSOCKS5H:
		sd, err := socksDialer(u, base)
		if err != nil {
			return nil, err
		}
		localDNS := u.Scheme == SchemeSOCKS5
		return func(ctx context.Context, network, address string) (net.Conn, error) {
			target := address
			if localDNS {
				resolved, rerr := resolveLocal(ctx, address)
				if rerr != nil {
					return nil, rerr
				}
				target = resolved
			}
			return dialSOCKS(ctx, sd, network, target)
		}, nil
	case SchemeHTTP:
		return func(ctx context.Context, network, address string) (net.Conn, error) {
			return dialHTTPConnect(ctx, base, u, network, address)
		}, nil
	default:
		return nil, fmt.Errorf("proxy: unsupported scheme %q", u.Scheme)
	}
}

func socksDialer(u *url.URL, base *net.Dialer) (xproxy.Dialer, error) {
	var auth *xproxy.Auth
	if u.User != nil {
		pass, _ := u.User.Password()
		auth = &xproxy.Auth{User: u.User.Username(), Password: pass}
	}
	sd, err := xproxy.SOCKS5("tcp", u.Host, auth, base)
	if err != nil {
		return nil, fmt.Errorf("proxy %s: %w", RedactURL(u), err)
	}
	return sd, nil
}

func resolveLocal(ctx context.Context, address string) (string, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return "", err
	}
	if net.ParseIP(host) != nil {
		return address, nil
	}
	ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return "", err
	}
	if len(ips) == 0 {
		return "", fmt.Errorf("proxy: no address for host")
	}
	return net.JoinHostPort(ips[0].IP.String(), port), nil
}

func dialSOCKS(ctx context.Context, d xproxy.Dialer, network, address string) (net.Conn, error) {
	if cd, ok := d.(xproxy.ContextDialer); ok {
		return cd.DialContext(ctx, network, address)
	}
	type result struct {
		c   net.Conn
		err error
	}
	ch := make(chan result, 1)
	go func() {
		c, err := d.Dial(network, address)
		ch <- result{c: c, err: err}
	}()
	select {
	case <-ctx.Done():
		go func() {
			r := <-ch
			if r.c != nil {
				_ = r.c.Close()
			}
		}()
		return nil, ctx.Err()
	case r := <-ch:
		return r.c, r.err
	}
}

func dialHTTPConnect(ctx context.Context, base *net.Dialer, u *url.URL, network, address string) (net.Conn, error) {
	if network != "tcp" && network != "tcp4" && network != "tcp6" {
		return nil, fmt.Errorf("proxy: http CONNECT supports tcp only, got %q", network)
	}
	conn, err := base.DialContext(ctx, "tcp", u.Host)
	if err != nil {
		return nil, fmt.Errorf("proxy %s: %w", RedactURL(u), err)
	}
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	} else if base.Timeout > 0 {
		_ = conn.SetDeadline(time.Now().Add(base.Timeout))
	}
	req := &http.Request{
		Method: http.MethodConnect,
		URL:    &url.URL{Opaque: address},
		Host:   address,
		Header: make(http.Header),
	}
	if u.User != nil {
		pass, _ := u.User.Password()
		cred := base64.StdEncoding.EncodeToString([]byte(u.User.Username() + ":" + pass))
		req.Header.Set("Proxy-Authorization", "Basic "+cred)
	}
	if err := req.Write(conn); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("proxy %s: CONNECT write failed", RedactURL(u))
	}
	br := bufio.NewReader(conn)
	res, err := http.ReadResponse(br, req)
	if err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("proxy %s: CONNECT read failed", RedactURL(u))
	}
	if res.Body != nil {
		_ = res.Body.Close()
	}
	if res.StatusCode != http.StatusOK {
		_ = conn.Close()
		return nil, fmt.Errorf("proxy %s: CONNECT %s: %s", RedactURL(u), address, res.Status)
	}
	_ = conn.SetDeadline(time.Time{})
	if br.Buffered() > 0 {
		return &bufferedConn{Conn: conn, r: br}, nil
	}
	return conn, nil
}

type bufferedConn struct {
	net.Conn
	r *bufio.Reader
}

func (c *bufferedConn) Read(p []byte) (int, error) { return c.r.Read(p) }

// ApplyTransport points an existing transport at the instance proxy.
// Empty proxy leaves the transport untouched so http.ProxyFromEnvironment stays.
// A set proxy uses http.ProxyURL. DialContext is left alone so traffic is not
// proxied twice. Go's Transport already speaks http, socks5 and socks5h.
func ApplyTransport(tr *http.Transport, proxyRaw string) error {
	if tr == nil {
		return fmt.Errorf("proxy: nil transport")
	}
	u, err := Parse(proxyRaw)
	if err != nil {
		return err
	}
	if u == nil {
		return nil
	}
	tr.Proxy = http.ProxyURL(u)
	return nil
}

// ProxyFunc returns a func for http.Transport.Proxy or rest.Config.Proxy.
// Empty proxy returns nil so callers keep environment behaviour.
func ProxyFunc(proxyRaw string) (func(*http.Request) (*url.URL, error), error) {
	u, err := Parse(proxyRaw)
	if err != nil {
		return nil, err
	}
	if u == nil {
		return nil, nil
	}
	return http.ProxyURL(u), nil
}

// NewTransport builds the shared HTTP transport shape: environment proxies by
// default, instance proxy when set, optional insecure TLS and forced HTTP/1.1.
func NewTransport(proxyRaw string, tlsInsecure, forceHTTP1 bool) (*http.Transport, error) {
	u, err := Parse(proxyRaw)
	if err != nil {
		return nil, err
	}
	tr := &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{
			Timeout:   10 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		MaxIdleConns:          100,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
		ForceAttemptHTTP2:     !forceHTTP1,
	}
	if forceHTTP1 {
		tr.TLSNextProto = map[string]func(authority string, c *tls.Conn) http.RoundTripper{}
	}
	if tlsInsecure {
		tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: true} //nolint:gosec // LAN self-signed endpoints
	}
	if u != nil {
		tr.Proxy = http.ProxyURL(u)
	}
	return tr, nil
}

// HTTPClient builds a client for one instance. timeout <= 0 means no overall
// client timeout.
func HTTPClient(proxyRaw string, tlsInsecure, forceHTTP1 bool, timeout time.Duration) (*http.Client, error) {
	tr, err := NewTransport(proxyRaw, tlsInsecure, forceHTTP1)
	if err != nil {
		return nil, err
	}
	c := &http.Client{Transport: tr}
	if timeout > 0 {
		c.Timeout = timeout
	}
	return c, nil
}

// MustDialer is DialContext with DefaultTimeout. Callers that already validated
// the proxy at load time can ignore the error; it is still returned.
func MustDialer(proxyRaw string) (DialFunc, error) {
	return DialContext(proxyRaw, DefaultTimeout)
}
