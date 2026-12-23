# brench

**Honest HTTP benchmarks from one Go binary: in your terminal, in CI, and in a local web UI.**

brench sends load to an HTTP service you own and tells you how long people would wait, including the queueing most quick load tools leave out. Every number comes with a one-line explanation, so you can read the report on your first day and still defend it in a design review.

```bash
go install github.com/samanx10/brench@latest
brench https://example.com -c 50 -d 10s
```

Replace `https://example.com` with a service you own or have permission to test.

- **Two load models, clearly labelled.** Fixed concurrency (closed loop) answers "how fast can 50 clients go?". Fixed rate (`--rate`, open model) answers "what do users wait at 500 requests per second?" and measures latency from when each request was *due*.
- **Percentiles you can trust.** p50 to p99.9 and the exact max come from an HDR histogram of every request, not a sample. Warmup is run and then left out.
- **Made for CI.** Assertions on p95, p99, p99.9, error rate and throughput; exit codes; JUnit XML; a Markdown summary for pull requests; a versioned JSON report.
- **Local and safe by default.** One binary, no account, nothing leaves your machine. Private and loopback addresses are blocked unless you say they are yours.

> brench is new. The report format (schema v2) and the features below are what this branch implements; see [docs/ROADMAP.md](docs/ROADMAP.md) for what is coming.

## Contents

