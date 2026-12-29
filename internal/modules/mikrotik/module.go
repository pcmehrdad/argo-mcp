package mikrotik

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/go-routeros/routeros/v3"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
	"gopkg.in/yaml.v3"

	"github.com/pcmehrdad/argo-mcp/internal/configstore"
	"github.com/pcmehrdad/argo-mcp/internal/mcputil"
	mt "github.com/pcmehrdad/argo-mcp/internal/mikrotik"
	"github.com/pcmehrdad/argo-mcp/internal/proxy"
)

type Credentials struct {
	ID, Label, Host, User, Password string
	Port                            int
	TLS, TLSInsecure                bool
	Timeout                         time.Duration
	Proxy                           string
}

type Public struct {
	ID         string `json:"id"`
	Label      string `json:"label"`
	Configured bool   `json:"configured"`
	Host       string `json:"host"`
	Port       int    `json:"port"`
	TLS        bool   `json:"tls"`
}

type fileDoc struct {
	ID          string `yaml:"id"`
	Enabled     *bool  `yaml:"enabled"`
	Label       string `yaml:"label"`
	Host        string `yaml:"host"`
	Port        int    `yaml:"port"`
	User        string `yaml:"user"`
	Password    string `yaml:"password"`
	TLS         bool   `yaml:"tls"`
	TLSInsecure *bool  `yaml:"tlsInsecure"`
	TimeoutMs   int    `yaml:"timeoutMs"`
	Proxy       string `yaml:"proxy"`
}

var cache *configstore.Cache[Credentials]

// pool keeps one live client per instance for speed (mutex per instance).
type pooled struct {
	mu    sync.Mutex
	cli   *routeros.Client
	addr  string
	user  string
	pass  string
	tls   bool
	insec bool
	proxy string
}

var (
	poolMu sync.Mutex
	pool   = map[string]*pooled{}
)

func Init(configRoot string) {
	cache = configstore.NewCache(filepath.Join(configRoot, "mikrotik"), 2*time.Second, loadAll)
}

func loadAll(dir string) ([]Credentials, error) {
	files, err := configstore.ListYAML(dir)
	if err != nil {
		return nil, err
	}
	out := make([]Credentials, 0, len(files))
	seen := map[string]string{}
	for _, path := range files {
		raw, err := os.ReadFile(path)
		if err != nil {
			configstore.SkipWarn("mikrotik", path, err)
			continue
		}
		var doc fileDoc
		if err := yaml.Unmarshal(raw, &doc); err != nil {
			configstore.SkipWarn("mikrotik", path, fmt.Errorf("yaml: %w", err))
			continue
		}
		if doc.ID == "" {
			configstore.SkipWarn("mikrotik", path, fmt.Errorf("id is required"))
			continue
		}
		if doc.Enabled != nil && !*doc.Enabled {
			continue
		}
		proxyURL, perr := proxy.Normalize(doc.Proxy)
		if perr != nil {
			configstore.SkipWarn("mikrotik", path, perr)
			continue
		}
		if prev, ok := seen[doc.ID]; ok {
			configstore.DuplicateIDWarn("mikrotik", doc.ID, prev, path)
			continue
		}
		host := strings.TrimSpace(doc.Host)
		user := strings.TrimSpace(doc.User)
		if host == "" || user == "" || doc.Password == "" {
			configstore.SkipWarn("mikrotik", path, fmt.Errorf("host, user, and password are required"))
			continue
		}
		if doc.Port < 1 || doc.Port > 65535 {
			configstore.SkipWarn("mikrotik", path, fmt.Errorf("port is required"))
			continue
		}
		timeout := doc.TimeoutMs
		if timeout <= 0 {
			timeout = 10_000
		}
		tlsInsecure := false
		if doc.TLSInsecure != nil {
			tlsInsecure = *doc.TLSInsecure
		}
		label := strings.TrimSpace(doc.Label)
		if label == "" {
			label = doc.ID
		}
		seen[doc.ID] = path
		out = append(out, Credentials{
			ID: doc.ID, Label: label, Host: host, Port: doc.Port, User: user, Password: doc.Password,
			TLS: doc.TLS, TLSInsecure: tlsInsecure, Timeout: time.Duration(timeout) * time.Millisecond,
			Proxy: proxyURL})
	}
	return out, nil
}

