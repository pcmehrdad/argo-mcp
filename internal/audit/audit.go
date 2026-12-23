package audit

import (
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type Event struct {
	At    string `json:"at"`
	Tool  string `json:"tool"`
	OK    bool   `json:"ok"`
	Args  any    `json:"args,omitempty"`
	Error string `json:"error,omitempty"`
}

const (
	maxAuditBytes = 50 << 20 // 50 MiB then rotate
	auditName     = "audit.jsonl"
	auditRotated  = "audit.jsonl.1"
)

var (
	mu     sync.Mutex
	logDir string
	file   *os.File
	size   int64
)

func SetLogDir(dir string) {
	mu.Lock()
	defer mu.Unlock()
	if file != nil {
		_ = file.Close()
		file = nil
		size = 0
	}
	logDir = dir
}

// Close releases the persistent audit handle (call on shutdown).
func Close() {
	mu.Lock()
	defer mu.Unlock()
	if file != nil {
		_ = file.Close()
		file = nil
	}
}

// Write appends one JSONL line. Args are redacted; full upstream payloads must
// not be passed in. Stdout mirroring is off by default (set MCP_AUDIT_STDOUT=1)
// so Docker json-file logs do not retain secrets or flood under high QPS.
func Write(ev Event) {
	ev.Args = RedactArgs(ev.Args)
	line, err := json.Marshal(ev)
	if err != nil {
		slog.Error("audit marshal failed", "err", err)
		return
	}
	if auditStdoutEnabled() {
		slog.Info("audit", "line", string(line))
	}

	mu.Lock()
	defer mu.Unlock()
	if logDir == "" {
		return
	}
	if err := ensureLocked(); err != nil {
		slog.Error("audit open failed", "err", err)
		return
	}
	n, err := file.Write(append(line, '\n'))
	if err != nil {
		slog.Error("audit write failed", "err", err)
		_ = file.Close()
		file = nil
		return
	}
	size += int64(n)
	if size >= maxAuditBytes {
		rotateLocked()
	}
}

func auditStdoutEnabled() bool {
	v := strings.TrimSpace(os.Getenv("MCP_AUDIT_STDOUT"))
	switch strings.ToLower(v) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func ensureLocked() error {
	if file != nil {
		return nil
	}
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		return err
	}
	path := filepath.Join(logDir, auditName)
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	st, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return err
	}
	file = f
	size = st.Size()
	return nil
}

func rotateLocked() {
	if file == nil {
		return
	}
	_ = file.Close()
	file = nil
	src := filepath.Join(logDir, auditName)
	dst := filepath.Join(logDir, auditRotated)
	_ = os.Remove(dst)
	_ = os.Rename(src, dst)
	size = 0
	_ = ensureLocked()
	// touch mtime for ops visibility
	_ = os.Chtimes(dst, time.Now(), time.Now())
}