- [Quickstart](#quickstart)
- [Why "honest" numbers](#why-honest-numbers)
- [Reading the report](#reading-the-report)
- [CLI reference](#cli-reference)
- [Config files](#config-files)
- [Using brench in CI](#using-brench-in-ci)
- [Web UI and HTTP API](#web-ui-and-http-api)
- [Safety model](#safety-model)
- [How brench compares](#how-brench-compares)
- [Building, Docker and releases](#building-docker-and-releases)
- [Contributing](#contributing)

## Quickstart

You need Go 1.24 or newer.

```bash
go install github.com/samanx10/brench@latest   # puts brench in $(go env GOPATH)/bin

brench https://example.com -c 50 -d 10s        # 50 connections for 10 seconds
brench https://example.com --rate 200 -d 30s   # 200 requests per second, on a schedule
brench serve                                   # web UI on http://127.0.0.1:8080
```

Testing something on your own machine? Loopback is blocked by default, so say so:

```bash
brench http://127.0.0.1:3000/health --allow-private -c 20 -d 5s
```

While a run is going you see one live line (requests per second and p99 for the last second, errors, requests in flight). Press Ctrl-C once to stop early: brench finishes the requests already in flight and still prints and writes the report. Press it twice to quit immediately.

## Why "honest" numbers

Most quick load tools run a fixed number of connections, and each connection sends its next request only after the previous one returns. That is a fine way to ask "how fast can 50 clients go?". It is a poor way to ask "what do my users wait?", because of **coordinated omission**: when the server slows down, the load tool slows down with it, and the requests that would have queued up are never sent, so they are never measured.

A small example. A server answers in 1 ms, but once during a 10-second test it freezes for 1 second.

- **Closed loop, 1 connection.** About 9,000 requests take 1 ms. One request takes 1,000 ms. The tool reports **p99 = 1 ms**. The freeze is a single slow request out of nine thousand.
- **What users saw.** Users kept arriving at 1,000 per second. The 1,000 who arrived during the freeze waited anywhere from 1 to 1,000 ms. That is 10% of all requests, so **p99 is about 900 ms**.

Same server, same freeze; the first number is off by nearly 1000x.

brench handles this in two ways:

1. **`--rate N` (constant-rate executor).** Requests are scheduled at fixed times (`start + k/rate`), whether or not earlier ones came back, up to `--max-in-flight`. Latency is measured from the scheduled time, so waiting in line counts. If too many requests are already open, the extra ones are counted as **dropped**, never silently skipped. Service time (from the actual send) is reported next to it; the gap between the two is the queueing the server caused.
2. **Closed-loop runs say what they cannot see.** A `-c N` run without a rate reports service time and prints a note that queueing is not visible in it.

The rules brench follows for every number are written down in [.agents/skills/benchmark-methodology/SKILL.md](.agents/skills/benchmark-methodology/SKILL.md): every request goes into an HDR histogram (3 significant digits), percentiles are never computed from samples or averaged across windows, the time series holds independent 1-second windows instead of running averages, warmup is excluded, and percentiles with too few requests behind them are flagged.

## Reading the report

The terminal report is built from the same JSON report that `--json` writes. Sections that have no data are left out. An example, from the test fixture of a constant-rate run against a server that stalls for 500 ms every 2 seconds (abridged):

```text
  brench  checkout API  GET http://127.0.0.1:18090/stall?every=2&for=500
          fixed rate 1,000 req/s (open model) · max 1,000 in flight
          10 s measured · 2 s warmup not counted

  Result    completed
  Requests  10,000 in 10 s  ·  999.6 req/s
  Success   99.85%  ·  15 failed
  Dropped   4  scheduled requests not sent: max in flight was full

  Latency                            from each request's scheduled send time
    p50        1.12 ms   half of requests were faster than this
    p90        2.31 ms   9 in 10 were faster
    p95        3.90 ms   19 in 20 were faster
    p99         471 ms   99 in 100 were faster: the slow end people notice
    p99.9       508 ms   999 in 1,000 were faster
    max         512 ms   the single slowest request
    mean       24.3 ms   ± 88.1 ms · averages hide the slow tail
    service    3.20 ms   p99 from actual send; the gap above is queueing

  Per second                                           one column per second
    req/s   ██████████  min 1,000.0 · max 1,000.0
    p99     ▂█▂█▂█▂█▂█  min 3.00 ms · max 480 ms

  Coordinated omission                            queueing the server caused
    A closed-loop tool would report p99 = 3.20 ms (service time). Measured
    from when each request was due, people waited p99 = 471 ms.
    468 ms of that p99 was waiting in line behind slow requests.

  Assertions  ✗ 1 failed
    ✗ p99 471.0ms > max 200.0ms
```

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
brench serve [flags]          start the local web UI
brench version                print version, commit, build date, Go version and platform
brench help [command]         help for run, serve or version
```

Running `brench` with no arguments prints help. Flags and the URL can come in any order.

### Run flags

| Flag | Default | Meaning |
|---|---|---|
| `-c, --concurrency N` | 10 | Closed loop: number of connections. Constant rate: default max in flight. |
| `-d, --duration D` | 10s | How long to measure. `10s`, `2m`, `1m30s` or plain seconds. Rounded up to whole seconds. |
| `-r, --rate N` | 0 (off) | Requests per second on a fixed schedule. Selects the constant-rate executor. |
| `--executor E` | auto | `closed` or `constant-rate`. Auto: constant-rate when a rate is set, otherwise closed. `closed` with `--rate` throttles the connections instead. |
| `--max-in-flight N` | `-c` if given, else 1000 | Constant rate: most requests open at once. More arrivals are counted as dropped. |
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
| `-q, --quiet` | | Print one summary line instead of the full report. |
| `--no-color` | | No ANSI colours. Also off with `NO_COLOR`, `TERM=dumb`, or when output is not a terminal. |
| `--allow-private` | | Allow loopback, private and link-local targets. See [Safety model](#safety-model). |

Use `-` as the path for `--json`, `--junit` or `--md` to write it to stdout; the human report then goes to stderr so the two never mix. Older flag names from api-benchmark still work: `--workers` (`-c`), `--rps` (`-r`), `--url`.

Written reports never contain secret-looking header values (`Authorization`, `Cookie`, anything with `token`, `key`, `secret`, `password`, `auth` or `session` in the name) or request bodies; they are replaced with `[redacted]`.

### Exit codes

| Code | Meaning |
|---|---|
| 0 | The run finished and every assertion passed (or there were none). |
| 1 | The run finished and at least one assertion failed. |
| 2 | Usage or config error, including a target the safety rules block. |
| 3 | The run could not start or failed, or an output file could not be written. |
| 130 | Stopped with Ctrl-C. The partial report is still printed and written. |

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
| `maxInFlight` | `workers` | Constant-rate concurrency cap; overflow is counted as dropped. |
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

## Using brench in CI

Start the service in the job, benchmark it, and let the exit code gate the build:

```yaml
# .github/workflows/bench.yml
jobs:
  bench:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
      - uses: actions/setup-go@v5
        with: { go-version: "1.24" }
      - run: go install github.com/samanx10/brench@latest
      - run: ./start-my-service.sh &        # your service on 127.0.0.1:8080
      - name: benchmark
        run: |
          brench run -f bench.yaml --allow-private \
            --junit brench.xml --json brench.json --md - >> "$GITHUB_STEP_SUMMARY"
      - uses: actions/upload-artifact@v4
        if: always()
        with: { name: brench, path: "brench.*" }
```

- The step fails with exit code 1 when an assertion fails, 2 on a config mistake, 3 when the run itself failed.
- `--md -` writes a Markdown summary (headline table, coordinated-omission note, assertions, folded details) to stdout for the job summary or a PR comment. The full terminal report still appears in the log, on stderr.
- `--junit` gives test-report tools one test case per run.
- `--json` keeps the full schema v2 report for later comparison.

CI machines are noisy. A single run against a tight threshold will flake; leave headroom, or compare against a baseline run on the same machine. Built-in repeated runs with a statistical comparison are on the [roadmap](docs/ROADMAP.md).

## Web UI and HTTP API

```bash
brench serve                  # http://127.0.0.1:8080
brench serve --port 9000 --allow-private
```

The UI is embedded in the binary (vanilla JavaScript, no build step, no external requests). You configure a run (fixed concurrency or fixed rate, warmup, scenarios), watch it live with per-second charts, and get the full honest report: percentiles to p99.9, histogram, a scatter of sampled requests over time, phase breakdown, per-step stats and the coordinated-omission callout. Runs are kept in history (`data/runs.json`) where you can reopen, compare and delete them, and every run has a self-contained HTML report you can save or print.

`brench serve` flags (each also has an environment variable): `--host` (`HOST`, default `127.0.0.1`), `--port` (`PORT`, 8080), `--allow-private` (`ALLOW_PRIVATE`), `--store-path` (`STORE_PATH`, empty keeps history in memory), `--max-history` (`MAX_HISTORY`, 1000), `--max-workers`, `--max-duration`, `--max-rps`, `--cors` (`CORS_ALLOW_ORIGINS`, `*`), `--pprof` (`ENABLE_PPROF`), `--shutdown-timeout` (`SHUTDOWN_TIMEOUT`, 10s). A flag beats its environment variable.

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
| `GET, POST /api/profiles`, `GET, DELETE /api/profiles/{name}` | Saved configs. |
| `GET /ws/tests/{id}` | WebSocket of live snapshots (about every 500 ms). |
| `GET /health`, `GET /readyz` | Liveness and readiness. |
| `GET /metrics` | Prometheus metrics for the current run. |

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

| | brench | [k6](https://github.com/grafana/k6) | [oha](https://github.com/hatoo/oha) | [vegeta](https://github.com/tsenart/vegeta) | [wrk2](https://github.com/giltene/wrk2) |
|---|---|---|---|---|---|
| Written in | Go | Go | Rust | Go | C |
| Load model | closed (`-c`) or constant rate (`--rate`) | closed and open (arrival-rate executors) | closed; `-q` sets a rate | constant rate | constant rate (`-R` is required) |
| Coordinated omission | constant-rate latency from scheduled time, service time beside it, CO section in the report | arrival-rate executors keep sending while the target is slow | optional `--latency-correction` | open model by design | latency corrected from the schedule |
| Scenarios | YAML: weighted or ordered steps, JSON extraction | JavaScript | single URL | targets list | Lua scripts |
| Live view | terminal line, local web UI | terminal; web dashboard | terminal UI | periodic text reports; `vegeta plot` after the run | none |
| CI gates | assertions, exit codes, JUnit, Markdown | thresholds with a failing exit code | none built in | none built in | none built in |
| Protocols | HTTP/1.1, HTTP/2 | HTTP, WebSocket, gRPC and more | HTTP/1.1, HTTP/2 | HTTP/1.1, HTTP/2 | HTTP/1.1 |

When to pick something else:

- **k6** when you want to script tests in JavaScript, need protocols beyond HTTP, or run large distributed tests. It is far more mature than brench.
- **oha** for a quick, pretty look at an endpoint from the terminal.
- **vegeta** when you want a Go library or to compose attacks and reports with Unix pipes.
- **wrk2** for very high request rates from a small C binary with Lua hooks.

brench aims at the gap between them: honest open-model numbers by default when you give a rate, explanations a beginner can follow, and reports that drop straight into CI and pull requests.

## Building, Docker and releases

```bash
git clone https://github.com/samanx10/brench && cd brench
make build          # ./brench with version, commit and date stamped in
make check          # gofmt check, go vet, go test -race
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

A systemd unit for a long-running UI is in [packaging/brench.service](packaging/brench.service). Tagged versions (`v*`) are built by [goreleaser](.goreleaser.yml) for Linux, macOS and Windows on amd64 and arm64 and attached to the GitHub release with checksums.

## Contributing

brench is built by people and coding agents together. Start with [AGENTS.md](AGENTS.md) (principles, layout, checks, how parallel work is organised) and [HANDOFF.md](HANDOFF.md) (current state). Every number brench prints follows [the methodology rules](.agents/skills/benchmark-methodology/SKILL.md); changes to the engine are checked with real runs as described in [verify-brench](.agents/skills/verify-brench/SKILL.md).

Bug reports with the `--json` report attached are the most useful kind.

## License

[MIT](LICENSE) © 2026 Saman Pandey
