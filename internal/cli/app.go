// Package cli implements the brench command line: run, serve, version and help.
package cli

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/samanx10/brench/internal/flagx"
	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/models"
)

// Exit codes. Documented in README "Exit codes"; CI scripts depend on them.
const (
	ExitOK          = 0   // run finished and every assertion passed (or there were none)
	ExitAssertions  = 1   // run finished but an assertion failed, every request failed or a check failed on every response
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

	// runHist is the run history read by --history, for the trend finding
	// in the terminal, Markdown, HTML and CI outputs of this run.
	runHist []models.FinalResult

	// baseConfig is the request brench curl built; run and run --agents use it
	// in place of a config file.
	baseConfig *models.TestConfig

	// The dev loop (runlog.go, again.go, watch.go).
	invocation []string            // the command line after "brench", for the run log
	noSave     bool                // --no-save: keep this run out of the run log
	benchName  string              // the named benchmark this run used
	benchFile  string              // its project file, absolute
	lastResult *models.FinalResult // the redacted result of the latest run
	prevRun    *models.FinalResult // brench again / --watch: compare with this run
	compact    bool                // --watch: a short result and the change
	// hideWrote is a folder of brench's own (quickstart's temp folder):
	// files written there are not listed in the "wrote ..." line.
	hideWrote string
	// preflightDial is the connect check before a run (preflight.go); nil
	// dials for real.
	preflightDial func(ctx context.Context, addr string, limits models.Limits) error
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
	a.invocation = args
	if len(args) == 0 {
		a.printHelpPage(a.stdout, firstRunHelp)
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
	case "find":
		return a.findCmd(args[1:])
	case "report":
		return a.report(args[1:])
	case "history":
		return a.history(args[1:])
	case "last":
		return a.last(args[1:])
	case "again":
		return a.again(args[1:])
	case "diff":
		return a.diff(args[1:])
	case "ls":
		return a.ls(args[1:])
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
	case "validate":
		return a.validate(args[1:])
	case "schema":
		return a.schema(args[1:])
	case "probe":
		return a.probe(args[1:])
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
		if len(args) > 1 && !isHelpArg(args[1]) {
			return a.helpTopic(args[1])
		}
		a.printHelp(a.stdout) // brench help, brench help help, brench help --help
		return ExitOK
	}
	// `brench https://example.com -c 50` and `brench -c 50 https://example.com`
	// are shortcuts for `brench run …`.
	if strings.Contains(args[0], "://") || strings.HasPrefix(args[0], "-") {
		return a.runOrDist(args) // --agents works here too
	}
	// brench NAME [flags]: a named benchmark of ./brench.yaml
	if isBenchmarkName(args[0]) {
		return a.runOrDist(args)
	}
	// `brench :8080/health` and `brench POST https://... name=x` (an upper-case
	// method, then a URL) are run shortcuts too.
	if localShorthand(args[0]) != args[0] ||
		(len(args) > 1 && runMethods[args[0]] && (strings.Contains(args[1], "://") || localShorthand(args[1]) != args[1])) {
		return a.runOrDist(args)
	}
	fmt.Fprintf(a.stderr, "brench: unknown command %q\n", args[0])
	if up := strings.ToUpper(args[0]); up != args[0] && runMethods[up] && len(args) > 1 && (strings.Contains(args[1], "://") || localShorthand(args[1]) != args[1]) {
		// brench post https://...: the bare form wants the method in capitals
		fmt.Fprintf(a.stderr, "Did you mean 'brench %s %s'? (without run, the method is written in capitals)\n", up, strings.Join(args[1:], " "))
	} else if s, ok := commandHints[args[0]]; ok {
		fmt.Fprintf(a.stderr, "Did you mean 'brench %s'?\n", s)
	} else if s := flagx.Suggest(args[0], commandNames); len(s) > 0 {
		fmt.Fprintf(a.stderr, "Did you mean 'brench %s'?\n", s[0])
	} else if s := benchmarkSuggest(args[0]); s != "" {
		fmt.Fprintf(a.stderr, "Did you mean 'brench %s' (a benchmark of %s)?\n", s, findProjectFile(""))
	} else if configLike(args[0]) {
		fmt.Fprintf(a.stderr, "To run a config file: brench run -f %s\n", args[0])
	} else if strings.Contains(args[0], ".") || strings.Contains(args[0], ":") {
		fmt.Fprintf(a.stderr, "To benchmark a URL, include the scheme: brench %s%s\n", schemeFor(args[0]), args[0])
		if port := localPortOf(args[0]); port != "" {
			fmt.Fprintf(a.stderr, "On this machine, brench :%s is short for http://localhost:%s\n", port, port)
		}
	}
	fmt.Fprintln(a.stderr, "Run 'brench help' for usage.")
	return ExitUsage
}

