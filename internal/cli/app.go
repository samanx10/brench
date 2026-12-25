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
	a.stderr = a.wrapStderr(a.stderr) // errors and notes wrap on words at the terminal width
	if len(args) == 0 {
		a.printReflowed(a.stdout, firstRunHelp)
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
	case "init":
		return a.initCmd(args[1:])
	case "quickstart", "demo":
		return a.quickstart(args[1:])
	case "curl":
		return a.curl(args[1:])
	case "import":
		return a.importCmd(args[1:])
	case "ws", "websocket":
		return a.ws(args[1:])
	case "grpc":
		return a.grpc(args[1:])
	case "completion":
		return a.completion(args[1:])
	case "version", "--version", "-version", "-v":
		return a.version(args[1:])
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
		return a.runOrDist(args) // --agents works here too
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
var commandNames = []string{"run", "agent", "serve", "mcp", "gate", "llm", "report", "share", "share-server", "vs", "doctor", "init", "quickstart", "demo", "curl", "import", "ws", "grpc", "completion", "version", "help"}

func (a *App) helpTopic(topic string) int {
	switch topic {
	case "run":
		a.showHelp(runHelp + distRunHelp)
	case "agent":
		a.showHelp(agentHelp)
	case "serve":
		a.showHelp(serveHelp)
	case "mcp":
		a.showHelp(mcpHelp)
	case "gate":
		a.showHelp(gateHelp)
	case "llm":
		a.showHelp(llmHelp)
	case "report":
		a.showHelp(reportHelp)
	case "share":
		a.showHelp(shareHelp)
	case "share-server":
		a.showHelp(shareServerHelp)
	case "vs":
		a.showHelp(vsHelp)
	case "doctor":
		a.showHelp(doctorHelp)
	case "init":
		a.showHelp(initHelp)
	case "quickstart", "demo":
		a.showHelp(quickstartHelp)
	case "glossary", "terms":
		a.showHelp(glossaryHelp)
	case "curl":
		a.showHelp(curlHelp)
	case "import":
		a.showHelp(importHelp)
	case "ws", "websocket":
		a.showHelp(wsHelp)
	case "grpc":
		a.showHelp(grpcHelp)
	case "completion":
		a.showHelp(completionHelp)
	case "version":
		a.showHelp(versionHelp)
	default:
		if page, ok := featureTopics[topic]; ok {
			a.showHelp(page)
			return ExitOK
		}
		return a.unknownHelpTopic(topic)
	}
	return ExitOK
}

func (a *App) printHelp(w io.Writer) {
	a.printReflowed(w, mainHelp)
}

const mainHelp = `brench: honest HTTP benchmarks from your terminal, your CI and your browser.

New here? brench quickstart runs a 5-second demo and explains the report;
brench init then writes a config for your own service.

Usage:
  brench <URL> [flags]          benchmark a URL (same as brench run)
  brench run [URL] [flags]      benchmark a URL or a config file
  brench curl -- curl ...       benchmark the request a curl command makes
  brench import har|openapi F   make a config from a browser HAR or an OpenAPI spec
  brench ws URL [flags]         benchmark a WebSocket server (echo, connect, subscribe)
  brench grpc HOST:PORT [flags] benchmark gRPC calls, unary or streaming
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
  brench init [URL]             answer a few questions, get a commented brench.yaml
  brench quickstart             a 5-second demo on a built-in server, explained
  brench completion SHELL       shell completion for bash, zsh, fish or powershell
  brench version [--check]      print version information (--check: is there a newer release?)
  brench help [command|topic]   show help for a command or a topic

Help topics (brench help TOPIC):
  glossary  the words in a report    stages    load that changes over time
  slo       pass or fail a run       checks    look at every response
  data      rows from a file         metrics   Prometheus, Grafana, OTel
  baseline  catch a regression against a saved run

Examples:
  brench https://example.com -c 50 -d 10s        50 connections for 10 seconds
  brench https://example.com -n 1000             1,000 requests, then stop
  brench https://example.com --rate 200 -d 30s   200 requests/s on a fixed schedule
  brench https://example.com --slo 'p99<300ms,error-rate<1%'   exit 1 if missed
  brench https://localhost:8443/ --allow-private -k  a local server with a self-signed cert
  brench run -f examples/simple.yaml --md -      config file, Markdown summary to stdout
  brench serve                                   open the web UI

Only benchmark systems you own or have permission to test. Private and loopback
addresses are blocked unless you pass --allow-private.

Run 'brench help run' for every run flag.
`

const runHelp = `Usage:
  brench run [URL] [flags]
  brench <URL> [flags]

Basics (the request):
  -m, -X, --method M      HTTP method (default GET)
  -H, --header "K: V"     request header, repeatable; beats --header-file
      --header-file PATH  headers from a file, one "Name: value" per line (# comments)
  -b, --body S            request body; -b @file reads it from a file (as curl -d @file)
      --body-file PATH    read the request body from a file
      --content-type T    Content-Type header, e.g. application/json
  -u, --basic-auth U:P    HTTP basic auth (Authorization: Basic ...)
      --bearer TOKEN      Authorization: Bearer TOKEN (use "$TOKEN" from your shell)
      --timeout D         whole-request timeout (default 10s)
  -f, --config PATH       YAML or JSON config file (flags override its values)
      --name S            label for this run in reports and history
  Templates in the URL, headers and body: {{.RandInt}}, {{randInt 1 100}},
  {{randString 12}}, {{uuid}}, {{randItem "a" "b"}}, {{.Vars.NAME}} from extract
  rules (see docs/guide/config.md).

Load shape:
  -c, --concurrency N     connections (closed loop) or default max in flight (default 10)
  -d, --duration D        how long to measure: 10s, 1m, or plain seconds (default 10s)
  -n, --requests N        stop after N requests (closed loop; -d becomes a cap,
                          default 3600s). With --rate, exactly N on the schedule
  -r, --rate N            requests per second on a fixed schedule; implies --executor
                          constant-rate (latency counts from the intended send time)
      --max-rate N        closed loop capped at N requests/s in total (also caps
                          worker stages); not a schedule, so queueing is not measured
      --executor E        closed | constant-rate (default: constant-rate if --rate is set, else closed)
      --max-in-flight N   constant-rate: most requests open at once; over it, arrivals
                          are counted as dropped (default 1000)
      --warmup D          run load first for D, leave it out of every number (default 0)
      --ramp D            closed: start workers gradually; constant-rate: ramp the rate from 0
      --stages LIST       rate over time, DURATION:RATE pairs: 30s:100,1m:100,30s:0
                          ramps 0->100 in 30s, holds 1m, ramps down; sets -d and
                          --rate (the peak); not with --ramp or --warmup. With
                          -n the schedule ends after N requests.
                          Workers instead (closed loop): 30s:10w,1m:50w,30s:0w
      --seed N            repeat each worker's random picks (weighted steps,
                          {{randInt}}, {{randString}}, {{uuid}}, {{randItem}})

Test data and checks:
      --data FILE         rows for {{.Data.COLUMN}}: a CSV with a header row, a
                          JSON array of objects, or a text file ({{.Data.line}})
      --data-mode M       sequential (default: in order, shared, wraps), random
                          (repeatable with --seed), unique (each row once, then
                          the run ends) or per-worker (worker i uses row i)
      --check K=V         check every response, counted per check (repeatable):
                          status=2xx  contains=TEXT  not-contains=TEXT
                          matches=REGEX  header=NAME[~TEXT]  json=PATH[=VALUE]
                          max-ms=500. A failed check is not a failed request:
                          gate with --slo checks>99%

Advanced: TLS:
      --cacert FILE       trust this PEM CA certificate too (self-signed or private CA; repeatable)
      --cert FILE         client certificate (PEM) for mutual TLS
      --key FILE          its private key (PEM; may be in the --cert file)
  -k, --insecure          do not check the server certificate (test servers only)
      --sni NAME          TLS server name to send instead of the URL's host
      --tls-min V         lowest TLS version: 1.0, 1.1, 1.2 (default) or 1.3

Advanced: connection:
      --http1             HTTP/1.1 only (no h2 in the TLS handshake)
      --http2             HTTP/2 only: h2 over TLS, h2c (prior knowledge) over http://
  -x, --proxy URL         send requests through an HTTP(S) or SOCKS5 proxy;
                          --proxy env uses HTTP_PROXY/HTTPS_PROXY/NO_PROXY
                          (without --proxy, brench never uses a proxy)
      --resolve H:P:ADDR  connect to ADDR for host H port P, keeping the URL, Host
                          and TLS name (as curl --resolve; repeatable)
      --connect-to H:P:H2:P2  connect to H2:P2 for H:P (as curl --connect-to; repeatable)
      --connect-timeout D TCP connect timeout (default 10s)
      --max-conns N       at most N connections per host; requests wait for one
                          (the wait counts in latency)
      --disable-keepalive new connection for every request (measures connect + TLS)
      --max-dials-per-sec N  pace new connections (default on Windows 500/s after a
                          burst of 50, elsewhere no limit; 0 = no limit). Stops a
                          slow target's accept queue overflowing ("connection
                          refused") when the pool grows
  --http2, --proxy, --max-conns and --disable-keepalive send through Go's net/http
  client instead of brench's faster direct HTTP/1.1 path.

Thresholds:
      --slo LIST          checks for the finished run, e.g. 'p99<200ms,error-rate<1%,rps>1000';
                          metrics p50 p90 p95 p99 p999 avg min max (ms, s, us),
                          error-rate success-rate (%), rps, requests failed dropped
                          (counts), checks (% of response checks passed);
                          ops < <= > >=. Repeatable; also slo: in a config.
                          A missed check exits 1 and is listed in every report

Baseline:
      --baseline FILE     compare this run with a saved result (--save-baseline or
                          --json file; a brench gate baseline works too): p50, p95,
                          p99, rps and error rate, e.g. "p99 +12% vs baseline
                          (significant)". A missing FILE is a note, not an error
      --save-baseline FILE  save this run as the next baseline (after comparing,
                          so --baseline and --save-baseline can be the same file)
      --fail-on-regression LIMITS  exit 1 when a metric got worse by more than
                          its limit: 10% (p50, p95, p99 and rps) or a list such
                          as p99:10%,rps:-5%,error-rate:1 (points). Needs --baseline

Output:
  -o, --output F          print format F to stdout: json, md, junit, html, csv,
                          csv:steps, text (default) or quiet; or -o FILE.json|.md|
                          .xml|.html|.csv (.steps.csv: the per-step table)
      --json PATH         write the full report (schema v2) as JSON
      --junit PATH        write a JUnit XML file (assertions and SLO become a test case)
      --md PATH           write a Markdown summary for a PR comment or job summary
      --html PATH         write the self-contained HTML report
      --csv PATH          write the per-second windows as CSV
                          use - as PATH to write to stdout; the terminal report moves to stderr
      --share-dir DIR     write report.html, poster.svg/.png, og.svg/.png,
                          badge.svg/.png, summary.md and result.json into DIR (see brench help report)
      --share URL         upload the redacted result to a brench share server and
                          print the link (see brench help share)
      --github-summary FILE  append the Markdown summary to FILE (default
                          $GITHUB_STEP_SUMMARY in GitHub Actions, which also gets
                          $GITHUB_OUTPUT values and ::error annotations)
      --no-ci-output      none of that in CI (also BRENCH_CI_OUTPUT=off)
  -q, --quiet             print one summary line instead of the full report
      --no-color          no ANSI colours (also: NO_COLOR=1, or when stdout is not a terminal)
      --live              live dashboard on stderr (default on an interactive terminal)
      --no-live           plain progress line instead of the dashboard
` + metricsHelp + `
Safety:
      --allow-private     allow loopback, private and link-local targets (only ones you own)

Exit codes:
  0 finished, assertions and SLO passed (or none)   1 an assertion or SLO check failed
  2 usage or config error                           3 run failed or an output could not be written
  130 interrupted with Ctrl-C (the partial report is still printed)

Examples:
  brench https://example.com -c 50 -d 10s
  brench https://example.com -n 10000 -c 100  10,000 requests, then stop
  brench https://example.com --stages 30s:200,2m:200,30s:0  ramp up, hold, down
  brench https://example.com --rate 500 -d 1m --warmup 5s --slo 'p99<250ms'
  brench https://localhost:8443/ --allow-private --cacert dev-ca.pem --http2
  brench 'https://example.com/{{.Data.line}}' --data ids.txt --check status=200
  brench https://example.com/orders -m POST -b @order.json --bearer "$TOKEN"
  brench https://example.com --resolve example.com:443:203.0.113.7  one backend
  brench run http://127.0.0.1:8080/ --allow-private -d 5s -o json > out.json
  brench run -f examples/constant-rate.yaml --junit out.xml --md summary.md
  brench run -f bench.yaml --baseline base.json --fail-on-regression p99:10%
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
      --cors ORIGINS        other origins allowed to call the API (default same origin, env CORS_ALLOW_ORIGINS)
      --allowed-hosts LIST  Host names the UI answers to, e.g. loopback,bench.internal
                            ("loopback" = localhost and 127.0.0.1; default: loopback
                            names on a loopback listener; env ALLOWED_HOSTS). Set it
                            with --host 0.0.0.0 so DNS-rebinding pages are refused
      --pprof               expose /debug/pprof (env ENABLE_PPROF)
      --shutdown-timeout D  graceful shutdown timeout (default 10s, env SHUTDOWN_TIMEOUT)
      --expand-env          fill ${env:NAME} placeholders in configs sent to the API
                            (off by default: placeholders are sent as written)
      --env-allow LIST      the only variables --expand-env may read, e.g. TOKEN,API_KEY;
                            a config naming any other variable is refused

Do not combine --host 0.0.0.0 with --allow-private: anyone on your network could
then use brench to send load to your private network.

Examples:
  brench serve                                   http://127.0.0.1:8080
  brench serve --port 9000 --allow-private       test your own local services
  brench serve --store-path ""                   keep history in memory only
`
