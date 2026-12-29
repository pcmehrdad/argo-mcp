package proxy

import (
	"bufio"
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestParseEmpty(t *testing.T) {
	for _, in := range []string{"", "  ", "\t"} {
		u, err := Parse(in)
		if err != nil || u != nil {
			t.Fatalf("Parse(%q) = %v, %v; want nil, nil", in, u, err)
		}
		n, err := Normalize(in)
		if err != nil || n != "" {
			t.Fatalf("Normalize(%q) = %q, %v", in, n, err)
		}
	}
}

func TestParseAccepted(t *testing.T) {
	cases := []string{
		"socks5://user:pass@127.0.0.1:1080",
		"socks5://127.0.0.1:1080",
		"socks5h://user:pass@proxy.example:1080",
		"socks5h://proxy.example:1080",
		"http://user:pass@127.0.0.1:8080",
		"http://127.0.0.1:8080",
		"SOCKS5://Host.Example:1080",
		"  http://127.0.0.1:3128  ",
	}
	for _, in := range cases {
		u, err := Parse(in)
		if err != nil {
			t.Fatalf("Parse(%q): %v", in, err)
		}
		if u.Scheme != strings.ToLower(strings.SplitN(strings.TrimSpace(in), ":", 2)[0]) {
			t.Fatalf("scheme not lowercased: %q -> %q", in, u.Scheme)
		}
		if u.Hostname() == "" {
			t.Fatalf("missing host for %q", in)
		}
	}
}

func TestParseSocksSchemesStayDistinct(t *testing.T) {
	a, err := Parse("socks5://127.0.0.1:1080")
	if err != nil {
		t.Fatal(err)
	}
	b, err := Parse("socks5h://127.0.0.1:1080")
	if err != nil {
		t.Fatal(err)
	}
	if a.Scheme != "socks5" || b.Scheme != "socks5h" {
		t.Fatalf("schemes collapsed: %s vs %s", a.Scheme, b.Scheme)
	}
	na, _ := Normalize("socks5://127.0.0.1:1080")
	nb, _ := Normalize("socks5h://127.0.0.1:1080")
	if na == nb {
		t.Fatal("normalized socks5 and socks5h must differ")
	}
}

func TestParseRejects(t *testing.T) {
	for _, in := range []string{
		"https://127.0.0.1:443",
		"socks4://127.0.0.1:1080",
		"socks://127.0.0.1:1080",
		"127.0.0.1:1080",
		"ftp://127.0.0.1:21",
		"http://",
		"http://:8080",
		"socks5://127.0.0.1",
		"not a url ::::",
	} {
		if _, err := Parse(in); err == nil {
			t.Fatalf("Parse(%q) should fail", in)
		}
	}
}

func TestRedactPassword(t *testing.T) {
	got := Redact("socks5://user:secret@host:1080")
	if got != "socks5://user@host:1080" {
		t.Fatalf("Redact = %q", got)
	}
	if strings.Contains(got, "secret") {
		t.Fatal("password leaked")
	}
	if Redact("http://127.0.0.1:8080") != "http://127.0.0.1:8080" {
		t.Fatalf("no-userinfo redact: %q", Redact("http://127.0.0.1:8080"))
	}
	if Redact("SOCKS5H://User:pw@h:1") != "socks5h://User@h:1" {
		t.Fatalf("scheme/user redact: %q", Redact("SOCKS5H://User:pw@h:1"))
	}
}

func TestApplyTransport(t *testing.T) {
	if err := ApplyTransport(nil, "http://127.0.0.1:8080"); err == nil {
		t.Fatal("nil transport must error")
	}
	tr := &http.Transport{Proxy: http.ProxyFromEnvironment}
	if err := ApplyTransport(tr, ""); err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequest(http.MethodGet, "http://example.com/", nil)
	// empty proxy must leave ProxyFromEnvironment in place
	if tr.Proxy == nil {
		t.Fatal("empty proxy must not clear Proxy")
	}
	if err := ApplyTransport(tr, "http://user:secret@127.0.0.1:8080"); err != nil {
		t.Fatal(err)
	}
	u, err := tr.Proxy(req)
	if err != nil || u == nil || u.Host != "127.0.0.1:8080" {
		t.Fatalf("Proxy = %v, %v", u, err)
	}

	tr5 := &http.Transport{Proxy: http.ProxyFromEnvironment}
	if err := ApplyTransport(tr5, "socks5://127.0.0.1:1080"); err != nil {
		t.Fatal(err)
	}
	if tr5.Proxy != nil {
		t.Fatal("socks5 must not use Transport.Proxy; Go maps socks5 to socks5h")
	}
	if tr5.DialContext == nil {
		t.Fatal("socks5 must install DialContext")
	}

	trH := &http.Transport{Proxy: http.ProxyFromEnvironment}
	if err := ApplyTransport(trH, "socks5h://127.0.0.1:1080"); err != nil {
		t.Fatal(err)
	}
	uh, err := trH.Proxy(req)
	if err != nil || uh == nil || uh.Scheme != "socks5h" {
		t.Fatalf("socks5h Proxy = %v, %v", uh, err)
	}
}

func TestDialHTTPConnectAndAuth(t *testing.T) {
	origin, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer origin.Close()
	go func() {
		c, err := origin.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		_, _ = c.Write([]byte("pong"))
	}()

	var sawAuth string
	proxyLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer proxyLn.Close()
	go serveHTTPConnect(proxyLn, origin.Addr().String(), &sawAuth)

	proxyURL := "http://alice:s3cret@" + proxyLn.Addr().String()
	dial, err := DialContext(proxyURL, 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	conn, err := dial(ctx, "tcp", origin.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	buf := make([]byte, 4)
	if _, err := io.ReadFull(conn, buf); err != nil {
		t.Fatal(err)
	}
	if string(buf) != "pong" {
		t.Fatalf("got %q", buf)
	}
	want := "Basic " + base64.StdEncoding.EncodeToString([]byte("alice:s3cret"))
	if sawAuth != want {
		t.Fatalf("Proxy-Authorization = %q, want %q", sawAuth, want)
	}
}

func serveHTTPConnect(ln net.Listener, origin string, sawAuth *string) {
	c, err := ln.Accept()
	if err != nil {
		return
	}
	defer c.Close()
	br := bufio.NewReader(c)
	req, err := http.ReadRequest(br)
	if err != nil {
		return
	}
	*sawAuth = req.Header.Get("Proxy-Authorization")
	if req.Method != http.MethodConnect {
		_, _ = io.WriteString(c, "HTTP/1.1 405 Method Not Allowed\r\n\r\n")
		return
	}
	up, err := net.Dial("tcp", origin)
	if err != nil {
		_, _ = io.WriteString(c, "HTTP/1.1 502 Bad Gateway\r\n\r\n")
		return
	}
	defer up.Close()
	_, _ = io.WriteString(c, "HTTP/1.1 200 Connection Established\r\n\r\n")
	go io.Copy(up, br)
	_, _ = io.Copy(c, up)
}

func TestDialSOCKS5LocalVsRemoteDNS(t *testing.T) {
	origin, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer origin.Close()
	go func() {
		for {
			c, err := origin.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				_, _ = c.Write([]byte("ok"))
			}(c)
		}
	}()

	socksLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer socksLn.Close()

	var mu sync.Mutex
	var atyps []byte
	go serveSOCKS5(socksLn, origin.Addr().String(), &mu, &atyps)

	_, originPort, _ := net.SplitHostPort(origin.Addr().String())
	target := net.JoinHostPort("localhost", originPort)

	dial5, err := DialContext("socks5://"+socksLn.Addr().String(), 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	dialH, err := DialContext("socks5h://"+socksLn.Addr().String(), 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	c1, err := dial5(ctx, "tcp", target)
	if err != nil {
		t.Fatal(err)
	}
	c1.Close()
	c2, err := dialH(ctx, "tcp", target)
	if err != nil {
		t.Fatal(err)
	}
	c2.Close()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(atyps)
		mu.Unlock()
		if n >= 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(atyps) < 2 {
		t.Fatalf("socks server saw %d connects", len(atyps))
	}
	if atyps[0] != 0x01 && atyps[0] != 0x04 {
		t.Fatalf("socks5 should send an IP, atyp=%d", atyps[0])
	}
	if atyps[1] != 0x03 {
		t.Fatalf("socks5h should send a hostname, atyp=%d", atyps[1])
	}
}

func serveSOCKS5(ln net.Listener, origin string, mu *sync.Mutex, atyps *[]byte) {
	for {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		go handleSOCKS5(c, origin, mu, atyps)
	}
}

func handleSOCKS5(c net.Conn, origin string, mu *sync.Mutex, atyps *[]byte) {
	defer c.Close()
	hdr := make([]byte, 2)
	if _, err := io.ReadFull(c, hdr); err != nil {
		return
	}
	nmethods := int(hdr[1])
	methods := make([]byte, nmethods)
	if _, err := io.ReadFull(c, methods); err != nil {
		return
	}
	if _, err := c.Write([]byte{0x05, 0x00}); err != nil {
		return
	}
	req := make([]byte, 4)
	if _, err := io.ReadFull(c, req); err != nil {
		return
	}
	atyp := req[3]
	mu.Lock()
	*atyps = append(*atyps, atyp)
	mu.Unlock()
	switch atyp {
	case 0x01:
		if _, err := io.ReadFull(c, make([]byte, 4+2)); err != nil {
			return
		}
	case 0x04:
		if _, err := io.ReadFull(c, make([]byte, 16+2)); err != nil {
			return
		}
	case 0x03:
		l := make([]byte, 1)
		if _, err := io.ReadFull(c, l); err != nil {
			return
		}
		if _, err := io.ReadFull(c, make([]byte, int(l[0])+2)); err != nil {
			return
		}
	default:
		return
	}
	up, err := net.Dial("tcp", origin)
	if err != nil {
		_, _ = c.Write([]byte{0x05, 0x05, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
		return
	}
	defer up.Close()
	_, _ = c.Write([]byte{0x05, 0x00, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
	go io.Copy(up, c)
	_, _ = io.Copy(c, up)
}

func TestDialContextCancelSOCKSWithoutContextDialer(t *testing.T) {
	// Cover the fallback path by wrapping a Dial-only proxy dialer.
	started := make(chan struct{})
	block := make(chan struct{})
	d := dialOnly{fn: func(network, address string) (net.Conn, error) {
		close(started)
		<-block
		return nil, fmt.Errorf("unblocked")
	}}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := dialSOCKS(ctx, d, "tcp", "127.0.0.1:1")
		done <- err
	}()
	<-started
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("expected cancel error")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("dial did not return after cancel")
	}
	close(block)
}

type dialOnly struct {
	fn func(network, address string) (net.Conn, error)
}

func (d dialOnly) Dial(network, address string) (net.Conn, error) {
	return d.fn(network, address)
}

func TestHTTPTransportSOCKS5LocalVsRemoteDNS(t *testing.T) {
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "ok")
	}))
	defer origin.Close()

	socksLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer socksLn.Close()

	var mu sync.Mutex
	var atyps []byte
	_, originPort, _ := net.SplitHostPort(strings.TrimPrefix(origin.URL, "http://"))
	go serveSOCKS5(socksLn, net.JoinHostPort("127.0.0.1", originPort), &mu, &atyps)

	target := "http://" + net.JoinHostPort("localhost", originPort) + "/"

	c5, err := HTTPClient("socks5://"+socksLn.Addr().String(), false, false, 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	cH, err := HTTPClient("socks5h://"+socksLn.Addr().String(), false, false, 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	res5, err := c5.Get(target)
	if err != nil {
		t.Fatal(err)
	}
	res5.Body.Close()
	resH, err := cH.Get(target)
	if err != nil {
		t.Fatal(err)
	}
	resH.Body.Close()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(atyps)
		mu.Unlock()
		if n >= 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(atyps) < 2 {
		t.Fatalf("socks server saw %d connects", len(atyps))
	}
	if atyps[0] != 0x01 && atyps[0] != 0x04 {
		t.Fatalf("HTTP socks5 should send an IP, atyp=%d", atyps[0])
	}
	if atyps[1] != 0x03 {
		t.Fatalf("HTTP socks5h should send a hostname, atyp=%d", atyps[1])
	}
}

func TestDialHTTPConnectAccepts2xx(t *testing.T) {
	origin, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer origin.Close()
	go func() {
		c, err := origin.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		_, _ = c.Write([]byte("pong"))
	}()

	proxyLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer proxyLn.Close()
	go func() {
		c, err := proxyLn.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		br := bufio.NewReader(c)
		req, err := http.ReadRequest(br)
		if err != nil {
			return
		}
		up, err := net.Dial("tcp", origin.Addr().String())
		if err != nil {
			return
		}
		defer up.Close()
		_, _ = io.WriteString(c, "HTTP/1.1 201 Created\r\n\r\n")
		_ = req
		go io.Copy(up, br)
		_, _ = io.Copy(c, up)
	}()

	dial, err := DialContext("http://"+proxyLn.Addr().String(), 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	conn, err := dial(ctx, "tcp", origin.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	buf := make([]byte, 4)
	if _, err := io.ReadFull(conn, buf); err != nil {
		t.Fatal(err)
	}
	if string(buf) != "pong" {
		t.Fatalf("got %q", buf)
	}
}

func TestDialHTTPConnectCancelWithoutDeadline(t *testing.T) {
	proxyLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer proxyLn.Close()
	accepted := make(chan struct{})
	go func() {
		c, err := proxyLn.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		close(accepted)
		buf := make([]byte, 1)
		_, _ = c.Read(buf) // hang until the client closes
		time.Sleep(5 * time.Second)
	}()

	dial, err := DialContext("http://"+proxyLn.Addr().String(), 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := dial(ctx, "tcp", "127.0.0.1:9")
		done <- err
	}()
	select {
	case <-accepted:
	case <-time.After(2 * time.Second):
		t.Fatal("proxy did not accept")
	}
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("expected cancel error")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("CONNECT did not return after cancel")
	}
}

func TestDialHTTPConnectLateCancelKeepsConn(t *testing.T) {
	origin, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer origin.Close()
	go func() {
		c, err := origin.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		_, _ = c.Write([]byte("pong"))
		time.Sleep(200 * time.Millisecond)
	}()

	proxyLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer proxyLn.Close()
	var sawAuth string
	go serveHTTPConnect(proxyLn, origin.Addr().String(), &sawAuth)

	dial, err := DialContext("http://"+proxyLn.Addr().String(), 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	conn, err := dial(ctx, "tcp", origin.Addr().String())
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	defer conn.Close()
	cancel()
	buf := make([]byte, 4)
	if _, err := io.ReadFull(conn, buf); err != nil {
		t.Fatalf("cancel after CONNECT must not close the returned conn: %v", err)
	}
	if string(buf) != "pong" {
		t.Fatalf("got %q", buf)
	}
}

func TestRedactErrorLeavesBarePasswordAlone(t *testing.T) {
	err := fmt.Errorf("GET /timeout: connection refused")
	got := RedactError(err, "http://user:timeout@127.0.0.1:8080")
	if got.Error() != err.Error() {
		t.Fatalf("bare password must not rewrite unrelated words: %q", got)
	}
	leaky := fmt.Errorf("proxyconnect tcp: http://user:timeout@127.0.0.1:8080: refused")
	red := RedactError(leaky, "http://user:timeout@127.0.0.1:8080")
	if strings.Contains(red.Error(), "timeout@") || strings.Contains(red.Error(), ":timeout@") {
		t.Fatalf("userinfo password leaked: %q", red)
	}
	if !strings.Contains(red.Error(), "user@127.0.0.1:8080") {
		t.Fatalf("redacted form missing: %q", red)
	}
}

func TestDialEmptyIsDirect(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		c.Close()
	}()
	dial, err := DialContext("", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := dial(context.Background(), "tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	conn.Close()
}