// schemeFor guesses the scheme a bare host[:port] most likely speaks: a
// local or private server, or a port other than 443/8443, is almost always
// plain HTTP, and suggesting https:// there leads to a TLS error.
func schemeFor(hostPort string) string {
	h, port := hostPort, ""
	if i := strings.IndexAny(h, "/?#"); i >= 0 {
		h = h[:i]
	}
	if host, p, err := net.SplitHostPort(h); err == nil {
		h, port = host, p
	}
	h = strings.Trim(h, "[]")
	if port == "443" || port == "8443" {
		return "https://"
	}
	if strings.EqualFold(h, "localhost") || strings.HasSuffix(strings.ToLower(h), ".localhost") || strings.HasSuffix(strings.ToLower(h), ".local") {
		return "http://"
	}
	if ip := net.ParseIP(h); ip != nil {
		if loadtest.IsPrivateIP(ip) {
			return "http://"
		}
	}
	if port != "" && port != "443" {
		return "http://"
	}
	return "https://"
}

// commandNames are the subcommands, for "did you mean".
var commandNames = []string{"run", "agent", "serve", "mcp", "gate", "find", "llm", "report", "share", "share-server", "vs", "history", "last", "again", "diff", "ls", "doctor", "init", "validate", "schema", "probe", "quickstart", "demo", "curl", "import", "ws", "grpc", "completion", "version", "help"}

// commandHints maps words people type for a command that has another name.
var commandHints = map[string]string{
	"trend": "history trend", "trends": "history trend", "list": "history list", "show": "history show",
	"rerun": "again", "repeat": "again", "compare": "diff", "open": "last --open", "runs": "history list",
}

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
	case "find":
		a.showHelp(findHelp)
	case "report":
		a.showHelp(reportHelp)
	case "history":
		a.showHelp(historyHelp)
	case "last":
		a.showHelp(lastHelp)
	case "again":
		a.showHelp(againHelp)
	case "diff":
		a.showHelp(diffHelp)
	case "ls":
		a.showHelp(lsHelp)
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
	case "validate":
		a.showHelp(validateHelp)
	case "schema":
		a.showHelp(schemaHelp)
	case "probe":
		a.showHelp(probeHelp)
	case "quickstart", "demo":
		a.showHelp(quickstartHelp)
	case "glossary", "terms":
		a.showHelp(glossaryHelp)
	case "curl":
		a.showHelp(curlHelp)
	case "import":
		a.showHelp(importHelpText())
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
	a.printHelpPage(w, mainHelp)
}

