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
	"sync"
	"sync/atomic"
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
	handedOff := false
	stop := closeOnDone(ctx, conn)
	defer func() {
		if !handedOff {
			_ = stop()
		}
	}()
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
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("proxy %s: CONNECT write failed", RedactURL(u))
	}
	br := bufio.NewReader(conn)
	res, err := http.ReadResponse(br, req)
	if err != nil {
		_ = conn.Close()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("proxy %s: CONNECT read failed", RedactURL(u))
	}
	if res.Body != nil {
		_ = res.Body.Close()
	}
	if res.StatusCode < 200 || res.StatusCode > 299 {
		_ = conn.Close()
		return nil, fmt.Errorf("proxy %s: CONNECT %s: %s", RedactURL(u), address, res.Status)
	}
	_ = conn.SetDeadline(time.Time{})
	// Disarm cancel-close before returning. A coincident cancel must not
	// close a connection the caller is about to use; if cancel already
	// closed it, fail instead of handing back a dead socket.
	if !stop() {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("proxy %s: CONNECT cancelled", RedactURL(u))
	}
	handedOff = true
	if br.Buffered() > 0 {
		return &bufferedConn{Conn: conn, r: br}, nil
	}
	return conn, nil
}

const (
	connectWatching int32 = iota
	connectReleased
	connectAborted
)

// closeOnDone closes conn when ctx is cancelled so CONNECT handshake I/O
// unblocks even if ctx has no deadline. stop is idempotent: true means the
// handshake still owns a live conn; false means cancel already closed it.
func closeOnDone(ctx context.Context, conn net.Conn) func() bool {
	var state atomic.Int32
	var once sync.Once
	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			if state.CompareAndSwap(connectWatching, connectAborted) {
				_ = conn.Close()
			}
		case <-done:
		}
	}()
	return func() bool {
		if state.CompareAndSwap(connectWatching, connectReleased) {
			once.Do(func() { close(done) })
			return true
		}
		once.Do(func() { close(done) })
		return state.Load() == connectReleased
	}
}

type bufferedConn struct {
	net.Conn
	r *bufio.Reader
}

func (c *bufferedConn) Read(p []byte) (int, error) { return c.r.Read(p) }

// ApplyTransport points an existing transport at the instance proxy.
// Empty proxy leaves the transport untouched so http.ProxyFromEnvironment stays.
// socks5 resolves DNS locally: Proxy is cleared and DialContext dials through
// SOCKS, because Go's Transport treats socks5 the same as socks5h.
// socks5h and http use http.ProxyURL. DialContext is left alone for those
// schemes so traffic is not proxied twice.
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
	return applyURL(tr, u, DefaultTimeout)
}

func applyURL(tr *http.Transport, u *url.URL, dialTimeout time.Duration) error {
	if u.Scheme == SchemeSOCKS5 {
		dial, err := DialContext(canonical(u), dialTimeout)
		if err != nil {
			return err
		}
		tr.Proxy = nil
		tr.DialContext = dial
		return nil
	}
	tr.Proxy = http.ProxyURL(u)
	return nil
}

// ProxyFunc returns a func for http.Transport.Proxy or rest.Config.Proxy.
// Empty proxy returns nil so callers keep environment behaviour.
// socks5 returns a function that yields a nil URL: Go maps socks5 to socks5h,
// so local DNS must be done with DialContext instead of Proxy.
func ProxyFunc(proxyRaw string) (func(*http.Request) (*url.URL, error), error) {
	u, err := Parse(proxyRaw)
	if err != nil {
		return nil, err
	}
	if u == nil {
		return nil, nil
	}
	if u.Scheme == SchemeSOCKS5 {
		return func(*http.Request) (*url.URL, error) { return nil, nil }, nil
	}
	return http.ProxyURL(u), nil
}

// RedactError replaces a configured proxy URL (and user:pass@ userinfo) in err.
// The password substring alone is left untouched so short secrets cannot wipe
// unrelated words out of the message.
func RedactError(err error, proxyRaw string) error {
	if err == nil {
		return nil
	}
	raw := strings.TrimSpace(proxyRaw)
	if raw == "" {
		return err
	}
	msg := err.Error()
	red := Redact(raw)
	for _, s := range []string{raw} {
		if s != "" && strings.Contains(msg, s) {
			msg = strings.ReplaceAll(msg, s, red)
		}
	}
	if norm, nerr := Normalize(raw); nerr == nil && norm != "" && norm != raw && strings.Contains(msg, norm) {
		msg = strings.ReplaceAll(msg, norm, red)
	}
	if u, perr := Parse(raw); perr == nil && u != nil && u.User != nil {
		if pass, ok := u.User.Password(); ok && pass != "" {
			userinfo := u.User.Username() + ":" + pass + "@"
			if strings.Contains(msg, userinfo) {
				msg = strings.ReplaceAll(msg, userinfo, u.User.Username()+"@")
			}
			enc := url.UserPassword(u.User.Username(), pass).String() + "@"
			if enc != userinfo && strings.Contains(msg, enc) {
				msg = strings.ReplaceAll(msg, enc, u.User.Username()+"@")
			}
		}
	}
	if msg == err.Error() {
		return err
	}
	return fmt.Errorf("%s", msg)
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
		if err := applyURL(tr, u, 10*time.Second); err != nil {
			return nil, err
		}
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
