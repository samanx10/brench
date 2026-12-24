package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"

	"github.com/samanx10/brench/internal/config"
	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/server"
	"github.com/samanx10/brench/web"
)

func (a *App) serve(args []string) int {
	cfg, err := config.ApplyFlags(config.LoadFromEnv(), args)
	if errors.Is(err, flag.ErrHelp) {
		fmt.Fprint(a.stdout, serveHelp)
		return ExitOK
	}
	if err != nil {
		fmt.Fprintf(a.stderr, "brench serve: %v\nRun 'brench help serve' for usage.\n", err)
		return ExitUsage
	}

	slog.SetDefault(slog.New(slog.NewTextHandler(a.stderr, &slog.HandlerOptions{Level: slog.LevelInfo})))

	if cfg.Limits.AllowPrivate && !isLoopbackHost(cfg.Host) {
		fmt.Fprintf(a.stderr, "warning: listening on %s with private targets allowed: anyone who can reach this port can send load into your network\n", cfg.Host)
	}

	stampEngineVersion(a.build.Version)
	srv := server.NewWithConfig(cfg, web.FS)
	errc := make(chan error, 1)
	go func() { errc <- srv.Start(cfg.Host, cfg.Port) }()

	fmt.Fprintf(a.stderr, "brench %s web UI on http://%s  (Ctrl-C to stop)\n", a.build.Version, net.JoinHostPort(displayHost(cfg.Host), cfg.Port))

	sig := make(chan os.Signal, 1)
	a.notify(sig)
	defer a.stop(sig)

	select {
	case err := <-errc:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			fmt.Fprintf(a.stderr, "brench serve: %v\n", err)
			return ExitRunFailed
		}
		return ExitOK
	case <-sig:
	}
	slog.Info("shutting down")
	ctx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		slog.Error("shutdown error", "err", err)
		return ExitRunFailed
	}
	slog.Info("server stopped")
	return ExitOK
}

// stampEngineVersion makes every result the engine, compare and llm packages
// produce in this process (serve, mcp) carry the binary's version, like the
// CLI stamps run and vs results.
func stampEngineVersion(v string) {
	if v != "" && v != "dev" {
		loadtest.Version = v
	}
}

func isLoopbackHost(h string) bool {
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

func displayHost(h string) string {
	if h == "" || h == "0.0.0.0" || h == "::" {
		return "127.0.0.1"
	}
	return h
}
