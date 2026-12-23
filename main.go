package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/pcmehrdad/argo-mcp/internal/audit"
	"github.com/pcmehrdad/argo-mcp/internal/env"
	"github.com/pcmehrdad/argo-mcp/internal/mcpgw"
	appserver "github.com/pcmehrdad/argo-mcp/internal/server"
	"github.com/pcmehrdad/argo-mcp/internal/version"
)

func main() {
	if len(os.Args) > 1 && (os.Args[1] == "--version" || os.Args[1] == "-v") {
		fmt.Printf("argo-mcp version %s, commit %s, built %s\n", version.Version, version.Commit, version.BuildDate)
		return
	}
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo})))

	slog.Info("starting argo-mcp",
		"version", version.Version,
		"commit", version.Commit,
		"build_date", version.BuildDate,
	)

	cfg, err := env.Load()
	if err != nil {
		return err
	}
	if env.WeakAuthToken(cfg.AuthToken) {
		slog.Warn("MCP_AUTH_TOKEN looks weak (placeholder or shorter than 24 chars); replace before exposing this gateway")
	}
	audit.SetLogDir(cfg.LogDir)
	_ = os.MkdirAll(cfg.LogDir, 0o755)
	defer audit.Close()

	mcpSrv := mcpgw.New(cfg.ConfigDir)
	httpSrv := appserver.New(cfg, mcpSrv, mcpgw.Ready)

	errCh := make(chan error, 1)
	go func() {
		err := httpSrv.ListenAndServe()
		if err != nil && err != http.ErrServerClosed {
			errCh <- err
			return
		}
		errCh <- nil
	}()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	select {
	case <-ctx.Done():
		slog.Info("shutdown signal received")
	case err := <-errCh:
		return err
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return httpSrv.Shutdown(shutdownCtx)
}