func ListPublic() ([]Public, error) {
	all, err := cache.All()
	if err != nil {
		return nil, err
	}
	out := make([]Public, 0, len(all))
	for _, c := range all {
		out = append(out, Public{ID: c.ID, Label: c.Label, Configured: true, Host: c.Host, Port: c.Port, TLS: c.TLS})
	}
	return out, nil
}

func resolve(id string) (Credentials, error) {
	all, err := cache.All()
	if err != nil {
		return Credentials{}, err
	}
	for _, c := range all {
		if c.ID == id {
			return c, nil
		}
	}
	return Credentials{}, fmt.Errorf("Unknown MikroTik instance: %s. Add configs/mcp/mikrotik/%s.yaml", id, id)
}

func getPool(creds Credentials) *pooled {
	addr := fmt.Sprintf("%s:%d", creds.Host, creds.Port)

	poolMu.Lock()
	p, ok := pool[creds.ID]
	if !ok {
		p = &pooled{}
		pool[creds.ID] = p
	}
	poolMu.Unlock()

	p.mu.Lock()
	defer p.mu.Unlock()
	changed := p.addr != addr || p.user != creds.User || p.pass != creds.Password || p.tls != creds.TLS || p.insec != creds.TLSInsecure || p.proxy != creds.Proxy
	p.addr = addr
	p.user = creds.User
	p.pass = creds.Password
	p.tls = creds.TLS
	p.insec = creds.TLSInsecure
	p.proxy = creds.Proxy
	if changed && p.cli != nil {
		p.cli.Close()
		p.cli = nil
	}
	return p
}

func dialRouterOS(addr, user, pass string, useTLS, insecure bool, proxyRaw string, timeout time.Duration) (*routeros.Client, error) {
	if strings.TrimSpace(proxyRaw) == "" {
		if useTLS {
			cfg := &tls.Config{InsecureSkipVerify: insecure} //nolint:gosec
			return routeros.DialTLSTimeout(addr, user, pass, cfg, timeout)
		}
		return routeros.DialTimeout(addr, user, pass, timeout)
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	dial, err := proxy.DialContext(proxyRaw, timeout)
	if err != nil {
		return nil, err
	}
	conn, err := dial(ctx, "tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("could not connect to router os: %w", err)
	}
	if useTLS {
		host, _, splitErr := net.SplitHostPort(addr)
		if splitErr != nil {
			host = addr
		}
		cfg := &tls.Config{InsecureSkipVerify: insecure, ServerName: host} //nolint:gosec
		tlsConn := tls.Client(conn, cfg)
		if err := tlsConn.HandshakeContext(ctx); err != nil {
			_ = conn.Close()
			return nil, fmt.Errorf("could not connect to router os: %w", err)
		}
		conn = tlsConn
	}
	cli, err := routeros.NewClient(conn)
	if err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("could not connect to router os: %w", err)
	}
	if err := cli.LoginContext(ctx, user, pass); err != nil {
		_ = cli.Close()
		return nil, fmt.Errorf("could not login: %w", err)
	}
	return cli, nil
}

func (p *pooled) dialLocked(timeout time.Duration) error {
	if p.cli != nil {
		p.cli.Close()
		p.cli = nil
	}
	var (
		cli *routeros.Client
		err error
	)
	cli, err = dialRouterOS(p.addr, p.user, p.pass, p.tls, p.insec, p.proxy, timeout)
	if err != nil {
		return err
	}
	p.cli = cli
	// Async mode is required for RunArgsContext to honor per-command deadlines.
	_ = p.cli.Async()
	return nil
}

func isTransportErr(err error) bool {
	if err == nil {
		return false
	}
	var de *routeros.DeviceError
	if errors.As(err, &de) {
		return false
	}
	var ue *routeros.UnknownReplyError
	if errors.As(err, &ue) {
		return false
	}
	msg := strings.ToLower(err.Error())
	for _, needle := range []string{
		"eof", "broken pipe", "connection reset", "i/o timeout",
		"use of closed", "connection refused", "wsarecv", "wsasend",
		"network is unreachable",
	} {
		if strings.Contains(msg, needle) {
			return true
		}
	}
	return false
}

