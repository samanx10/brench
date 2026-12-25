# CLI reference

Every brench command, every flag with its default, exit codes and environment variables.

## Commands

```text
brench <URL> [flags]          benchmark a URL (same as brench run)
brench run [URL] [flags]      benchmark a URL or a config file
brench curl [flags] -- curl … benchmark the request a curl command makes
brench import har|openapi F   make a config from a browser HAR file or an OpenAPI spec
brench ws URL [flags]         benchmark a WebSocket server (echo, connect, subscribe)
brench grpc HOST:PORT [flags] benchmark unary gRPC calls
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
brench version                print version, commit, build date, Go version and platform
brench help [command]         help for a command
```

Running `brench` with no arguments prints help. `brench --version` and `brench -v` work like `brench version`. A first argument that contains `://` or starts with `-` is treated as `brench run`. A bare host such as `brench example.com` is an error (exit 2) with a hint to add the scheme.

## brench run

```text
brench run [URL] [flags]
brench <URL> [flags]
```

Flags and the URL can come in any order. Give either a URL or a config file with `-f`; flags override values from the file.

### Load

| Flag | Default | Meaning |
|---|---|---|
| `-c, --concurrency N` | 10 | Closed loop: number of connections. Fixed rate: the default in-flight limit. |
| `-d, --duration D` | 10s | How long to measure. `10s`, `2m`, `1m30s` or plain seconds. Fractions round up to whole seconds, with a note. |
| `-r, --rate N` | 0 (off) | Requests per second on a fixed schedule. Selects the constant-rate executor. |
| `--executor E` | auto | `closed` or `constant-rate`. Auto means constant-rate when a rate is set, otherwise closed. `--executor closed --rate N` throttles the connections instead. |
| `--max-in-flight N` | see note | Constant rate: most requests open at once. More arrivals are counted as dropped. |
| `--max-dials-per-sec N` | 500 on Windows, no limit elsewhere | New connections per second after a burst of 50; `0` = no limit. Keeps a slow target's accept queue from overflowing ("connection refused") while the pool grows. Also applies to `vs`, `gate` and `run --agents` (split across agents like the rate); in a config file or the API it is `maxDialsPerSec` (`-1` = no limit). See [FAQ](faq.md). |
| `--warmup D` | 0 | Send load for D first and leave it out of every number. |
| `--ramp D` | 0 | Closed: start connections gradually over D. Constant rate: ramp the rate up from 0 over D. Must not be longer than the duration. |
| `--timeout D` | 10s | Per-request timeout, 1 to 60 seconds. |

`--max-in-flight` default: with `--rate` and neither `-c` nor `--max-in-flight`, brench allows 1,000 requests in flight (or `MAX_WORKERS` if that is lower). With `-c N` it allows N. `--executor constant-rate` without a rate is a usage error.

### Request

| Flag | Default | Meaning |
|---|---|---|
| `-m, --method M` | GET | HTTP method: GET, POST, PUT, PATCH, DELETE, HEAD or OPTIONS. |
| `-H, --header "K: V"` | | Request header. Repeat for more. |
| `-b, --body S` | | Request body. |
| `--body-file PATH` | | Read the request body from a file. Use either this or `--body`. |
| `-f, --config PATH` | | YAML or JSON config file. See [Config files](config.md). |
| `--name S` | | Label for the run in reports and history. |

`Host`, `Content-Length` and `Connection` headers are dropped, because Go's HTTP client sets them.

### Output

| Flag | Default | Meaning |
|---|---|---|
| `--json PATH` | | Write the full report (schema v2) as JSON. |
| `--junit PATH` | | Write JUnit XML: one test case, failed when an assertion fails. |
| `--md PATH` | | Write a Markdown summary for a PR comment or a CI job summary. |
| `--share-dir DIR` | | Write the HTML report, posters, badge and JSON into DIR. See [Share](share.md). |
| `-q, --quiet` | | Print one summary line instead of the full report. |
| `--no-color` | | No ANSI colours. Also off with `NO_COLOR`, `TERM=dumb`, or when output is not a terminal. |
| `--live` | on at a terminal | Draw the live dashboard on stderr (see below). |
| `--no-live` | | Use the one-line progress instead of the dashboard. |

### Safety and distribution

| Flag | Default | Meaning |
|---|---|---|
| `--allow-private` | off | Allow loopback, private and link-local targets. Only ones you own. |
| `--agents LIST` | | Run the load from brench agents: `ssh://user@host` (preferred) or `host:port`, comma-separated. See [Distributed load](distributed.md). |
| `--agent-token T` | `BRENCH_AGENT_TOKEN` | Shared token for `host:port` agents, sent only inside TLS. |
| `--agent-fingerprint FP` | | Pin TCP agents' TLS certificates: `sha256:...` as printed by `brench agent`, comma-separated. `host:port#sha256:...` in `--agents` pins one agent. |
| `--agent-insecure` | | Plaintext TCP to agents started with `--insecure`. Warns; only for loopback or an ssh tunnel. |
| `--agent-cmd CMD` | `brench agent --stdio` | Remote command for `ssh://` agents, if `brench` is not on the remote `PATH`. |

