// Package sqlclient is the shared engine for the pgsql, mysql and sqlserver modules: connection
// pooling keyed by instance, a read-only statement guard, argument binding (never string
// interpolation), row/exec result shaping, and value normalization.
package sqlclient

import (
	"context"
	"database/sql"
	"encoding/base64"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/microsoft/go-mssqldb"

	"github.com/pcmehrdad/argo-mcp/internal/proxy"
)

// Config is the connection + policy for one instance.
type Config struct {
	ID           string
	Driver       string // "pgx" | "mysql" | "sqlserver"
	DSN          string
	AllowWrite   bool
	MaxRows      int
	QueryTimeout time.Duration
	MaxOpenConns int
	Proxy        string
	fingerprint  string
}

func (c Config) Fingerprint() string { return c.fingerprint }

// SetFingerprint is called by loaders after the config is complete.
func (c *Config) SetFingerprint(fp string) { c.fingerprint = fp }

type pool struct {
	mu sync.Mutex
	db map[string]*entry
}

type entry struct {
	db *sql.DB
	fp string
}

var pools = map[string]*pool{}

func poolFor(driver string) *pool {
	if p, ok := pools[driver]; ok {
		return p
	}
	p := &pool{db: map[string]*entry{}}
	pools[driver] = p
	return p
}

// Open returns a live *sql.DB for the instance, reusing the pooled one while the config matches.
func Open(ctx context.Context, c Config) (*sql.DB, error) {
	p := poolFor(c.Driver)
	p.mu.Lock()
	defer p.mu.Unlock()
	if e, ok := p.db[c.ID]; ok && e.fp == c.fingerprint {
		return e.db, nil
	}
	if e, ok := p.db[c.ID]; ok {
		_ = e.db.Close()
		delete(p.db, c.ID)
	}
	db, err := openDB(c)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", c.Driver, err)
	}
	maxConns := c.MaxOpenConns
	if maxConns <= 0 {
		maxConns = 4
	}
	db.SetMaxOpenConns(maxConns)
	db.SetMaxIdleConns(maxConns)
	db.SetConnMaxLifetime(30 * time.Minute)
	pingCtx, cancel := context.WithTimeout(ctx, c.QueryTimeout)
	defer cancel()
	if err := db.PingContext(pingCtx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("connect %s/%s: %w", c.Driver, c.ID, err)
	}
	p.db[c.ID] = &entry{db: db, fp: c.fingerprint}
	return db, nil
}

func openDB(c Config) (*sql.DB, error) {
	proxyRaw := strings.TrimSpace(c.Proxy)
	if proxyRaw == "" {
		return sql.Open(c.Driver, c.DSN)
	}
	timeout := c.QueryTimeout
	if timeout <= 0 {
		timeout = proxy.DefaultTimeout
	}
	dial, err := proxy.DialContext(proxyRaw, timeout)
	if err != nil {
		return nil, err
	}
	switch c.Driver {
	case "pgx":
		cfg, err := pgx.ParseConfig(c.DSN)
		if err != nil {
			return nil, err
		}
		cfg.DialFunc = pgconn.DialFunc(dial)
		return stdlib.OpenDB(*cfg), nil
	case "mysql":
		cfg, err := mysql.ParseDSN(c.DSN)
		if err != nil {
			return nil, err
		}
		cfg.DialFunc = dial
		connector, err := mysql.NewConnector(cfg)
		if err != nil {
			return nil, err
		}
		return sql.OpenDB(connector), nil
	case "sqlserver":
		connector, err := mssql.NewConnector(c.DSN)
		if err != nil {
			return nil, err
		}
		connector.Dialer = proxy.ContextDialer{Dial: dial}
		return sql.OpenDB(connector), nil
	default:
		return nil, fmt.Errorf("proxy dial is not supported for driver %q", c.Driver)
	}
}

// CloseAll is used by tests.
func CloseAll() {
	for _, p := range pools {
		p.mu.Lock()
		for k, e := range p.db {
			_ = e.db.Close()
			delete(p.db, k)
		}
		p.mu.Unlock()
	}
}

