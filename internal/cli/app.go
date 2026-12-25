// Package cli implements the brench command line: run, serve, version and help.
package cli

import (
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/samanx10/brench/internal/flagx"
	"github.com/samanx10/brench/internal/models"
)

// Exit codes. Documented in README "Exit codes"; CI scripts depend on them.
const (
	ExitOK          = 0   // run finished and every assertion passed (or there were none)
	ExitAssertions  = 1   // run finished but at least one assertion failed
	ExitUsage       = 2   // bad flags, bad config file or a target the safety rules block
	ExitRunFailed   = 3   // the run could not start or aborted, or an output file could not be written
	ExitInterrupted = 130 // stopped with Ctrl-C (the partial report is still printed and written)
)

// App is one invocation of the brench binary. Fields are injectable for tests.
type App struct {
	build  BuildInfo
	stdin  io.Reader // brench mcp reads protocol messages here
	stdout io.Writer
	stderr io.Writer

	getenv func(string) string
	isTTY  func(io.Writer) bool
	// notify subscribes c to interrupt signals; stop undoes it.
	notify func(c chan<- os.Signal)
	stop   func(c chan<- os.Signal)

	// baseConfig is the request brench curl built; run and run --agents use it
	// in place of a config file.
	baseConfig *models.TestConfig
}

// New returns an App writing to stdout and stderr.
func New(build BuildInfo, stdout, stderr io.Writer) *App {
	return &App{
		build:  build,
		stdin:  os.Stdin,
		stdout: stdout,
		stderr: stderr,
		getenv: os.Getenv,
		isTTY:  isTerminal,
		notify: func(c chan<- os.Signal) { signal.Notify(c, os.Interrupt, syscall.SIGTERM) },
		stop:   func(c chan<- os.Signal) { signal.Stop(c) },
	}
}

// Main runs the command line and returns the process exit code.
func (a *App) Main(args []string) int {
	if len(args) == 0 {
		a.printHelp(a.stdout)
		return ExitOK
	}
	switch args[0] {
	case "run":
		return a.runOrDist(args[1:])
	case "agent":
		return a.agent(args[1:])
	case "serve":
		return a.serve(args[1:])
	case "mcp":
		return a.mcp(args[1:])
	case "gate":
		return a.gate(args[1:])
	case "llm":
		return a.llm(args[1:])
	case "report":
		return a.report(args[1:])
	case "share":
		return a.shareCmd(args[1:])
	case "share-server":
		return a.shareServer(args[1:])
	case "vs":
		return a.vs(args[1:])
	case "doctor":
		return a.doctor(args[1:])
	case "curl":
		return a.curl(args[1:])
	case "import":
		return a.importCmd(args[1:])
	case "ws", "websocket":
		return a.ws(args[1:])
	case "grpc":
		return a.grpc(args[1:])
	case "version", "--version", "-version", "-v":
		fmt.Fprintln(a.stdout, a.build.Line())
		return ExitOK
	case "help", "--help", "-help", "-h":
		if len(args) > 1 {
			return a.helpTopic(args[1])
		}
		a.printHelp(a.stdout)
		return ExitOK
	}
	// `brench https://example.com -c 50` and `brench -c 50 https://example.com`
	// are shortcuts for `brench run …`.
	if strings.Contains(args[0], "://") || strings.HasPrefix(args[0], "-") {
		return a.run(args)
	}
	fmt.Fprintf(a.stderr, "brench: unknown command %q\n", args[0])
	if s := flagx.Suggest(args[0], commandNames); len(s) > 0 {
		fmt.Fprintf(a.stderr, "Did you mean 'brench %s'?\n", s[0])
	} else if strings.Contains(args[0], ".") || strings.Contains(args[0], ":") {
		fmt.Fprintf(a.stderr, "To benchmark a URL, include the scheme: brench https://%s\n", args[0])
	}
	fmt.Fprintln(a.stderr, "Run 'brench help' for usage.")
	return ExitUsage
}

