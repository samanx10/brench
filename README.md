# brench

**Load testing that measures what users wait, not just what the load tool saw. One Go binary: terminal, CI and a local web UI.**

![brench card for an open-model run against a server that stalls 500 ms every 2 s: p99 511 ms](docs/samples/stall-open/og.svg)

*A real run against a local server that freezes for 500 ms every 2 seconds. At 1,000 requests per second on a fixed schedule, p99 is 511 ms. A closed-loop run of the same server with 10 connections reports p99 = 22.5 ms. [Why the two differ](docs/case-studies/p99-your-load-tester-is-hiding.md).*

## Install

Works today, with Go 1.27.5 or newer:

```bash
go install github.com/samanx10/brench@latest     # puts brench in $(go env GOPATH)/bin
```

After the first release (v0.2.0, not published yet), one command on any OS:

| OS | Command |
|---|---|
| Linux, macOS | `curl -fsSL https://raw.githubusercontent.com/samanx10/brench/main/scripts/install.sh \| sh` |
| Windows (PowerShell) | `irm https://raw.githubusercontent.com/samanx10/brench/main/scripts/install.ps1 \| iex` |
| Homebrew | `brew install samanx10/tap/brench` |
| Scoop | `scoop bucket add samanx10 https://github.com/samanx10/scoop-bucket; scoop install brench` |
| Docker | `docker run --rm ghcr.io/samanx10/brench version` |

The scripts check the SHA-256 of what they download, send no telemetry, never use sudo unless you pass `--sudo`, and take `--dry-run` to show what they would do. Release archives also carry man pages and shell completions. [docs/install.md](docs/install.md) has every option; `brench version --check` tells you when a newer release is out.

## Your first benchmark in 30 seconds

No server needed: brench brings a small demo one along.

```bash
brench quickstart
```

It starts the demo server on 127.0.0.1, sends 200 requests per second for 5 seconds, prints the report and then explains it in plain English: what p50 and p99 mean, why they differ here, what coordinated omission is, and whether the result can be trusted. Add `--both` to also run it the way most quick load tools do and see the two p99s side by side (4.60 ms against 189 ms on a laptop, same server).

Then point it at something of yours:

```bash
brench init                                        # a few questions, a commented brench.yaml and the command to run it
brench doctor https://your-service.example/health  # this machine and the target: TLS, a 401, a wrong port, battery, VM
brench https://your-service.example/health --rate 200 -d 30s --share-dir out/
```

The last line sends 200 requests per second for 30 seconds, measures each one from when it was due, prints the report, and writes an HTML report, posters, a badge, a Markdown summary and the JSON into `out/`. Use a service you own or may test. On your own machine add `--allow-private`; loopback and private addresses are blocked by default.

Already have a curl? `brench curl -c 50 -d 30s -- curl https://your-service.example/items -H 'Accept: application/json'`. A browser HAR file or an OpenAPI spec works too: see the [import guide](docs/guide/import.md). New to load testing? [Getting started](docs/guide/getting-started.md), [recipes](docs/guide/recipes.md) (copy-paste commands for common tasks) and the [glossary](docs/guide/glossary.md) (p50, p99, open and closed load) are written for you.

## Why it is different

- **Latency from the intended send time.** With `--rate`, request *k* is due at `start + k/rate` and is measured from then, so queueing behind a slow server counts. Service time is shown beside it, and requests the tool could not send are counted as dropped, never silently skipped. A run without a rate says that its numbers are service time only.
- **Every request in an HDR histogram.** p50 to p99.9 and the exact max, never from samples or averaged windows. Per-second windows are independent. Warmup is excluded.
- **"Is B faster?" with statistics.** `brench vs` interleaves rounds and gives a Mann–Whitney p-value and a bootstrap 95% CI, or says there is no significant difference. `brench gate` fails a pull request only on a significant regression above a threshold, and ships as a GitHub Action.
- **Results you can share.** `brench report` turns any result into an HTML report, SVG posters, a README badge and a PR-ready Markdown summary, rendered locally.
- **WebSocket and gRPC.** `brench ws` (echo round trips, handshakes, subscribe feeds) and `brench grpc` (unary calls by server reflection or a protoset) with the same latency model, percentiles and reports: [WebSocket](docs/guide/websocket.md), [gRPC](docs/guide/grpc.md).
- **Beyond one URL.** `brench llm` (time to first token, inter-token latency, tokens/s, where throughput stops scaling), `brench mcp` for coding agents, `brench agent` for load from several machines over ssh.
- **Local and safe by default.** No account, nothing leaves your machine, private targets blocked unless you say they are yours, reports never hold auth headers or bodies.