var readOnlyKeywords = map[string]bool{
	"SELECT": true, "WITH": true, "SHOW": true, "EXPLAIN": true, "DESCRIBE": true, "DESC": true,
	"VALUES": true, "TABLE": true, "PRAGMA": true,
}

var writeKeywords = map[string]bool{
	"INSERT": true, "UPDATE": true, "DELETE": true, "MERGE": true, "REPLACE": true, "UPSERT": true,
	"CREATE": true, "ALTER": true, "DROP": true, "TRUNCATE": true, "RENAME": true, "COMMENT": true,
	"GRANT": true, "REVOKE": true, "CALL": true, "DO": true, "EXEC": true, "EXECUTE": true, "SET": true,
	"COPY": true, "VACUUM": true, "ANALYZE": true, "REINDEX": true, "CLUSTER": true, "REFRESH": true,
	"LOCK": true, "LOAD": true, "HANDLER": true, "KILL": true, "RESET": true, "DISCARD": true,
	"BEGIN": true, "COMMIT": true, "ROLLBACK": true, "SAVEPOINT": true, "START": true, "USE": true,
	"PREPARE": true, "DEALLOCATE": true, "DECLARE": true, "FETCH": true, "CLOSE": true, "BACKUP": true,
	"RESTORE": true, "DBCC": true, "SHUTDOWN": true, "WAITFOR": true, "BULK": true, "REPAIR": true,
}

