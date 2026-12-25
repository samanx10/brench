# CLI reference

Every brench command, every flag with its default, exit codes and environment variables.

## Commands

```text
brench <URL> [flags]          benchmark a URL (same as brench run)
brench run [URL] [flags]      benchmark a URL or a config file
brench curl [flags] -- curl … benchmark the request a curl command makes
brench import har|openapi F   make a config from a browser HAR file or an OpenAPI spec
brench ws URL [flags]         benchmark a WebSocket server (echo, connect, subscribe)
brench grpc HOST:PORT [flags] benchmark gRPC calls (unary and streaming)
brench serve [flags]          start the local web UI and HTTP API
brench vs URL_A URL_B [flags] compare two targets in interleaved rounds
brench report <file> [flags]  turn a saved JSON report into HTML, posters (SVG/PNG), a badge, Markdown or a static site
brench share <file> [flags]   upload a redacted result to a share server you run, print the link
brench share-server [flags]   self-hosted share links with link previews
brench gate [flags]           fail CI on a statistically real regression
brench llm [flags]            benchmark an OpenAI-compatible streaming endpoint
brench mcp [flags]            MCP server over stdio, for coding agents
brench agent [flags]          worker for distributed runs
brench doctor [URL] [--json]  check this machine (and target) for a trustworthy benchmark
brench init [URL] [flags]     answer a few questions, get a commented brench.yaml
brench quickstart [flags]     a 5-second demo on a built-in server, explained (also: brench demo)
brench completion SHELL       shell completion script for bash, zsh, fish or powershell
brench version                print version, commit, build date, Go version and platform
brench help [command|topic]   help for a command, or a topic: stages, slo, checks, data, metrics, baseline, glossary
```

Running `brench` with no arguments prints a short start screen (quickstart, init, one URL); `brench help` lists every command and the help topics, and `brench help glossary` explains the words in a report. `brench help run`, `ws`, `grpc` and `llm` group their flags (Basics, Load shape, Output, Safety, ...); ws and grpc list the run flags that matter most for them and point at `brench help run` for the rest. Short topic pages cover the features that span several flags: `brench help stages`, `slo`, `checks`, `data`, `metrics` and `baseline` (each with examples). A mistyped command, flag or help topic gets a suggestion (`brench help slos` → did you mean `brench help slo`?).

**Terminal width.** On an interactive terminal, errors, notes and hints wrap on words at the terminal's width (continuation lines indented two columns), and help pages and reports re-wrap below 80 columns: flag descriptions and report sentences wrap under their own column. Example commands and the `brench ...` lines to copy are never broken (the terminal wraps them, so copying still gives one line). A URL or path longer than a continuation line gets a line of its own, moved left to fit when that is enough, and is never split; one wider than the terminal starts at column 0 and the terminal breaks it at the edge, which still copies whole. `TERM=dumb` (Emacs shell, some IDE consoles) is laid out for 80 columns, without colours or redraws. Output to a file, a pipe or CI is never re-wrapped. `brench --version` and `brench -v` work like `brench version`. A first argument that contains `://` or starts with `-` is treated as `brench run`. A bare host such as `brench example.com` is an error (exit 2) with a hint to add the scheme.

## brench run

```text
brench run [URL] [flags]
brench <URL> [flags]
```

Flags and the URL can come in any order. Give either a URL or a config file with `-f`; flags override values from the file.

### Basics (the request)

| Flag | Default | Meaning |
|---|---|---|
| `-m, -X, --method M` | GET | HTTP method: GET, POST, PUT, PATCH, DELETE, HEAD or OPTIONS. |
| `-H, --header "K: V"` | | Request header. Repeat for more. Beats `--header-file`. |
| `--header-file PATH` | | Headers from a file: one `Name: value` per line; blank lines and `#` comments are skipped. |
| `-b, --body S` | | Request body. `-b @file` reads it from a file, like `curl -d @file` (use `--body-file` for a body that really starts with `@`). |
| `--body-file PATH` | | Read the request body from a file. Use either this or `--body`. |
| `--content-type T` | | Sets `Content-Type`, e.g. `application/json`. Refused together with `-H "Content-Type: ..."`. |
| `-u, --basic-auth USER:PASS` | | HTTP basic auth (`Authorization: Basic ...`). `user:` is an empty password. |
| `--bearer TOKEN` | | `Authorization: Bearer TOKEN`. Pass `"$TOKEN"` from your shell so it stays out of your history. Not with `--basic-auth` or `-H Authorization`. |
| `-f, --config PATH` | | YAML or JSON config file. See [Config files](config.md). |
| `--name S` | | Label for the run in reports and history. |

`Host`, `Content-Length` and `Connection` headers are dropped, because Go's HTTP client sets them. Authorization values never reach a report (see [Writing to stdout](#writing-to-stdout)).

The URL, header values and body can use templates: `{{.RandInt}}` (a random number per request), `{{randInt 1 100}}`, `{{randString 12}}`, `{{uuid}}`, `{{randItem "a" "b"}}`, `{{upper .Vars.name}}` and values that earlier steps extract (`{{.Vars.token}}`). See [Config files](config.md).

### Load shape

| Flag | Default | Meaning |
|---|---|---|
| `-c, --concurrency N` | 10 | Closed loop: number of connections. Fixed rate: the default in-flight limit. |
| `-d, --duration D` | 10s | How long to measure. `10s`, `2m`, `1m30s` or plain seconds. Fractions round up to whole seconds, with a note. |
| `-n, --requests N` | | Stop after N measured requests (closed loop, like `hey -n`/`oha -n`). Without `-d` the duration becomes a cap of `MAX_DURATION_SECONDS` (3600 s); with `-d` whichever comes first ends the run, and brench notes when the duration did. The run counts as completed and its measured window ends with the last of the N requests, so throughput is N over that time. With `--rate` (and `--ramp`, `--warmup`) the schedule sends exactly N measured requests and the measured window ends when request N+1 would have been due, so any N works: `-n 250 --rate 100` runs 2.5 s, its windows are 100/100/50 and the last half second's throughput is still 100/s. Without `-d` the duration becomes what the schedule needs; a smaller `-d` is refused (`needs 2.5s, but -d is 2s`). A request of the N that could not be sent in time is dropped as usual, so latency still counts from each intended send time. With `--stages` (rates) the schedule ends after N requests and the duration stays the stages' sum: `--stages 1s:40,1s:40 -n 30` sends 20 then 10 and ends at 1.25 s; an N above what the stages schedule is refused with the total (`the stages schedule only 60 requests in all`). With worker stages the run ends after N requests or when the stages end, whichever comes first. With `--agents` a fixed-rate `-n` runs like stages (every agent an interleaved share of the same N slots, so the merged windows are the single-machine ones) and a closed-loop `-n` is split like workers (at least 1 per agent). Not with `vs`, `gate` or `ws --mode subscribe`. |
| `-r, --rate N` | 0 (off) | Requests per second on a fixed schedule. Selects the constant-rate executor. |
| `--max-rate N` | | Closed loop capped at N requests per second in total (the same as `--executor closed --rate N`). This is a throttle, not a schedule: when the server slows down brench sends less, so queueing is not measured. Use `--rate` for that. With worker stages (`--stages 30s:10w,1m:50w --max-rate 500`) it caps the workers running at the time, together; with rate stages it is refused (they already set the rate). In a config file the same cap is `requestsPerSecond` next to worker stages. Not with `--rate`. |
| `--stages LIST` | | Arrival rate over time, as `DURATION:RATE` pairs: `30s:100,1m:100,30s:0` ramps from 0 to 100 req/s over 30 s, holds 100 for a minute and ramps down to 0 over 30 s (each stage moves linearly from the previous rate, like k6 stages). Sets the duration (the sum) and `--rate` (the peak) and selects constant-rate, so latency counts from each intended send time. The report's `targetRps` is the average the schedule asked for over the measured window. In a config file: `stages: [{durationSeconds: 30, rate: 100}, ...]`. **Worker stages** shape a closed loop's concurrency instead: `--stages 30s:10w,1m:50w,30s:0w` ramps from 0 to 10 workers over 30 s, then to 50 over a minute, then down to 0 (`DURATION:WORKERSw`; the rate stays the default unit and one run uses one unit, `1s:10,1s:4w` is refused). Worker g runs while the staged count is above g, so on a ramp from 0 to 10 over 10 s worker g starts at g seconds and on the way down stops at 10-g seconds; a stopping worker finishes its request in flight and sends no other. Sets `-d` (the sum), `-c` (the peak) and the closed executor; each window's `workers` field (and the CSV/JSON windows) shows the average number of workers scheduled in that second. Config: `stages: [{durationSeconds: 30, workers: 10}, ...]` with `executor: closed`. With `--agents` each agent runs an interleaved share (see [Distributed runs](distributed.md)). `-n` ends a rate schedule after N requests (or a worker-staged run at N); `--max-rate` caps worker stages (refused with rate stages). Not with `--rate`, `--ramp`, `--warmup`, `vs` or `gate`. |
| `--executor E` | auto | `closed` or `constant-rate`. Auto means constant-rate when a rate is set, otherwise closed. `--executor closed --rate N` throttles the connections instead. |
| `--max-in-flight N` | see note | Constant rate: most requests open at once. More arrivals are counted as dropped. |
| `--max-dials-per-sec N` | 500 on Windows, no limit elsewhere | New connections per second after a burst of 50; `0` = no limit. Keeps a slow target's accept queue from overflowing ("connection refused") while the pool grows. Also applies to `vs`, `gate` and `run --agents` (split across agents like the rate); in a config file or the API it is `maxDialsPerSec` (`-1` = no limit). See [FAQ](faq.md). |
| `--warmup D` | 0 | Send load for D first and leave it out of every number. |
| `--ramp D` | 0 | Closed: start connections gradually over D. Constant rate: ramp the rate up from 0 over D. Must not be longer than the duration. |
| `--timeout D` | 10s | Per-request timeout, 1 to 60 seconds. |
| `--seed N` | random | Seed each worker's random numbers: weighted step picks, `{{.RandInt}}`, `{{randInt lo hi}}`, `{{randString N}}`, `{{uuid}}` and `{{randItem ...}}`. Worker i draws the same sequence every run (from the seed and its index) and different workers draw independent sequences; which worker sends which request still depends on timing, so a one-worker run (`-c 1 -n N`) repeats request for request. The seed is recorded in the report (`environment.seed`) and printed in the footer (`seed 42 (--seed 42 repeats the random picks)`). Without `--seed` every run is random and nothing is recorded. With `--agents`, agent i is seeded with N+i (see [Distributed runs](distributed.md)). |

