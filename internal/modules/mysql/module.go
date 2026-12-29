// Package mysql exposes MySQL/MariaDB queries through go-sql-driver/mysql. Read-only by default;
// writes require allowWrite: true in the instance YAML.
package mysql

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
	"gopkg.in/yaml.v3"

	"github.com/pcmehrdad/argo-mcp/internal/configstore"
	"github.com/pcmehrdad/argo-mcp/internal/mcputil"
	"github.com/pcmehrdad/argo-mcp/internal/proxy"
	"github.com/pcmehrdad/argo-mcp/internal/sqlclient"
)

type Credentials struct {
	ID, Label, Host, Database, Username, Password, SSLMode string
	Port                                                   int
	DSNOverride                                            string
	AllowWrite                                             bool
	MaxRows                                                int
	QueryTimeout                                           time.Duration
	MaxOpenConns                                           int
	fingerprint                                            string
	Proxy                                                  string
}

type Public struct {
	ID         string `json:"id"`
	Label      string `json:"label"`
	Configured bool   `json:"configured"`
	Host       string `json:"host"`
	Port       int    `json:"port"`
	Database   string `json:"database"`
	Username   string `json:"username"`
	AllowWrite bool   `json:"allowWrite"`
}

type fileDoc struct {
	ID             string `yaml:"id"`
	Enabled        *bool  `yaml:"enabled"`
	Label          string `yaml:"label"`
	Host           string `yaml:"host"`
	Port           int    `yaml:"port"`
	Database       string `yaml:"database"`
	Username       string `yaml:"username"`
	Password       string `yaml:"password"`
	SSLMode        string `yaml:"sslMode"`
	DSN            string `yaml:"dsn"`
	AllowWrite     *bool  `yaml:"allowWrite"`
	MaxRows        int    `yaml:"maxRows"`
	QueryTimeoutMs int    `yaml:"queryTimeoutMs"`
	MaxOpenConns   int    `yaml:"maxOpenConns"`
	Proxy          string `yaml:"proxy"`
}

var cache *configstore.Cache[Credentials]

func Init(configRoot string) {
	cache = configstore.NewCache(filepath.Join(configRoot, "mysql"), 2*time.Second, loadAll)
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
			configstore.SkipWarn("mysql", path, err)
			continue
		}
		var doc fileDoc
		if err := yaml.Unmarshal(raw, &doc); err != nil {
			configstore.SkipWarn("mysql", path, fmt.Errorf("yaml: %w", err))
			continue
		}
		if doc.ID == "" {
			configstore.SkipWarn("mysql", path, fmt.Errorf("id is required"))
			continue
		}
		if prev, ok := seen[doc.ID]; ok {
			configstore.DuplicateIDWarn("mysql", doc.ID, prev, path)
			continue
		}
		if doc.Enabled != nil && !*doc.Enabled {
			continue
		}
		proxyURL, perr := proxy.Normalize(doc.Proxy)
		if perr != nil {
			configstore.SkipWarn("mysql", path, perr)
			continue
		}
		c := Credentials{
			ID: doc.ID, Host: strings.TrimSpace(doc.Host), Port: doc.Port,
			Database: strings.TrimSpace(doc.Database), Username: strings.TrimSpace(doc.Username),
			Password: doc.Password, SSLMode: strings.TrimSpace(doc.SSLMode),
			DSNOverride: strings.TrimSpace(doc.DSN), MaxRows: doc.MaxRows,
			MaxOpenConns: doc.MaxOpenConns,
			Proxy:        proxyURL}
		if doc.AllowWrite != nil {
			c.AllowWrite = *doc.AllowWrite
		}
		if c.Port == 0 {
			c.Port = 3306
		}
		c.QueryTimeout = time.Duration(doc.QueryTimeoutMs) * time.Millisecond
		if c.QueryTimeout <= 0 {
			c.QueryTimeout = 30 * time.Second
		}
		if c.MaxRows <= 0 {
			c.MaxRows = 500
		}
		if doc.Label != "" {
			c.Label = strings.TrimSpace(doc.Label)
		} else {
			c.Label = doc.ID
		}
		if c.DSNOverride == "" {
			if c.Host == "" || c.Database == "" || c.Username == "" {
				configstore.SkipWarn("mysql", path, fmt.Errorf("host, database and username are required (or set dsn)"))
				continue
			}
		}
		c.fingerprint = fingerprint(c)
		c.Proxy = proxyURL
		seen[doc.ID] = path
		out = append(out, c)
	}
	return out, nil
}

func fingerprint(c Credentials) string {
	return fmt.Sprintf("%s|%d|%s|%s|%s|%s|%s|%v|%d|%d|%d|%s", c.Host, c.Port, c.Database, c.Username,
		c.Password, c.SSLMode, c.DSNOverride, c.AllowWrite, c.MaxRows, c.QueryTimeout, c.MaxOpenConns, c.Proxy)
}

