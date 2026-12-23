package server

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	mcpserver "github.com/mark3labs/mcp-go/server"

	"github.com/pcmehrdad/argo-mcp/internal/contract"
	"github.com/pcmehrdad/argo-mcp/internal/env"
	"github.com/pcmehrdad/argo-mcp/internal/version"
)

// ModuleStatus is one row in GET /ready (config load health, not upstream ping).
type ModuleStatus struct {
	ID        string `json:"id"`
	OK        bool   `json:"ok"`
	Instances int    `json:"instances"`
	Error     string `json:"error,omitempty"`
}

// ReadyCheck probes module config caches. Nil means /ready only checks ConfigDir.
type ReadyCheck func() []ModuleStatus

type HTTP struct {
	cfg     env.Config
	mcp     *mcpserver.StreamableHTTPServer
	httpSrv *http.Server
	ready   ReadyCheck
}

func New(cfg env.Config, mcpSrv *mcpserver.MCPServer, ready ReadyCheck) *HTTP {
	stream := mcpserver.NewStreamableHTTPServer(mcpSrv,
		mcpserver.WithEndpointPath(contract.MCPPath),
		mcpserver.WithStateLess(true),
		// DNS-rebinding protection stays on. Requests over loopback must carry a
		// localhost Host header; remote clients are unaffected (address-based).
		mcpserver.WithAllowedHosts(cfg.AllowedHosts...),
	)

	h := &HTTP{cfg: cfg, mcp: stream, ready: ready}
	mux := http.NewServeMux()
	mux.HandleFunc(contract.HealthPath, h.handleHealth)
	mux.HandleFunc("/ready", h.handleReady)
	mux.Handle(contract.MCPPath, h.requireBearer(stream))

	h.httpSrv = &http.Server{
		Addr:              cfg.Addr(),
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
		// Tool calls can run tens of seconds; keep write budget generous.
		WriteTimeout: 5 * time.Minute,
		IdleTimeout:  2 * time.Minute,
	}
	return h
}

func (h *HTTP) requireBearer(next http.Handler) http.Handler {
	want := []byte(h.cfg.AuthToken)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header := r.Header.Get("Authorization")
		const prefix = "Bearer "
		got := ""
		if strings.HasPrefix(header, prefix) {
			got = strings.TrimSpace(header[len(prefix):])
		}
		if subtle.ConstantTimeCompare([]byte(got), want) != 1 {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "unauthorized"})
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (h *HTTP) handleHealth(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(contract.HealthBody{
		Status:  contract.HealthStatus,
		Service: contract.HealthService,
		Version: version.Version,
		MCP:     contract.HealthMCPPath,
	})
}

func (h *HTTP) handleReady(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	st, err := os.Stat(h.cfg.ConfigDir)
	if err != nil || !st.IsDir() {
		w.WriteHeader(http.StatusServiceUnavailable)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status": "not_ready",
			"error":  "MCP_CONFIG_DIR missing or not a directory",
			"dir":    h.cfg.ConfigDir,
		})
		return
	}
	body := map[string]any{
		"status": "ready",
		"dir":    h.cfg.ConfigDir,
	}
	if h.ready != nil {
		mods := h.ready()
		body["modules"] = mods
		// Never 503 for a single bad YAML (fault-tolerant load keeps peers up).
		// Only mark degraded when every checked module failed to load.
		if len(mods) > 0 {
			anyOK := false
			for _, m := range mods {
				if m.OK {
					anyOK = true
					break
				}
			}
			if !anyOK {
				body["status"] = "degraded"
			}
		}
	}
	_ = json.NewEncoder(w).Encode(body)
}

// ServeHTTP exposes the mux for tests.
func (h *HTTP) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.httpSrv.Handler.ServeHTTP(w, r)
}

func (h *HTTP) ListenAndServe() error {
	slog.Info("mcp listening", "addr", "http://"+h.cfg.Addr()+contract.MCPPath, "health", contract.HealthPath)
	return h.httpSrv.ListenAndServe()
}

func (h *HTTP) Shutdown(ctx context.Context) error {
	_ = h.mcp.Shutdown(ctx)
	return h.httpSrv.Shutdown(ctx)
}
