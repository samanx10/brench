# CLI reference

Every brench command, every flag with its default, exit codes and environment variables. To run benchmarks from Go code or inside `go test`, see the [Go library](https://samanx10.github.io/brench/docs/go-library.md).

## Commands

```text
brench <URL> [flags]          benchmark a URL (same as brench run)
brench run [URL] [flags]      benchmark a URL or a config file
brench probe URL [flags]      send one request and show the request, response, timings and checks
brench curl [flags] -- curl … benchmark the request a curl command makes
brench import KIND FILE       make a config from a HAR file, an OpenAPI spec, a .http file, a Postman or Bruno collection
brench import mcp URL         make a config that load tests an MCP server's tools
brench ws URL [flags]         benchmark a WebSocket server (echo, connect, subscribe)
brench grpc HOST:PORT [flags] benchmark gRPC calls (unary and streaming)
brench serve [flags]          start the local web UI and HTTP API
brench vs URL_A URL_B [flags] compare two targets in interleaved rounds
brench report <file> [flags]  turn a saved JSON report into HTML, posters (SVG/PNG), a badge, Markdown or a static site
brench last [--open]          the newest run's report again (-o json|md|html)
brench again [RUN] [flags]    repeat a saved run (flags override) and compare with it
brench diff [A] [B]           compare two saved runs, each metric tested
brench history [list|show|rm] the run history every command shares, newest first
brench history trend [TARGET] a target's runs over time: table, sparkline, tested steps, a reading
brench ls                     the named benchmarks of ./brench.yaml (brench run NAME runs one)
brench share <file> [flags]   upload a redacted result to a share server you run, print the link
brench share-server [flags]   self-hosted share links with link previews
brench gate [flags]           fail CI on a statistically real regression
brench find URL --slo LIST    the highest rate the target sustains within an SLO
brench llm [flags]            benchmark an OpenAI-compatible streaming endpoint
brench mcp [flags]            MCP server over stdio, for coding agents
brench agent [flags]          worker for distributed runs
brench doctor [URL] [--json]  check this machine (and target) for a trustworthy benchmark
brench init [URL] [flags]     answer a few questions, get a commented brench.yaml
brench validate [FILE...]     check config files without sending load (CI, pre-commit, editors)
brench schema                 print the JSON Schema of config files (editor autocomplete)
brench quickstart [flags]     a 5-second demo on a built-in server, explained (also: brench demo)
brench completion SHELL       shell completion script for bash, zsh, fish or powershell
brench version                print version, commit, build date, Go version and platform
brench help [command|topic]   help for a command, or a topic: stages, slo, checks, data, metrics, baseline, trends, glossary
```

Running `brench` with no arguments prints a short start screen (quickstart, init, one URL); `brench help` lists every command and the help topics, and `brench help glossary` explains the words in a report. `brench help run`, `ws`, `grpc` and `llm` group their flags (Basics, Load shape, Output, Safety, ...); ws and grpc list the run flags that matter most for them and point at `brench help run` for the rest. Short topic pages cover the features that span several flags: `brench help stages`, `slo`, `checks`, `data`, `metrics`, `baseline` and `trends` (each with examples). A mistyped command, flag or help topic gets a suggestion (`brench help slos` → did you mean `brench help slo`?).

**Terminal width.** On an interactive terminal, errors, notes and hints wrap on words at the terminal's width (continuation lines indented two columns), and help pages and reports re-wrap below 80 columns: flag descriptions and report sentences wrap under their own column. Example commands and the `brench ...` lines to copy are never broken (the terminal wraps them, so copying still gives one line). A URL or path longer than a continuation line gets a line of its own, moved left to fit when that is enough, and is never split; one wider than the terminal starts at column 0 and the terminal breaks it at the edge, which still copies whole. `TERM=dumb` (Emacs shell, some IDE consoles) is laid out for 80 columns, without colours or redraws. Output to a file, a pipe or CI is never re-wrapped. `brench --version` and `brench -v` work like `brench version`. A first argument that contains `://` or starts with `-` is treated as `brench run`, and so is the name of a benchmark in `./brench.yaml` (`brench api`). A bare host such as `brench example.com` is an error (exit 2) with a hint to add the scheme; `brench trend` and `brench trends` point at `brench history trend`.

**Flag names across commands.** The same idea has one canonical name everywhere; the other spellings are aliases that keep working.

| Idea | Canonical | Also accepted | Where it differs |
|---|---|---|---|
| How long to measure | `-d, --duration D` | `brench vs -d D` means `--round D` (each side's round; a note says so) | `vs --round`; in an interleaved `gate`, `-d` is each round; a config file says `durationSeconds` |
| Concurrency | `-c, --concurrency N` | | `llm -c` takes a list (`1,4,16`) |
| Rate | `-r, --rate N` | | |
| Request count | `-n, --requests N` | | not with `vs` or `gate` |
| Skip certificate checks | `-k, --insecure` | `brench grpc -k` (and `grpc --list -k`) | |
| Run history file | `--history FILE` | `--store-path FILE` on `history`, `serve` and `mcp` (both names work on all three) | env `STORE_PATH` |
| gRPC request message | `--data JSON`, `--data-file PATH` on `grpc` | `--message JSON`, `--message-file PATH` (the name `ws` and `init` use) | on `run`, `--data FILE` is a file of test-data rows |
| HTTP method | `-m, -X, --method` on `run` | | `init -m` is the mode; `grpc --method` is the RPC |
| JSON report | `--json PATH` | `-o FILE.json`, `-o json` (stdout) | `doctor --json` and `version --json` are switches that print JSON |
| Allow local targets | `--allow-private` | env `ALLOW_PRIVATE=true` | |
| Allow this machine only | `--allow-loopback` | env `ALLOW_LOOPBACK=true` | 127.0.0.0/8, `::1`, `localhost`; other private addresses stay blocked |

## brench run

```text
brench run [URL] [flags]
brench <URL> [flags]
```

Flags and the URL can come in any order. Give either a URL or a config file with `-f`; flags override values from the file. With neither, `brench run` (and `brench gate`, `run --agents`) uses `brench.yaml` from the current folder, the file `brench init` writes (then `brench.yml`, then `brench.json`), and says so on stderr: `note: using brench.yaml from this folder (-f FILE picks another config)`.

### Basics (the request)

| Flag | Default | Meaning |
|---|---|---|
| `-m, -X, --method M` | GET | HTTP method: GET, POST, PUT, PATCH, DELETE, HEAD or OPTIONS. |
| `-H, --header "K: V"` | | Request header. Repeat for more. Beats `--header-file`. |
| `--header-file PATH` | | Headers from a file: one `Name: value` per line; blank lines and `#` comments are skipped. |
| `-b, --body S` | | Request body. `-b @file` reads it from a file, like `curl -d @file` (use `--body-file` for a body that really starts with `@`). Without a `Content-Type` header brench picks one: by the file's extension (`.csv`, `.xml`, `.txt`, `.png`, `.pdf`, ...), else `application/octet-stream` for a body that is not UTF-8 text, else `application/json` when the body parses as JSON (templates count as values), `application/x-www-form-urlencoded` for `a=b&c=d`, `text/plain` otherwise, with a note when it is not JSON. An explicit header always wins. |
| `--body-file PATH` | | Read the request body from a file. Use either this or `--body`. |
| `--content-type T` | | Sets `Content-Type`, e.g. `application/json`. Refused together with `-H "Content-Type: ..."`. |
| `-u, --basic-auth USER:PASS` | | HTTP basic auth (`Authorization: Basic ...`). `user:` is an empty password. |
| `--bearer TOKEN` | | `Authorization: Bearer TOKEN`. Pass `"$TOKEN"` from your shell so it stays out of your history. Not with `--basic-auth` or `-H Authorization`. |
| `-f, --config PATH` | `./brench.yaml` | YAML or JSON config file. See [Config files](https://samanx10.github.io/brench/docs/config.md). `-f -` reads the config from stdin: JSON when it starts with `{`, YAML otherwise; relative paths in it start at the current folder. |
| `-e, --env NAME` | | Use environment `NAME` of the config file: its keys override the top level. See [Environments](https://samanx10.github.io/brench/docs/config.md#environments). |
| `--env-file FILE` | | Values for the config's `${env:NAME}` placeholders, as `NAME=value` lines (dotenv syntax). A variable set in your environment wins. brench never reads a `.env` file by itself and never prints these values. |
| `--dry-run` | | Print the resolved plan and exit 0 without sending a request: the config file and environment used, `baseUrl` and `vars`, the load model with every default filled in, each request or step (method, URL, headers with secrets shown as `[redacted]` or `${env:NAME}`, a body preview, extracts), data sources with row counts, checks, SLO, assertions, outputs and whether private targets are allowed. `-o json` prints the same as JSON, with the full resolved config under `resolved`. The config is checked exactly as for a run (a bad field or a blocked target still exits 2). |
| `--once`, `--debug` | | Send **one** request (or one pass through the scenario's steps, in order, weighted or not) and show everything: the request line, headers (secrets as `[redacted]` or `${env:NAME}`) and body, the response status, headers and body, the timings (DNS, connect, TLS, time to first byte, total), each extracted value (and the rules that found nothing) and every check. Nothing is recorded. Exit 1 when a check fails or a request gets no response. Uses the run's client, TLS and safety rules, test data and templates. `-o json` prints it as JSON. HTTP only. Same as [`brench probe`](#brench-probe). |
| `--body-limit N` | 2048 | With `--once`: the bytes of each body to show (`0` = all). |
| `--name S` | | Label for the run in reports and history. |
| `--print-curl` | off | Print the request as a curl command and exit; nothing is sent. See [request items](#request-items-httpie-style). |
| `--show-secrets` | off | With `--print-curl`: print secret header values instead of `$TOKEN`-style shell variables. |

`Host`, `Content-Length` and `Connection` headers are dropped, because Go's HTTP client sets them. Authorization values never reach a report (see [Writing to stdout](#writing-to-stdout)).

The URL, header values and body can use templates: `{{.RandInt}}` (a random number per request), `{{randInt 1 100}}`, `{{randString 12}}`, `{{uuid}}`, `{{randItem "a" "b"}}`, `{{fake "email"}}` (made-up test data: names, emails, addresses ...), `{{upper .Vars.name}}` and values that earlier steps extract (`{{.Vars.token}}`). See [Config files](https://samanx10.github.io/brench/docs/config.md).

### Request items (httpie style)

```text
brench run [METHOD] URL [items...] [flags]
brench POST :8080/users name=ada age:=36 'tags:=["a","b"]' q==term X-Api-Key:abc
```

Words after the URL can describe the request the way [httpie](https://httpie.io/docs/cli/request-items) and [xh](https://github.com/ducaale/xh) do, so a JSON body needs no shell-quoted JSON:

| Item | Meaning | Example |
|---|---|---|
| `Header:value` | A header (like `-H "Header: value"`). | `X-Api-Key:abc` |
| `field=value` | A string field of a JSON object body. | `name=ada` gives `{"name":"ada"}` |
| `field:=json` | A raw JSON field: number, boolean, null, array or object. | `age:=36`, `'tags:=["a"]'` |
| `field=@file`, `field:=@file` | A string field (trailing newline dropped) or a JSON field read from a file. | `bio=@bio.txt` |
| `param==value` | A query parameter, URL-encoded and added to the URL's query. | `q==blue shoes` |
| `field@file`, `field@file;type=MIME` | A file upload: the body becomes `multipart/form-data` (see below). | `avatar@me.png` |
| `a[b]=x`, `a[]=x`, `a[0]=x`, `[]=x` | Nested JSON, as in httpie: an object key, an item added to a list, a list index, a top-level list. | `user[name]=ada tags[]=go` gives `{"user":{"name":"ada"},"tags":["go"]}` |

- **Fields make a JSON body**, keys in the order given: `Content-Type: application/json` and `Accept: application/json, */*;q=0.5` unless you set them (an item, `-H` or `--content-type`), and `POST` unless a method is given. Fields with `-b`/`--body-file` are refused, and so is a field given twice. Names nest as in [httpie's nested JSON](https://httpie.io/docs/cli/nested-json): `user[name]=ada user[langs][]=go user[langs][]=c pts[1]:=2` gives `{"user":{"name":"ada","langs":["go","c"]},"pts":[null,2]}`; a name used both as a value and an object (`u=1 u[n]=2`) is refused, and `\[` writes a literal bracket (`'a\[b]=1'` is the field `a[b]`).
- **Uploads make a multipart form.** One `field@file` item turns the body into `multipart/form-data` (a boundary derived from the content, `POST` unless a method is given): each upload is a file part named after the file, its type from the extension or `;type=`, and every `field=value` / `field=@file` item becomes a text field (names as written, not nested). `field:=json` items and a `Content-Type` header of your own are refused with uploads. The file is read once, when the run starts, and sent byte for byte (a `{{` in it is not a template); the body still has to fit `MAX_BODY_BYTES`.
- **METHOD** is an optional first word (`GET`, `POST`, `PUT`, `PATCH`, `DELETE`, `HEAD`, `OPTIONS`, in upper or lower case) followed by the URL. `-X` with a different method word is refused; `-X PUT url name=x` beats the implied `POST`.
- **`:8080/path`** is `http://localhost:8080/path` and `:/path` is `http://localhost/path` (loopback still needs `--allow-private`).
- **Precedence and safety.** Flags still go anywhere. Words after the URL are request items only when *every* one of them parses as one; otherwise the old error stands (`expected one URL, got 2 arguments`), so a second URL is never read as a header (`http://b`, `api.example.com:443` and other words with `//` or dots before the colon are not items). The separator that comes first wins, and at the same place the longer one (`==` before `=`, `:=` before `:`); a backslash escapes a separator character (`a\:b=1` is the field `a:b`).
- The bare form works too: `brench :8080/health` and `brench POST https://api.example.com/items name=x` (an upper-case method followed by a URL) run without the word `run`.

`--print-curl` prints the curl command for the request brench would send (after the config file, flags and items are applied) and sends nothing; a scenario prints one command per step. Secret headers (`Authorization`, cookies, API keys, tokens) print as shell variables named the way [imports](https://samanx10.github.io/brench/docs/import.md#secrets-and-placeholders) name them, `-H "Authorization: Bearer $TOKEN"`, so the command can be pasted with the variable set; `--show-secrets` prints the values. Templates such as `{{uuid}}` print as written, with a note. A body read from a file (`-b @file`, `--body-file`) prints as `--data-binary @file`, and an upload (`field@file`) as curl form parts that read the files: `-F 'logo=@logo.png;type=image/png' --form-string owner=ada` (curl picks its own boundary), so binary bytes go out exactly as brench sends them.

```bash
brench run POST :8080/users name=ada age:=36 --print-curl
# curl http://localhost:8080/users -H 'Accept: application/json, */*;q=0.5' -H 'Content-Type: application/json' --data-raw '{"name":"ada","age":36}'
```

### Load shape

| Flag | Default | Meaning |
|---|---|---|
| `-c, --concurrency N` | 10 | Closed loop: number of connections. Fixed rate: the default in-flight limit. |
| `-d, --duration D` | 10s | How long to measure. `10s`, `2m`, `1m30s` or plain seconds. Fractions round up to whole seconds, with a note. |
| `-n, --requests N` | | Stop after N measured requests (closed loop, like `hey -n`/`oha -n`). Without `-d` the duration becomes a cap of `MAX_DURATION_SECONDS` (3600 s); with `-d` whichever comes first ends the run, and brench notes when the duration did. The run counts as completed and its measured window ends with the last of the N requests, so throughput is N over that time. With `--rate` (and `--ramp`, `--warmup`) the schedule sends exactly N measured requests and the measured window ends when request N+1 would have been due, so any N works: `-n 250 --rate 100` runs 2.5 s, its windows are 100/100/50 and the last half second's throughput is still 100/s. Without `-d` the duration becomes what the schedule needs; a smaller `-d` is refused (`needs 2.5s, but -d is 2s`). A request of the N that could not be sent in time is dropped as usual, so latency still counts from each intended send time. With `--stages` (rates) the schedule ends after N requests and the duration stays the stages' sum: `--stages 1s:40,1s:40 -n 30` sends 20 then 10 and ends at 1.25 s; an N above what the stages schedule is refused with the total (`the stages schedule only 60 requests in all`). With worker stages the run ends after N requests or when the stages end, whichever comes first. With `--agents` a fixed-rate `-n` runs like stages (every agent an interleaved share of the same N slots, so the merged windows are the single-machine ones) and a closed-loop `-n` is split like workers (at least 1 per agent). Not with `vs`, `gate` or `ws --mode subscribe`. |
| `-r, --rate N` | 0 (off) | Requests per second on a fixed schedule. Selects the constant-rate executor. |
| `--max-rate N` | | Closed loop capped at N requests per second in total (the same as `--executor closed --rate N`). This is a throttle, not a schedule: when the server slows down brench sends less, so queueing is not measured. Use `--rate` for that. With worker stages (`--stages 30s:10w,1m:50w --max-rate 500`) it caps the workers running at the time, together; with rate stages it is refused (they already set the rate). In a config file the same cap is `requestsPerSecond` next to worker stages. Not with `--rate`. |
| `--stages LIST` | | Arrival rate over time, as `DURATION:RATE` pairs: `30s:100,1m:100,30s:0` ramps from 0 to 100 req/s over 30 s, holds 100 for a minute and ramps down to 0 over 30 s (each stage moves linearly from the previous rate, like k6 stages). Sets the duration (the sum) and `--rate` (the peak) and selects constant-rate, so latency counts from each intended send time. The report's `targetRps` is the average the schedule asked for over the measured window. In a config file: `stages: [{durationSeconds: 30, rate: 100}, ...]`. **Worker stages** shape a closed loop's concurrency instead: `--stages 30s:10w,1m:50w,30s:0w` ramps from 0 to 10 workers over 30 s, then to 50 over a minute, then down to 0 (`DURATION:WORKERSw`; the rate stays the default unit and one run uses one unit, `1s:10,1s:4w` is refused). Worker g runs while the staged count is above g, so on a ramp from 0 to 10 over 10 s worker g starts at g seconds and on the way down stops at 10-g seconds; a stopping worker finishes its request in flight and sends no other. Sets `-d` (the sum), `-c` (the peak) and the closed executor; each window's `workers` field (and the CSV/JSON windows) shows the average number of workers scheduled in that second. Config: `stages: [{durationSeconds: 30, workers: 10}, ...]` with `executor: closed`. With `--agents` each agent runs an interleaved share (see [Distributed runs](https://samanx10.github.io/brench/docs/distributed.md)). `-n` ends a rate schedule after N requests (or a worker-staged run at N); `--max-rate` caps worker stages (refused with rate stages). Not with `--rate`, `--ramp`, `--warmup`, `vs` or `gate`. |
| `--executor E` | auto | `closed` or `constant-rate`. Auto means constant-rate when a rate is set, otherwise closed. `--executor closed --rate N` throttles the connections instead. |
| `--max-in-flight N` | see note | Constant rate: most requests open at once. More arrivals are counted as dropped. |
| `--max-dials-per-sec N` | 500 on Windows, no limit elsewhere | New connections per second after a burst of 50; `0` = no limit. Keeps a slow target's accept queue from overflowing ("connection refused") while the pool grows. Also applies to `vs`, `gate` and `run --agents` (split across agents like the rate); in a config file or the API it is `maxDialsPerSec` (`-1` = no limit). See [FAQ](https://samanx10.github.io/brench/docs/faq.md). |
| `--warmup D` | 0 | Send load for D first and leave it out of every number. |
| `--ramp D` | 0 | Closed: start connections gradually over D. Constant rate: ramp the rate up from 0 over D. Must not be longer than the duration. |
| `--timeout D` | 10s | Per-request timeout, 1 to 60 seconds. |
| `--arrival A` | uniform | How a fixed-rate run spaces its arrivals: `uniform` (evenly), `poisson` (random, exponential gaps at the same average rate) or `burst:N` (N at once every N/rate seconds; `burst` is `burst:10`). Follows ramps and stages; latency still counts from each intended send time. A Poisson run's seed comes from `--seed` (else random) and is recorded as `test.config.arrivalSeed`. Needs `--rate` or rate stages. Config: `arrival`, `arrivalSeed`. See [Traces, Server-Timing and arrivals](https://samanx10.github.io/brench/docs/tracing.md#arrival-patterns---arrival). |
| `--trace` | off | Send a W3C `traceparent` header (random trace and span ids, sampled) with every HTTP request and gRPC call, and keep the trace ids of the 10 slowest and up to 10 failed requests (`exemplars` in the JSON, a Traces section in every report). Not with `brench ws`. Config: `trace: true`. See [tracing](https://samanx10.github.io/brench/docs/tracing.md). |
| `--trace-url T` | | Link template for those trace ids, `{trace_id}` replaced by the id: `--trace-url 'https://jaeger.example.com/trace/{trace_id}'`. Implies `--trace`. Clickable (OSC 8) in terminals that support it, links in the HTML report and web UI. Config: `traceUrl`. |
| `--seed N` | random | Seed each worker's random numbers: weighted step picks, `{{.RandInt}}`, `{{randInt lo hi}}`, `{{randString N}}`, `{{uuid}}`, `{{randItem ...}}`, `{{fake ...}}`, `{{randHex N}}`, `{{randAlpha N}}` and `{{randFloat lo hi}}`. Worker i draws the same sequence every run (from the seed and its index) and different workers draw independent sequences; which worker sends which request still depends on timing, so a one-worker run (`-c 1 -n N`) repeats request for request. The seed is recorded in the report (`environment.seed`) and printed in the footer (`seed 42 (--seed 42 repeats the random picks)`). Without `--seed` every run is random and nothing is recorded. With `--agents`, agent i is seeded with N+i (see [Distributed runs](https://samanx10.github.io/brench/docs/distributed.md)). |

`--max-in-flight` default: with `--rate` and neither `-c` nor `--max-in-flight`, brench allows 1,000 requests in flight (or `MAX_WORKERS` if that is lower). With `-c N` it allows N. `--executor constant-rate` without a rate is a usage error.

### Test data and checks

| Flag | Default | Meaning |
|---|---|---|
| `--data FILE` | | Rows for `{{.Data.COLUMN}}`: a CSV with a header row, a `.tsv`, a JSON array of objects, or a text file (one row per line, `{{.Data.line}}`). Replaces the config file's `data.file` and keeps its other settings. Values never reach a report. See [Test data](https://samanx10.github.io/brench/docs/config.md#test-data). |
| `--data-mode M` | sequential | `sequential` (rows in order, shared by every worker, wrapping), `random` (repeatable with `--seed`), `unique` (each row once in the whole run, then the run ends) or `per-worker` (worker i uses row i). |
| `--check K=V` | | A response check on every request, repeatable: `status=2xx` (or `200`, `200,201`, `200-299`), `contains=TEXT`, `not-contains=TEXT`, `matches=REGEX`, `not-matches=REGEX`, `header=NAME` or `header=NAME~TEXT`, `json=PATH` or `json=PATH=VALUE`, `max-ms=500`. Counted per check in every report; a failed check is not a failed request. Gate with `--slo 'checks>99%'`. See [Checks](https://samanx10.github.io/brench/docs/config.md#checks). |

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

`--resolve` and `--connect-to` keep the private-address guard: the address actually dialled must be public unless `--allow-private` is set. They and `--connect-timeout` also apply to `ws` and `grpc`; the other connection flags are HTTP only. `--http2`, `--proxy`, `--max-conns` and `--disable-keepalive` send every request through Go's net/http client instead of brench's direct HTTP/1.1 path (see `BRENCH_HTTP_CLIENT` below). With `run --agents` the TLS and connection flags travel to every agent in the config's `tls`, `http` and `connection` sections (see [Config files](https://samanx10.github.io/brench/docs/config.md#tls-and-connections)), flags winning over the file: `--cacert` and `tls.caFile` are read here and sent inline, a proxy URL is sent to the agents (each applies the proxy guard under its own `--allow-private`; agents from before Sprint 13, without the `proxy1` capability, are refused), and a client key (`--cert`/`--key`) or `--proxy env` is refused, from a flag or the file alike. `connection.maxConns` (`--max-conns`) is per agent.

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

Operators are `<`, `<=`, `>` and `>=`; checks are separated by commas, spaces are ignored. Aliases: `median` (p50), `p99.9` (p999), `mean` (avg), `errors` (error-rate), `throughput` (rps). `--slo` is repeatable and beats `slo:` in a config file. A run that measured no requests fails every rate and latency check ("not measured"). The terminal report gets an SLO section, `--quiet` says `SLO met` or `SLO MISSED (...)`, Markdown gets a table and JUnit a failure. The JSON report gets `slo` (see [report schema](https://samanx10.github.io/brench/docs/reference/report-schema.md)). Not with `vs` or `gate`; `brench gate` judges regressions instead.

**Per-step and per-status checks.** Filters in braces right after the metric narrow a check:

```bash
brench -f flow.yaml --slo 'p99{step=login}<500ms,p95{step="GET /items"}<100ms'
brench https://api.example.com/ --rate 200 --slo 'error-rate{status=5xx}<0.1%,requests{status=429}<10'
brench -f flow.yaml --slo 'failed{step=login,status=401}<1'
```

| Filter | Metrics | Value |
|---|---|---|
| `step=NAME` | latency, `error-rate`, `success-rate`, `rps`, `requests`, `failed` | That scenario step's own numbers (its row in the Steps table; `rps` is its requests over the measured window). The name is the step's `name:` or `METHOD path`, matched exactly or, when unambiguous, ignoring case. Quote a name with spaces, commas or braces: `step="GET /items"`. A name that is not a step of the scenario is refused before the run. |
| `status=CODE` | `error-rate`, `requests`, `failed` | Requests that got the code (`503`) or class (`5xx`): `error-rate{status=5xx}` is their share of all requests (of the step's, with `step=`), `requests`/`failed` their count. Latency has no status filter: brench keeps no histogram per status code and percentiles cannot be rebuilt from others. |

The canonical form keeps the filters (`p99{step=login}<500ms`) in `slo.spec`, and each check in the JSON carries `step` and `status`; every report (terminal, Markdown, HTML, JUnit, CI annotations) prints the check with its filter. The old syntax is unchanged.

**Stop early (`--abort-on-fail`).** A 10-minute soak that is all 503s after 20 seconds should not run 10 minutes. With `--abort-on-fail` brench judges the SLO once a second over the requests measured so far, starting `--abort-after` (default `10s`) into the measured window, and stops as soon as a check has *clearly* failed:

| Check | Judged early when |
|---|---|
| `pX` (p50 ... p99.9) | it is over and its scope has at least max(100, 10/(1-X)) requests: 100 for p50/p90, 200 for p95, 1,000 for p99, 10,000 for p99.9, so a percentile is never judged on its slowest few requests |
| `avg`, `error-rate`, `success-rate`, `checks` | it is over with at least 100 requests in its scope |
| `requests`, `failed`, `dropped` with `<`/`<=`, `max` with `<`/`<=`, `min` with `>`/`>=` | at once: these only move one way, so the miss is final |
| `rps`, `requests>N`, `min<N`, ... | never early: a run in progress cannot show them missed for good |

The run then ends like a Ctrl-C (in-flight requests finish) and every report covers the part that ran: the terminal says `Result  stopped early by --abort-on-fail` and `Stopped early at 0:12 by --abort-on-fail: error-rate<1% missed (100% after 3,600 requests)`, `--quiet` says `aborted at 12s`, Markdown has a caution note, the HTML report a banner, GitHub Actions an error annotation and the output `slo_aborted=true`, and the JSON `aborted` (see [report schema](https://samanx10.github.io/brench/docs/reference/report-schema.md)). The exit code is 1, like any missed SLO. `--abort-after D` alone implies `--abort-on-fail`; `--abort-after 0` judges from the first second. In a config file: `abortOnFail: true`, `abortAfterSeconds: 30`. It works for `run`, `ws`, `grpc`, `curl` and serve runs (the engine judges); with `--agents` the controller judges the merged live numbers of every agent and stops them all (checks with `step=` are judged at the end only there, the live view has no per-step numbers). Not with `vs` or `gate`.

### Baseline (`--baseline`)

Compare this run with a saved result and fail on a regression ([CI guide](https://samanx10.github.io/brench/docs/ci.md#baseline-regression-brench-run---baseline)):

```bash
brench run -f bench.yaml --baseline base.json --fail-on-regression p99:10%,rps:-5% --save-baseline base.json
```

| Flag | Meaning |
|---|---|
| `--baseline FILE` | A result from `--save-baseline`, `--json` or `brench gate --save-baseline`. Prints a line per metric (p50, p95, p99, rps, error rate) such as `p99 +12% vs baseline (significant)`, and adds `baseline` to the JSON report. A missing FILE is a note. |
| `--save-baseline FILE` | Save this run as the next baseline (after comparing; can be the same file). |
| `--fail-on-regression LIMITS` | Exit 1 when a metric got worse by more than its limit: `10%` (p50, p95, p99, rps) or `p99:10%,rps:-5%,error-rate:1` (error rate in percentage points). Needs `--baseline`. |

Significance is tested over per-second windows (5 or more a side, Mann–Whitney, Holm-adjusted): medium confidence, since the two runs were measured at different times. Shorter runs get the change only, labelled low confidence. Not with `vs` or `gate`.

`--history FILE` adds the run to a history file (the `brench serve` format, redacted, under its lock; created when missing) after reading it, so a run that continues a worsening streak gets a `trend` finding in the terminal report, Markdown, HTML and CI output; `brench history trend --history FILE` shows the trend ([Trends](https://samanx10.github.io/brench/docs/trends.md), [CI recipe](https://samanx10.github.io/brench/docs/ci.md#trends-across-ci-runs)). Not with `vs` or `gate`.

### CI output

Inside GitHub Actions (`GITHUB_ACTIONS=true`) run, vs and gate append their Markdown summary to `$GITHUB_STEP_SUMMARY`, write `p50_ms`, `p99_ms`, `rps`, `error_rate`, `slo_pass` and more to `$GITHUB_OUTPUT`, and print `::error` annotations for missed SLO checks and regressions ([CI guide](https://samanx10.github.io/brench/docs/ci.md#automatic-ci-output)). `--github-summary FILE` writes the summary to FILE anywhere; `--no-ci-output` or `BRENCH_CI_OUTPUT=off` turns it all off.

### Output

| Flag | Default | Meaning |
|---|---|---|
| `-o, --output F` | text | `json`, `md`, `junit`, `html`, `csv` (per-second windows) or `csv:steps` (per-step table of a scenario run) prints that format to stdout (the terminal report moves to stderr); `text` is the default report and `quiet` is `-q`. A file name ending in `.json`, `.md`, `.xml`, `.html` or `.csv` writes that format to the file; `FILE.steps.csv` writes the per-step table (a run without steps is refused before it starts). Repeat `-o` for more outputs: `-o r.json -o r.html` writes both (at most one to stdout). |
| `--json PATH` | | Write the full report (schema v2) as JSON. |
| `--junit PATH` | | Write JUnit XML: one test case, failed when an assertion or SLO check fails. |
| `--md PATH` | | Write a Markdown summary for a PR comment or a CI job summary. |
| `--html PATH` | | Write the self-contained HTML report (the same as `brench report --html`). |
| `--csv PATH` | | Write the per-second windows as CSV: `t_s,requests,throughput_per_s,ok,failed,p50_ms,p95_ms,p99_ms,max_ms,in_flight,dropped`, plus `workers` for a run with worker stages (columns in [reading results](https://samanx10.github.io/brench/docs/reading-results.md)). |
| `--share-dir DIR` | | Write the HTML report, posters, badge and JSON into DIR. See [Share](https://samanx10.github.io/brench/docs/share.md). |
| `-q, --quiet` | | Print one summary line instead of the full report. |
| `--no-color` | | No ANSI colours. Also off with `NO_COLOR`, `TERM=dumb`, or when output is not a terminal. |
| `--live` | on at a terminal | Draw the live dashboard on stderr (see below). |
| `--no-live` | | Use the one-line progress instead of the dashboard. |
| `--no-keys` | | Do not read keys during the run (see [Live controls](#live-controls-keys)); also `BRENCH_NO_KEYS=1`. |

### Metrics export

Watch the run in Prometheus, Grafana, an OpenTelemetry collector or InfluxDB. Details, metric names and a ready dashboard: [Metrics export](https://samanx10.github.io/brench/docs/metrics.md).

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
| `--no-preflight` | off | Skip the connect check and the early stop. Before the load starts, brench opens one TCP connection to each target host and port (no request is sent, skipped with a proxy, `--resolve` or `--connect-to`): a refused port, a host name that does not resolve or a connect timeout exits 3 at once with the reason. During the run, when the first 3 s of measuring are all connection errors (refused, reset, DNS, TLS, plain HTTP answering an `https://` URL), brench stops, prints the report of the part that ran and exits 3. `vs` and `gate` run the same connect check on both targets (on the one target with a saved baseline) before the first round and exit 3 the same way; they have no early stop. |
| `--agents LIST` | | Run the load from brench agents: `ssh://user@host` (preferred) or `host:port`, comma-separated. See [Distributed load](https://samanx10.github.io/brench/docs/distributed.md). |
| `--agent-token T` | `BRENCH_AGENT_TOKEN` | Shared token for `host:port` agents, sent only inside TLS. |
| `--agent-fingerprint FP` | | Pin TCP agents' TLS certificates: `sha256:...` as printed by `brench agent`, comma-separated. `host:port#sha256:...` in `--agents` pins one agent. |
| `--agent-insecure` | | Plaintext TCP to agents started with `--insecure`. Warns; only for loopback or an ssh tunnel. |
| `--agent-cmd CMD` | `brench agent --stdio` | Remote command for `ssh://` agents, if `brench` is not on the remote `PATH`. |

Older and alternative flag names still work as hidden aliases: `--workers` (`-c`), `--rps` (`-r`), `--url`, `--ramp-up` (`--ramp`), `--markdown` (`--md`), `--ca-cert` (`--cacert`), `--user` (`--basic-auth`), `--http1.1` (`--http1`) and `--no-keepalive` (`--disable-keepalive`). `--agents` also works with the `brench <URL>` shortcut.

### Dev loop

Full guide: [Dev loop](https://samanx10.github.io/brench/docs/dev-loop.md).

| Flag | Default | Meaning |
|---|---|---|
| `--watch [PATHS]` | | Run again each time a watched file changes: the config, data, body and header files, plus the files or folders after it (`--watch src/`) or in `--watch=a,b`. One line per run and the change against the previous run; Ctrl-C stops. Not with `--agents`. |
| `--exec CMD` | | Start your server, wait until it is ready, run, then stop it and every process it started. CMD runs without a shell unless it uses shell syntax. A literal loopback target is then allowed without `--allow-private`. |
| `--wait-for T` | the target's host:port | Ready check for `--exec`: `host:port` (a TCP connect) or a URL (2xx or 3xx). |
| `--exec-timeout D` | 60s | How long `--exec` waits for the server. |
| `--exec-log FILE` | `brench-exec/server-PID.log` in the temp folder (PID: brench's process id) | Where the server's output goes. |
| `--no-save` | | Leave this run out of the [run history](https://samanx10.github.io/brench/docs/dev-loop.md#the-run-history) (also `BRENCH_NO_SAVE=1`). |

`brench run NAME` runs the benchmark NAME of the project file (`./brench.yaml`, `.yml`, `.json` or `-f FILE`); see [named benchmarks](https://samanx10.github.io/brench/docs/dev-loop.md#named-benchmarks-brench-run-name) and `brench ls`.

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
- **latency**: p50, p99 and p99.9 so far. For `--rate` runs, *corrected* is measured from each scheduled send time (what users wait) and *service* from the actual send (what a closed-loop tool reports). The yellow line explains a gap. For closed-loop runs there is one row and a reminder that queueing is hidden. The sample above was captured on Windows before brench timed latency with `QueryPerformanceCounter`, so its service times below about 0.4 ms read as 0 ms; current builds measure them (see [timing.md](https://samanx10.github.io/brench/docs/reference/timing.md)).
- **p99 /s** and **req /s**: one bar per closed 1 s window (by scheduled send time), newest on the right. A window is shown once nothing can still land in it, so during a backlog they lag a little.
- **spread**: the latency distribution so far on a log scale from the fastest to the slowest request; in colour, the body (up to p50), p50 to p99 and the tail beyond p99 are tinted differently.
- **checks** (runs with `--check` or test data only): the share of check evaluations passed so far (never rounded up to 100% with a failure), how many failed, which checks are failing, and how many rows of each data source were used or that it ran out. In a distributed run the agents stream these live (older agents' counts arrive at the end, marked *some agents report at the end*).
- **errors**: counts by class (timeout, connection refused, `HTTP 503`, `cut off at end of run`, ...).

The dashboard is on by default only when nothing machine-readable goes to stdout (`--json -` and friends turn it off), `--quiet` is off and `NO_COLOR` is unset. `--live` turns it on whenever stderr is a terminal, even when stdout is piped (with `NO_COLOR` it is drawn without colours). `--no-live` always turns it off. When stderr is not a terminal or `TERM=dumb`, brench never draws it: on a terminal it redraws one progress line four times a second, otherwise it prints one plain line every 5 seconds. A captured frame is in [docs/samples/terminal-live.txt](https://samanx10.github.io/brench/docs/reference/samples/terminal-live.txt) (`terminal-live.ansi` has the colours: `cat` it in a terminal).

### Live controls (keys)

While the dashboard is on and stdin is a terminal, `brench run` reads keys and changes the load without a restart:

| Key | Does |
|---|---|
| `+` or `↑` | 10% more load (at least 1): the rate for `--rate` runs, the number of sending workers (up to `-c`) for closed-loop runs |
| `-` or `↓` | 10% less load (at least 1/s, or 1 worker) |
| space (or `p`) | pause, then resume at the load it had |
| `q` | stop now and print the report (like Ctrl-C; exit code 130) |
| `?` | show the keys |

The bottom of the dashboard shows the keys and the load now (`keys  +/- rate 1,100/s · space pause · q stop · ? help`), then for a few seconds what the last key did. Keys work once the measured window starts (not during `--warmup`). They are off with `--no-keys` or `BRENCH_NO_KEYS=1`, whenever the dashboard is off (`--no-live`, `--quiet`, output to stdout, no terminal), when stdin is not a terminal (piped or redirected), and for runs whose load is fixed in advance: `--stages`, `-n`, `--mode subscribe`, `--stream-rate` and distributed runs (`--agents`). Ctrl-C works as always: brench only turns off line editing and echo on stdin, never the interrupt key, and puts the terminal back before the report.

Honest numbers with a changing load:

- Every change is recorded with its time and the new load (`controls` in the JSON).
- The whole-run numbers still cover every request, but they mix loads, so the report adds a **Load changes** table (terminal, Markdown, HTML and `segments` in the JSON): one row per load, with its own requests, req/s, error rate and p50/p95/p99. Each row's percentiles come from the merged per-second histograms of its own windows, never from averaging. The one-second window a change happened in mixes two loads and belongs to no row (it still counts in the totals); a load that lasted less than that shows as not measured.
- A rate raised beyond what `--max-in-flight` senders can carry queues and drops arrivals like any `--rate` run: they are counted from their scheduled time and reported as dropped, per row too. The target rate in the report is the average the live schedule asked for.
- Pausing does not stretch the run: the measured window keeps its length, and the paused seconds show as a `paused` row with no requests. A rate (or workers) set while paused is recorded at the time it was set and takes effect at the resume; the paused row does not split.

The same controls are in the web UI's API: `POST /api/tests/{id}/control` (see [Web UI](https://samanx10.github.io/brench/docs/web-ui.md#http-api)).

`brench vs` shows the same kind of view: overall progress, the side-round running now with its live req/s and p99, and the running medians of p50, p99 and req/s for each side over the rounds finished so far with the B/A ratio, plus each round's p99 on a shared scale. The verdict (Mann–Whitney U and a bootstrap CI) is computed only at the end. `brench llm` shows one row per concurrency level with its progress, requests, errors, TTFT p50/p99 and output tokens per second (marked ≈ while the level runs; the final report recomputes it exactly).

### Ctrl-C

Press Ctrl-C once to stop early. brench waits for the requests already in flight, then prints and writes the partial report, and exits with 130. Press it twice to quit immediately.

## brench probe

```bash
brench probe https://api.example.com/health
brench probe https://api.example.com/orders -X POST -b @order.json --bearer "$TOKEN"
brench probe -e staging                       # one pass through brench.yaml's scenario
brench curl --once -- curl https://api.example.com/me -H "Authorization: Bearer $TOKEN"
```

Answers "is my config right?" before any load: `brench probe` is `brench run --once`. It sends one request, or one pass through a scenario's steps, and prints it curl `-v` style:

```text
== step 1 of 2: login
> POST https://api.example.com/login
> Content-Type: application/json
>
> {"user":"ann"}
< HTTP/1.1 200 OK
< Content-Type: application/json
<
< {"data":{"token":"eyJhbGciOi..."}}
  timing   dns 1.21 ms  connect 9.8 ms  tls 24.3 ms  ttfb 61.0 ms  total 61.4 ms  (new connection, TLS 1.3)
  extract  token = eyJhbGciOi...
  check    pass  status is 2xx
```

It takes every `run` flag that shapes the request (`-X`, `-H`, `-b`, `--bearer`, `--data`, `--check`, `-k`, `--cacert`, `--resolve`, `--allow-private`, ...) and `-f`, `-e` and `--env-file`; with no URL and no `-f` it uses `brench.yaml` in this folder. Load flags (`-c`, `-d`, `--rate`, `--stages`, ...) and report outputs are refused. A 401 or 403 gets a hint about the credentials. Exit 0 when every request got a response and every check passed, 1 otherwise, 2 for a usage or config error.

## brench curl

```text
brench curl [run flags] -- curl <curl args...>
brench curl <curl args...>
brench curl [run flags] -- '<pasted command>' | -
```

Benchmarks the request a curl command describes. Run flags go before `--` (or before the word `curl`); everything after it is curl's, with or without the leading `curl`. One argument with spaces is read as a pasted command (POSIX shell or Windows `cmd` quoting, as browsers' "Copy as cURL" writes it); `-` reads the command from stdin. A pasted command that starts with `curl` may also come first, with run flags after it: `brench curl 'curl https://api.example.com/ -H "Accept: application/json"' -n 50 -q`. Every [run flag](#brench-run) works, including `--json`, `--share-dir` and `--agents`; a URL or `-f` among them is an error, because the request comes from curl.

| Flag | Meaning |
|---|---|
| `--print-config` | Print the config as YAML instead of running. Secrets become `${env:NAME}` placeholders. |
| `--show-secrets` | Keep Authorization, Cookie, API-key and token values in the printed config. |

Read from curl: the URL, `-X`, `-H`, `-d`/`--data`, `--data-raw`, `--data-binary`, `--data-urlencode` (and `@file`), `--json`, `-u`, `-A`, `-b name=value`, `-e`, `-G`, `-I`, `-m`, `--oauth2-bearer`, `-F`/`--form` and `--form-string` (a multipart body with a generated boundary), `--variable` with `--expand-<option>` (curl 8.3+ `{{name}}` syntax and functions), `-K`/`--config FILE` (curl config syntax). URL globs (`[1-10]`, `[a-z]`, `{a,b}`) become one weighted step per URL, at most 20; `-g` turns globbing off. Output and transport options are ignored with a note; `-T` and `--next` are refused. Guide: [Import](https://samanx10.github.io/brench/docs/import.md#brench-curl).

## brench import

```text
brench import har <file.har> [flags]
brench import openapi <spec.yaml|spec.json|https://.../openapi.yaml> [flags]
brench import http <requests.http> [--env NAME] [flags]
brench import postman <collection.json> [-e environment.json] [flags]
brench import bruno <collection-folder> [--env NAME] [flags]
brench import mcp <URL> [flags]
```

Writes a brench config (YAML) to stdout or `-o PATH`; notes and skipped entries go to stderr. Generated configs set `workers: 10` and `durationSeconds: 30`; flags on `brench run -f` override them. Guide: [Import](https://samanx10.github.io/brench/docs/import.md).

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
| `--keep-redirects` | off | Keep a recorded `3xx` and the request that followed it as two steps. By default they are folded into one (`GET /a -> /b`), since brench follows redirects itself. See [redirects](https://samanx10.github.io/brench/docs/import.md#redirects). |
| `--keep-preflight` | off | Keep CORS preflights (`OPTIONS` the browser sent on its own). |
| `--keep-failed` | off | Keep requests that got no response (status `0`: blocked by an extension, cancelled or failed in the browser). |
| `--keep-cached` | off | Keep requests the browser answered from its cache or a service worker; the server never saw them. |
| `--no-checks` | off | No status checks. By default each step checks that it gets the status the recording got (see [status checks](https://samanx10.github.io/brench/docs/import.md#status-checks-and-the-summary)). |
| `--no-correlate` | off | Replay recorded values as they are: no automatic `extract` chaining of tokens, ids and CSRF values, and no cookie jar. See [correlation](https://samanx10.github.io/brench/docs/import.md#correlation-tokens-ids-and-cookies). |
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

`http`, `postman`, `bruno` (one request: a plain config; several: a sequence scenario in file order; see [the guide](https://samanx10.github.io/brench/docs/import.md#brench-import-http)):

| Flag | Default | Meaning |
|---|---|---|
| `--weighted` | off | A weighted mix (weight 1 each) instead of a sequence. |
| `--show-secrets` | off | Keep secret-looking values written in the file. Private environment values (`http-client.private.env.json`, Postman `secret`, Bruno `vars:secret`) are placeholders always. |
| `--env NAME` | | `http`: environment from `http-client.env.json` (+ `.private.env.json`) or REST Client's `.vscode/settings.json`; `bruno`: `environments/NAME.bru`. |
| `--env-file FILE`, `--private-env-file FILE` | next to the file | `http`: other environment files. |
| `-e, --environment FILE` | | `postman`: an exported environment. |
| `--folder NAME` | all | `postman`, `bruno`: import one folder. |
`mcp` (an MCP server on the Streamable HTTP transport; weighted scenario: `initialize` and `notifications/initialized` once per virtual user, then one `tools/call NAME` step per tool, with status, JSON-RPC result and `isError` checks). `--name` defaults to the server's name; `--max-steps` counts the 2 set-up steps (3 to 20). Guide: [MCP servers](https://samanx10.github.io/brench/docs/import.md#brench-import-mcp).

| Flag | Default | Meaning |
|---|---|---|
| `--args FILE` | | Arguments per tool, JSON or YAML (`{echo: {text: hi}}`); values may hold templates. A tool that requires arguments and has none here is skipped. |
| `--tools LIST` | every tool | Tools to call, in this order, such as `search,recent`. |
| `--weight NAME=N` | 1 | A tool's weight; repeat. |
| `--include-destructive` | off | Also call tools annotated `destructiveHint: true`. |
| `-H, --header 'K: V'` | | Header sent at import and written into the config; repeat. |
| `--bearer TOKEN` | | `Authorization: Bearer TOKEN`, the same way. |
| `--show-secrets` | off | Keep auth values instead of `${env:NAME}` placeholders. |
| `--protocol-version V` | `2025-06-18` | Protocol revision to ask for in `initialize`. |
| `--allow-private` | off | Connect to private and loopback addresses. |

## brench ws

```text
brench ws ws://HOST/PATH | wss://HOST/PATH [ws flags] [run flags]
```

`brench websocket` is the same command. Every [run flag](#brench-run) works except `-m`, `-b`, `--body-file` and `-f` (`--agents` works); `-H` headers go on the upgrade request. Guide: [WebSocket](https://samanx10.github.io/brench/docs/websocket.md).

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

Unary, server-streaming, client-streaming and bidi calls (the kind comes from the descriptor) with the request built from JSON, message types from server reflection (v1, then v1alpha), `--proto` or `--protoset`. Every [run flag](#brench-run) works except `-m`, `-b`, `--body-file` and `-f` (`--agents` works); `-H "key: value"` sends metadata. Errors are counted as `grpc <Code>`. Guide: [gRPC](https://samanx10.github.io/brench/docs/grpc.md).

| Flag | Default | Meaning |
|---|---|---|
| `--list` | | List the server's methods by reflection (name, kind, request -> reply type, a `--data` template) instead of running, with the same discovery as the web UI; `-H` goes along as metadata and is never printed. Exit 1 when discovery fails. |
| `--method M` | required | `package.Service/Method` (not with `--list`). |
| `--data JSON` | empty message | Request message as protobuf JSON. `--message JSON` is the same. |
| `--data-file PATH` | | Read the request JSON from a file. `--message-file PATH` is the same. |
| `--plaintext` | TLS | HTTP/2 without TLS (h2c). |
| `-k, --insecure` | verify | Skip TLS certificate checks (self-signed servers). |
| `--protoset FILE` | reflection | FileDescriptorSet (`protoc --descriptor_set_out=F --include_imports`, `buf build -o F`). |
| `--proto FILE` | reflection | `.proto` source parsed in-process (repeatable). |
| `--import-path DIR` | current dir | Where `--proto` files and imports are found (repeatable). |
| `--connections N` | 1 | HTTP/2 connections the senders share, 1 to 64. |
| `--stream-messages N` | | Client streaming: messages per call (default 10); server streaming: stop after N; bidi: reopen the stream after N round trips. |
| `--stream-rate N` | | Client streaming: messages/s inside a call; bidi: round trips/s per stream (fixed schedule of N × `-c`). |

`brench run -f FILE` runs a config with `protocol: websocket` or `protocol: grpc` too ([report schema](https://samanx10.github.io/brench/docs/reference/report-schema.md)).

## brench serve

Starts the local web UI and HTTP API. See [Web UI](https://samanx10.github.io/brench/docs/web-ui.md).

| Flag | Env var | Default | Meaning |
|---|---|---|---|
| `--host H` | `HOST` | 127.0.0.1 | Listen address. |
| `--port P` | `PORT` | 8080 | Listen port. |
| `--allow-private` | `ALLOW_PRIVATE` | false | Allow loopback and private targets. On a loopback listener without `--cors` or `--allowed-hosts`, the web UI can also allow them until the server stops ([Local targets](https://samanx10.github.io/brench/docs/web-ui.md#local-targets)). |
| `--allow-loopback` | `ALLOW_LOOPBACK` | false | Allow this machine only (127.0.0.0/8, `::1`, `localhost`); 10.x, 192.168.x, link-local, `0.0.0.0` and names that resolve to them stay blocked. The web UI's **Allow this machine** is the same switch for the session. |
| `--store-path PATH` | `STORE_PATH` | the run history | History file (`--history PATH` is the same). Default: `data/runs.json` in the current folder when it exists (the old default, with a note), else `<user config dir>/brench/runs.json`, the file `brench run` and `brench mcp` use ([the run history](https://samanx10.github.io/brench/docs/dev-loop.md#the-run-history)). `--store-path ""` keeps history in memory only; an empty `STORE_PATH` falls back to the default. |
| `--open` | | | Open the web UI in the browser once it listens (not in CI or without a display). |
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
| `--env-hosts LIST` | | | The only hosts a filled-in config may send requests to: `host`, `host:port`, `*.domain` (subdomains only) or an IP, such as `api.example.com,*.staging.example.com`. Required with `--expand-env`; a config with a request (any step, proxy, resolve, redirect) to another host gets HTTP 400 before any variable is read. [Details](https://samanx10.github.io/brench/docs/import.md#brench-serve-and-brench-mcp). |

A flag beats its environment variable. brench warns if you listen on a non-loopback address with private targets allowed.

## brench vs

```text
brench vs A B [flags]
```

Benchmarks two targets in interleaved rounds and prints a verdict with a confidence interval and a p-value. It takes every `brench run` flag as the shared base config (`-d D` sets each round like `--round D`, with a note; when both are given `--round` wins; `--junit`, `--slo`, `-n`, `--stages`, `--dry-run`, `--once`, the baseline flags and the metrics exporters (`--prometheus`, `--otlp`, `--influx`, `--metrics-*`) are refused), plus:

| Flag | Default | Meaning |
|---|---|---|
| `--rounds N` | 6 | Rounds per side, 3 or more (fewer is refused before any load, except as the rounds per look of `--until-confident`). 4 is the minimum that can reach p < 0.05. |
| `--round D` | 10s | Load per side in one round: `10s`, `1m` or plain seconds. `-d D` means the same in `vs`. |
| `--label-a S`, `--label-b S` | A, B | Names for the two sides in reports. |
| `--alpha X` | 0.05 | Significance level for the Mann–Whitney U test. |
| `--min-change X` | 5% | Smallest median change that counts as a difference: `0.05` or `5%`. With `--until-confident` it is also the equivalence margin. |
| `--until-confident` | off | Run `--rounds` at a time and stop as soon as p99 clearly differs or is within `--min-change` either way. Each look tests at its share of `--alpha`, so stopping early does not raise the false-positive rate. See [Compare](https://samanx10.github.io/brench/docs/compare.md#stop-when-the-answer-is-clear). |
| `--max-rounds N` | 30 | Most rounds per side with `--until-confident`. |
| `-o, --output F` | text | Like `run`: a format to print to stdout (`json`, `md`, `html`, `csv` for the metrics table, `csv:rounds` for one row per round of each side, `text`, `quiet`), or a file whose extension names it (`.json`, `.md`, `.html`, `.csv`, `.rounds.csv`). |
| `--json PATH`, `--md PATH` | | Comparison as JSON or Markdown. `-` writes to stdout. |
| `--html PATH` | | Self-contained HTML report: the verdict, every metric with its CI and p, the rounds (chart and table) and the setup. The same file as `brench report --html`. |
| `--csv PATH` | | The metrics table as CSV: `metric,unit,lower_is_better,a,b,merged_ratio_b_over_a,median_round_ratio_b_over_a,ci_low,ci_high,p,significant,better` (`a`, `b` and `merged_ratio_b_over_a` come from all rounds merged; the verdict and `ci_low`/`ci_high` use the median of the per-round ratios, which the slowest round moves less, so the two ratios can differ). The rounds table (`-o FILE.rounds.csv`) has `side,label,round,started_at,throughput_per_s,error_rate_pct,p50_ms,p90_ms,p95_ms,p99_ms,p999_ms,max_ms`. |
| `--share-dir DIR` | | Write `report.html`, `poster.svg`, `og.svg`, `badge.svg`, `summary.md` and `result.json` for the comparison into DIR. |
| `-q, --quiet` | | Print only the verdict line. |
| `--live`, `--no-live` | on at a terminal | Live dashboard with running A/B medians, or the plain round lines. |
| `--exec CMD` | | Start one server for both targets before the first round and stop it after (as `run --exec`). |
| `--exec-a CMD`, `--exec-b CMD` | | Start A's and B's servers (two builds side by side); each must be ready on its target's port. `--exec-log F` writes `F.a.log` and `F.b.log`. |

`--warmup` runs once per side before its first round. Exit codes: 0 whenever the comparison ran, whatever the verdict; 2 usage error; 3 a round failed or an output could not be written; 130 interrupted (finished rounds are reported). Use `brench gate` for pass or fail. Guide: [Compare two targets](https://samanx10.github.io/brench/docs/compare.md).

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
| `--open` | Open the HTML report in the browser: the `--html` or `--share-dir` file, else one written to `reports/` next to the run history. Not in CI or without a display. |
| `--history FILE` | A run history (`brench run --history`, `brench serve`): the terminal summary, `--html` and `--md` of a run include its `trend` finding when the run continues a worsening streak ([Trends](https://samanx10.github.io/brench/docs/trends.md)). Runs only. |
| `--prometheus-textfile PATH` | A run's final numbers in the Prometheus text format for the node_exporter textfile collector, written atomically (`-` for stdout). Add `--metrics-label K=V` for extra labels. See [Metrics export](https://samanx10.github.io/brench/docs/metrics.md#final-results-node_exporter-textfile). |

Guide: [Share and badges](https://samanx10.github.io/brench/docs/share.md).

## brench last, again, diff

Read the [run history](https://samanx10.github.io/brench/docs/dev-loop.md#the-run-history) that every run is added to. Full guide: [Dev loop](https://samanx10.github.io/brench/docs/dev-loop.md).

```bash
brench last [-o text|json|md|html] [--open] [-q]
brench again [RUN] [run flags]        # flags override the saved ones
brench diff [A] [B] [-o text|json|md]
```

- `brench last`: the newest run's report, its id and command line. `--open` writes the HTML report next to the history (`reports/run-<id>.html`) and opens it.
- `brench again`: repeats the newest run (or RUN) with its saved command line, from the folder it ran in; the report's Baseline section (and `baseline` in `--json`) compares the new run with it. Secrets are never saved: a run that used `--bearer`, `-u`, a sensitive `-H` header or an inline `-b` body needs it again (`brench again --bearer "$TOKEN"`); brench names what is missing (exit 2).
- `brench diff`: p50, p95, p99, rps and the error rate of two runs, each tested over the per-second windows. Default: the newest run against the run before it with the same target (and load shape when there is one); one argument compares it with the newest. A and B are history ids (a unique prefix is enough), `last`, `last~N` (N runs before the newest) or result files. `-o json` gives `{kind: "brench.diff", a, b, comparison}` (`comparison` is a [BaselineComparison](https://samanx10.github.io/brench/docs/reference/report-schema.md)).

Each takes `--history`/`--store-path FILE` to read another history, and `--no-color`.

## brench ls

Lists the named benchmarks of the project file (`./brench.yaml`, `.yml`, `.json`, or `-f FILE`): name, target, load and newest run. `-o json` for scripts, `--names` for one name per line (the shell completions use it). See [named benchmarks](https://samanx10.github.io/brench/docs/dev-loop.md#named-benchmarks-brench-run-name).

## brench history

`brench history` (or `history list [--last N|--all] [-o json]`) lists the newest runs of the run history: id, time, p99, rps, errors and target. `history show RUN [-o json|md|html] [--open] [-q]` prints one; `history rm RUN...` removes runs. RUN is an id from the list (a unique prefix is enough), `last` or `last~N`.

`brench history trend [TARGET]` reads the run history of `brench run`, `brench serve` and `brench mcp` and shows how one target's numbers moved from run to run: a table, a sparkline, the change of each step with its significance test (as `--baseline`), and a reading such as "p99 has risen 3 runs in a row, +18% since 12 Dec: the last change was a real slowdown (p = 0.011, medium confidence)". Only runs with the latest run's load shape are compared; others are listed. Without TARGET it lists the targets. Full guide: [Trends](https://samanx10.github.io/brench/docs/trends.md).

```bash
brench history trend
brench history trend http://127.0.0.1:8080/api --metric p99 --last 10
brench history trend --name checkout -o md
```

| Flag | Meaning |
|---|---|
| `TARGET` | A URL as the runs used it (a login can be left out), or `"METHOD URL"` as the target list prints it. |
| `--name N` | The runs labelled N instead of TARGET. |
| `--metric M` | `p50`, `p95`, `p99` (default), `rps` or `errors`. |
| `--last N` | The newest N runs (default 20, at most 500). |
| `--latest` | The target of the newest completed run (the one a CI step just added) instead of TARGET. |
| `-o, --output F` | `text` (default), `json` ([trend document](https://samanx10.github.io/brench/docs/reference/report-schema.md#trend-brench-history-trend)), `csv` or `md`. |
| `--history P` | History file, also `--store-path` (default: the run history: `STORE_PATH`, else `data/runs.json` if it exists, else `<user config dir>/brench/runs.json`). |
| `--dir D` | Read the brench results saved in folder D (`-o json`, `--save-baseline`, gate baselines, history files) instead. |
| `--no-color` | No colours (also `NO_COLOR=1`). |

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

Self-hosted share service: stores uploads in DIR and serves `/r/{id}` (report with link-preview tags), `/r/{id}/og.png`, `og.svg`, `poster.png`, `poster.svg`, `badge.svg`, `badge.png`, `/r/{id}.json`, and `DELETE /api/share/{id}` with the delete token. Reports expire after `--max-age` (90 days by default); `--max-reports` and `--max-total-bytes` evict the oldest; `--admin-token` turns on `/api/admin/reports`; `--trusted-proxies` lets a reverse proxy's `X-Forwarded-For` count. Routes, limits, security and deployment: [Share links](https://samanx10.github.io/brench/docs/share.md#share-links), [Deploy a share server](https://samanx10.github.io/brench/docs/share.md#deploy-a-share-server).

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

Every other flag is a `brench run` flag (`-f bench.yaml`, `-c`, `--rate`, ...) and applies to each run or round. The run flags that shape, write, upload or export one run's report are refused, as is the live view: `-o`, `--html`, `--csv`, `--junit`, `--share`, `--share-dir`, `--slo`, `--fail-on-regression`, `--history`, `--prometheus`, `--otlp`, `--influx`, `--metrics-*`, `-n`, `--stages`, `--dry-run`, `--once`, `--live`, `--no-live` and `--no-keys`; shell completions leave them out. Exit codes: 0 no regression (or too noisy to judge, without `--fail-on-noise`), 1 regression, 2 usage error, 3 a run failed, 130 interrupted. Guide: [CI and load gates](https://samanx10.github.io/brench/docs/ci.md).

## brench find

```text
brench find URL --slo LIST [--start N] [--max N] [--step-duration D] [flags]
```

Finds the highest fixed request rate the target sustains while meeting an SLO: short constant-rate steps that double from `--start` until one misses the SLO, then halve the gap between the last rate that passed and the first that failed until they are within `--precision`. A step passes when every SLO check passes and it reached 95% of its rate. Latency is measured from each request's scheduled send time, so queueing counts. Guide: [Find the highest rate under an SLO](https://samanx10.github.io/brench/docs/find.md).

| Flag | Default | Meaning |
|---|---|---|
| `--slo LIST` | required | The objective every step must meet, as in `brench run --slo` (`slo:` in a `-f` config works too): latency, `error-rate`, `success-rate`, `checks`. `rps`, `requests`, `failed` and `dropped` are refused: find sets the rate and every step's length. |
| `--start N` | 50 | First rate, req/s. When it fails, the search halves down (to 1 req/s) before it searches up. |
| `--max N` | 10000 (`BRENCH_MAX_RPS`) | Highest rate tried. |
| `--step-duration D` | 10s | Measured time per step. |
| `--precision F` | 5% | Stop when (first fail - last pass) / last pass is within F (`0.05` or `5%`; 1%-50%), or the two are 1 req/s apart. |
| `--max-steps N` | 20 | Most steps (3-50). |
| `--warmup D` | 2s | Load before each step, not measured: connections open, caches warm. |
| `-o, --output F` | text | `json`, `md` or `text` to stdout, or a file ending in `.json` or `.md`. |
| `--json PATH`, `--md PATH` | | The search as JSON or Markdown. `-` writes to stdout. |
| `-q, --quiet` | | Print only the verdict. |
| `--agents LIST` | | Send every step from these agents ([Distributed runs](https://samanx10.github.io/brench/docs/reference/distributed.md)), which share its rate; each step dials them again. Each agent needs at least 1 req/s, so `--start` must be at least the number of agents and the search stops there. A step an agent did not finish stops the search (exit 3) instead of judging an incomplete step. `--agent-token`, `--agent-fingerprint`, `--agent-insecure` and `--agent-cmd` work as in `brench run`. |

Every other flag is a request or connection flag of `brench run` (`-m`, `-H`, `-b`, TLS, `-c`/`--max-in-flight`, `--allow-private`, `-f`, ...). Refused: `--rate`, `--max-rate`, `-d`, `-n`, `--executor`, `--ramp`, `--stages`, `--html`, `--csv`, `--junit`, `--share`, `--share-dir`, `--baseline`, `--save-baseline`, `--fail-on-regression`, `--history`, `--github-summary`, `--live`, the metrics exporters; completions leave them out. Without `-c` or `--max-in-flight` up to 1,000 requests may be in flight.

The steps go to stderr as they finish; the report (steps table, verdict, capacity model, notes) to stdout. The search stops early when half or more of a step's requests fail (the target is down, not slow) and when a failing step's findings say brench itself was the limit (`client-bottleneck`: its CPU over 85%, or it could not send on schedule) twice at the same rate: the first time the step is kept with `repeated: true`, judges nothing and the rate runs again, so one busy moment on the machine does not end the search; the verdict then says the target's limit is above what this machine can send. A failing step's reason comes from the run's findings (queueing, errors, where the p99 went); with fewer than 1,000 requests in the step, from time to first byte or the send queue. With 6 or more steps, a Universal Scalability Law fit of reached rate against requests in flight (Little's law: reached x mean service time) is shown when R² is at least 0.95 (see `capacity` in [Reading results](https://samanx10.github.io/brench/docs/reading-results.md)).

JSON (`-o json`): `{url, slo, start, max, stepSeconds, warmupSeconds, precision, status, sustainsRps, best?, fail?, steps[], verdict, caveats[], capacity?, error?, environment?, agents?, rateUnit}` (`rateUnit`: what the rates count, `req/s`, or `iterations/s` for a sequence scenario, where `--rate` schedules iterations and each sends every step; `rate`, `achievedRps` and `sustainsRps` are in it. `agents`: how many agents sent every step; with agents a step's `clientCpuPct` is the busiest agent's); `status` is `found`, `at-max` (every rate up to `--max` passed), `none`, `client-limited`, `failed`, `cancelled` or `step-limit`; each step is `{n, rate, achievedRps, requests, p50Ms, p99Ms, errorPct, inFlight, clientCpuPct?, pass, checks[], why?, cause?, clientLimited?, repeated?}`. Exit codes: 0 a rate met the SLO (also `at-max`, and `client-limited` above a passing rate), 1 no rate met it, 2 usage error, 3 a step could not run or the target failed from the first step, 130 interrupted.

```bash
brench find http://127.0.0.1:8080/api --allow-private --slo 'p99<200ms,error-rate<1%'
brench find https://staging.example.com/search --slo 'p95<100ms' --start 100 --max 5000 -o md
brench find https://staging.example.com/ --slo 'p99<300ms' --agents ssh://load1,ssh://load2
```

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
| `--slo LIST` | | Goodput: a request is good when it finished and met every check, `ttft`, `itl` (its mean gap between tokens; alias `tpot`) and `e2e`, for example `ttft<500ms,itl<50ms`. Each level reports good requests/s and good tokens/s; the verdict names the highest concurrency meeting the SLO. |
| `--slo-attainment P` | 99% | Share of a level's requests that must be good for it to meet the SLO. |
| `-o, --output F` | text | Like `run`: a format to print to stdout (`json`, `md`, `html`, `csv`, `text`), or a file whose extension names it (`.json`, `.md`, `.html`, `.csv`). |
| `--json PATH`, `--md PATH` | | Report as JSON or Markdown. `-` writes to stdout. |
| `--html PATH` | | Self-contained HTML report: charts against the concurrency levels, failure reasons, the per-level table, the setup (endpoint by host only, no prompt text). |
| `--csv PATH` | | One row per concurrency level, lowest first: `concurrency,requests,failed,ttft_p50_ms,ttft_p99_ms,itl_p50_ms,itl_p99_ms,e2e_p50_ms,e2e_p99_ms,output_tok_per_s,stream_tok_per_s_p50,output_tokens,prompt_tokens,tokens_estimated,wall_s`; with `--slo` also `good,good_pct,good_per_s,good_tok_per_s,meets_slo`. |
| `--share-dir DIR` | | Write `report.html`, `poster.svg`, `og.svg`, `badge.svg`, `summary.md` and `result.json` into DIR. |
| `--name S` | | Label stored with the result. |
| `--live`, `--no-live` | on at a terminal | Live per-level dashboard (TTFT, tok/s), or the plain progress line. |

```bash
brench llm --base-url http://127.0.0.1:11434/v1 --model llama3.2 --allow-private -c 1,2,4 -n 20
```

Guide: [LLM endpoints](https://samanx10.github.io/brench/docs/llm.md).

## brench mcp

```bash
brench mcp
brench mcp --allow-private
```

Runs a Model Context Protocol server over stdin and stdout so coding agents can run and read benchmarks. Private targets need `--allow-private` here **and** `allowPrivate` in the tool call.

| Flag | Default | Meaning |
|---|---|---|
| `--allow-private` | off (env `ALLOW_PRIVATE`) | First of the two keys for private and loopback targets. |
| `--store-path P` | env `STORE_PATH`, else the run history (`data/runs.json` if it exists, else `<user config dir>/brench/runs.json`) | Run history, the same file `brench run` and `brench serve` use by default. `--history P` is the same. |
| `--report-dir D` | `<dir of store>/reports` | Where full JSON reports are written. `""` turns it off. |
| `--max-duration N` | 300 | Longest single benchmark, in seconds. |
| `--log-level L` | warn | `debug`, `info`, `warn` or `error`, on stderr. |
| `--expand-env` | off | Fill `${env:NAME}` placeholders in `run_benchmark` arguments, for `--env-allow` names only. |
| `--env-allow LIST` | | The variables `--expand-env` may read; required with it. Other names are refused. |
| `--env-hosts LIST` | | The only hosts a filled-in call may send requests to (`host`, `host:port`, `*.domain`, IP); required with `--expand-env`. Calls to other hosts are refused before any variable is read. |

Guide: [MCP and agents](https://samanx10.github.io/brench/docs/mcp.md).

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

The agent applies its own `MAX_WORKERS`, `MAX_REQUESTS_PER_SECOND` and `MAX_DURATION_SECONDS`; a controller cannot raise them. Guide: [Distributed load](https://samanx10.github.io/brench/docs/distributed.md).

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
| `clock` | Linux clock source (warns if not `tsc`); on macOS the measured `time.Now` step. On Windows, the clock brench times latency with: `QueryPerformanceCounter` (0.1 µs steps) instead of Go's runtime clock; warns if `BRENCH_CLOCK=runtime` forces the coarse clock or the counter is unavailable. See [timing.md](https://samanx10.github.io/brench/docs/reference/timing.md). |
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

### Templates: brench init --template

```bash
brench init --template api https://api.example.com/health
brench init --template scenario https://staging.example.com -o login-flow.yaml
brench init --template list
```

A known-good, commented starting config in one command, with no questions. The URL is optional (each template has a local default, and `:8080/path` means `http://localhost:8080/path`); `-o`, `--name` and `--force` work as above, and everything else is edited in the file. Every template is checked with the rules of `brench run -f` before it is written.

| Template | What it writes |
|---|---|
| `api` | A REST endpoint at 50 requests/s (open model) with a warmup, checks on every response (`status: 2xx`, `maxMs: 500`) and an `slo:` that fails the run (exit 1) for CI. |
| `scenario` | A sequence scenario: `POST /login` with `${env:PASSWORD}`, `extract` of the token and user id, then two authenticated calls using `{{.Vars.token}}`, each with checks; a cookie jar per user. |
| `llm` | An OpenAI-compatible `/chat/completions` endpoint as plain HTTP at 2 requests/s, with a check on `choices.0.message.content`. For time to first token and tokens per second use [brench llm](https://samanx10.github.io/brench/docs/llm.md). |
| `ws` | A WebSocket echo config ([guide](https://samanx10.github.io/brench/docs/websocket.md)). |
| `grpc` | A unary gRPC call to `grpc.health.v1.Health/Check` by reflection, at a fixed rate with an SLO ([guide](https://samanx10.github.io/brench/docs/grpc.md)). |

### CI files: brench init ci

```bash
brench init ci github                                  # .github/workflows/brench.yml
brench init ci gitlab https://staging.example.com/api  # .gitlab-ci.yml
brench init ci circleci --start "make run &" --slo 'p99<250ms,error-rate<1%'
brench init ci jenkins -o -                            # print the Jenkinsfile
brench init ci github --gate                           # an interleaved pull-request gate
```

Writes a CI file that starts your service, polls it until it answers (30 s), runs brench with an SLO and keeps the reports: the [GitHub Action](https://samanx10.github.io/brench/docs/ci.md#github-action) on GitHub (job summary, a PR comment, step outputs), and on GitLab, CircleCI and Jenkins the release installed by [`scripts/install.sh`](https://samanx10.github.io/brench/docs/reference/install.md) (SHA-256 checked, into `$HOME/.local/bin`) at the version in `BRENCH_VERSION`, `latest` until you pin one (`v0.2.0`), then `brench run ... --junit --json --md --html` into `results/`, with the JUnit file published as test results. On Jenkins the service is started in the same `sh` step as the run: Jenkins stops the processes a step started when that step ends. (The `ghcr.io/samanx10/brench` image is distroless, with no shell, so it cannot run a GitLab `script:`.) The target is `-f FILE`, else `brench.yaml`/`brench.yml`/`brench.json` in the current folder when there is one, else the URL (default `http://127.0.0.1:8080/health`). `--allow-private` is added when the target is loopback or a private address. An existing file is never overwritten without `--force`: print the job with `-o -` and merge it into your pipeline instead.

| Flag | Default | Meaning |
|---|---|---|
| `-f, --config FILE` | `brench.yaml` if present | Config the job runs. |
| `--slo S` | `p99<500ms,error-rate<1%` | Pass/fail rule; leave headroom, CI machines are noisy. |
| `--start CMD` | a `TODO` placeholder | Command that starts your service in the background. |
| `--health URL` | the target | URL to poll until the service answers. |
| `--gate` | off | GitHub only: the action's interleaved [gate](https://samanx10.github.io/brench/docs/ci.md#the-action-in-gate-mode) (base on `:8080`, pull request on `:8081`). |
| `-o, --output PATH` | per CI | `.github/workflows/brench.yml`, `.gitlab-ci.yml`, `.circleci/config.yml`, `Jenkinsfile`; `-` = stdout. |
| `--force` | | Replace an existing file. |
## brench validate

```bash
brench validate                          # brench.yaml in this folder
brench validate bench/*.yaml -o json     # every file, machine-readable
brench validate -e staging --env-file staging.env
cat bench.yaml | brench validate -
```

Checks config files the way `brench run -f` loads them, and sends nothing: the YAML or JSON, every field name (with "did you mean"), values and limits, templates, `${env:NAME}` placeholders, data and TLS files, and, without `-e`, the top level and every environment of the file. Errors carry the line where the format gives one. Exit 0 when every file is valid, 2 otherwise. Private and loopback targets are fine here (nothing is sent); `brench run` still asks for `--allow-private`.

```text
ok    brench.yaml
ok    brench.yaml (-e local)
error bad.yaml:4: unknown field "worker" (did you mean "workers"?)
```

| Flag | Default | Meaning |
|---|---|---|
| `-e, --env NAME` | every environment | Check only environment `NAME`. |
| `--env-file FILE` | | Values for `${env:NAME}`, as for `run`. |
| `--allow-missing-env` | | A placeholder whose variable is not set is a warning, checked with a stand-in value (for CI that checks configs without the secrets). Without it every missing name is listed in one error. |
| `-o, --output F` | `text` | `json`: `{"ok": true, "files": [{"file", "environment", "ok", "errors": [{"line", "message"}], "warnings"}]}`. |

To see what a valid config will do (every default filled in), use `brench run --dry-run`.

## brench schema

```bash
brench schema > brench.schema.json
```

Prints the JSON Schema (draft-07) of config files, the same as the committed [`schema/brench.schema.json`](https://github.com/samanx10/brench/blob/main/schema/brench.schema.json): every field, its type, allowed values and a one-line description. Editors use it for autocomplete and checks while you type; see [Editor support](https://samanx10.github.io/brench/docs/config.md#editor-support) for VS Code, Neovim, JetBrains and JSON configs. Takes no arguments.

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

One table for every command. `brench run` covers its shortcuts too (`brench URL`, `brench NAME`, `brench :8080`, `again`, `curl`, `ws`, `grpc`).

| Code | `brench run` | Other commands |
|---|---|---|
| 0 | The run finished and every assertion and SLO check passed, or there were none. | `vs`: the comparison ran, whatever the verdict. `gate`: no regression. `find`: a rate met the SLO. `validate`: every file is valid. `probe` / `--once`: every request got a response and every check passed. `--dry-run`, `--print-curl`: the plan was printed. |
| 1 | The run finished and something it was asked to judge failed: an assertion or `--slo` check (also when `--abort-on-fail` stopped the run on it), a `--fail-on-regression` limit against `--baseline`, **every request failed** (the verdict names the top cause and what to check: a 401 means the auth header, connection refused means nothing listens on that port, an https URL to a plain-HTTP server means use `http://`), or **a `--check` failed on every response**. A check that fails on only some responses does not change the exit code; gate on it with `--slo checks>99%`. | `gate`: a regression was found. `find`: no rate met the SLO. `probe` / `--once`: a check failed or a request got no response. `llm`: every request of the sweep failed. |
| 2 | Usage or config error, including a target the safety rules block and a template that names a column, var or action that does not exist, and a gRPC `--method` the server (or `--proto`) does not have or a `--data` that does not fit its request message. | The same for every command; `validate`: a file is not valid. |
| 3 | The run could not start or failed, an output file could not be written, or the target could not be reached: the connect check before the run failed, or the first 3 s were all connection errors and brench stopped the run (see `--no-preflight`). A distributed run where some agents did not report. | `vs`, `gate`: a target failed the connect check, or a round failed. `find`: a step could not run. Any command: an output file could not be written. |
| 130 | Stopped with Ctrl-C (or `q` in the live view). The partial report is still printed and written. | The same; `vs` reports the finished rounds. |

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
| `BRENCH_ALLOW_PRIVATE` | false | The same under brench's own prefix (`1` or `true`); either one turns it on. A config file can say `allowPrivate: true` too. |
| `ALLOW_LOOPBACK`, `BRENCH_ALLOW_LOOPBACK` | false | Same as `--allow-loopback`: this machine only. |
| `MAX_WORKERS` | 1000 | Highest allowed concurrency. |
| `MAX_DURATION_SECONDS` | 3600 | Longest allowed run, also the longest warmup. |
| `MAX_REQUESTS_PER_SECOND` | 10000 | Highest allowed rate. |
| `MAX_BODY_BYTES` | 1048576 | Largest request body (1 MiB). |
| `MAX_RESPONSE_BODY_BYTES` | 1048576 | Response bytes read per request (1 MiB). |
| `DEFAULT_TIMEOUT_SECONDS` | 10 | Timeout when none is given. |
| `NO_COLOR` | | Any value turns colours off. |
| `HTTP_PROXY`, `HTTPS_PROXY`, `NO_PROXY` | | Read only with `--proxy env`. |
| `STORE_PATH` | the run history | The history file `brench run`, `serve`, `mcp`, `last`, `again`, `diff` and `history` share ([run history](https://samanx10.github.io/brench/docs/dev-loop.md#the-run-history)). |
| `MAX_HISTORY` | 1000 | Runs a history keeps; a CLI run prunes the shared file to this, like `brench serve`. |
| `BRENCH_NO_SAVE` | | `1` (or `true`, `yes`, `on`): runs are not added to the run history, as `--no-save`. |
| `BRENCH_NO_OPEN` | | `1`: `--open` prints the file or URL instead of starting a browser (also in CI and without a display). |
| `BRENCH_CI_OUTPUT` | | `off` (or `0`, `false`, `no`) is `--no-ci-output`: no job summary, step outputs or annotations in CI. |
| `GITHUB_STEP_SUMMARY`, `GITHUB_OUTPUT`, `GITHUB_ACTIONS` | | Set by GitHub Actions; brench writes its summary, outputs and annotations there ([CI output](#ci-output)). |
| `BRENCH_SHARE_SERVER` | | Default `--server` for `brench share`. |
| `BRENCH_SHARE_TOKEN` | | Upload token for `brench share`, `--share` and the default `--token` of `brench share-server`. |
| `BRENCH_HTTP_CLIENT` | | `nethttp` sends every HTTP request through Go's net/http client. By default HTTP/1.1 requests use brench's own HTTP/1.1 path, which costs about half the CPU per request; the numbers measured are the same. That covers `http://` and `https://` with any method and a body up to 64 KiB. A request that may have reached the server is never resent, the same rule net/http uses. An `https://` host takes the direct path only if a handshake before the run shows it picks HTTP/1.1, so a server that speaks HTTP/2 still gets HTTP/2. `Expect: 100-continue`, larger bodies, WebSocket and gRPC always use net/http. Use it for an A/B or to rule the direct path out. Read when each run starts. |

`brench serve` also reads `HOST`, `PORT`, `STORE_PATH`, `MAX_HISTORY`, `CORS_ALLOW_ORIGINS`, `ALLOWED_HOSTS`, `ENABLE_PPROF` and `SHUTDOWN_TIMEOUT` (table above).