Older flag names still work as hidden aliases: `--workers` (`-c`), `--rps` (`-r`), `--url`, `--ramp-up` (`--ramp`), `-X` (`-m`) and `--markdown` (`--md`).

### Writing to stdout

Use `-` as the path for `--json`, `--junit` or `--md` to write that output to stdout. The human report then goes to stderr, so the two never mix:

```bash
brench run -f bench.yaml --json - | jq '.latency.p99'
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
brench import openapi <spec.yaml|spec.json> [flags]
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
| `--weighted` | off | Weighted scenario: each distinct request once, weighted by how often it was recorded. |
| `--include-host H` | all | Keep only this host and its subdomains. Repeat, or `a,b`. |
| `--exclude-static` | true | Leave out images, CSS, scripts, fonts and media. `--exclude-static=false` keeps them. |
| `--keep-browser-headers` | off | Keep `sec-ch-*`, `sec-fetch-*` and similar headers. |
| `--no-dedupe` | off | Keep repeated identical requests. |
| `--no-think-time` | off | No pauses between steps. |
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
| `--allow-private` | off | With `--allow-remote-refs`: allow private and loopback addresses for those fetches. |

## brench ws

```text
brench ws ws://HOST/PATH | wss://HOST/PATH [ws flags] [run flags]
```

`brench websocket` is the same command. Every [run flag](#brench-run) works except `-m`, `-b`, `--body-file`, `-f` and `--agents`; `-H` headers go on the upgrade request. Guide: [WebSocket](websocket.md).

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
```

