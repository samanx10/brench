package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/samanx10/brench/internal/config"
	"github.com/samanx10/brench/internal/envexpand"
	"github.com/samanx10/brench/internal/flagx"
	"github.com/samanx10/brench/internal/hostlist"
	"github.com/samanx10/brench/internal/mcp"
	"github.com/samanx10/brench/internal/models"
)

// mcpBackends lets other packages plug the vs, llm and gate features into the
// MCP server without this file importing them. Add an init() in a file of
// this package:
//
//	func init() { registerMCPBackend(func(o *mcp.Options) { o.Comparer = vsComparer{} }) }
var mcpBackends []func(*mcp.Options)

func registerMCPBackend(f func(*mcp.Options)) { mcpBackends = append(mcpBackends, f) }

const mcpHelp = `Usage:
  brench mcp [flags]

Runs brench as a Model Context Protocol server over stdio (JSON-RPC 2.0,
protocol 2025-06-18) so coding agents can benchmark, compare and explain.
Stdout carries protocol messages only; logs go to stderr.

Tools: run_benchmark, explain_result, compare_targets, find_rate,
benchmark_llm, check_regression, list_runs, get_run.

Flags:
      --allow-private     let tool calls target private and loopback addresses;
                          each call must also pass "allowPrivate": true
      --store-path P      run history shared with brench serve
                          (also --history P) (default: env STORE_PATH, else
                          the run history brench run and serve share:
                          <user config dir>/brench/runs.json)
      --report-dir D      where full JSON reports are written
                          (default: <dir of store>/reports; "" disables)
      --max-duration N    longest single benchmark in seconds (default 300)
      --log-level L       debug | info | warn | error (default warn)
      --expand-env        fill ${env:NAME} placeholders in run_benchmark
                          arguments (off by default: sent as written); results
                          keep the placeholders
      --env-allow LIST    the only variables --expand-env may read, e.g.
                          TOKEN,API_KEY; a call naming any other variable is
                          refused
      --env-hosts LIST    the only hosts a filled-in call may send requests
                          to: host, host:port or *.domain (subdomains), e.g.
                          api.example.com,*.staging.example.com; a call to
                          any other host is refused (needed by --expand-env)

Setup for Claude Code:  claude mcp add brench -- brench mcp
Examples:
  claude mcp add brench -- brench mcp
  claude mcp add brench -- brench mcp --allow-private --max-duration 60

More: docs/agents.md
`

func (a *App) mcp(args []string) int {
	fs := flag.NewFlagSet("mcp", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}

	cfg := config.LoadFromEnvFunc(a.getenv)
	allowPrivate := fs.Bool("allow-private", cfg.Limits.AllowPrivate, "")
	storePath := fs.String("store-path", a.getenv("STORE_PATH"), "")
	fs.StringVar(storePath, "history", *storePath, "") // brench run --history's name for the same file
	reportDir := fs.String("report-dir", "\x00default", "")
	maxDuration := fs.Int("max-duration", 300, "")
	logLevel := fs.String("log-level", "warn", "")
	expandEnv := fs.Bool("expand-env", false, "")
	envAllow := fs.String("env-allow", "", "")
	envHosts := fs.String("env-hosts", "", "")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprint(a.stderr, mcpHelp) // stdout is the MCP channel
			return ExitOK
		}
		fmt.Fprintf(a.stderr, "brench mcp: %v\nRun 'brench help mcp' for usage.\n", flagx.Explain(err, fs))
		return ExitUsage
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(a.stderr, "brench mcp: unexpected argument %q\n", fs.Arg(0))
		return ExitUsage
	}
	allow, err := envexpand.ParseAllow(*envAllow)
	hosts, herr := hostlist.Parse(*envHosts)
	switch {
	case err != nil:
		fmt.Fprintf(a.stderr, "brench mcp: --env-allow: %v\n", err)
		return ExitUsage
	case herr != nil:
		fmt.Fprintf(a.stderr, "brench mcp: --env-hosts: %v\n", herr)
		return ExitUsage
	case *expandEnv && len(allow) == 0:
		fmt.Fprintln(a.stderr, "brench mcp: --expand-env needs --env-allow NAME[,NAME2]: list the variables a tool call may use, so a caller cannot read the rest of the environment")
		return ExitUsage
	case *expandEnv && hosts.Len() == 0:
		fmt.Fprintln(a.stderr, "brench mcp: --expand-env needs --env-hosts HOST[,HOST2]: list the hosts the values may be sent to, for example --env-hosts api.example.com,*.staging.example.com, so a caller cannot send them to a host of its choosing")
		return ExitUsage
	case !*expandEnv && len(allow) > 0:
		fmt.Fprintln(a.stderr, "brench mcp: --env-allow has no effect without --expand-env")
		return ExitUsage
	case !*expandEnv && hosts.Len() > 0:
		fmt.Fprintln(a.stderr, "brench mcp: --env-hosts has no effect without --expand-env")
		return ExitUsage
	}
	if *storePath == "" {
		// the history brench run and brench serve share (storepath.go)
		c := a.defaultStore()
		*storePath = c.Path
		if n := c.legacyNote(); n != "" {
			fmt.Fprintln(a.stderr, n)
		}
	}
	if *reportDir == "\x00default" {
		*reportDir = ""
		if *storePath != "" {
			*reportDir = filepath.Join(filepath.Dir(*storePath), "reports")
		}
	}
	if *storePath != "" {
		if err := os.MkdirAll(filepath.Dir(*storePath), 0o755); err != nil {
			fmt.Fprintf(a.stderr, "brench mcp: %v\n", err)
			return ExitUsage
		}
	}
	var level slog.Level
	if err := level.UnmarshalText([]byte(*logLevel)); err != nil {
		fmt.Fprintf(a.stderr, "brench mcp: bad --log-level %q\n", *logLevel)
		return ExitUsage
	}
	// The engine logs through slog's default logger: keep it off stdout.
	logger := slog.New(slog.NewTextHandler(a.stderr, &slog.HandlerOptions{Level: level}))
	slog.SetDefault(logger)

	stampEngineVersion(a.build.Version)
	limits := cfg.Limits
	limits.AllowPrivate = *allowPrivate
	opts := mcp.Options{
		Version:            a.build.Version,
		Limits:             limits,
		MaxDurationSeconds: *maxDuration,
		StorePath:          *storePath,
		ReportDir:          *reportDir,
		Prepare:            func(c *models.TestConfig) { normalize(c) },
		Redact:             redactResult,
		EnvLookup:          mcpEnvLookup(*expandEnv, allow, a.getenv),
		EnvHosts:           hosts,
		Log:                logger,
	}
	for _, f := range mcpBackends {
		f(&opts)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	logger.Info("brench mcp: serving on stdio", "store", *storePath, "reports", *reportDir, "allowPrivate", *allowPrivate)
	if err := mcp.New(opts).Serve(ctx, a.stdin, a.stdout); err != nil && !errors.Is(err, context.Canceled) {
		fmt.Fprintf(a.stderr, "brench mcp: %v\n", err)
		return ExitRunFailed
	}
	return ExitOK
}

// mcpEnvLookup is the ${env:NAME} lookup for tool calls: nil (placeholders
// stay literal) unless --expand-env, and then only the --env-allow names.
func mcpEnvLookup(on bool, allow []string, getenv func(string) string) envexpand.Lookup {
	if !on {
		return nil
	}
	return envexpand.Allowlist(allow, getenv, "brench mcp --env-allow")
}