| | brench | [k6](https://github.com/grafana/k6) | [oha](https://github.com/hatoo/oha) | [vegeta](https://github.com/tsenart/vegeta) | [wrk2](https://github.com/giltene/wrk2) |
|---|---|---|---|---|---|
| Written in | Go | Go | Rust | Go | C |
| Load model | closed (`-c`) or constant rate (`--rate`) | closed and open (arrival-rate executors) | closed; `-q` sets a rate | constant rate | constant rate (`-R` is required) |
| Coordinated omission | latency from scheduled time, service time beside it, dropped count | arrival-rate executors keep sending while the target is slow | optional `--latency-correction` | open model by design | latency corrected from the schedule |
| Scenarios | YAML: weighted or ordered steps, JSON extraction | JavaScript | single URL | targets list | Lua scripts |
| A/B comparison | `brench vs`: interleaved rounds, significance test | not built in | not built in | not built in | not built in |
| CI gates | assertions, exit codes, JUnit, Markdown, `brench gate` | thresholds with a failing exit code | none built in | none built in | none built in |
| Protocols | HTTP/1.1, HTTP/2, WebSocket, unary gRPC | HTTP, WebSocket, gRPC and more | HTTP/1.1, HTTP/2 | HTTP/1.1, HTTP/2 | HTTP/1.1 |

All of these are good tools; this is how they differ as of December 2026, as far as we know. Pick **k6** for JavaScript scripting, more protocols or large managed tests (it is far more mature), **oha** for a quick terminal look, **vegeta** as a Go library or with Unix pipes, **wrk2** for fixed-rate load from a small C binary. More in [How brench compares](#how-brench-compares).

## See it on real numbers

- **[Case studies](docs/case-studies/README.md)**, run on a laptop with exact commands, raw JSON and caveats: [the p99 your load tester is hiding](docs/case-studies/p99-your-load-tester-is-hiding.md) (22.5 ms vs 511 ms), [is it actually faster?](docs/case-studies/is-it-actually-faster.md) (`vs` on identical and 10%-slower servers), [finding the knee of an LLM server](docs/case-studies/llm-streaming-knee.md), and [brench next to oha, k6, vegeta, wrk2 and ghz](docs/case-studies/reference-tools.md) (same target and machine: 95–97% of oha's closed-loop throughput with 12% more CPU per request, the least CPU of five tools at a fixed 10,000 req/s; every open-model tool reports a stall that oha's default hides at p90).
- **[Cookbook](examples/README.md)**: ready-to-run configs and scripts for a REST smoke test, a login-and-token flow, an SLO check, `vs` of two versions, a CI gate, an LLM sweep, distributed runs and MCP setup.
- **[Your first honest benchmark in 10 minutes](docs/launch/tutorial-first-benchmark.md)** if you are new to load testing, and the [reviewer brief](docs/launch/reviewer-brief.md) (what to check, known limitations) if you are not.

> brench is new. The report format (schema v2) and the features below are what this branch implements; see [docs/ROADMAP.md](docs/ROADMAP.md) for what is coming. The full user guide is in [docs/guide/](docs/guide/README.md).

## Contents

- [Quickstart](#quickstart)
- [Why "honest" numbers](#why-honest-numbers)
- [Reading the report](#reading-the-report)
- [CLI reference](#cli-reference)
- [Config files](#config-files)
- [Compare two targets: brench vs](#compare-two-targets-brench-vs)
- [Share: brench report and --share-dir](#share-brench-report-and---share-dir)
- [Using brench in CI](#using-brench-in-ci)
- [CI guide: GitHub Action, job summary and annotations, baseline regressions, GitLab, Jenkins](docs/guide/ci.md)
- [Go library and go test](#go-library-and-go-test)
- [LLM endpoints: brench llm](#llm-endpoints-brench-llm)
- [Coding agents: brench mcp](#coding-agents-brench-mcp)
- [Distributed load: brench agent](#distributed-load-brench-agent)
- [Web UI and HTTP API](#web-ui-and-http-api)
- [Safety model](#safety-model)
- [How brench compares](#how-brench-compares)
- [Building, Docker and releases](#building-docker-and-releases)
- [Contributing](#contributing)

## Quickstart

Install with Go 1.27.5 or newer:

```bash
go install github.com/samanx10/brench@latest   # puts brench in $(go env GOPATH)/bin
```

After the first tagged release (v0.2.0, not published yet) there are one-line installs for every OS: `curl -fsSL https://raw.githubusercontent.com/samanx10/brench/main/scripts/install.sh | sh` on Linux and macOS, `irm https://raw.githubusercontent.com/samanx10/brench/main/scripts/install.ps1 | iex` on Windows, Homebrew, Scoop and the image `ghcr.io/samanx10/brench`. See [Install](#install) and [docs/install.md](docs/install.md).

```bash
brench quickstart                              # a 5 s demo on a built-in server, explained
brench init                                    # questions in, a commented brench.yaml out
brench https://example.com -c 50 -d 10s        # 50 connections for 10 seconds
brench https://example.com --rate 200 -d 30s   # 200 requests per second, on a schedule
brench serve                                   # web UI on http://127.0.0.1:8080
brench curl -c 20 -- curl https://example.com/api -H 'Accept: application/json'  # already have a curl?
brench import har session.har -o session.yaml  # replay a browser recording (also: import openapi)
```

Testing something on your own machine? Loopback is blocked by default, so say so:

```bash
brench http://127.0.0.1:3000/health --allow-private -c 20 -d 5s
```

While a run is going, an interactive terminal shows a live dashboard on stderr: progress, completed vs target rate, requests in flight, the backlog of requests due but not yet sent, corrected and service-time p50/p99/p99.9, per-second p99 and req/s sparklines, a latency distribution strip and errors by class (`--no-live` for a single progress line; pipes and CI logs get plain lines). See [docs/guide/cli.md](docs/guide/cli.md#live-dashboard---live). Press Ctrl-C once to stop early: brench finishes the requests already in flight and still prints and writes the report. Press it twice to quit immediately.

## Why "honest" numbers

Most quick load tools run a fixed number of connections, and each connection sends its next request only after the previous one returns. That is a fine way to ask "how fast can 50 clients go?". It is a poor way to ask "what do my users wait?", because of **coordinated omission**: when the server slows down, the load tool slows down with it, and the requests that would have queued up are never sent, so they are never measured.

A small example. A server answers in 1 ms, but once during a 10-second test it freezes for 1 second.

- **Closed loop, 1 connection.** About 9,000 requests take 1 ms. One request takes 1,000 ms. The tool reports **p99 = 1 ms**. The freeze is a single slow request out of nine thousand.
- **What users saw.** Users kept arriving at 1,000 per second. The 1,000 who arrived during the freeze waited anywhere from 1 to 1,000 ms. That is 10% of all requests, so **p99 is about 900 ms**.

Same server, same freeze; the first number is off by nearly 1000x.

Measured for real on a laptop, with a server that freezes for 500 ms every 2 seconds: 10 closed-loop connections reported p99 = 22.5 ms, 1,000 requests per second on a schedule reported p99 = 511 ms ([case study](docs/case-studies/p99-your-load-tester-is-hiding.md)).

brench handles this in two ways:

1. **`--rate N` (constant-rate executor).** Requests are scheduled at fixed times (`start + k/rate`), whether or not earlier ones came back, up to `--max-in-flight`. Latency is measured from the scheduled time, so waiting in line counts. If too many requests are already open, the extra ones are counted as **dropped**, never silently skipped. Service time (from the actual send) is reported next to it; the gap between the two is time requests spent waiting to be sent. Requests the server holds after they were sent count in both, which is why a separate closed-loop run is the fair comparison for a server-side stall.
2. **Closed-loop runs say what they cannot see.** A `-c N` run without a rate reports service time and prints a note that queueing is not visible in it.

The rules brench follows for every number are written down in [.agents/skills/benchmark-methodology/SKILL.md](.agents/skills/benchmark-methodology/SKILL.md): every request goes into an HDR histogram (3 significant digits), percentiles are never computed from samples or averaged across windows, the time series holds independent 1-second windows instead of running averages, warmup is excluded, and percentiles with too few requests behind them are flagged.

## Reading the report

The terminal report is built from the same JSON report that `--json` writes. Sections that have no data are left out. A real run, from the [case study](docs/case-studies/p99-your-load-tester-is-hiding.md): 1,000 requests per second against a server that stalls for 500 ms every 2 seconds, on a Windows laptop (abridged):

```text
  brench  open model, 1000 req/s  GET http://127.0.0.1:18230/stall?every=2&for=500
          fixed rate 1,000 req/s (open model) · max 1,000 in flight
          20 s measured · 2 s warmup not counted

  Result    completed
  Requests  20,000 in 20 s  ·  1,000.0 req/s
  Success   100.00%  ·  no failures

  Latency                            from each request's scheduled send time
    p50        10.9 ms   half of requests were faster than this
    p90         345 ms   9 in 10 were faster
    p95         439 ms   19 in 20 were faster
    p99         511 ms   99 in 100 were faster: the slow end people notice
    p99.9       599 ms   999 in 1,000 were faster
    max         628 ms   the single slowest request
    mean       83.9 ms   ± 143 ms · averages hide the slow tail
    service     507 ms   p99 from actual send; the gap above is queueing

  Per second                                           one column per second
    req/s   ████████████████████  min 1,000.0 · max 1,000.0
    p99     ▆▇▆▇▇▇▆██▇▆▇▆▇▆▇▆▇▇▇  min 471 ms · max 618 ms

  Where the time went        p50 / p99, for requests that paid for the phase
    Connect     1.92 ms / 22.4 ms         ×102  TCP connection setup
    TTFB        6.12 ms / 504 ms       ×20,000  server work + network
    Transfer       0 ms / 74.0 ms      ×20,000  reading the response body
    102 new connections; 99.5% of requests reused one
```

The same server measured with 10 closed-loop connections reports p99 = 22.5 ms. The report's "Coordinated omission" section compares latency with service time from the same run; here the stalled requests were already in flight, so service time includes the stall and that section reports little queueing. The case study explains why, and why the separate closed-loop run is the real comparison.

The full report also has a latency histogram, a breakdown of where the time went (DNS, connect, TLS, time to first byte, transfer, connection reuse), per-step numbers for scenarios, and status codes and errors. Colours appear only on a terminal; `--no-color` or `NO_COLOR=1` turns them off. Green is used only for assertions that passed.

| Term | Meaning |
|---|---|
| p50, p90, p95, p99, p99.9 | p99 = 99 of 100 requests were faster than this. Tail percentiles (p99, p99.9) are what users notice. With fewer than 100 (p99) or 1,000 (p99.9) requests they are close to the max, and the report says so. |
| max | The slowest single request, exact. |
| mean | The average. Shown, but averages hide the slow tail. |
| service time | Actual send to response. In a closed-loop run this is the only latency there is. |
| dropped | Requests the schedule wanted to send while `--max-in-flight` were already open. |
| req/s | Achieved throughput over the measured window (warmup excluded). |

The JSON report is documented field by field in [docs/report-schema.md](docs/report-schema.md).

## CLI reference

```text
brench <URL> [flags]          benchmark a URL (same as brench run)
brench run [URL] [flags]      benchmark a URL or a config file
brench curl [flags] -- curl … benchmark the request a curl command makes
brench import KIND FILE       make a config from a HAR file, an OpenAPI spec, a .http file, a Postman or Bruno collection
brench vs URL_A URL_B [flags] compare two targets, interleaved rounds
brench report <file> [flags]  posters, badges, HTML and Markdown from a saved result
brench gate [flags]           fail CI on a significant performance regression
brench llm [flags]            benchmark a streaming LLM endpoint (TTFT, ITL, tokens/s)
brench mcp [flags]            MCP server on stdio for coding agents
brench agent [flags]          load agent for distributed runs (run --agents)
brench serve [flags]          start the local web UI
brench quickstart [flags]     a 5-second demo on a built-in server, explained in plain English
brench init [URL] [flags]     a commented config from a few questions (or flags with --yes)
brench doctor [URL] [flags]   check this machine and the target before a benchmark
brench version                print version, commit, build date, Go version and platform
brench help [command]         help for a command
```

Running `brench` with no arguments prints help. Flags and the URL can come in any order.

### Run flags

| Flag | Default | Meaning |
|---|---|---|
| `-c, --concurrency N` | 10 | Closed loop: number of connections. Constant rate: default max in flight. |
| `-d, --duration D` | 10s | How long to measure. `10s`, `2m`, `1m30s` or plain seconds. Rounded up to whole seconds. |
| `-r, --rate N` | 0 (off) | Requests per second on a fixed schedule. Selects the constant-rate executor. |
| `--executor E` | auto | `closed` or `constant-rate`. Auto: constant-rate when a rate is set, otherwise closed. `closed` with `--rate` throttles the connections instead. |
| `--max-in-flight N` | `-c` if given, else 1000 (or `MAX_WORKERS` if lower) | Constant rate: most requests open at once. More arrivals are counted as dropped. |
| `--warmup D` | 0 | Send load for D first and leave it out of every number. |
| `--ramp D` | 0 | Closed: start connections gradually over D. Constant rate: ramp the rate up from 0 over D. |
| `--timeout D` | 10s | Per-request timeout (1 to 60 s). |
| `-m, --method M` | GET | HTTP method: GET, POST, PUT, PATCH, DELETE, HEAD, OPTIONS. |
| `-H, --header "K: V"` | | Request header. Repeat for more. |
| `-b, --body S` | | Request body. |
| `--body-file PATH` | | Read the request body from a file. |
| `-f, --config PATH` | | YAML or JSON config file. Flags override its values. |
| `--name S` | | Label for the run in reports and history. |
| `--json PATH` | | Write the full report (schema v2) as JSON. |
| `--junit PATH` | | Write JUnit XML: one test case, failed when an assertion fails. |
| `--md PATH` | | Write a Markdown summary for a PR comment or a CI job summary. |
| `--share-dir DIR` | | Write `report.html`, `poster.svg`, `og.svg`, `badge.svg`, `summary.md` and `result.json` into DIR. |
| `-q, --quiet` | | Print one summary line instead of the full report. |
| `--no-color` | | No ANSI colours. Also off with `NO_COLOR`, `TERM=dumb`, or when output is not a terminal. |
| `--allow-private` | | Allow loopback, private and link-local targets. See [Safety model](#safety-model). |
| `--agents LIST` | | Run the load from brench agents: `ssh://[user@]host[:port]` or `host:port`, comma-separated. See [Distributed load](#distributed-load-brench-agent). |
| `--agent-token T` | | Token for `host:port` agents (or `BRENCH_AGENT_TOKEN`). |
| `--agent-fingerprint FP` | | Pin TCP agents' TLS certificates (`sha256:...`, printed by `brench agent`); or `host:port#sha256:...` in `--agents`. |
| `--agent-insecure` | | Plaintext TCP to agents started with `--insecure` (warns). |
| `--agent-cmd CMD` | `brench agent --stdio` | Remote command for `ssh://` agents. |

Use `-` as the path for `--json`, `--junit` or `--md` to write it to stdout; the human report then goes to stderr so the two never mix. Older flag names from api-benchmark still work: `--workers` (`-c`), `--rps` (`-r`), `--url`.

Written reports never contain secret-looking header values (`Authorization`, `Cookie`, anything with `token`, `key`, `secret`, `password`, `auth` or `session` in the name) or request bodies; they are replaced with `[redacted]`.

### Exit codes

| Code | Meaning |
|---|---|
| 0 | The run finished and every assertion passed (or there were none). |
| 1 | The run finished and something it judged failed: an assertion or `--slo` check, `--fail-on-regression`, **every request failed**, or a `--check` failed on every response. |
| 2 | Usage or config error, including a target the safety rules block. |
| 3 | The run could not start or failed, or an output file could not be written. A distributed run where some agents did not report also exits 3. |
| 130 | Stopped with Ctrl-C. The partial report is still printed and written. |

`brench vs` exits 0 whatever the verdict; `brench gate` exits 1 on a regression. Each command's codes are in `brench help <command>`.

### Environment variables

`brench run` and `brench serve` share these safety limits:

| Variable | Default | Meaning |
|---|---|---|
| `ALLOW_PRIVATE` | false | Same as `--allow-private`. |
| `MAX_WORKERS` | 1000 | Highest allowed concurrency. |
| `MAX_DURATION_SECONDS` | 3600 | Longest allowed run. |
| `MAX_REQUESTS_PER_SECOND` | 10000 | Highest allowed rate. |
| `MAX_BODY_BYTES` | 1048576 | Largest request body. |
| `MAX_RESPONSE_BODY_BYTES` | 1048576 | Response bytes read per request. |
| `DEFAULT_TIMEOUT_SECONDS` | 10 | Timeout when none is given. |

## Config files

Anything you can say with flags you can put in a YAML or JSON file, plus assertions and multi-step scenarios. Unknown fields are an error, so a typo fails loudly instead of being ignored. Runnable examples live in [examples/](examples/); a test parses and validates every one of them.

```yaml
# bench.yaml
name: checkout-api
url: https://staging.example.com/api/checkout
method: POST
headers:
  Content-Type: application/json
body: '{"cart": 42}'
requestsPerSecond: 500        # constant-rate executor
maxInFlight: 500
warmupSeconds: 5
durationSeconds: 60
timeoutSeconds: 5
assertions:
  maxP99Ms: 250
  maxP999Ms: 800
  maxErrorRate: 0.5           # percent
  minRps: 480
```

```bash
brench run -f bench.yaml --json result.json
```

| Field | Default | Meaning |
|---|---|---|
| `name` | | Label for history and reports. |
| `url`, `method`, `headers`, `body` | `method: GET` | The request. Not needed when `scenario` is set. |
| `workers` | 10 | Closed: connections. Constant rate: default `maxInFlight`. |
| `requestsPerSecond` | 0 | Target rate. Above 0 selects constant-rate unless `executor` says otherwise. |
| `executor` | auto | `closed` or `constant-rate`. |
| `maxInFlight` | `workers` when given, else 1000 | Constant-rate concurrency cap; overflow is counted as dropped. |
| `durationSeconds` | 10 | Measured window. |
| `warmupSeconds` | 0 | Run first, excluded from results. |
| `rampUpSeconds` | 0 | Closed: start workers gradually. Constant rate: ramp the rate from 0. |
| `timeoutSeconds` | 10 | Per request, 1 to 60. |
| `assertions` | | See below. |
| `scenario` | | See below. |

**Assertions** turn a run into a pass or fail (exit code 1 and a JUnit failure when one fails). Latencies are in milliseconds, rates in percent.

| Field | Fails when |
|---|---|
| `maxP95Ms`, `maxP99Ms`, `maxP999Ms`, `maxAvgMs` | that latency is above the value |
| `maxErrorRate` | failed requests are above this percentage |
| `minSuccessRate` | successful (2xx/3xx) requests are below this percentage |
| `minRps` | achieved throughput is below this |
| `requireStatus` | any response has a status not in this set, e.g. `{200: true, 201: true}` |

### Scenarios

A scenario replaces the single `url` with up to 20 steps.

- `mode: weighted` (default): each iteration picks one step at random by `weight`. Use it for a traffic mix.
- `mode: sequence`: each iteration runs every step in order, like one user logging in and then using the token. `extract` pulls values out of a JSON response for later steps, and `thinkTimeMs` pauses after a step.

```yaml
name: login-then-fetch
workers: 10
durationSeconds: 20
scenario:
  mode: sequence
  steps:
    - name: login
      method: POST
      url: https://staging.example.com/login
      body: '{"user": "load-{{.RandInt}}"}'
      extract:
        token: data.token          # dot path into the JSON response
    - name: profile
      url: https://staging.example.com/me
      headers:
        Authorization: "Bearer {{.Vars.token}}"
      thinkTimeMs: 100
```

Step fields: `name` (defaults to `METHOD path`), `method`, `url`, `headers`, `body`, `weight`, `extract`, `thinkTimeMs`. URLs, headers and bodies are Go templates with `{{.RandInt}}`, `{{.Vars.<name>}}` and the functions `randInt min max`, `upper` and `lower`. The older single-value `extractor` field and `{{.Prev.<field>}}` still work. The report shows latency, failures and status codes per step.

## Compare two targets: brench vs

Two runs of the same benchmark never give the same p99, so "B was 5% faster" after one run each means little. `brench vs` runs short rounds in alternating order (A, B, then B, A, ...) so drift on the machine hits both sides, merges each side's histograms exactly, and compares every metric (p50, p95, p99, p99.9, throughput, error rate) across rounds with a Mann–Whitney U test and a bootstrap 95% confidence interval of the median ratio.

```bash
brench vs http://127.0.0.1:3000/ http://127.0.0.1:3001/ --allow-private \
  --label-a node --label-b rust --rate 2000 --round 10s --rounds 6 --json vs.json
```

It prints one verdict such as `rust is 2.9x faster than node at p99 (95% CI 2.7x–3.1x, p = 0.002)`, or says there is no significant difference. Every run flag sets the shared load; `--rounds N` (default 6, at least 4 to ever reach p < 0.05), `--round D` (default 10s; `-d` is ignored), `--label-a`/`--label-b`, `--alpha` (0.05), `--min-change` (`0.05` or `5%`, default 5%) and `--share-dir DIR` control the comparison. It exits 0 whatever the verdict. Guide: [docs/guide/compare.md](docs/guide/compare.md).

## Share: brench report and --share-dir

`brench report` turns a saved result (from `brench run`, `brench vs` or `brench llm` with `--json`; the type is detected) into shareable files. Everything is rendered locally, with no external requests; targets are shown without credentials or query strings.

```bash
brench run https://api.example.com --rate 200 -d 30s --json run.json
brench report run.json --og og.svg --badge badge.svg     # 1200x630 card, README badge
brench report vs.json --share-dir share/                 # all files at once
brench report run.json --md - >> "$GITHUB_STEP_SUMMARY"
```

Outputs: `--html` (self-contained report), `--svg` (1080x1350 poster), `--og` (1200x630 card), `--badge`, `--md`, and `--share-dir DIR` for all of them plus `result.json`; `--theme dark|light`. `brench run`, `brench vs` and `brench llm` take `--share-dir DIR` and write the same set right after they finish (not yet for distributed runs). Guide: [docs/guide/share.md](docs/guide/share.md).

## Using brench in CI

Start the service in the job, benchmark it, and let the exit code gate the build:

```yaml
# .github/workflows/bench.yml
jobs:
  bench:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v7
      - uses: actions/setup-go@v7
        with: { go-version: "1.27.5" }
      - run: go install github.com/samanx10/brench@latest
      - run: ./start-my-service.sh &        # your service on 127.0.0.1:8080
      - name: benchmark
        run: |
          brench run -f bench.yaml --allow-private \
            --junit brench.xml --json brench.json --md - >> "$GITHUB_STEP_SUMMARY"
      - uses: actions/upload-artifact@v7
        if: always()
        with: { name: brench, path: "brench.*" }
```

- The step fails with exit code 1 when an assertion fails (or every request failed), 2 on a config mistake, 3 when the run itself failed or could not reach the target.
- `--md -` writes a Markdown summary (headline table, coordinated-omission note, assertions, folded details) to stdout for the job summary or a PR comment. The full terminal report still appears in the log, on stderr.
- `--junit` gives test-report tools one test case per run.
- `--json` keeps the full schema v2 report for later comparison.

CI machines are noisy. A single run against a tight threshold will flake; leave headroom, or use `brench gate`.

### brench gate and the GitHub Action

`brench gate` fails a pull request only on a regression that is statistically significant **and** bigger than `--max-regression`. The recommended mode is **interleaved**: start the base build and the PR build side by side and pass `--baseline-target`; brench measures them in alternating rounds (like `brench vs`), so drift on a shared CI runner hits both sides and cancels, and tests the paired per-round ratios with an exact Wilcoxon signed-rank test (default 8 rounds, threshold 10%). Only p50, throughput and error rate can fail the gate by default (`--metrics` adds p95/p99), and their p-values are Holm-adjusted together so an unchanged build fails at most alpha (5%) of the time. The fallback is **sequential**: compare against runs saved earlier with a Mann–Whitney U test; it cannot tell runner drift from a code change, so it warns and its default threshold is 25%. Error rate uses `--max-error-increase` in percentage points (default 1). When nothing regressed but p50 scatters more than `--max-noise` (default 20%), the result is "too noisy to judge" (exit 0 with a warning, 1 with `--fail-on-noise`).

```bash
# interleaved: base build on :8080, PR build on :8081
brench gate --baseline-target http://127.0.0.1:8080/api --md comment.md http://127.0.0.1:8081/api -c 10 -d 10s --allow-private
# sequential
brench gate --save-baseline base.json --runs 5 http://127.0.0.1:8080/api -c 10 -d 10s --allow-private
brench gate --baseline base.json --runs 5 --md comment.md http://127.0.0.1:8080/api -c 10 -d 10s --allow-private
brench gate --baseline base.json --current cur.json     # compare files you already have
```

Exit codes: 0 no regression, 1 regression, 2 usage error, 3 a run failed. The repository root is also a composite GitHub Action that gates pull requests (interleaved with `baseline-target`, or against a baseline cached on the default branch) and keeps one PR comment up to date:

```yaml
      - uses: samanx10/brench@main   # pin a tag or commit SHA in real use
        with:
          baseline-target: http://127.0.0.1:8080/api   # base build, started in an earlier step
          command: http://127.0.0.1:8081/api -c 10 -d 10s --warmup 2s --allow-private
```

Inputs: `command` (the gate's run flags), `baseline-target`, `rounds`, `runs`, `max-regression`, `max-noise`, `fail-on-noise`, `max-error-increase`, `alpha`, `mode` (`auto`, `interleaved`, `save`, `gate`), `cache-key`, `comment`, `fail-on-regression`, `github-token`, `version`, `go-version`, `setup-go`. Outputs: `regressed`, `noisy`, `status`, `exit-code`, `report-md`, `report-json`, `mode`. Details and a copy-paste workflow that builds both: [docs/ci.md](docs/ci.md). The same action also runs any brench command with `args:` (plus `slo`, `config`, an artifact and step outputs such as `p99_ms`): [docs/guide/ci.md](docs/guide/ci.md).

## Go library and go test

Assert a handler's latency inside `go test` with the same engine (`go get github.com/samanx10/brench`):

```go
func TestLoadListItems(t *testing.T) {
	res := brenchtest.Run(t, api.Handler(), brenchtest.Path("/items"), brenchtest.Rate(300))
	brenchtest.AssertP99Below(t, res, 25*time.Millisecond)
	brenchtest.AssertNoErrors(t, res)
}
```

`brenchtest` serves the handler on an `httptest` server, honours `-short`, and fails with the numbers and a hint. `bench.Run(ctx, bench.Options{...})` is the same from any Go program, and `brenchtest.Compare` is `brench vs` for two handlers. Both packages follow semver. See the [Go library guide](docs/guide/go-library.md).

## LLM endpoints: brench llm

Benchmarks an OpenAI-compatible streaming chat endpoint (`POST {base}/chat/completions` with `stream: true`: vLLM, Ollama, llama.cpp server, LM Studio, hosted APIs) across a concurrency sweep. Per level it reports time to first token, inter-token latency and end-to-end latency from HDR histograms, plus aggregate and per-stream tokens per second, and names the level where throughput stops scaling.

```bash
brench llm --base-url http://127.0.0.1:11434/v1 --model llama3.2 --allow-private -c 1,2,4 -n 20
brench llm --base-url https://api.openai.com/v1 --model gpt-4o-mini --api-key-env OPENAI_API_KEY -c 1,4 -d 20s
```

`--api-key-env` takes the **name** of an environment variable; the key is never stored or printed. Defaults: `-c 1`, `-d 30s` per level, `--max-tokens 256`, `--timeout 120s`. Guide: [docs/guide/llm.md](docs/guide/llm.md).

## Coding agents: brench mcp

`brench mcp` is a Model Context Protocol server over stdio (JSON-RPC 2.0, protocol 2025-06-18) with eight tools: `run_benchmark`, `explain_result`, `compare_targets`, `find_rate`, `benchmark_llm`, `check_regression`, `list_runs` and `get_run`.

```bash
claude mcp add brench -- brench mcp
```

Private targets need **both** `brench mcp --allow-private` and `"allowPrivate": true` on the tool call. History is shared with `brench serve` when both use the same `--store-path`. Setup for Claude Code, Claude Desktop, Cursor and Codex, plus CLI recipes: [docs/agents.md](docs/agents.md).

## Distributed load: brench agent

When one machine runs out of CPU or sockets, `brench run --agents` splits the rate or connections across several machines, starts them at one corrected start time, and merges their exact HDR histograms into one report.

```bash
brench run https://api.example.com/health --rate 6000 -d 60s \
  --agents ssh://ubuntu@load1,ssh://ubuntu@load2,ssh://ubuntu@load3
```

`ssh://` agents run `brench agent --stdio` over ssh (no open ports, no token). TCP agents use `brench agent --listen 127.0.0.1:7070 --token T`, which speaks TLS 1.3 and prints its certificate fingerprint; the controller pins it with `--agents 127.0.0.1:7070#sha256:...` and sends `--agent-token T` only inside the verified session. A non-loopback listen address needs `--listen-public`; plaintext needs `--insecure` and `--agent-insecure`. The live dashboard and `--share-dir` work as for a single run. Each agent enforces its own safety limits. A run where some agents did not report is labelled partial and exits 3. Details: [docs/distributed.md](docs/distributed.md).

## Web UI and HTTP API

```bash
brench serve                  # http://127.0.0.1:8080
brench serve --port 9000 --allow-private
```

The UI is embedded in the binary (vanilla JavaScript, no build step, no external requests). You configure a run (fixed concurrency or fixed rate, warmup, scenarios), watch it live with per-second charts, and get the full honest report: percentiles to p99.9, histogram, a scatter of sampled requests over time, phase breakdown, per-step stats and the coordinated-omission callout. Runs are kept in the run history every command shares (`<user config dir>/brench/runs.json`; CLI runs show up there too) where you can reopen, compare and delete them, and every run has a self-contained HTML report you can save or print. Comparisons from `brench vs` and LLM runs are kept too (`compares.json` and `llm-runs.json` next to the history file). Guide: [docs/guide/web-ui.md](docs/guide/web-ui.md).

`brench serve` flags (each also has an environment variable): `--host` (`HOST`, default `127.0.0.1`), `--port` (`PORT`, 8080), `--allow-private` (`ALLOW_PRIVATE`), `--store-path` (`STORE_PATH`; `--store-path ""` keeps history in memory, an empty `STORE_PATH` falls back to the default run history, `<user config dir>/brench/runs.json`, or `data/runs.json` when that file exists in the current folder), `--max-history` (`MAX_HISTORY`, 1000), `--max-workers`, `--max-duration`, `--max-rps`, `--cors` (`CORS_ALLOW_ORIGINS`, same origin only), `--allowed-hosts` (`ALLOWED_HOSTS`, the `Host` names the UI answers to; the container image sets `loopback`), `--pprof` (`ENABLE_PPROF`), `--shutdown-timeout` (`SHUTDOWN_TIMEOUT`, 10s). A flag beats its environment variable.

The UI talks to a small JSON API you can script against:

| Method and path | Does |
|---|---|
| `POST /api/tests` | Start a run. Body: a config as in [Config files](#config-files). At most 10 per minute per client. |
| `GET /api/tests?limit=&offset=` | List past runs. |
| `GET /api/tests/{id}` | Status of a run. |
| `POST /api/tests/{id}/stop` | Stop a run. |
| `GET /api/tests/{id}/results` | The report (schema v2 JSON). |
| `GET /api/tests/{id}/report.html` | Self-contained HTML report. |
| `DELETE /api/tests/{id}` | Delete a run from history. |
| `GET /api/tests/{id}/poster.svg`, `og.svg`, `badge.svg` | Share images (`?theme=light`, `?download=1`). |
| `POST /api/compare`, `GET /api/compare`, `GET /api/compare/{id}` | Start, list and get `brench vs` comparisons. |
| `POST /api/compare/{id}/stop`, `DELETE /api/compare/{id}` | Stop or delete a comparison. |
| `GET /api/compare/{id}/poster.svg`, `og.svg`, `badge.svg` | Comparison share images. |
| `POST /api/llm`, `GET /api/llm`, `GET /api/llm/{id}`, `POST /api/llm/{id}/stop` | Start, list, get and stop LLM runs. |
| `GET /api/llm/{id}/poster.svg`, `og.svg`, `badge.svg` | LLM run share images. |
| `GET, POST /api/profiles`, `GET, DELETE /api/profiles/{name}` | Saved configs. |
| `GET /api/trash`, `POST /api/trash/restore` | Undo a delete within 60 s (`{"kind": "run", "id": "..."}`; `"setup"` for a saved setup). |
| `GET /ws/tests/{id}` | WebSocket of live snapshots (about every 500 ms). |
| `GET /ws/compare/{id}` | WebSocket of comparison progress. |
| `GET /health`, `GET /readyz` | Liveness (`{"status":"ok","service":"brench"}`) and readiness. |
| `GET /metrics` | Prometheus metrics for the current run: the same `brench_*` families as `brench run --prometheus` ([metrics guide](docs/guide/metrics.md)), plus a `test_id` label. |

## Safety model

brench is a load generator. Pointed at the wrong place it is a denial-of-service tool, so it is careful by default:

- **Only test what you own** or have written permission to test. That includes staging environments run by other teams and third-party APIs.
- **Private targets are blocked** unless you pass `--allow-private` (or `ALLOW_PRIVATE=true`): loopback (`127.0.0.0/8`, `::1`), `0.0.0.0/8`, private ranges (`10/8`, `172.16/12`, `192.168/16`, `fc00::/7`), link-local (`169.254/16`, `fe80::/10`) and `localhost`. Host names are resolved and checked before the run starts.
- **Limits** cap concurrency, rate, duration, timeouts and body sizes ([environment variables](#environment-variables)). Request methods are limited to the usual seven; redirects are followed at most three times.
- **The web UI binds to 127.0.0.1.** Do not run `brench serve --host 0.0.0.0 --allow-private`: anyone who can reach the port could use your machine to send load into your private network. brench prints a warning if you do.
- **Reports hold no secrets or personal data**: secret-looking headers and request bodies are redacted in written reports, and the environment section records only brench and Go versions, OS, architecture and CPU count, never host names, user names or IP addresses.
- No stealth features, IP rotation or protection bypasses, now or later.

## How brench compares

All of these are good tools. This is how they differ as of December 2026, as far as we know; check each project's docs for the current state.

The feature table is [at the top](#why-it-is-different).

When to pick something else:

- **k6** when you want to script tests in JavaScript, need protocols beyond HTTP, WebSocket and unary gRPC, or run large managed distributed tests. It is far more mature than brench.
- **oha** for a quick, pretty look at an endpoint from the terminal.
- **vegeta** when you want a Go library or to compose attacks and reports with Unix pipes.
- **wrk2** for fixed-rate load from a small C binary with Lua hooks.

brench aims at the gap between them: honest open-model numbers by default when you give a rate, explanations a beginner can follow, and reports that drop straight into CI and pull requests.

## Building, Docker and releases

```bash
git clone https://github.com/samanx10/brench && cd brench
make build          # ./brench with version, commit and date stamped in
make check          # gofmt check, go vet, go test -race
make lint vuln      # golangci-lint, govulncheck
make smoke          # build and run against a throwaway local server
make help           # every target
```

Docker (the image runs `brench serve`; publish the port on loopback only):

```bash
docker build -t brench .
docker run --rm -p 127.0.0.1:8080:8080 -v brench-data:/data brench
docker compose up                         # same, via compose.yaml
docker compose --profile monitoring up    # plus Prometheus and Grafana on 127.0.0.1
```

A systemd unit for a long-running UI is in [packaging/brench.service](packaging/brench.service). Tagged versions (`v*`) are built by [goreleaser](.goreleaser.yaml) for Linux, macOS and Windows on amd64 and arm64 and attached to a draft GitHub release with checksums and SBOMs, plus a multi-arch distroless image; `make release-snapshot` is the local dry run. Install options: [docs/install.md](docs/install.md). Release notes: [CHANGELOG.md](CHANGELOG.md).

## Contributing

brench is built by people and coding agents together. Start with [AGENTS.md](AGENTS.md) (principles, layout, checks, how parallel work is organised) and [HANDOFF.md](HANDOFF.md) (current state). Every number brench prints follows [the methodology rules](.agents/skills/benchmark-methodology/SKILL.md); changes to the engine are checked with real runs as described in [verify-brench](.agents/skills/verify-brench/SKILL.md).

Bug reports with the `--json` report attached are the most useful kind.

## License

[MIT](LICENSE) © 2026 Saman Pandey