Unary calls with the request built from JSON, message types from server reflection or `--protoset`. Every [run flag](#brench-run) works except `-m`, `-b`, `--body-file`, `-f` and `--agents`; `-H "key: value"` sends metadata. Errors are counted as `grpc <Code>`. Guide: [gRPC](grpc.md).

| Flag | Default | Meaning |
|---|---|---|
| `--method M` | required | `package.Service/Method`. |
| `--data JSON` | empty message | Request message as protobuf JSON. |
| `--data-file PATH` | | Read the request JSON from a file. |
| `--plaintext` | TLS | HTTP/2 without TLS (h2c). |
| `--insecure` | verify | Skip TLS certificate checks (self-signed servers). |
| `--protoset FILE` | reflection | FileDescriptorSet (`protoc --descriptor_set_out=F --include_imports`, `buf build -o F`). |
| `--connections N` | 1 | HTTP/2 connections the senders share, 1 to 64. |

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
| `--cors ORIGINS` | `CORS_ALLOW_ORIGINS` | * | CORS allow list. |
| `--pprof` | `ENABLE_PPROF` | false | Expose `/debug/pprof`. |
| `--shutdown-timeout D` | `SHUTDOWN_TIMEOUT` | 10s | Graceful shutdown timeout. |
| `--expand-env` | | false | Fill `${env:NAME}` placeholders in configs sent to `POST /api/tests`, for `--env-allow` names only. Off: placeholders are sent as written. |
| `--env-allow LIST` | | | The variables `--expand-env` may read, such as `TOKEN,API_KEY`. Required with `--expand-env`; a config naming any other variable gets HTTP 400. |

A flag beats its environment variable. brench warns if you listen on a non-loopback address with private targets allowed.

## brench vs

```text
brench vs A B [flags]
```

Benchmarks two targets in interleaved rounds and prints a verdict with a confidence interval and a p-value. It takes every `brench run` flag as the shared base config (`-d` is ignored: each round lasts `--round`; `--junit` is refused), plus:

| Flag | Default | Meaning |
|---|---|---|
| `--rounds N` | 6 | Rounds per side. 4 is the minimum that can reach p < 0.05. |
| `--round D` | 10s | Load per side in one round: `10s`, `1m` or plain seconds. |
| `--label-a S`, `--label-b S` | A, B | Names for the two sides in reports. |
| `--alpha X` | 0.05 | Significance level for the Mann–Whitney U test. |
| `--min-change X` | 5% | Smallest median change that counts as a difference: `0.05` or `5%`. |
| `--json PATH`, `--md PATH` | | Comparison as JSON or Markdown. `-` writes to stdout. |
| `--share-dir DIR` | | Write `report.html`, `poster.svg`, `og.svg`, `badge.svg`, `summary.md` and `result.json` for the comparison into DIR. |
| `-q, --quiet` | | Print only the verdict line. |
| `--live`, `--no-live` | on at a terminal | Live dashboard with running A/B medians, or the plain round lines. |

`--warmup` runs once per side before its first round. Exit codes: 0 whenever the comparison ran, whatever the verdict; 2 usage error; 3 a round failed or an output could not be written; 130 interrupted (finished rounds are reported). Use `brench gate` for pass or fail. Guide: [Compare two targets](compare.md).

## brench report

```text
brench report <result.json> [--html out] [--svg out] [--png out] [--og out] [--og-png out] [--badge out] [--md out] [--share-dir DIR] [--site DIR [--base-url URL]]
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
| `--md PATH` | Markdown summary. |
| `--share-dir DIR` | All of the above plus `result.json` into DIR. |
| `--site DIR` | Static site: `index.html` with Open Graph tags, PNG/SVG cards, badge, JSON. |
| `--base-url URL` | Where `--site` is served; makes `og:image` absolute. |
| `--theme T` | Poster theme: `dark` (default) or `light`. |

Guide: [Share and badges](share.md).

## brench share

```text
brench share <result.json> [--server URL] [--token T] [--dry-run]
brench share --delete URL --delete-token T
```

Uploads a redacted result to a `brench share-server` and prints the link and a delete token. Nothing is uploaded without `--server` or `BRENCH_SHARE_SERVER`. `--dry-run` prints the exact body that would be sent and uploads nothing. `brench run`, `brench vs` and `brench llm` take `--share URL` to upload straight after the run (the link goes to stderr; `BRENCH_SHARE_TOKEN` is used). A refused or failed upload exits 3.

## brench share-server

```text
brench share-server --data DIR [--listen 127.0.0.1:8090] [--public-url URL] [--token T] [--max-bytes N] [--rate N] [--theme T]
```

Self-hosted share service: stores uploads in DIR and serves `/r/{id}` (report with link-preview tags), `/r/{id}/og.png`, `og.svg`, `poster.png`, `poster.svg`, `badge.svg`, `/r/{id}.json`, and `DELETE /api/share/{id}` with the delete token. Routes, limits and security: [Share links](share.md#share-links).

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

Every other flag is a `brench run` flag (`-f bench.yaml`, `-c`, `--rate`, ...) and applies to each run or round. Exit codes: 0 no regression (or too noisy to judge, without `--fail-on-noise`), 1 regression, 2 usage error, 3 a run failed, 130 interrupted. Guide: [CI gate](ci.md).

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
| `--json PATH`, `--md PATH` | | Report as JSON or Markdown. `-` writes to stdout. |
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
brench doctor                          # this machine
brench doctor http://127.0.0.1:8080/   # also: is the target on this machine?
brench doctor --json                   # machine-readable
```

Checks the things that quietly distort a benchmark and says what to do about each. It changes nothing and sends nothing; a URL is only resolved, never requested. Each check is `ok`, `warn` (fix it, or say so next to the number), `info` or `unknown` (could not be checked on this OS). The exit code is 0 unless the arguments are wrong (2).

| Check | What it looks at |
|---|---|
| `build` | brench version, commit, build date, Go version and platform (the `brench version` line); warns if the binary was built with `-race` or with optimisations off. |
| `cpus` | Logical CPUs and `GOMAXPROCS`; warns if a quota caps Go below the CPU count, or on 2 or fewer CPUs. |
| `open-files` | `ulimit -n` on Linux and macOS (warns below 10000, each connection needs one). Not applicable on Windows. |
| `ephemeral-ports` | The outgoing port range (`/proc/sys/net/ipv4/ip_local_port_range`, `sysctl`, `netsh`); warns below 16384 ports. |
| `time-wait` | How many new connections per second the port range sustains if the target closes connections (ports / TIME_WAIT: 60 s Linux, 30 s macOS, 120 s Windows). |
| `accept-queue` | Windows only: a local server queues about 200 unaccepted connections and refuses the rest; how brench paces new connections (`--max-dials-per-sec`). |
| `clock` | Linux clock source (warns if not `tsc`); on macOS the measured `time.Now` step. On Windows, the clock brench times latency with: `QueryPerformanceCounter` (0.1 µs steps) instead of Go's runtime clock, which moves in 0.3 to 1 ms steps there; warns if `BRENCH_CLOCK=runtime` forces the coarse clock or the counter is unavailable. See [timing.md](../timing.md). |
| `power` | Linux CPU governor and turbo, the Windows power plan, macOS Low Power Mode. |
| `target` | With a URL: loopback targets share CPUs with brench (warn), private targets need `--allow-private`. Resolved addresses are not printed. |

`--json` prints `{schema: "brench.doctor/v1", os, arch, checks: [{name, status, finding, advice}], summary: {ok, warn, info, unknown}, verdict}`. Check names are stable; new checks may be added.

## Exit codes

| Code | Meaning |
|---|---|
| 0 | The run finished and every assertion passed, or there were none. |
| 1 | The run finished and at least one assertion failed. `brench gate`: a regression was found. |
| 2 | Usage or config error, including a target the safety rules block. |
| 3 | The run could not start or failed, or an output file could not be written. A distributed run where some agents did not report also exits 3. |
| 130 | Stopped with Ctrl-C. The partial report is still printed and written. |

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
| `BRENCH_SHARE_SERVER` | | Default `--server` for `brench share`. |
| `BRENCH_SHARE_TOKEN` | | Upload token for `brench share`, `--share` and the default `--token` of `brench share-server`. |

`brench serve` also reads `HOST`, `PORT`, `STORE_PATH`, `MAX_HISTORY`, `CORS_ALLOW_ORIGINS`, `ENABLE_PPROF` and `SHUTDOWN_TIMEOUT` (table above).