// DSN builds a go-sql-driver/mysql DSN. Read-only instances also set the session variable
// transaction_read_only=1, so a bypassed guard still cannot write.
func DSN(c Credentials) string {
	if c.DSNOverride != "" {
		return c.DSNOverride
	}
	params := url.Values{}
	params.Set("parseTime", "true")
	params.Set("loc", "UTC")
	params.Set("charset", "utf8mb4")
	params.Set("interpolateParams", "false")
	switch strings.ToLower(c.SSLMode) {
	case "disable", "false", "off":
		params.Set("tls", "false")
	case "require", "true", "on":
		params.Set("tls", "true")
	case "", "prefer":
		params.Set("tls", "preferred")
	default:
		params.Set("tls", c.SSLMode)
	}
	if !c.AllowWrite {
		params.Set("sessionVariables", "transaction_read_only=1")
	}
	return fmt.Sprintf("%s:%s@tcp(%s)/%s?%s",
		c.Username, c.Password, net.JoinHostPort(c.Host, strconv.Itoa(c.Port)), c.Database, params.Encode())
}

func ListPublic() ([]Public, error) {
	all, err := cache.All()
	if err != nil {
		return nil, err
	}
	out := make([]Public, 0, len(all))
	for _, c := range all {
		out = append(out, Public{
			ID: c.ID, Label: c.Label, Configured: true, Host: c.Host, Port: c.Port,
			Database: c.Database, Username: c.Username, AllowWrite: c.AllowWrite,
		})
	}
	return out, nil
}

func resolve(id string) (sqlclient.Config, error) {
	all, err := cache.All()
	if err != nil {
		return sqlclient.Config{}, err
	}
	for _, c := range all {
		if c.ID == id {
			cfg := sqlclient.Config{
				ID: c.ID, Driver: "mysql", DSN: DSN(c), AllowWrite: c.AllowWrite,
				MaxRows: c.MaxRows, QueryTimeout: c.QueryTimeout, MaxOpenConns: c.MaxOpenConns,
				Proxy: c.Proxy,
			}
			cfg.SetFingerprint(c.fingerprint)
			return cfg, nil
		}
	}
	return sqlclient.Config{}, fmt.Errorf("Unknown mysql instance: %s. Add configs/mcp/mysql/%s.yaml", id, id)
}

func Register(s *server.MCPServer) {
	s.AddTool(mcp.NewTool("mysql_query",
		mcp.WithDescription("Run one SQL statement on MySQL/MariaDB. Read-only by default (SELECT/WITH/SHOW/EXPLAIN/DESCRIBE); writes (INSERT/UPDATE/DELETE/DDL) only work on instances with allowWrite: true. Read-only instances also refuse data-modifying CTEs, EXPLAIN of writes, and SELECT INTO, and run reads in a READ ONLY transaction. Bind values with ? placeholders in args — never interpolate strings. Results are capped by max_rows (default 500)."),
		mcp.WithString("instance_id", mcp.Required(), mcp.Description("mysql id from list_instances(module=\"mysql\")")),
		mcp.WithString("sql", mcp.Required(), mcp.Description("Single SQL statement")),
		mcp.WithArray("args", mcp.Description("Positional parameters bound to ? placeholders")),
		mcp.WithNumber("max_rows", mcp.Description("Row cap for this call (default from instance config, max 5000)")),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args := req.GetArguments()
		id := mcputil.ArgString(args, "instance_id")
		sqlText := mcputil.ArgString(args, "sql")
		params, err := mcputil.ArgAnySlice(args, "args")
		auditArgs := map[string]any{"instance_id": id, "sql": sqlText, "args": params}
		if err != nil {
			return mcputil.TextErr("mysql_query", auditArgs, err), nil
		}
		cfg, err := resolve(id)
		if err != nil {
			return mcputil.TextErr("mysql_query", auditArgs, err), nil
		}
		kind, err := sqlclient.Guard(sqlText, cfg.AllowWrite)
		if err != nil {
			return mcputil.TextErr("mysql_query", auditArgs, err), nil
		}
		db, err := sqlclient.Open(ctx, cfg)
		if err != nil {
			return mcputil.TextErr("mysql_query", auditArgs, err), nil
		}
		auditArgs["kind"] = kind
		var out map[string]any
		if sqlclient.ReturnsRows(sqlText) {
			out, err = sqlclient.Query(ctx, db, cfg, sqlText, params, mcputil.ArgInt(args, "max_rows", 0))
		} else {
			out, err = sqlclient.Exec(ctx, db, cfg, sqlText, params)
		}
		if err != nil {
			return mcputil.TextErr("mysql_query", auditArgs, err), nil
		}
		out["instance_id"] = id
		return mcputil.TextOK("mysql_query", auditArgs, out), nil
	})
}