const mainHelp = `brench: honest HTTP benchmarks from your terminal, your CI and your browser.

New here? brench quickstart runs a 5-second demo and explains the report;
brench init then writes a config for your own service.

Usage:
  brench <URL> [flags]          benchmark a URL (same as brench run)
  brench probe URL [flags]      send one request, show it, its response, timings
  brench run [URL] [flags]      benchmark a URL or a config file
  brench curl -- curl ...       benchmark the request a curl command makes
  brench import KIND FILE       config from HAR, OpenAPI, .http, Postman, Bruno
  brench import mcp URL         make a config that calls an MCP server's tools
  brench ws URL [flags]         benchmark a WebSocket server (echo, subscribe)
  brench grpc HOST:PORT [flags] benchmark gRPC calls, unary or streaming
  brench gate [flags]           fail CI on a significant performance regression
  brench find URL --slo LIST    the highest rate the target sustains in an SLO
  brench vs URL_A URL_B [flags] compare two targets, interleaved rounds
  brench serve [flags]          start the local web UI on http://127.0.0.1:8080
  brench mcp [flags]            MCP server on stdio for coding agents
  brench agent [flags]          load agent for distributed runs (run --agents)
  brench llm [flags]            benchmark a streaming LLM endpoint (TTFT, tok/s)
  brench report <file> [flags]  posters, badges, HTML, Markdown from a result
  brench last [--open]          the newest run again (-o json|md|html)
  brench again [flags]          repeat the newest run (flags override), compare
  brench diff [A] [B]           compare two saved runs, with a significance test
  brench history [list|show|rm] every run brench saved, newest first
  brench history trend [TARGET] is a target getting slower? its runs over time
  brench ls                     the named benchmarks in ./brench.yaml
  brench share <file> --server URL  upload a result, get a share link
  brench share-server --data DIR    self-hosted share links with link previews
  brench doctor [URL] [--json]  is this machine (and target) fit to benchmark?
  brench init [URL]             answer a few questions, get a brench.yaml
  brench validate [FILE...]     check config files without sending load
  brench schema                 the JSON Schema of config files (for editors)
  brench quickstart             a 5-second demo on a built-in server, explained
  brench completion SHELL       completion for bash, zsh, fish or powershell
  brench version [--check]      version information (--check: a newer release?)
  brench help [command|topic]   show help for a command or a topic

Help topics (brench help TOPIC):
  glossary  the words in a report    stages    load that changes over time
  slo       pass or fail a run       checks    look at every response
  data      rows from a file         metrics   Prometheus, Grafana, OTel
  baseline  catch a regression against a saved run
  tracing   trace ids, Server-Timing, poisson or burst arrival
  trends    is my service getting slower over time?

Examples:
  brench https://example.com -c 50 -d 10s        50 connections for 10 seconds
  brench https://example.com -n 1000             1,000 requests, then stop
  brench https://example.com --rate 200 -d 30s   200 requests/s, fixed schedule
  brench https://example.com --slo 'p99<300ms,error-rate<1%'   exit 1 if missed
  brench https://localhost:8443/ --allow-private -k  local, self-signed cert
  brench run -f examples/simple.yaml --md -      config file, Markdown to stdout
  brench serve                                   open the web UI

Only benchmark systems you own or have permission to test. Private and loopback
addresses are blocked unless you pass --allow-private.

Run 'brench help run' for every run flag.
`