`--max-in-flight` default: with `--rate` and neither `-c` nor `--max-in-flight`, brench allows 1,000 requests in flight (or `MAX_WORKERS` if that is lower). With `-c N` it allows N. `--executor constant-rate` without a rate is a usage error.

### Test data and checks

| Flag | Default | Meaning |
|---|---|---|
| `--data FILE` | | Rows for `{{.Data.COLUMN}}`: a CSV with a header row, a `.tsv`, a JSON array of objects, or a text file (one row per line, `{{.Data.line}}`). Replaces the config file's `data.file` and keeps its other settings. Values never reach a report. See [Test data](config.md#test-data). |
| `--data-mode M` | sequential | `sequential` (rows in order, shared by every worker, wrapping), `random` (repeatable with `--seed`), `unique` (each row once in the whole run, then the run ends) or `per-worker` (worker i uses row i). |
| `--check K=V` | | A response check on every request, repeatable: `status=2xx` (or `200`, `200,201`, `200-299`), `contains=TEXT`, `not-contains=TEXT`, `matches=REGEX`, `header=NAME` or `header=NAME~TEXT`, `json=PATH` or `json=PATH=VALUE`, `max-ms=500`. Counted per check in every report; a failed check is not a failed request. Gate with `--slo 'checks>99%'`. See [Checks](config.md#checks). |

```bash
brench 'https://api.example.com/users/{{.Data.line}}' --data ids.txt --data-mode random --seed 1 --check status=200
```

### Advanced: TLS

| Flag | Default | Meaning |
|---|---|---|
| `--cacert FILE` | system roots | Also trust this PEM CA certificate: a self-signed or private-CA server. Repeatable. The system roots stay trusted. |
| `--cert FILE` | | Client certificate (PEM) for mutual TLS. |
| `--key FILE` | | Its private key (PEM). May be left out when the `--cert` file holds the key too. |
| `-k, --insecure` | off | Do not check the server's certificate. For test servers only; not with `--cacert`. |
| `--sni NAME` | URL host | TLS server name to send (and check the certificate against). |
| `--tls-min V` | 1.2 | Lowest TLS version: `1.0`, `1.1`, `1.2` or `1.3`. |

The TLS flags work for `run`, `curl`, `ws` (wss://), `grpc` (the TLS default; not with `--plaintext`), `vs` and `gate`. A run whose requests fail with "TLS failure" prints a hint to use `--cacert` or `-k`. `brench curl` turns curl's `-k` into `--insecure`.

```bash
brench https://localhost:8443/ --allow-private --cacert ./dev-ca.pem
brench https://api.internal/ --cert client.pem --key client-key.pem --cacert corp-ca.pem
```

### Advanced: connection

| Flag | Default | Meaning |
|---|---|---|
| `--http1` | | HTTP/1.1 only: h2 is not offered in the TLS handshake. |
| `--http2` | | HTTP/2 only: h2 over TLS (a server without h2 fails every request), h2c with prior knowledge over `http://`. |
| `-x, --proxy URL` | none | Send requests through an `http://`, `https://` or `socks5://` proxy. `--proxy env` uses `HTTP_PROXY`, `HTTPS_PROXY` and `NO_PROXY`. Without `--proxy` brench never uses a proxy, even when those variables are set, because a proxy changes what is measured. A loopback or private proxy needs `--allow-private`. Without `--allow-private`, brench resolves each target itself, refuses private addresses and gives the proxy only the checked IP (CONNECT to the IP for https, the IP in the request line for http, an IP over SOCKS5), so the proxy never resolves a name for you; `--proxy env` is not guarded this way. |
| `--resolve HOST:PORT:ADDR` | | Connect to the IP ADDR for HOST:PORT, like `curl --resolve`. The URL, `Host` header, TLS name and certificate check keep HOST. Repeatable. |
| `--connect-to HOST:PORT:HOST2:PORT2` | | Connect to HOST2:PORT2 for HOST:PORT, like `curl --connect-to`; an empty HOST2 keeps HOST. Repeatable. |
| `--connect-timeout D` | 10s | Timeout for each TCP connect: `500ms`, `2s` or seconds. |
| `--max-conns N` | no cap | At most N connections per host, open and idle. Requests wait for a free one, and the wait counts in latency. |
| `--disable-keepalive` | | A new connection (and TLS handshake) for every request. Not with `--max-conns`. |

`--resolve` and `--connect-to` keep the private-address guard: the address actually dialled must be public unless `--allow-private` is set. They and `--connect-timeout` also apply to `ws` and `grpc`; the other connection flags are HTTP only. `--http2`, `--proxy`, `--max-conns` and `--disable-keepalive` send every request through Go's net/http client instead of brench's direct HTTP/1.1 path (see `BRENCH_HTTP_CLIENT` below). With `run --agents` the TLS and connection flags travel to every agent in the config's `tls`, `http` and `connection` sections (see [Config files](config.md#tls-and-connections)), flags winning over the file: `--cacert` and `tls.caFile` are read here and sent inline, a proxy URL is sent to the agents (each applies the proxy guard under its own `--allow-private`; agents from before Sprint 13, without the `proxy1` capability, are refused), and a client key (`--cert`/`--key`) or `--proxy env` is refused, from a flag or the file alike. `connection.maxConns` (`--max-conns`) is per agent.

### Thresholds (`--slo`)

`--slo LIST` checks the finished run against service-level objectives and exits 1 when one is missed:

```bash
brench https://api.example.com/ --rate 500 -d 1m --slo 'p99<250ms,error-rate<0.1%,rps>=490'
```

| Metric | Unit | Value from |
|---|---|---|
| `p50` `p90` `p95` `p99` `p999` `avg` `min` `max` | `ms` (default), `s`, `us`, `ns`, `m` | The headline latency: from the intended send time with `--rate`, service time in a closed loop. |
| `error-rate`, `success-rate` | `%` (default) | Failed or successful requests over all measured requests. |
| `rps` | requests per second | Measured-window throughput. |
| `requests`, `failed`, `dropped` | count | Totals. |
| `checks` | `%` (default) | The share of response checks (`--check`, `check:`) that passed, over every check of every request. Not measured (the check fails) when the run has no checks. |

Operators are `<`, `<=`, `>` and `>=`; checks are separated by commas, spaces are ignored. Aliases: `median` (p50), `p99.9` (p999), `mean` (avg), `errors` (error-rate), `throughput` (rps). `--slo` is repeatable and beats `slo:` in a config file. A run that measured no requests fails every rate and latency check ("not measured"). The terminal report gets an SLO section, `--quiet` says `SLO met` or `SLO MISSED (...)`, Markdown gets a table and JUnit a failure. The JSON report gets `slo` (see [report schema](../report-schema.md)). Not with `vs` or `gate`; `brench gate` judges regressions instead.

### Baseline (`--baseline`)

Compare this run with a saved result and fail on a regression ([CI guide](ci.md#baseline-regression-brench-run---baseline)):

```bash
brench run -f bench.yaml --baseline base.json --fail-on-regression p99:10%,rps:-5% --save-baseline base.json
```

| Flag | Meaning |
|---|---|
| `--baseline FILE` | A result from `--save-baseline`, `--json` or `brench gate --save-baseline`. Prints a line per metric (p50, p95, p99, rps, error rate) such as `p99 +12% vs baseline (significant)`, and adds `baseline` to the JSON report. A missing FILE is a note. |
| `--save-baseline FILE` | Save this run as the next baseline (after comparing; can be the same file). |
| `--fail-on-regression LIMITS` | Exit 1 when a metric got worse by more than its limit: `10%` (p50, p95, p99, rps) or `p99:10%,rps:-5%,error-rate:1` (error rate in percentage points). Needs `--baseline`. |

Significance is tested over per-second windows (5 or more a side, Mann–Whitney, Holm-adjusted): medium confidence, since the two runs were measured at different times. Shorter runs get the change only, labelled low confidence. Not with `vs` or `gate`.

### CI output

Inside GitHub Actions (`GITHUB_ACTIONS=true`) run, vs and gate append their Markdown summary to `$GITHUB_STEP_SUMMARY`, write `p50_ms`, `p99_ms`, `rps`, `error_rate`, `slo_pass` and more to `$GITHUB_OUTPUT`, and print `::error` annotations for missed SLO checks and regressions ([CI guide](ci.md#automatic-ci-output)). `--github-summary FILE` writes the summary to FILE anywhere; `--no-ci-output` or `BRENCH_CI_OUTPUT=off` turns it all off.

### Output

| Flag | Default | Meaning |
|---|---|---|
| `-o, --output F` | text | `json`, `md`, `junit`, `html`, `csv` (per-second windows) or `csv:steps` (per-step table of a scenario run) prints that format to stdout (the terminal report moves to stderr); `text` is the default report and `quiet` is `-q`. A file name ending in `.json`, `.md`, `.xml`, `.html` or `.csv` writes that format to the file; `FILE.steps.csv` writes the per-step table. |
| `--json PATH` | | Write the full report (schema v2) as JSON. |
| `--junit PATH` | | Write JUnit XML: one test case, failed when an assertion or SLO check fails. |
| `--md PATH` | | Write a Markdown summary for a PR comment or a CI job summary. |
| `--html PATH` | | Write the self-contained HTML report (the same as `brench report --html`). |
| `--csv PATH` | | Write the per-second windows as CSV: `t_s,requests,throughput_per_s,ok,failed,p50_ms,p95_ms,p99_ms,max_ms,in_flight,dropped`, plus `workers` for a run with worker stages (columns in [reading results](reading-results.md)). |
| `--share-dir DIR` | | Write the HTML report, posters, badge and JSON into DIR. See [Share](share.md). |
| `-q, --quiet` | | Print one summary line instead of the full report. |
| `--no-color` | | No ANSI colours. Also off with `NO_COLOR`, `TERM=dumb`, or when output is not a terminal. |
| `--live` | on at a terminal | Draw the live dashboard on stderr (see below). |
| `--no-live` | | Use the one-line progress instead of the dashboard. |

### Metrics export

Watch the run in Prometheus, Grafana, an OpenTelemetry collector or InfluxDB. Details, metric names and a ready dashboard: [Metrics export](metrics.md).

| Flag | Default | Meaning |
|---|---|---|
| `--prometheus ADDR` | | Serve `/metrics` (Prometheus text format) during the run, e.g. `127.0.0.1:9464` or `9464`. Loopback only unless `--prometheus-public`. |
| `--prometheus-public` | off | Allow a non-loopback `--prometheus` address. Anyone who reaches it can read the run's numbers. |
| `--metrics-linger D` | `0` | Keep `/metrics` up for D after the run so the last scrape sees the final numbers (at most 1h; Ctrl-C ends it). |
| `--otlp URL` | | Push OTLP/HTTP JSON metrics to a collector; a bare host gets `/v1/metrics`. |
| `--influx URL` | | Push InfluxDB line protocol to a write URL (`/api/v2/write?org=..&bucket=..` or v1 `/write?db=..`). |
| `--metrics-interval D` | `10s` | How often `--otlp`/`--influx` push (at least 1s). A final push always follows the run. |
| `--metrics-header H` | | `Name: value` header on every push, repeatable (for example `Authorization: Token $INFLUX_TOKEN`). Never printed. |
| `--metrics-label K=V` | | Extra label on every series, repeatable. |
| `--metrics-buckets L` | 0.5ms to 30s | Latency histogram bounds, e.g. `1ms,10ms,100ms,1s`. |

These flags are CLI-only: they are not config-file or API fields, so `brench serve`, MCP and agents can never be told to send numbers anywhere. With `--agents` the controller exports the merged view. `brench vs` and `brench gate` refuse them.

### Safety and distribution

| Flag | Default | Meaning |
|---|---|---|
| `--allow-private` | off | Allow loopback, private and link-local targets. Only ones you own. |
| `--agents LIST` | | Run the load from brench agents: `ssh://user@host` (preferred) or `host:port`, comma-separated. See [Distributed load](distributed.md). |
| `--agent-token T` | `BRENCH_AGENT_TOKEN` | Shared token for `host:port` agents, sent only inside TLS. |
| `--agent-fingerprint FP` | | Pin TCP agents' TLS certificates: `sha256:...` as printed by `brench agent`, comma-separated. `host:port#sha256:...` in `--agents` pins one agent. |
| `--agent-insecure` | | Plaintext TCP to agents started with `--insecure`. Warns; only for loopback or an ssh tunnel. |
| `--agent-cmd CMD` | `brench agent --stdio` | Remote command for `ssh://` agents, if `brench` is not on the remote `PATH`. |

Older and alternative flag names still work as hidden aliases: `--workers` (`-c`), `--rps` (`-r`), `--url`, `--ramp-up` (`--ramp`), `--markdown` (`--md`), `--ca-cert` (`--cacert`), `--user` (`--basic-auth`), `--http1.1` (`--http1`) and `--no-keepalive` (`--disable-keepalive`). `--agents` also works with the `brench <URL>` shortcut.

### Writing to stdout

Use `-o FORMAT`, or `-` as the path for `--json`, `--junit`, `--md`, `--html` or `--csv`, to write that output to stdout (only one at a time). The human report then goes to stderr, so the two never mix:

```bash
brench run -f bench.yaml -o json | jq '.latency.p99'
brench run -f bench.yaml --md - >> "$GITHUB_STEP_SUMMARY"
```

Written reports never contain secret-looking header values or request bodies. Headers named `Authorization` or `Cookie`, or with `token`, `key`, `secret`, `password`, `auth` or `session` in the name, are replaced with `[redacted]`.

### Live dashboard (`--live`)

When stdout and stderr are both an interactive terminal, `brench run` draws a live dashboard on stderr, redrawn 8 times a second with plain ANSI escapes (it works in Windows Terminal, the classic Windows console, macOS Terminal, iTerm2 and any xterm-like terminal):

```text
  brench  GET http://127.0.0.1:18220/stall?every=2&for=500                ● live
  fixed rate 1,000 req/s (open model) · max 10 in flight · 10 s measured · 2 s …

  ███████████████████████████████░░░░░░░░░░░░░░░░░░░░░   59%  5s / 10s · 5s left

  rate      566.2 / 1,000 req/s     in flight  10 / 10     backlog  443 waiting
  requests  5,513                   errors     0

  latency            p50        p99      p99.9
  corrected     0.884 ms     474 ms     498 ms   from each scheduled send
  service           0 ms    21.2 ms     498 ms   from the actual send
  ▲ queueing adds 453 ms to p99: requests waited for a free sender

  p99 /s  ▁█▁█                                                            491 ms
  req /s  ████                                                             1,000
          last 4 s · peak p99 491 ms · peak 1,000 req/s

  spread  ▁   ▁ ▁ ▁ ▁ ▁▁▁▁▁ ▁▁▁▂▂▂▃▄▄▄▄▅▅█▇█▇▆▅▄▅▄▄▄▄▃▅▃▃▃▃▃▄▃▃▃▃▃▃▄▂▂▂▃▃▄▃▄▄▄▅▅
          0.001 ms                       log scale                        500 ms

  errors  none
  Ctrl-C stops early and still prints the report
```

How to read it:

- **Progress**: share of the measured window done, elapsed and remaining. During `--warmup` the bar is yellow and says nothing is recorded yet.
- **rate**: requests completed over the last second, against the target rate for `--rate` runs. It turns yellow when it falls below 95% of the target.
- **in flight**: requests on the wire now, out of `--max-in-flight` (or `-c`).
- **backlog** (`--rate` runs only): requests that are due on the schedule but not sent yet because every sender is busy. A growing backlog is coordinated omission happening live: those requests are still measured from when they were due.
- **latency**: p50, p99 and p99.9 so far. For `--rate` runs, *corrected* is measured from each scheduled send time (what users wait) and *service* from the actual send (what a closed-loop tool reports). The yellow line explains a gap. For closed-loop runs there is one row and a reminder that queueing is hidden. The sample above was captured on Windows before brench timed latency with `QueryPerformanceCounter`, so its service times below about 0.4 ms read as 0 ms; current builds measure them (see [timing.md](../timing.md)).
- **p99 /s** and **req /s**: one bar per closed 1 s window (by scheduled send time), newest on the right. A window is shown once nothing can still land in it, so during a backlog they lag a little.
- **spread**: the latency distribution so far on a log scale from the fastest to the slowest request; in colour, the body (up to p50), p50 to p99 and the tail beyond p99 are tinted differently.
- **checks** (runs with `--check` or test data only): the share of check evaluations passed so far (never rounded up to 100% with a failure), how many failed, which checks are failing, and how many rows of each data source were used or that it ran out. In a distributed run the agents stream these live (older agents' counts arrive at the end, marked *some agents report at the end*).
- **errors**: counts by class (timeout, connection refused, `HTTP 503`, `cut off at end of run`, ...).

The dashboard is on by default only when nothing machine-readable goes to stdout (`--json -` and friends turn it off), `--quiet` is off and `NO_COLOR` is unset. `--live` turns it on whenever stderr is a terminal, even when stdout is piped (with `NO_COLOR` it is drawn without colours). `--no-live` always turns it off. When stderr is not a terminal or `TERM=dumb`, brench never draws it: on a terminal it redraws one progress line four times a second, otherwise it prints one plain line every 5 seconds. A captured frame is in [docs/samples/terminal-live.txt](../samples/terminal-live.txt) (`terminal-live.ansi` has the colours: `cat` it in a terminal).

`brench vs` shows the same kind of view: overall progress, the side-round running now with its live req/s and p99, and the running medians of p50, p99 and req/s for each side over the rounds finished so far with the B/A ratio, plus each round's p99 on a shared scale. The verdict (Mann–Whitney U and a bootstrap CI) is computed only at the end. `brench llm` shows one row per concurrency level with its progress, requests, errors, TTFT p50/p99 and output tokens per second (marked ≈ while the level runs; the final report recomputes it exactly).

### Ctrl-C

Press Ctrl-C once to stop early. brench waits for the requests already in flight, then prints and writes the partial report, and exits with 130. Press it twice to quit immediately.

## brench curl

```text
brench curl [run flags] -- curl <curl args...>
brench curl <curl args...>
brench curl [run flags] -- '<pasted command>' | -
```

Benchmarks the request a curl command describes. Run flags go before `--` (or before the word `curl`); everything after it is curl's, with or without the leading `curl`. One argument with spaces is read as a pasted command (POSIX shell or Windows `cmd` quoting, as browsers' "Copy as cURL" writes it); `-` reads the command from stdin. Every [run flag](#brench-run) works, including `--json`, `--share-dir` and `--agents`; a URL or `-f` among them is an error, because the request comes from curl.

| Flag | Meaning |
|---|---|
| `--print-config` | Print the config as YAML instead of running. Secrets become `${env:NAME}` placeholders. |
| `--show-secrets` | Keep Authorization, Cookie, API-key and token values in the printed config. |

Read from curl: the URL, `-X`, `-H`, `-d`/`--data`, `--data-raw`, `--data-binary`, `--data-urlencode` (and `@file`), `--json`, `-u`, `-A`, `-b name=value`, `-e`, `-G`, `-I`, `-m`, `--oauth2-bearer`, `-F`/`--form` and `--form-string` (a multipart body with a generated boundary), `--variable` with `--expand-<option>` (curl 8.3+ `{{name}}` syntax and functions), `-K`/`--config FILE` (curl config syntax). URL globs (`[1-10]`, `[a-z]`, `{a,b}`) become one weighted step per URL, at most 20; `-g` turns globbing off. Output and transport options are ignored with a note; `-T` and `--next` are refused. Guide: [Import](import.md#brench-curl).

## brench import

```text
brench import har <file.har> [flags]
brench import openapi <spec.yaml|spec.json|https://.../openapi.yaml> [flags]
```

Writes a brench config (YAML) to stdout or `-o PATH`; notes and skipped entries go to stderr. Generated configs set `workers: 10` and `durationSeconds: 30`; flags on `brench run -f` override them. Guide: [Import](import.md).

| Flag | Default | Meaning |
|---|---|---|
| `-o, --output PATH` | stdout | Where to write the config. |
| `--name S` | file name (HAR), `info.title` (OpenAPI) | Name of the run. |
| `--max-steps N` | 20 | Most steps to keep, 1 to 20. |

`har` (sequence scenario in recorded order, think time from timestamps):

| Flag | Default | Meaning |
|---|---|---|
| `--weighted` | off | Weighted scenario: each distinct request once, weighted by how often it was recorded. Values are still chained; a step waits until the step producing its value has run for that user (counted as skipped). |
| `--include-host H` | all | Keep only this host and its subdomains. Repeat, or `a,b`. |
| `--exclude-static` | true | Leave out images, CSS, scripts, fonts and media. `--exclude-static=false` keeps them. |
| `--keep-browser-headers` | off | Keep `sec-ch-*`, `sec-fetch-*` and similar headers. |
| `--no-dedupe` | off | Keep repeated identical requests. |
| `--no-think-time` | off | No pauses between steps. |
| `--keep-redirects` | off | Keep a recorded `3xx` and the request that followed it as two steps. By default they are folded into one (`GET /a -> /b`), since brench follows redirects itself. See [redirects](import.md#redirects). |
| `--no-correlate` | off | Replay recorded values as they are: no automatic `extract` chaining of tokens, ids and CSRF values, and no cookie jar. See [correlation](import.md#correlation-tokens-ids-and-cookies). |
| `--show-secrets` | off | Keep secret values instead of `${env:NAME}` placeholders. |

`openapi` (OpenAPI 3.0 and 3.1, Swagger 2.0; weighted scenario, one step per operation; external `$ref`s to files resolved):

| Flag | Default | Meaning |
|---|---|---|
| `--methods LIST` | GET | Operations to import, such as `GET,POST`. |
| `--base-url URL` | `servers[0]` | Target base URL. Needed when the spec's server is relative. |
| `--param NAME=VALUE` | | Value for a path, query or header parameter; repeat. Beats examples in the spec and adds optional parameters. |
| `--seed N` | 0 | Seed for values generated from schemas when the spec has no example; the same seed gives the same config. |
| `--no-generate` | off | Never generate values: skip operations whose parameters or body have no example. |
| `--allow-remote-refs` | off | Fetch `$ref`s to `http(s)` URLs, with the run's safety rules. |
| `--allow-private` | off | Allow private and loopback addresses when fetching the spec from a URL or remote `$ref`s. |

## brench ws

```text
brench ws ws://HOST/PATH | wss://HOST/PATH [ws flags] [run flags]
```

`brench websocket` is the same command. Every [run flag](#brench-run) works except `-m`, `-b`, `--body-file` and `-f` (`--agents` works); `-H` headers go on the upgrade request. Guide: [WebSocket](websocket.md).

| Flag | Default | Meaning |
|---|---|---|
| `--mode M` | echo | `echo` (send a message, wait for the next one back), `connect` (handshake, then close) or `subscribe` (count pushed messages; latency is the gap between them). |
| `--message S` | | Text to send: every iteration in echo mode (required there), once after connecting in subscribe mode. |
| `--message-file PATH` | | Read the message from a file (at most `MAX_BODY_BYTES`). |
| `--binary` | off | Send binary frames. |
| `--expect S` | | Every reply must contain S, else the error `unexpected response`. |
| `--rate-per-conn N` | | Echo: N messages per second per connection; sets `--rate` to N × connections and `--max-in-flight` to the connections (`-c`, or `--max-in-flight` if given). |

## brench grpc

```text
brench grpc HOST:PORT --method package.Service/Method [grpc flags] [run flags]
brench grpc HOST:PORT --list [-H "key: value"] [--plaintext | --insecure] [--allow-private]
```

Unary, server-streaming, client-streaming and bidi calls (the kind comes from the descriptor) with the request built from JSON, message types from server reflection (v1, then v1alpha), `--proto` or `--protoset`. Every [run flag](#brench-run) works except `-m`, `-b`, `--body-file` and `-f` (`--agents` works); `-H "key: value"` sends metadata. Errors are counted as `grpc <Code>`. Guide: [gRPC](grpc.md).

| Flag | Default | Meaning |
|---|---|---|
| `--list` | | List the server's methods by reflection (name, kind, request -> reply type, a `--data` template) instead of running, with the same discovery as the web UI; `-H` goes along as metadata and is never printed. Exit 1 when discovery fails. |
| `--method M` | required | `package.Service/Method` (not with `--list`). |
| `--data JSON` | empty message | Request message as protobuf JSON. |
| `--data-file PATH` | | Read the request JSON from a file. |
| `--plaintext` | TLS | HTTP/2 without TLS (h2c). |
| `--insecure` | verify | Skip TLS certificate checks (self-signed servers). |
| `--protoset FILE` | reflection | FileDescriptorSet (`protoc --descriptor_set_out=F --include_imports`, `buf build -o F`). |
| `--proto FILE` | reflection | `.proto` source parsed in-process (repeatable). |
| `--import-path DIR` | current dir | Where `--proto` files and imports are found (repeatable). |
| `--connections N` | 1 | HTTP/2 connections the senders share, 1 to 64. |
| `--stream-messages N` | | Client streaming: messages per call (default 10); server streaming: stop after N; bidi: reopen the stream after N round trips. |
| `--stream-rate N` | | Client streaming: messages/s inside a call; bidi: round trips/s per stream (fixed schedule of N × `-c`). |

`brench run -f FILE` runs a config with `protocol: websocket` or `protocol: grpc` too ([report schema](../report-schema.md)).

## brench serve

Starts the local web UI and HTTP API. See [Web UI](web-ui.md).

| Flag | Env var | Default | Meaning |
|---|---|---|---|
| `--host H` | `HOST` | 127.0.0.1 | Listen address. |
| `--port P` | `PORT` | 8080 | Listen port. |
| `--allow-private` | `ALLOW_PRIVATE` | false | Allow loopback and private targets. |
| `--store-path PATH` | `STORE_PATH` | data/runs.json | History file. `--store-path ""` keeps history in memory only; an empty `STORE_PATH` falls back to the default. |
| `--max-history N` | `MAX_HISTORY` | 1000 | Runs kept in history. |
| `--max-workers N` | `MAX_WORKERS` | 1000 | Safety cap on workers. |
| `--max-duration N` | `MAX_DURATION_SECONDS` | 3600 | Safety cap on duration, in seconds. |
| `--max-rps N` | `MAX_REQUESTS_PER_SECOND` | 10000 | Safety cap on requests per second. |
| `--cors ORIGINS` | `CORS_ALLOW_ORIGINS` | (same origin) | Other origins (comma-separated, or `*`) that may call the API from a browser. Without it, POSTs and WebSocket upgrades from another origin get 403, and a loopback server refuses a `Host` that is not a loopback name. |
| `--allowed-hosts LIST` | `ALLOWED_HOSTS` | (loopback names on a loopback listener, any otherwise) | `Host` names the UI and API answer to, comma-separated: names or IPs, `loopback` (localhost, `*.localhost`, loopback IPs) or `*`. Others get 403, which stops DNS-rebinding pages. Set it whenever you use `--host 0.0.0.0`; the container image sets `loopback`. On a loopback listener the list adds names (a reverse proxy's) and loopback names keep working. `*` turns the guard off (serve logs a warning): only behind a proxy that checks `Host` itself. The list never opens state-changing requests from other origins: those still need `--cors`. `GET /health` and `/readyz` answer any `Host` so probes work; the `/demo` target answers this machine only (loopback or the listener's own address), whatever the list says. |
| `--pprof` | `ENABLE_PPROF` | false | Expose `/debug/pprof`. |
| `--shutdown-timeout D` | `SHUTDOWN_TIMEOUT` | 10s | Graceful shutdown timeout. |
| `--expand-env` | | false | Fill `${env:NAME}` placeholders in configs sent to `POST /api/tests`, for `--env-allow` names only. Off: placeholders are sent as written. |
| `--env-allow LIST` | | | The variables `--expand-env` may read, such as `TOKEN,API_KEY`. Required with `--expand-env`; a config naming any other variable gets HTTP 400. |

A flag beats its environment variable. brench warns if you listen on a non-loopback address with private targets allowed.

## brench vs

```text
brench vs A B [flags]
```

Benchmarks two targets in interleaved rounds and prints a verdict with a confidence interval and a p-value. It takes every `brench run` flag as the shared base config (`-d` is ignored: each round lasts `--round`; `--junit`, `--slo`, `-n`, `--stages`, the baseline flags and the metrics exporters (`--prometheus`, `--otlp`, `--influx`, `--metrics-*`) are refused), plus:

| Flag | Default | Meaning |
|---|---|---|
| `--rounds N` | 6 | Rounds per side. 4 is the minimum that can reach p < 0.05. |
| `--round D` | 10s | Load per side in one round: `10s`, `1m` or plain seconds. |
| `--label-a S`, `--label-b S` | A, B | Names for the two sides in reports. |
| `--alpha X` | 0.05 | Significance level for the Mann–Whitney U test. |
| `--min-change X` | 5% | Smallest median change that counts as a difference: `0.05` or `5%`. |
| `-o, --output F` | text | Like `run`: a format to print to stdout (`json`, `md`, `html`, `csv` for the metrics table, `csv:rounds` for one row per round of each side, `text`, `quiet`), or a file whose extension names it (`.json`, `.md`, `.html`, `.csv`, `.rounds.csv`). |
| `--json PATH`, `--md PATH` | | Comparison as JSON or Markdown. `-` writes to stdout. |
| `--html PATH` | | Self-contained HTML report: the verdict, every metric with its CI and p, the rounds (chart and table) and the setup. The same file as `brench report --html`. |
| `--csv PATH` | | The metrics table as CSV: `metric,unit,lower_is_better,a,b,ratio_b_over_a,ci_low,ci_high,p,significant,better`. The rounds table (`-o FILE.rounds.csv`) has `side,label,round,started_at,throughput_per_s,error_rate_pct,p50_ms,p90_ms,p95_ms,p99_ms,p999_ms,max_ms`. |
| `--share-dir DIR` | | Write `report.html`, `poster.svg`, `og.svg`, `badge.svg`, `summary.md` and `result.json` for the comparison into DIR. |
| `-q, --quiet` | | Print only the verdict line. |
| `--live`, `--no-live` | on at a terminal | Live dashboard with running A/B medians, or the plain round lines. |

`--warmup` runs once per side before its first round. Exit codes: 0 whenever the comparison ran, whatever the verdict; 2 usage error; 3 a round failed or an output could not be written; 130 interrupted (finished rounds are reported). Use `brench gate` for pass or fail. Guide: [Compare two targets](compare.md).

## brench report

```text
brench report <result.json> [--html out] [--svg out] [--png out] [--og out] [--og-png out] [--badge out] [--badge-png out] [--md out] [--share-dir DIR] [--site DIR [--base-url URL]] [--prometheus-textfile out.prom]
```

Reads a saved JSON file (`brench run --json`, `brench vs --json` or `brench llm --json`; `-` reads stdin) and detects whether it is a run, a comparison or an LLM run. With no output flags it prints the summary to the terminal. At most one output can use `-` (stdout).

| Flag | Writes |
|---|---|
| `--html PATH` | Self-contained HTML report (no external requests). |
| `--svg PATH` | Tall poster, 1080×1350. |
| `--png PATH` | Tall poster as PNG (pure Go, no external tools). |
| `--og PATH` | Social card, 1200×630. |
| `--og-png PATH` | Social card as PNG. |
| `--badge PATH` | Small badge, for example `p99 12ms @ 5k rps`. |
| `--badge-png PATH` | The badge as a 2× PNG (40 px tall). |
| `--md PATH` | Markdown summary. |
| `--share-dir DIR` | All of the above plus `result.json` into DIR. |
| `--site DIR` | Static site: `index.html` with Open Graph tags, PNG/SVG cards, badge, JSON. |
| `--base-url URL` | Where `--site` is served; makes `og:image` absolute. |
| `--theme T` | Poster theme: `dark` (default) or `light`. |
| `--prometheus-textfile PATH` | A run's final numbers in the Prometheus text format for the node_exporter textfile collector, written atomically (`-` for stdout). Add `--metrics-label K=V` for extra labels. See [Metrics export](metrics.md#final-results-node_exporter-textfile). |

Guide: [Share and badges](share.md).

## brench share

```text
brench share <result.json> [--server URL] [--token T] [--dry-run]
brench share --delete URL --delete-token T
brench share --list --admin-token T [--server URL]
brench share --admin-delete URL|ID --admin-token T
```

Uploads a redacted result to a `brench share-server` and prints the link and a delete token. Nothing is uploaded without `--server` or `BRENCH_SHARE_SERVER`. `--dry-run` prints the exact body that would be sent and uploads nothing. `brench run`, `brench vs` and `brench llm` take `--share URL` to upload straight after the run (the link goes to stderr; `BRENCH_SHARE_TOKEN` is used). A refused or failed upload exits 3. `--expires 7d` asks the server to delete the report sooner than its `--max-age`. With the server's admin token, `--list` prints every stored report (id, kind, upload time, size, expiry) and `--admin-delete` removes any of them; `BRENCH_SHARE_ADMIN_TOKEN` is read.

## brench share-server

```text
brench share-server --data DIR [--listen 127.0.0.1:8090] [--public-url URL] [--token T] [--admin-token T]
                    [--max-bytes N] [--max-age 90d] [--max-reports N] [--max-total-bytes N]
                    [--rate N] [--trusted-proxies CIDR,...] [--theme T] [--quiet]
```

Self-hosted share service: stores uploads in DIR and serves `/r/{id}` (report with link-preview tags), `/r/{id}/og.png`, `og.svg`, `poster.png`, `poster.svg`, `badge.svg`, `badge.png`, `/r/{id}.json`, and `DELETE /api/share/{id}` with the delete token. Reports expire after `--max-age` (90 days by default); `--max-reports` and `--max-total-bytes` evict the oldest; `--admin-token` turns on `/api/admin/reports`; `--trusted-proxies` lets a reverse proxy's `X-Forwarded-For` count. Routes, limits, security and deployment: [Share links](share.md#share-links), [Deploy a share server](share.md#deploy-a-share-server).

## brench gate

```text
brench gate --baseline-target URL [--rounds N] <run flags: current URL ...>   interleaved
brench gate --baseline base.json --current cur.json [flags]
brench gate --baseline base.json [--runs N] <run flags: URL or -f config ...>
brench gate --baseline-url URL   [--runs N] <run flags ...>
brench gate --save-baseline out.json [--runs N] <run flags ...>
```

| Flag | Default | Meaning |
|---|---|---|
| `--baseline-target URL` | | The base build's URL: interleaved mode, paired rounds like `brench vs`, judged with a Wilcoxon signed-rank test. |
| `--current-target URL` | | The current build's URL in interleaved mode (or give it as the URL argument). |
| `--rounds N` | 8 | Paired rounds in interleaved mode. The minimum depends on how many metrics are gated: 7 with the default three, 6 for one, 8 for five; fewer is refused. |
| `--baseline PATH` | | Baseline file. Repeatable; `brench run --json` files also work. |
| `--baseline-url URL` | | Download the baseline over HTTP(S). |
| `--current PATH` | | Current runs from files instead of running. Repeatable. |
| `--runs N` | 5 | Runs to make when benchmarking (sequential). 5 is the minimum that can be significant at alpha 0.05 with the default gated metrics. |
| `--save-baseline PATH` | | Run N times and write a baseline file, no comparison. |
| `--max-regression F` | 10% interleaved, 25% sequential | Relative change that fails: `0.1` or `10%`. A regression must be significant **and** larger than this. |
| `--max-error-increase F` | 1 | Error-rate increase, in percentage points, that fails. |
| `--alpha F` | 0.05 | Significance level of the whole gate. |
| `--metrics LIST` | `p50,throughput,errorRate` | Metrics that can fail the gate (`p95`, `p99`, `all` too); their p-values are Holm-adjusted together. Every metric is reported. |
| `--max-noise F` | 20% | p50 scatter above which a pass becomes "too noisy to judge". |
| `--fail-on-noise` | off | Exit 1 when the result is too noisy to judge. |
| `--md PATH`, `--json PATH` | | PR-comment Markdown or JSON. `-` writes to stdout. |
| `--ref S` | | Label stored in a saved baseline, for example a commit. |

Every other flag is a `brench run` flag (`-f bench.yaml`, `-c`, `--rate`, ...) and applies to each run or round. Exit codes: 0 no regression (or too noisy to judge, without `--fail-on-noise`), 1 regression, 2 usage error, 3 a run failed, 130 interrupted. Guide: [CI and load gates](ci.md).

## brench llm

```text
brench llm --base-url URL --model NAME [flags]
```

Benchmarks an OpenAI-compatible streaming chat endpoint (`POST {base}/chat/completions`, `stream: true`): time to first token, inter-token latency and tokens per second, across a concurrency sweep.

| Flag | Default | Meaning |
|---|---|---|
| `--base-url URL` | required | API base, for example `http://127.0.0.1:11434/v1`. |
| `--model NAME` | required | Model name sent in the request. |
| `-c, --concurrency LIST` | 1 | Concurrency levels to sweep, for example `1,4,16`. |
| `-d, --duration D` | 30s | Time per level. |
| `-n, --requests N` | | Requests per level, instead of a duration. |
| `--max-tokens N` | 256 | `max_tokens` per request. |
| `--prompt TEXT` | medium built-in prompt | Prompt text. |
| `--prompt-file PATH` | | Read the prompt from a file. |
| `--prompt-set NAME` | | Built-in prompt: `short`, `medium` or `long`. |
| `--temperature F` | 0 | Sampling temperature. |
| `--timeout D` | 120s | Per-request timeout, including the stream. |
| `--api-key-env NAME` | | Read the API key from environment variable NAME. Never stored or printed. |
| `--no-usage` | | Do not ask for `stream_options.include_usage`, for servers that reject it. |
| `--allow-private` | | Needed for a model server on your own machine, such as Ollama. |
| `-o, --output F` | text | Like `run`: a format to print to stdout (`json`, `md`, `html`, `csv`, `text`), or a file whose extension names it (`.json`, `.md`, `.html`, `.csv`). |
| `--json PATH`, `--md PATH` | | Report as JSON or Markdown. `-` writes to stdout. |
| `--html PATH` | | Self-contained HTML report: charts against the concurrency levels, failure reasons, the per-level table, the setup (endpoint by host only, no prompt text). |
| `--csv PATH` | | One row per concurrency level, lowest first: `concurrency,requests,failed,ttft_p50_ms,ttft_p99_ms,itl_p50_ms,itl_p99_ms,e2e_p50_ms,e2e_p99_ms,output_tok_per_s,stream_tok_per_s_p50,output_tokens,prompt_tokens,tokens_estimated,wall_s`. |
| `--share-dir DIR` | | Write `report.html`, `poster.svg`, `og.svg`, `badge.svg`, `summary.md` and `result.json` into DIR. |
| `--name S` | | Label stored with the result. |
| `--live`, `--no-live` | on at a terminal | Live per-level dashboard (TTFT, tok/s), or the plain progress line. |

```bash
brench llm --base-url http://127.0.0.1:11434/v1 --model llama3.2 --allow-private -c 1,2,4 -n 20
```

Guide: [LLM endpoints](llm.md).

## brench mcp

```bash
brench mcp
brench mcp --allow-private
```

Runs a Model Context Protocol server over stdin and stdout so coding agents can run and read benchmarks. Private targets need `--allow-private` here **and** `allowPrivate` in the tool call.

| Flag | Default | Meaning |
|---|---|---|
| `--allow-private` | off (env `ALLOW_PRIVATE`) | First of the two keys for private and loopback targets. |
| `--store-path P` | env `STORE_PATH`, else `<user config dir>/brench/runs.json` | Run history, shareable with `brench serve --store-path`. |
| `--report-dir D` | `<dir of store>/reports` | Where full JSON reports are written. `""` turns it off. |
| `--max-duration N` | 300 | Longest single benchmark, in seconds. |
| `--log-level L` | warn | `debug`, `info`, `warn` or `error`, on stderr. |
| `--expand-env` | off | Fill `${env:NAME}` placeholders in `run_benchmark` arguments, for `--env-allow` names only. |
| `--env-allow LIST` | | The variables `--expand-env` may read; required with it. Other names are refused. |

Guide: [MCP and agents](mcp.md).

## brench agent

```bash
brench agent --listen 127.0.0.1:PORT --token T   # listen on a port
brench agent --stdio                             # talk over stdin/stdout (used by ssh://)
```

A worker that takes part of a distributed run.

| Flag | Meaning |
|---|---|
| `--stdio` | Speak the agent protocol on stdin and stdout (used over ssh; no token). |
| `--listen ADDR` | Accept controllers on TCP ADDR over TLS 1.3, one session at a time. Prints the certificate fingerprint for the controller to pin. |
| `--token T` | Shared secret a TCP controller must send (or `BRENCH_AGENT_TOKEN`). Required with `--listen`. |
| `--tls-cert F`, `--tls-key K` | Certificate and key to present, created when both are missing, so the fingerprint survives restarts. Default: a new self-signed certificate at every start. |
| `--insecure` | Plaintext TCP instead of TLS (the controller needs `--agent-insecure`). Warns. |
| `--listen-public` | Allow a non-loopback `--listen` address. Prefer ssh. |
| `--allow-private` | Let this agent load private and loopback targets. |

The agent applies its own `MAX_WORKERS`, `MAX_REQUESTS_PER_SECOND` and `MAX_DURATION_SECONDS`; a controller cannot raise them. Guide: [Distributed load](distributed.md).

## brench doctor

```bash
brench doctor                                    # this machine
brench doctor https://api.example.com/health     # also: connect once and read the answer
brench doctor http://127.0.0.1:3000/ --allow-private
brench doctor --offline --json                   # resolve only, machine-readable
```

Checks the things that quietly distort a benchmark, or make it fail, and says what to do about each. It changes nothing. With a URL it resolves the host and, unless `--offline`, connects once: TCP, the TLS handshake for `https://` (version, HTTP/2, certificate expiry) and one GET, so a wrong port, an untrusted certificate or a 401 shows up before the benchmark does. Private and loopback targets are contacted only with `--allow-private`. Each check is `ok`, `warn` (fix it, or say so next to the number), `info`, `unknown` (could not be checked on this OS) or `fail` (a benchmark would fail). Exit code: 0 when nothing failed (warnings do not fail it), 1 when a check failed, 2 for bad arguments. On a terminal, findings and advice wrap under their own column. The text output ends with the next command to run: check a target, contact your own server once with `--allow-private`, or a first benchmark of the target.

| Flag | Meaning |
|---|---|
| `--allow-private` | Let doctor connect to a private or loopback target. |
| `--offline` | Do not connect to the target (only resolve it). |
| `--json` | Print the checks as JSON. |
| `--no-color` | Accepted for consistency; doctor never prints colours. |

| Check | What it looks at |
|---|---|
| `build` | brench version, commit, build date, Go version and platform (the `brench version` line); warns if the binary was built with `-race` or with optimisations off. |
| `cpus` | Logical CPUs and `GOMAXPROCS`; warns if a quota caps Go below the CPU count, or on 2 or fewer CPUs. |
| `open-files` | `ulimit -n` on Linux and macOS (warns below 10000, each connection needs one). Not applicable on Windows. |
| `ephemeral-ports` | The outgoing port range (`/proc/sys/net/ipv4/ip_local_port_range`, `sysctl`, `netsh`); warns below 16384 ports. |
| `time-wait` | How many new connections per second the port range sustains if the target closes connections (ports / TIME_WAIT: 60 s Linux, 30 s macOS, 120 s Windows). |
| `accept-queue` | Windows only: a local server queues about 200 unaccepted connections and refuses the rest; how brench paces new connections (`--max-dials-per-sec`). |
| `clock` | Linux clock source (warns if not `tsc`); on macOS the measured `time.Now` step. On Windows, the clock brench times latency with: `QueryPerformanceCounter` (0.1 µs steps) instead of Go's runtime clock; warns if `BRENCH_CLOCK=runtime` forces the coarse clock or the counter is unavailable. See [timing.md](../timing.md). |
| `power` | Linux CPU governor and turbo, the Windows power plan, macOS Low Power Mode. |
| `battery` | Running on battery (Windows `Win32_Battery`, Linux sysfs, macOS `pmset`): warns, since CPUs slow down on battery. |
| `machine` | Container markers, a cgroup v2 CPU quota, and whether this is a VM: numbers from a VM or a capped container are not bare-metal numbers. |
| `proxy` | Which `HTTP(S)_PROXY`/`NO_PROXY` variables are set (names only, never values). brench sends load direct unless `brench run --proxy` is given. |
| `target` | With a URL: loopback targets share CPUs with brench (warn), private targets need `--allow-private`. Resolved addresses are not printed. |
| `reachable` | With a URL: the one connection above. `fail` for no DNS, refused, TLS failure or a port not speaking HTTP; the status code is read with advice for 401/403/404/405/429/5xx/3xx. Addresses are stripped from errors. |

`--json` prints `{schema: "brench.doctor/v1", os, arch, checks: [{name, status, finding, advice}], summary: {ok, warn, info, unknown, fail}, verdict}`. Check names are stable; new checks and the `fail` status are additive (Sprint 10), so consumers should accept them.

## brench init

```bash
brench init                                   # ask me (on a terminal)
brench init https://api.example.com/health -y
brench init https://api.example.com/items --mode rate --rate 200 -d 1m -y
brench init https://old.example.com --mode compare --url-b https://new.example.com -y
brench init --mode har --har session.har -y
brench init 127.0.0.1:50051 --mode grpc --grpc-method pkg.Svc/Get --plaintext -y
```

Asks what you want to test and writes a commented config file (`brench.yaml`) plus the exact command to run it. On a terminal it asks questions; with `--yes`, or when stdin is not a terminal (CI, scripts, pipes), it uses the flags and defaults and asks nothing (`--ask` forces the questions, for Git Bash/mintty on Windows). The file is checked with the same rules `brench run -f` uses before it is written, an existing file is not overwritten without `--force`, and nothing is sent to the target. Printed commands carry `--allow-private` when the target needs it.

At a question, Enter takes the `[default]`, and the left and right arrows and Backspace edit the answer. Keys a line prompt cannot use (up and down, function keys) are dropped from the answer; on Windows the console's up arrow recalls an earlier answer, as in any console program. Ctrl-C quits without writing anything (exit 130); Ctrl-D (Ctrl-Z then Enter on Windows) ends the questions with "nothing was written" (exit 2).

| Flag | Default | Meaning |
|---|---|---|
| `-m, --mode M` | `quick` | `quick` (10 connections, 10 s), `max` (more connections, ramp-up, warmup), `rate` (N req/s on a schedule with a p99 limit), `compare` (A vs B with `brench vs`), `har` (replay a HAR via `brench import har`), `grpc`, `ws`. |
| `-d, --duration D` | 10s quick, 30s otherwise | How long to measure. |
| `-r, --rate N` | 100 | Requests per second (rate mode). |
| `-c, --concurrency N` | 10 (50 for max) | Connections. |
| `--url-b URL` | | The second URL (compare). |
| `--har FILE` | | The HAR file to replay (har). |
| `--grpc-method M`, `--data JSON`, `--plaintext` | | gRPC method, request JSON (default `{}`) and h2c. |
| `--message S` | `ping` | WebSocket message to echo. |
| `--name S` | from the host | Run name in reports. |
| `-o, --output PATH` | `brench.yaml` | Where to write the config (`-` = stdout). |
| `--force` | | Overwrite an existing file. |
| `-y, --yes` | | Ask nothing: use the flags and defaults. |
| `--ask` | | Ask even when stdin does not look like a terminal. |

## brench quickstart

```bash
brench quickstart            # also: brench demo
brench quickstart --both     # the same server closed-loop too: coordinated omission, measured
```

Your first benchmark with nothing to set up: brench starts a small demo server inside itself on 127.0.0.1 (a random free port), runs 5 s at 200 req/s on a fixed schedule, prints the normal report and then explains it from the run's own numbers (p50 and p99, why they differ, coordinated omission, whether the numbers can be trusted). The demo server answers at once except for a `--stall-ms` pause every 2 seconds, like a garbage-collection pause. Nothing leaves the machine.

| Flag | Default | Meaning |
|---|---|---|
| `-d, --duration D` | 5s | How long to measure. |
| `-r, --rate N` | 200 | Requests per second on a fixed schedule. |
| `--stall-ms MS` | 200 | How long the demo server pauses every 2 s (0 = never). |
| `--both` | | Also run it closed-loop (10 connections, each waits for its answer) and compare the two p99s. |
| `--port P` | 0 (any free port) | Demo server port on 127.0.0.1. |
| `--json PATH` | | Also save the full report as JSON. |
| `--no-color`, `--no-live` | | No colours; plain progress line instead of the live dashboard. |

Exit codes: 0 done, 2 bad flags, 3 the demo could not run.

## Exit codes

| Code | Meaning |
|---|---|
| 0 | The run finished and every assertion and SLO check passed, or there were none. |
| 1 | The run finished and at least one assertion or `--slo` check failed, or `--fail-on-regression` found a regression against `--baseline`. `brench gate`: a regression was found. |
| 2 | Usage or config error, including a target the safety rules block. |
| 3 | The run could not start or failed, or an output file could not be written. A distributed run where some agents did not report also exits 3. |
| 130 | Stopped with Ctrl-C. The partial report is still printed and written. |

## Shell completion

`brench completion bash|zsh|fish|powershell` prints a completion script for commands and flags (taken from each command's help, so every documented flag completes; after `brench help` it offers the commands and the help topics):

```bash
echo 'source <(brench completion bash)' >> ~/.bashrc
echo 'source <(brench completion zsh)' >> ~/.zshrc
brench completion fish > ~/.config/fish/completions/brench.fish
brench completion powershell | Out-String | Invoke-Expression   # add to $PROFILE
```

## Environment variables

`brench run` and `brench serve` share these safety limits. Values that do not parse are ignored and the default is kept.

| Variable | Default | Meaning |
|---|---|---|
| `ALLOW_PRIVATE` | false | Same as `--allow-private`. |
| `MAX_WORKERS` | 1000 | Highest allowed concurrency. |
| `MAX_DURATION_SECONDS` | 3600 | Longest allowed run, also the longest warmup. |
| `MAX_REQUESTS_PER_SECOND` | 10000 | Highest allowed rate. |
| `MAX_BODY_BYTES` | 1048576 | Largest request body (1 MiB). |
| `MAX_RESPONSE_BODY_BYTES` | 1048576 | Response bytes read per request (1 MiB). |
| `DEFAULT_TIMEOUT_SECONDS` | 10 | Timeout when none is given. |
| `NO_COLOR` | | Any value turns colours off. |
| `HTTP_PROXY`, `HTTPS_PROXY`, `NO_PROXY` | | Read only with `--proxy env`. |
| `BRENCH_CI_OUTPUT` | | `off` (or `0`, `false`, `no`) is `--no-ci-output`: no job summary, step outputs or annotations in CI. |
| `GITHUB_STEP_SUMMARY`, `GITHUB_OUTPUT`, `GITHUB_ACTIONS` | | Set by GitHub Actions; brench writes its summary, outputs and annotations there ([CI output](#ci-output)). |
| `BRENCH_SHARE_SERVER` | | Default `--server` for `brench share`. |
| `BRENCH_SHARE_TOKEN` | | Upload token for `brench share`, `--share` and the default `--token` of `brench share-server`. |
| `BRENCH_HTTP_CLIENT` | | `nethttp` sends every HTTP request through Go's net/http client. By default HTTP/1.1 requests use brench's own HTTP/1.1 path, which costs about half the CPU per request; the numbers measured are the same. That covers `http://` and `https://` with any method and a body up to 64 KiB. A request that may have reached the server is never resent, the same rule net/http uses. An `https://` host takes the direct path only if a handshake before the run shows it picks HTTP/1.1, so a server that speaks HTTP/2 still gets HTTP/2. `Expect: 100-continue`, larger bodies, WebSocket and gRPC always use net/http. Use it for an A/B or to rule the direct path out. Read when each run starts. |

`brench serve` also reads `HOST`, `PORT`, `STORE_PATH`, `MAX_HISTORY`, `CORS_ALLOW_ORIGINS`, `ALLOWED_HOSTS`, `ENABLE_PPROF` and `SHUTDOWN_TIMEOUT` (table above).