// commandNames are the subcommands, for "did you mean".
var commandNames = []string{"run", "agent", "serve", "mcp", "gate", "llm", "report", "share", "share-server", "vs", "doctor", "curl", "import", "ws", "grpc", "version", "help"}

func (a *App) helpTopic(topic string) int {
	switch topic {
	case "run":
		fmt.Fprint(a.stdout, runHelp+distRunHelp)
	case "agent":
		fmt.Fprint(a.stdout, agentHelp)
	case "serve":
		fmt.Fprint(a.stdout, serveHelp)
	case "mcp":
		fmt.Fprint(a.stdout, mcpHelp)
	case "gate":
		fmt.Fprint(a.stdout, gateHelp)
	case "llm":
		fmt.Fprint(a.stdout, llmHelp)
	case "report":
		fmt.Fprint(a.stdout, reportHelp)
	case "share":
		fmt.Fprint(a.stdout, shareHelp)
	case "share-server":
		fmt.Fprint(a.stdout, shareServerHelp)
	case "vs":
		fmt.Fprint(a.stdout, vsHelp)
	case "doctor":
		fmt.Fprint(a.stdout, doctorHelp)
	case "curl":
		fmt.Fprint(a.stdout, curlHelp)
	case "import":
		fmt.Fprint(a.stdout, importHelp)
	case "ws", "websocket":
		fmt.Fprint(a.stdout, wsHelp)
	case "grpc":
		fmt.Fprint(a.stdout, grpcHelp)
	case "version":
		fmt.Fprintln(a.stdout, "Usage: brench version\n\nPrints the brench version, commit, build date, Go version and platform.")
	default:
		fmt.Fprintf(a.stderr, "brench: no help for %q (try: run, curl, import, ws, grpc, vs, report, share, share-server, gate, llm, mcp, agent, serve, doctor, version)\n", topic)
		return ExitUsage
	}
	return ExitOK
}

func (a *App) printHelp(w io.Writer) {
	fmt.Fprint(w, mainHelp)
}

const mainHelp = `brench: honest HTTP benchmarks from your terminal, your CI and your browser.

Usage:
  brench <URL> [flags]          benchmark a URL (same as brench run)
  brench run [URL] [flags]      benchmark a URL or a config file
  brench curl -- curl ...        benchmark the request a curl command makes
  brench import har|openapi F   make a config from a browser HAR or an OpenAPI spec
  brench ws URL [flags]         benchmark a WebSocket server (echo, connect, subscribe)
  brench grpc HOST:PORT [flags] benchmark unary gRPC calls (reflection or --protoset)
  brench gate [flags]           fail CI on a significant performance regression
  brench vs URL_A URL_B [flags] compare two targets, interleaved rounds
  brench serve [flags]          start the local web UI on http://127.0.0.1:8080
  brench mcp [flags]            MCP server on stdio for coding agents (docs/agents.md)
  brench agent [flags]          load agent for distributed runs (run --agents)
  brench llm [flags]            benchmark a streaming LLM endpoint (TTFT, ITL, tokens/s)
  brench report <file> [flags]  posters, badges, HTML and Markdown from a saved result
  brench share <file> --server URL  upload a result to a share server, get a link
  brench share-server --data DIR    self-hosted share links with link previews
  brench doctor [URL] [--json]  check this machine (and target) for a trustworthy benchmark
  brench version                print version information
  brench help [command]         show help for a command

Examples:
  brench https://example.com -c 50 -d 10s        50 connections for 10 seconds
  brench https://example.com --rate 200 -d 30s   200 requests/s on a fixed schedule
  brench run -f examples/simple.yaml --md -      config file, Markdown summary to stdout
  brench serve                                   open the web UI

Only benchmark systems you own or have permission to test. Private and loopback
addresses are blocked unless you pass --allow-private.

Run 'brench help run' for every run flag.
`