const runHelp = `Usage:
  brench run [URL] [flags]
  brench <URL> [flags]
  brench run [METHOD] URL [request items...] [flags]

Request items (as in httpie and xh), after the URL:
  Header:value   a header             field=value    a JSON string field
  param==value   a query parameter    field:=json    raw JSON (36, true, [1])
  field=@file    string from a file   field:=@file   JSON from a file
  field@file     a file upload (multipart/form-data body; ;type=MIME sets its
                 type)
  Fields make a JSON body (POST unless a method is given, Content-Type and
  Accept: application/json); user[name]=x and tags[]=x nest as in httpie.
  :8080/path means http://localhost:8080/path.
  Words after the URL are items only when every one of them is one.
      --print-curl        print the request as a curl command; sends nothing
      --show-secrets      with --print-curl: print secret header values
                          (by default they print as "$TOKEN" shell variables)

Basics (the request):
  -m, -X, --method M      HTTP method (default GET)
  -H, --header "K: V"     request header, repeatable; beats --header-file
      --header-file PATH  headers from a file, one "Name: value" per line (#
                          comments)
  -b, --body S            request body; -b @file reads it from a file (as curl
                          -d @file)
      --body-file PATH    read the request body from a file
      --content-type T    Content-Type header, e.g. application/json
  -u, --basic-auth U:P    HTTP basic auth (Authorization: Basic ...)
      --bearer TOKEN      Authorization: Bearer TOKEN (use "$TOKEN" from your
                          shell)
      --timeout D         whole-request timeout (default 10s)
  -f, --config PATH       YAML or JSON config file (flags override its values);
                          -f - reads it from stdin. With no URL and no -f,
                          brench uses ./brench.yaml (or brench.yml, brench.json)
  -e, --env NAME          use environment NAME of the config file
                          (environments:)
      --env-file FILE     values for ${env:NAME} in the config, NAME=value
                          lines; your environment wins. brench never reads .env
                          by itself
      --dry-run           print the resolved plan (config, environment, target,
                          headers with secrets hidden, load, steps, data,
                          checks, SLO, outputs) and exit 0 without sending a
                          request; -o json prints it as JSON
      --once, --debug     send ONE request (or one pass through the scenario's
                          steps) and show request, response, timings, extracted
                          values and checks; exit 1 if a check fails. Nothing
                          is recorded (also: brench probe URL)
      --body-limit N      --once: show at most N bytes of each body (default
                          2048)
      --name S            label for this run in reports and history
  Templates in the URL, headers and body: {{.RandInt}}, {{randInt 1 100}},
  {{randString 12}}, {{uuid}}, {{randItem "a" "b"}}, {{timestamp}},
  {{now "iso8601"}}, {{fake "email"}} (test data: names, emails, ...),
  {{.Vars.NAME}} from extract rules (see docs/guide/config.md).

Load shape:
  -c, --concurrency N     connections (closed loop) or default max in flight
                          (default 10)
  -d, --duration D        how long to measure: 10s, 1m, or plain seconds
                          (default 10s)
  -n, --requests N        stop after N requests (closed loop; -d becomes a cap,
                          default 3600s). With --rate, exactly N on the schedule
  -r, --rate N            requests per second on a fixed schedule; implies
                          --executor constant-rate (latency counts from the
                          intended send time)
      --max-rate N        closed loop capped at N requests/s in total (also caps
                          worker stages); not a schedule, so queueing is not
                          measured
      --executor E        closed | constant-rate (default: constant-rate if
                          --rate is set, else closed)
      --max-in-flight N   constant-rate: most requests open at once; over it,
                          arrivals are counted as dropped (default 1000)
      --warmup D          run load first for D, leave it out of every number
                          (default 0)
      --ramp D            closed: start workers gradually; constant-rate: ramp
                          the rate from 0
      --stages LIST       rate over time, DURATION:RATE pairs:
                          30s:100,1m:100,30s:0 ramps 0->100 in 30s, holds 1m,
                          ramps down; sets -d and --rate (the peak); not with
                          --ramp or --warmup. With -n the schedule ends after
                          N requests.
                          Workers instead (closed loop): 30s:10w,1m:50w,30s:0w
      --seed N            repeat each worker's random picks (weighted steps,
                          {{randInt}}, {{randString}}, {{uuid}}, {{randItem}},
                          {{fake}})
      --arrival A         how a fixed rate spaces requests: uniform (default),
                          poisson (random gaps, same average rate) or burst:N
                          (N at once); latency still counts from the schedule

Test data and checks:
      --data FILE         rows for {{.Data.COLUMN}}: a CSV with a header row, a
                          JSON array of objects, or a text file ({{.Data.line}})
      --data-mode M       sequential (default: in order, shared, wraps), random
                          (repeatable with --seed), unique (each row once, then
                          the run ends) or per-worker (worker i uses row i)
      --check K=V         check every response, counted per check (repeatable):
                          status=2xx  contains=TEXT  not-contains=TEXT
                          matches=REGEX  not-matches=REGEX  header=NAME[~TEXT]
                          json=PATH[=VALUE]  max-ms=500.
                          A failed check is not a failed request: gate with
                          --slo checks>99%

Tracing:
      --trace             send a W3C traceparent with every request; the report
                          lists the trace ids of the slowest and failed requests
      --trace-url T       make those ids links: {trace_id} is replaced, e.g.
                          'https://jaeger.example.com/trace/{trace_id}'
  Server-Timing response headers are read on their own: the report shows where
  the server says its time went (brench help tracing).

Advanced: TLS:
      --cacert FILE       trust this PEM CA certificate too (self-signed or
                          private CA; repeatable)
      --cert FILE         client certificate (PEM) for mutual TLS
      --key FILE          its private key (PEM; may be in the --cert file)
  -k, --insecure          do not check the server certificate (test servers
                          only)
      --sni NAME          TLS server name to send instead of the URL's host
      --tls-min V         lowest TLS version: 1.0, 1.1, 1.2 (default) or 1.3

Advanced: connection:
      --http1             HTTP/1.1 only (no h2 in the TLS handshake)
      --http2             HTTP/2 only: h2 over TLS, h2c (prior knowledge) over
                          http://
  -x, --proxy URL         send requests through an HTTP(S) or SOCKS5 proxy;
                          --proxy env uses HTTP_PROXY/HTTPS_PROXY/NO_PROXY
                          (without --proxy, brench never uses a proxy)
      --resolve H:P:ADDR  connect to ADDR for host H port P, keeping the URL,
                          Host and TLS name (as curl --resolve; repeatable)
      --connect-to H:P:H2:P2  connect to H2:P2 for H:P (as curl --connect-to;
                              repeatable)
      --connect-timeout D TCP connect timeout (default 10s)
      --max-conns N       at most N connections per host; requests wait for one
                          (the wait counts in latency)
      --disable-keepalive new connection for every request (measures connect
                          + TLS)
      --max-dials-per-sec N  pace new connections (default on Windows 500/s
                          after a burst of 50, elsewhere no limit; 0 = no
                          limit). Stops a slow target's accept queue
                          overflowing ("connection refused") when the pool
                          grows
  --http2, --proxy, --max-conns and --disable-keepalive send through Go's
  net/http client instead of brench's faster direct HTTP/1.1 path.

Thresholds:
      --slo LIST          checks for the finished run, e.g.
                          'p99<200ms,error-rate<1%,rps>1000';
                          metrics p50 p90 p95 p99 p999 avg min max (ms, s, us),
                          error-rate success-rate (%), rps, requests failed
                          dropped (counts), checks (% of response checks
                          passed); ops < <= > >=. Repeatable; also slo: in a
                          config. A missed check exits 1 and is listed in every
                          report. Narrow a check: 'p99{step=login}<300ms',
                          'error-rate{status=5xx}<0.1%' (see brench help slo)
      --abort-on-fail     stop the run as soon as an --slo check has clearly
                          failed (enough requests to judge it); the partial
                          report says why, exit 1
      --abort-after D     time the SLO may not stop the run (default 10s;
                          implies --abort-on-fail)

Baseline:
      --baseline FILE     compare this run with a saved result (--save-baseline
                          or --json file; a brench gate baseline works too):
                          p50, p95, p99, rps and error rate, e.g. "p99 +12% vs
                          baseline (significant)". A missing FILE is a note, not
                          an error
      --save-baseline FILE  save this run as the next baseline (after comparing,
                          so --baseline and --save-baseline can be the same
                          file)
      --fail-on-regression LIMITS  exit 1 when a metric got worse by more than
                          its limit: 10% (p50, p95, p99 and rps) or a list such
                          as p99:10%,rps:-5%,error-rate:1 (points). Needs
                          --baseline
      --history FILE      add this run to a history file (brench serve's format,
                          redacted) and read it first: a run that continues a
                          worsening streak gets a trend finding. Show the trend
                          with brench history trend --history FILE

Dev loop:
      --watch [PATHS]     run again each time a file changes: the config, data,
                          body and header files, and PATHS (files or folders,
                          e.g. --watch src/ or --watch=bin/server). Prints one
                          line per run and the change against the previous run;
                          Ctrl-C stops
      --exec CMD          start your server first, wait until it is ready, run,
                          then stop it and every process it started. Its output
                          goes to a log file. CMD runs without a shell unless it
                          uses shell syntax (|, &&, ;, >, $VAR, NAME=value ...).
                          A loopback target is then allowed without
                          --allow-private
      --wait-for T        ready when T answers: host:port (a TCP connect) or a
                          URL (2xx or 3xx). Default: the target's host and port
      --exec-timeout D    how long to wait for the server (default 60s)
      --exec-log FILE     the server's output (default:
                          brench-exec/server-PID.log in the temp folder, PID
                          being brench's)
      --no-save           leave this run out of the run history (also
                          BRENCH_NO_SAVE=1). Every run is saved there, redacted:
                          see brench last, again, diff and history
  A project file with benchmarks: names several runs: brench run NAME (see
  brench help ls).

Output:
  -o, --output F          print format F to stdout: json, md, junit, html, csv,
                          csv:steps, text (default) or quiet; or
                          -o FILE.json|.md|.xml|.html|.csv (.steps.csv: the
                          per-step table); repeat for more: -o r.json -o r.html
      --json PATH         write the full report (schema v2) as JSON
      --junit PATH        write a JUnit XML file (assertions and SLO become a
                          test case)
      --md PATH           write a Markdown summary for a PR comment or job
                          summary
      --html PATH         write the self-contained HTML report
      --csv PATH          write the per-second windows as CSV
                          use - as PATH to write to stdout; the terminal report
                          moves to stderr
      --share-dir DIR     write report.html, poster.svg/.png, og.svg/.png,
                          badge.svg/.png, summary.md and result.json into DIR
                          (see brench help report)
      --share URL         upload the redacted result to a brench share server
                          and print the link (see brench help share)
      --github-summary FILE  append the Markdown summary to FILE (default
                          $GITHUB_STEP_SUMMARY in GitHub Actions, which also
                          gets $GITHUB_OUTPUT values and ::error annotations)
      --no-ci-output      none of that in CI (also BRENCH_CI_OUTPUT=off)
  -q, --quiet             print one summary line instead of the full report
      --no-color          no ANSI colours (also: NO_COLOR=1, or when stdout is
                          not a terminal)
      --live              live dashboard on stderr (default on an interactive
                          terminal)
      --no-live           plain progress line instead of the dashboard
      --no-keys           no live controls: with the dashboard on a terminal,
                          + and - change the load by 10%, space pauses, q stops
                          and reports, ? lists the keys (also BRENCH_NO_KEYS=1)
` + metricsHelp + `
Safety:
      --allow-private     allow loopback, private and link-local targets (only
                          ones you own); also BRENCH_ALLOW_PRIVATE=1, or
                          allowPrivate: true in a config
      --allow-loopback    allow this machine only (127.0.0.1, ::1, localhost);
                          other private addresses stay blocked (also
                          ALLOW_LOOPBACK=1)
      --no-preflight      skip the connect check before the run (a dead target
                          exits 3 at once) and the early stop when the first 3 s
                          are all connection errors

Exit codes:
  0   finished; assertions and SLO passed (or none)
  1   an assertion or SLO check failed, --abort-on-fail stopped the run,
      every request failed, or a check failed on every response
  2   usage or config error (a template typo included)
  3   could not run: the target refused the connect check, the first 3 s were
      all connection errors, the run failed, or an output could not be written
  130 interrupted with Ctrl-C or q (the partial report is still printed)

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
  brench run -f bench.yaml --watch src/      rerun on every change, show delta
  brench http://127.0.0.1:8080/ --exec "go run ./cmd/api"   start, bench, stop
  brench run api                             benchmark api in brench.yaml
`