func (p *pooled) run(timeout time.Duration, words []string) ([]map[string]string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.cli == nil {
		if err := p.dialLocked(timeout); err != nil {
			return nil, err
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	reply, err := p.cli.RunArgsContext(ctx, words)
	if err != nil {
		if ctx.Err() != nil {
			if p.cli != nil {
				p.cli.Close()
				p.cli = nil
			}
			return nil, fmt.Errorf("timeout after %s", timeout)
		}
		if !isTransportErr(err) {
			return nil, err
		}
		if dialErr := p.dialLocked(timeout); dialErr != nil {
			return nil, err
		}
		ctx2, cancel2 := context.WithTimeout(context.Background(), timeout)
		defer cancel2()
		reply, err = p.cli.RunArgsContext(ctx2, words)
		if err != nil {
			if ctx2.Err() != nil {
				if p.cli != nil {
					p.cli.Close()
					p.cli = nil
				}
				return nil, fmt.Errorf("timeout after %s", timeout)
			}
			return nil, err
		}
	}

	rows := make([]map[string]string, 0, len(reply.Re))
	for _, sen := range reply.Re {
		row := map[string]string{}
		for k, v := range sen.Map {
			row[k] = v
		}
		rows = append(rows, row)
	}
	return rows, nil
}

func apiCall(creds Credentials, command string, args []string, limit int, autoPrint bool) (words []string, rows []map[string]any, truncated bool, err error) {
	words, err = mt.PrepareWords(command, args, autoPrint)
	if err != nil {
		return nil, nil, false, err
	}
	p := getPool(creds)
	rawRows, err := p.run(creds.Timeout, words)
	if err != nil {
		return words, nil, false, fmt.Errorf("MikroTik API %s:%d [%s]: %w", creds.Host, creds.Port, strings.Join(words, " "), err)
	}
	if limit <= 0 {
		limit = 500
	}
	truncated = len(rawRows) > limit
	if truncated {
		rawRows = rawRows[:limit]
	}
	out := make([]map[string]any, 0, len(rawRows))
	for _, r := range rawRows {
		m := make(map[string]any, len(r))
		for k, v := range r {
			m[k] = v
		}
		out = append(out, m)
	}
	return words, out, truncated, nil
}

func Register(s *server.MCPServer) {
	s.AddTool(mcp.NewTool("mikrotik_api",
		mcp.WithDescription("Call the RouterOS binary API as the configured user. Bare menus auto-append /print. Catastrophic verbs are blocked."),
		mcp.WithString("instance_id", mcp.Required(), mcp.Description("Instance id from list_instances")),
		mcp.WithString("command", mcp.Required(), mcp.Description("RouterOS path or command")),
		mcp.WithArray("args", mcp.WithStringItems(), mcp.Description("Extra API words")),
		mcp.WithNumber("limit", mcp.Description("Max rows (default 500)")),
		mcp.WithBoolean("auto_print", mcp.Description("If true (default), bare menus get /print")),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args := req.GetArguments()
		instanceID := mcputil.ArgString(args, "instance_id")
		command := mcputil.ArgString(args, "command")
		extra := mcputil.ArgStringSlice(args, "args")
		limit := mcputil.ArgInt(args, "limit", 500)
		autoPrint := mcputil.ArgBool(args, "auto_print", true)
		auditArgs := map[string]any{"instance_id": instanceID, "command": command, "args": extra}
		creds, err := resolve(instanceID)
		if err != nil {
			return mcputil.TextErr("mikrotik_api", auditArgs, err), nil
		}
		words, rows, truncated, err := apiCall(creds, command, extra, limit, autoPrint)
		if err != nil {
			return mcputil.TextErr("mikrotik_api", auditArgs, err), nil
		}
		auditArgs = map[string]any{"instance_id": instanceID, "words": words, "count": len(rows), "truncated": truncated}
		return mcputil.TextOK("mikrotik_api", auditArgs, map[string]any{
			"instance_id": instanceID, "words": words, "count": len(rows), "truncated": truncated, "rows": rows,
		}), nil
	})
}