const runHelp = `Usage:
  brench run [URL] [flags]
  brench <URL> [flags]

Load:
  -c, --concurrency N     connections (closed loop) or default max in flight (default 10)
  -d, --duration D        how long to measure: 10s, 1m, or plain seconds (default 10s)
  -r, --rate N            requests per second on a fixed schedule; implies --executor constant-rate
      --executor E        closed | constant-rate (default: constant-rate if --rate is set, else closed)
      --max-in-flight N   constant-rate: most requests open at once; over it, arrivals are counted as dropped
      --max-dials-per-sec N  pace new connections (default on Windows 500/s after a
                          burst of 50, elsewhere no limit; 0 = no limit). Stops a
                          slow target's accept queue overflowing ("connection
                          refused") when the pool grows
      --warmup D          run load first for D, leave it out of every number (default 0)
      --ramp D            closed: start workers gradually; constant-rate: ramp the rate from 0
      --timeout D         per-request timeout (default 10s)

Request:
  -m, --method M          HTTP method (default GET)
  -H, --header "K: V"     request header, repeatable
  -b, --body S            request body
      --body-file PATH    read the request body from a file
  -f, --config PATH       YAML or JSON config file (flags override its values)
      --name S            label for this run in reports and history

Output:
      --json PATH         write the full report (schema v2) as JSON
      --junit PATH        write a JUnit XML file (assertions become a test case)
      --md PATH           write a Markdown summary for a PR comment or job summary
                          use - as PATH to write to stdout; the terminal report moves to stderr
      --share-dir DIR     write report.html, poster.svg/.png, og.svg/.png, badge.svg,
                          summary.md and result.json into DIR (see brench help report)
      --share URL         upload the redacted result to a brench share server and
                          print the link (see brench help share)
  -q, --quiet             print one summary line instead of the full report
      --no-color          no ANSI colours (also: NO_COLOR=1, or when stdout is not a terminal)
      --live              live dashboard on stderr (default on an interactive terminal)
      --no-live           plain progress line instead of the dashboard

Safety:
      --allow-private     allow loopback, private and link-local targets (only ones you own)

Exit codes:
  0 finished, assertions passed (or none)   1 an assertion failed
  2 usage or config error                   3 run failed or an output could not be written
  130 interrupted with Ctrl-C (the partial report is still printed)

Examples:
  brench https://example.com -c 50 -d 10s
  brench https://api.example.com/items --rate 500 -d 1m --warmup 5s
  brench run http://127.0.0.1:8080/ --allow-private -c 20 -d 5s --json out.json
  brench run -f examples/constant-rate.yaml --junit out.xml --md summary.md
`

const serveHelp = `Usage:
  brench serve [flags]

Starts the local web UI and HTTP API. Binds to 127.0.0.1 by default.

Flags:
      --host H              listen address (default 127.0.0.1, env HOST)
      --port P              listen port (default 8080, env PORT)
      --allow-private       allow loopback and private targets (env ALLOW_PRIVATE)
      --store-path PATH     history file (default data/runs.json, env STORE_PATH; empty = memory only)
      --max-history N       runs kept in history (default 1000, env MAX_HISTORY)
      --max-workers N       safety cap on workers (default 1000, env MAX_WORKERS)
      --max-duration N      safety cap on duration in seconds (default 3600, env MAX_DURATION_SECONDS)
      --max-rps N           safety cap on requests per second (default 10000, env MAX_REQUESTS_PER_SECOND)
      --cors ORIGINS        CORS allow list (default *, env CORS_ALLOW_ORIGINS)
      --pprof               expose /debug/pprof (env ENABLE_PPROF)
      --shutdown-timeout D  graceful shutdown timeout (default 10s, env SHUTDOWN_TIMEOUT)
      --expand-env          fill ${env:NAME} placeholders in configs sent to the API
                            (off by default: placeholders are sent as written)
      --env-allow LIST      the only variables --expand-env may read, e.g. TOKEN,API_KEY;
                            a config naming any other variable is refused

Do not combine --host 0.0.0.0 with --allow-private: anyone on your network could
then use brench to send load to your private network.
`