// Classify returns the leading keyword of a SQL statement (comments and whitespace stripped).
func Classify(sqlText string) string {
	s := stripLeadingComments(sqlText)
	if s == "" {
		return ""
	}
	end := strings.IndexFunc(s, func(r rune) bool { return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z') })
	if end < 0 {
		end = len(s)
	}
	return strings.ToUpper(s[:end])
}

func stripLeadingComments(s string) string {
	for {
		s = strings.TrimLeft(s, " \t\r\n")
		switch {
		case strings.HasPrefix(s, "--"):
			if i := strings.IndexByte(s, '\n'); i >= 0 {
				s = s[i+1:]
				continue
			}
			return ""
		case strings.HasPrefix(s, "/*"):
			if i := strings.Index(s, "*/"); i >= 0 {
				s = s[i+2:]
				continue
			}
			return ""
		case strings.HasPrefix(s, "#"):
			if i := strings.IndexByte(s, '\n'); i >= 0 {
				s = s[i+1:]
				continue
			}
			return ""
		}
		return s
	}
}

// Guard enforces the read-only policy. It returns the statement kind ("read" or "write").
func Guard(sqlText string, allowWrite bool) (string, error) {
	kw := Classify(sqlText)
	if kw == "" {
		return "", fmt.Errorf("sql is empty")
	}
	kind := "write"
	if readOnlyKeywords[kw] {
		kind = "read"
	} else if !writeKeywords[kw] {
		return "", fmt.Errorf("refusing statement starting with %q; only SELECT/WITH/SHOW/EXPLAIN/DESCRIBE are treated as reads", kw)
	}
	if kind == "read" && hiddenWrite(sqlText) {
		kind = "write"
	}
	if kind == "write" {
		if !allowWrite {
			return "", fmt.Errorf("write statement %q refused: instance is read-only (set allowWrite: true in the instance YAML)", kw)
		}
		return kind, nil
	}
	// Read statements may still smuggle a write after a semicolon.
	if hasAdditionalStatements(sqlText) && !allowWrite {
		return "", fmt.Errorf("multiple statements refused on a read-only instance")
	}
	return kind, nil
}

// ReturnsRows reports whether a statement should run through Query.
// Data-modifying statements that start with WITH, EXPLAIN, or SELECT still return rows.
func ReturnsRows(sqlText string) bool {
	return readOnlyKeywords[Classify(sqlText)]
}

func hasAdditionalStatements(s string) bool {
	for i, r := range s {
		if r == ';' && strings.TrimSpace(s[i+1:]) != "" {
			return true
		}
	}
	return false
}

// Query runs a read statement and returns rows plus metadata.
func Query(ctx context.Context, db *sql.DB, c Config, sqlText string, args []any, maxRows int) (map[string]any, error) {
	limit := maxRows
	if limit <= 0 {
		limit = c.MaxRows
	}
	if limit <= 0 {
		limit = 500
	}
	if limit > 5000 {
		limit = 5000
	}
	qctx, cancel := context.WithTimeout(ctx, c.QueryTimeout)
	defer cancel()
	start := time.Now()
	rows, finish, err := queryRows(qctx, db, c, sqlText, args)
	if err != nil {
		return nil, err
	}
	defer finish()
	cols, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0, limit)
	truncated := false
	for rows.Next() {
		if len(out) >= limit {
			truncated = true
			break
		}
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, err
		}
		row := make(map[string]any, len(cols))
		for i, col := range cols {
			row[col] = Normalize(vals[i])
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return map[string]any{
		"columns": cols, "rows": out, "row_count": len(out), "truncated": truncated,
		"max_rows": limit, "duration_ms": time.Since(start).Milliseconds(), "kind": "read",
	}, nil
}

// queryRows runs sqlText. Read-only pgsql and mysql instances use a READ ONLY
// transaction so a custom dsn cannot skip the session guard. SQL Server rejects
// sql.TxOptions.ReadOnly, so that driver relies on Guard.
func queryRows(ctx context.Context, db *sql.DB, c Config, sqlText string, args []any) (*sql.Rows, func(), error) {
	if c.AllowWrite || (c.Driver != "pgx" && c.Driver != "mysql") {
		rows, err := db.QueryContext(ctx, sqlText, args...)
		if err != nil {
			return nil, func() {}, err
		}
		return rows, func() { _ = rows.Close() }, nil
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		return nil, func() {}, err
	}
	tx, err := conn.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		_ = conn.Close()
		return nil, func() {}, err
	}
	rows, err := tx.QueryContext(ctx, sqlText, args...)
	if err != nil {
		_ = tx.Rollback()
		_ = conn.Close()
		return nil, func() {}, err
	}
	return rows, func() {
		_ = rows.Close()
		_ = tx.Rollback()
		_ = conn.Close()
	}, nil
}

// Exec runs a write statement (only enabled by allowWrite).
func Exec(ctx context.Context, db *sql.DB, c Config, sqlText string, args []any) (map[string]any, error) {
	qctx, cancel := context.WithTimeout(ctx, c.QueryTimeout)
	defer cancel()
	start := time.Now()
	res, err := db.ExecContext(qctx, sqlText, args...)
	if err != nil {
		return nil, err
	}
	affected, _ := res.RowsAffected()
	lastID, _ := res.LastInsertId()
	return map[string]any{
		"rows_affected": affected, "last_insert_id": lastID,
		"duration_ms": time.Since(start).Milliseconds(), "kind": "write",
	}, nil
}

// Normalize converts driver values into JSON-safe values.
func Normalize(v any) any {
	switch t := v.(type) {
	case nil:
		return nil
	case []byte:
		if utf8.Valid(t) {
			return string(t)
		}
		return base64.StdEncoding.EncodeToString(t)
	case time.Time:
		return t.UTC().Format(time.RFC3339Nano)
	case int64, float64, bool, string:
		return t
	case int, int32, uint32, uint64, float32:
		return t
	}
	s := fmt.Sprint(v)
	// pgx returns pgtype.Numeric and friends as structs; their String() is the decimal text.
	if strings.Contains(s, "&{") || strings.Contains(s, "{NaN") {
		return s
	}
	return s
}

// Describe limits are applied by callers via max_rows.
func Describe(c Config) map[string]any {
	return map[string]any{
		"driver": c.Driver, "allow_write": c.AllowWrite, "max_rows": c.MaxRows,
		"query_timeout_ms": c.QueryTimeout.Milliseconds(),
	}
}