const serveHelp = `Usage:
  brench serve [flags]

Starts the local web UI and HTTP API. Binds to 127.0.0.1 by default.

Flags:
      --host H              listen address (default 127.0.0.1, env HOST)
      --port P              listen port (default 8080, env PORT)
      --allow-private       allow loopback and private targets (env
                            ALLOW_PRIVATE)
      --allow-loopback      allow this machine only: loopback targets, while
                            other private addresses stay blocked (env
                            ALLOW_LOOPBACK)
      --store-path PATH     history file (default: the run history brench run
                            and mcp share, see brench help history; env
                            STORE_PATH; empty = memory only); --history PATH is
                            the same
      --max-history N       runs kept in history (default 1000, env MAX_HISTORY)
      --max-workers N       safety cap on workers (default 1000, env
                            MAX_WORKERS)
      --max-duration N      safety cap on duration in seconds (default 3600, env
                            MAX_DURATION_SECONDS)
      --max-rps N           safety cap on requests per second (default 10000,
                            env MAX_REQUESTS_PER_SECOND)
      --cors ORIGINS        other origins allowed to call the API (default same
                            origin, env CORS_ALLOW_ORIGINS)
      --allowed-hosts LIST  Host names the UI answers to, e.g.
                            loopback,bench.internal ("loopback" = localhost and
                            127.0.0.1; default: loopback names on a loopback
                            listener; env ALLOWED_HOSTS). Set it with --host
                            0.0.0.0 so DNS-rebinding pages are refused
      --open                open the web UI in the browser once it is listening
      --pprof               expose /debug/pprof (env ENABLE_PPROF)
      --shutdown-timeout D  graceful shutdown timeout (default 10s, env
                            SHUTDOWN_TIMEOUT)
      --expand-env          fill ${env:NAME} placeholders in configs sent to the
                            API (off by default: placeholders are sent as
                            written)
      --env-allow LIST      the only variables --expand-env may read, e.g.
                            TOKEN,API_KEY; a config naming any other variable is
                            refused
      --env-hosts LIST      the only hosts a filled-in config may send requests
                            to: host, host:port or *.domain (subdomains), e.g.
                            api.example.com,*.staging.example.com; a config
                            for any other host is refused (needed by
                            --expand-env)

Do not combine --host 0.0.0.0 with --allow-private: anyone on your network could
then use brench to send load to your private network.

Local targets without a restart: on the default loopback listener (no --cors,
no --allowed-hosts) the web UI can allow them until the server stops
("Allow local targets"). Anywhere else it shows the command to restart with.

Examples:
  brench serve                                   http://127.0.0.1:8080
  brench serve --port 9000 --allow-private       test your own local services
  brench serve --store-path ""                   keep history in memory only
  brench serve --open                            and open it in the browser
`

// localPortOf is the port and path of localhost:PORT[/path] (or
// 127.0.0.1:PORT), for the ":PORT" shorthand hint; "" otherwise.
func localPortOf(arg string) string {
	for _, h := range []string{"localhost:", "127.0.0.1:"} {
		if rest, ok := strings.CutPrefix(arg, h); ok && rest != "" && rest[0] >= '0' && rest[0] <= '9' {
			return rest
		}
	}
	return ""
}
