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
	"strings"
	"syscall"

	"github.com/samanx10/brench/internal/config"
	"github.com/samanx10/brench/internal/server"
	"github.com/samanx10/brench/web"
)

func (a *App) serve(args []string) int {
	open := false
	rest := make([]string, 0, len(args))
	for _, x := range args {
		if x == "--open" || x == "-open" {
			open = true
			continue
		}
		rest = append(rest, x)
	}
	args = rest
	cfg, err := config.ApplyFlags(config.LoadFromEnv(), args)
	if errors.Is(err, flag.ErrHelp) {
		a.showHelp(serveHelp)
		return ExitOK
	}
	if err != nil {
		fmt.Fprintf(a.stderr, "brench serve: %v\nRun 'brench help serve' for usage.\n", err)
		return ExitUsage
	}

	slog.SetDefault(slog.New(slog.NewTextHandler(a.stderr, &slog.HandlerOptions{Level: slog.LevelInfo})))

	// The default history is the one brench run and brench mcp use
	// (storepath.go): CLI runs show up under History.
	if a.getenv("STORE_PATH") == "" && !argsHaveFlag(args, "store-path") {
		c := a.defaultStore()
		if c.Path != "" {
			cfg.StorePath = c.Path
		}
		if n := c.legacyNote(); n != "" {
			a.printWrapped(a.stderr, n)
		}
	}

	if cfg.Limits.AllowPrivate && !isLoopbackHost(cfg.Host) {
		fmt.Fprintf(a.stderr, "warning: listening on %s with private targets allowed: anyone who can reach this port can send load into your network\n", cfg.Host)
	} else if cfg.Limits.AllowLoopback && !isLoopbackHost(cfg.Host) {
		fmt.Fprintf(a.stderr, "warning: listening on %s with loopback targets allowed: anyone who can reach this port can send load to services on this machine\n", cfg.Host)
	}

	stampEngineVersion(a.build.Version)
	// Bind before printing the URL, so a busy port is reported plainly
	// instead of after a "web UI on ..." line that is not true.
	addr := net.JoinHostPort(cfg.Host, cfg.Port)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		fmt.Fprintf(a.stderr, "brench serve: cannot listen on %s: %s\n", addr, listenAdvice(err, cfg.Port, "--port N"))
		return ExitRunFailed
	}
	srv := server.NewWithConfig(cfg, web.FS)
	srv.SetVersionCheck(a.serveVersionCheck)
	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()

	uiURL := "http://" + net.JoinHostPort(displayHost(cfg.Host), cfg.Port)
	fmt.Fprintf(a.stderr, "brench %s web UI on %s  (Ctrl-C to stop)\n", a.build.Version, uiURL)
	if cfg.StorePath != "" {
		fmt.Fprintf(a.stderr, "history: %s\n", cfg.StorePath)
	}
	if !cfg.Limits.AllowPrivate && !cfg.Limits.AllowLoopback && isLoopbackHost(cfg.Host) {
		fmt.Fprintln(a.stderr, "Testing a service on this machine? Allow local targets from the page, or restart with --allow-loopback (this machine only) or --allow-private.")
	}
	if open {
		a.open(openableURL(cfg.Host, cfg.Port))
	}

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

// listenAdvice explains a listen failure and what to do next; fix is the
// flag that picks another address ("--port N", "--listen 127.0.0.1:PORT").
func listenAdvice(err error, port, fix string) string {
	msg := err.Error()
	low := strings.ToLower(msg)
	switch {
	case errors.Is(err, syscall.EADDRINUSE) || strings.Contains(low, "address already in use") ||
		strings.Contains(low, "only one usage of each socket address"):
		return fmt.Sprintf("port %s is already in use by another program (maybe another brench); stop it or pick a free port with %s", port, fix)
	case errors.Is(err, syscall.EACCES) || strings.Contains(low, "permission denied") || strings.Contains(low, "forbidden by its access permissions"):
		return fmt.Sprintf("not allowed to use port %s (ports below 1024 need extra rights, and Windows reserves some ranges); pick another with %s", port, fix)
	case strings.Contains(low, "invalid port") || strings.Contains(low, "unknown port"):
		return fmt.Sprintf("%q is not a valid port: use a number from 1 to 65535 (%s)", port, fix)
	case strings.Contains(low, "no such host") || strings.Contains(low, "cannot assign requested address") ||
		strings.Contains(low, "requested address is not valid"):
		return "this machine has no such address: use --host 127.0.0.1 (the default) or an address of this machine"
	}
	return msg
}

// openableURL is the web UI's address for a browser on this machine: a
// wildcard listener is reached on 127.0.0.1.
func openableURL(host, port string) string {
	switch host {
	case "", "0.0.0.0", "::", "[::]":
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port) + "/"
}
