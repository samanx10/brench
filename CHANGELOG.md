# Changelog

All notable changes to brench are recorded here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and the project uses
[Semantic Versioning](https://semver.org/). Before 1.0, minor versions may
change flags and the report format; the report carries `schemaVersion` so old
files stay readable.

## [Unreleased]

Nothing has been tagged yet. Everything below is planned to ship as **v0.2.0**,
the first release of brench under this name.

### Breaking and behaviour changes (Sprint 10)

- **`brench serve` CORS is same-origin by default** (was `*`). Writes
  (POST/PUT/DELETE) and WebSocket upgrades from another origin get 403, and a
  server on a loopback address refuses requests whose `Host` is not loopback
  (DNS rebinding). The built-in web UI is same-origin and unaffected.
  Migration: a UI or script on another origin needs `--cors https://that.origin`
  (or `--cors '*'` to get the old behaviour for reads; cross-origin writes
  still need the origin listed).
- **The LLM API key goes only to listed hosts.** With
  `BRENCH_LLM_API_KEY_ENV` set, `brench serve` and `brench mcp` now also need
  `BRENCH_LLM_API_KEY_HOSTS` (comma-separated host names); a request naming
  any other `baseUrl` is refused, and a key without the list is refused.
  Migration: add `BRENCH_LLM_API_KEY_HOSTS=api.openai.com` (or your
  provider's host) next to the key variable.
- **History and API responses redact credentials**: Authorization, Cookie
  and token-like headers read `[redacted]`, URL logins `redacted@` and
  secret query values `redacted`, also for runs saved before. The web UI's
  Run again / Rerun fill the form without them and ask you to re-enter
  them instead of sending the placeholders.
- **Rate limits use the real peer address**; `X-Forwarded-For` and
  `X-Real-IP` are trusted only from a loopback proxy.
- `[::]` and `100.64.0.0/10` count as private targets (need `--allow-private`).
- MCP `explain_result`: `trust` is now `high`/`medium`/`low` (was
  `good`/`limited`/`poor`), the separate `warnings` list is gone (findings
  carry a severity), and the structured `insights` and `slo` are added.
- `brench doctor` exits 1 when a check fails (new status `fail`: the target
  does not resolve, refuses connections or fails TLS).
- `--timeout 0` is refused (it silently meant 10 s); `--live` with
  `--no-live` or `--quiet` is refused.

### Added (Sprint 10)

- **Reading a result, everywhere the same.** `internal/insights` ranks
  findings (errors, timeouts, rate missed, queueing, stalls, saturation,
  connection churn, warm-up, few samples, SLO missed, ...), a trust level and
  the next step. The terminal ("What this means"), Markdown, HTML report,
  MCP `explain_result` and the web UI's "In plain words" all show it; the
  API serves it as `insights` on `/api/tests/{id}/results` and the
  WebSocket final frame, and `POST /api/insights` reads any result.
- **`--slo`** (`slo:` in a config, an SLO field in the web form): checks
  like `p99<200ms,error-rate<1%,rps>1000`; the result gets an `slo` block,
  the run exits 1 on a miss, and every report shows it. API and MCP runs are
  evaluated by the engine too.
- **`--stages 30s:100,1m:100,30s:0`** staged constant-rate schedules (also
  `stages:` in a config and a Stages field in the web form; the web "Ramp up"
  preset uses it).
- **TLS and connection flags**: `--cacert`, `--cert`/`--key`, `-k/--insecure`,
  `--sni`, `--tls-min`, `--http1`, `--http2`, `-x/--proxy`, `--resolve`,
  `--connect-to`, `--connect-timeout`, `--max-conns`, `--disable-keepalive`;
  request helpers `-u/--basic-auth`, `--bearer`, `--header-file`,
  `--content-type`; `-n/--requests`, `--max-rate`, `--seed`. A run with `-k`
  is marked `environment.insecureTls` and noted in the findings.
- **Outputs**: `-o json|md|junit|html|csv|csv:steps|text|quiet` or
  `-o FILE.ext`, `--html PATH`, `--csv PATH`; `brench completion
  bash|zsh|fish|powershell`; grouped `brench run --help`.
- **Beginner path**: `brench` alone prints a short start screen,
  `brench quickstart` runs a 5-second explained demo on a built-in target,
  `brench init` writes a commented config from a few questions,
  `brench doctor URL` connects once and explains what would fail,
  `brench help glossary`, new examples and recipes.
- **Web UI**: a guided first run with a built-in `/demo` target and presets,
  field help on every input, actionable run errors, Run again / Rerun,
  body from a file, `/api/capabilities`.
- `vs` prints the practical difference ("In short") and warns about noisy
  rounds; the HTML report has a verdict card, a Findings panel and chart
  tooltips; the live TUI shows a one-line hint when errors rise or the rate
  is missed.

### Fixed (Sprint 10 audit)

- h1 client dropped Basic auth from URL credentials; h1 reused an idle
  connection holding unsolicited bytes.
- OpenAPI specs fetched by URL could read local files through a `$ref`
  (Windows drive paths); fan-out schemas no longer hang the import.
- The interleaved gate passed a build that completed no request; `vs` no
  longer refuses a winner over a tiny error-rate difference.
- Concurrent `POST /api/tests` could start several runs; the WebSocket ping
  goroutine leaked; `brench serve` could erase runs `brench mcp` saved into
  the same history file.
- Distributed: closed-loop agent lines show the measured rate; a partial
  constant-rate result targets the reporting agents' rate.
- LLM: per-stream tokens/s counts tokens after the first; SSE lines may end
  in a lone CR. curl import: `-H 'Name:'` removes a default header, `-u` no
  longer leaves URL credentials.
- `--json`, share and Markdown outputs redact URL credentials and secret
  query values.

### Added

- **HAR redirect folding.** `brench import har` folds a recorded 3xx and the
  request the browser made to follow it into one step (`GET /welcome ->
  /home`), at most two hops; `--keep-redirects` keeps them apart.
- **Weighted steps wait for their values.** In weighted scenarios a step
  that uses `{{.Vars.x}}` another step extracts is not sent before x is set
  for that user; a ready step is picked by weight instead, and the deferred
  pick is counted in the new additive `steps[].skipped`. The terminal,
  Markdown, HTML report and web UI step tables show a Skipped column only
  when a run has any; distributed runs sum it.
- **Direct HTTP/1.1 path for https and every method.** HTTPS hosts that
  negotiate HTTP/1.1 (one probe handshake per host before the run clock)
  and POST/PUT/PATCH/DELETE with bodies up to 64 KiB take brench's own
  client; a written non-replayable request is never resent. About 36-43%
  less CPU per request on Windows. `BRENCH_HTTP_CLIENT=nethttp` still
  switches it off. `scripts/target -tls-h1` serves HTTPS without HTTP/2.
- **Distributed stream rows.** Agents send live stream counters, so
  `run --agents` streaming gRPC/WebSocket runs show the same stream rows as
  a single-process run.

- **OpenAPI from a URL.** `brench import openapi https://...` fetches the
  spec (SSRF guard, `--allow-private` for loopback, 4 MiB cap with an
  error); `$ref`s on the spec's own host load without `--allow-remote-refs`,
  relative `servers[0]` resolves against the spec URL. Generated values now
  honour `pattern` (RE2) and `uniqueItems`, and XML request bodies are
  built from the schema (`xml.name`, attributes, wrapped arrays).
- **HAR correlation gaps.** Absolute `Location` values on the step's own
  origin chain through the new `relpath` template function; `--weighted`
  imports correlate too (`{{(or .Vars.x "recorded")}}`, cookie jar on).
- **gRPC discovery with metadata.** `POST /api/grpc/methods` sends header
  rows as reflection metadata (never stored or echoed; `${env:}` under
  `--expand-env`), and the web Discover button uses it. Discover lists each
  method's `kind`, and the run and compare forms take *Stream messages* and
  *Stream rate* for streaming methods.
- **`${env:NAME}` in `websocket.message` and `grpc.data`.**
- **Live stream rows** in the terminal dashboard for gRPC streaming runs.
- **Outcomes on WebSocket/gRPC samples** (`samples[].ok`, `samples[].error`,
  additive in schema v2): the scatter colours failures.
- **`BRENCH_HTTP_CLIENT=nethttp`** sends every HTTP request through net/http,
  for an A/B against the direct HTTP/1.1 path.
- **Streams panel.** gRPC streaming runs show streams, messages, msg/s, time
  to first message, gaps between messages and half-close to reply in the web
  report and the HTML report, next to the gRPC status table.
- **Share server operations.** `brench share-server` now expires reports
  (`--max-age`, default 90d, `0` = never; swept every minute) and uploaders
  can ask for less with `brench share --expires 7d` (`?expires=` on the API).
  `--max-reports` and `--max-total-bytes` cap storage by evicting the oldest
  reports. `--admin-token` turns on `GET /api/admin/reports` (paged: id,
  kind, created, size, expiry) and `DELETE /api/admin/reports/{id}`, used by
  `brench share --list` and `--admin-delete`. `--trusted-proxies CIDR,...`
  makes the rate limit and the access log honour `X-Forwarded-For` /
  `X-Real-IP` from your reverse proxy only (rightmost untrusted hop). PNGs
  are cached on disk per report, theme and renderer version with `ETag` /
  `If-None-Match` (poster: 77 ms cold, 1 ms warm). Access log on stderr
  without report ids (`--quiet` to turn off). The deployment guide covers
  Docker, Compose (`packaging/share-server.compose.yaml`), systemd
  (`packaging/brench-share.service`), Caddy, nginx and backups.
- **PNG badge.** `brench report --badge-png`, `badge.png` in `--share-dir`,
  and `/r/{id}/badge.png` on the share server.
- **gRPC streaming.** `brench grpc` detects server, client and bidi
  streaming from the descriptor. Server streaming reports the whole call plus
  time to first message (from the intended start), gaps between messages and
  messages/s; client streaming sends `--stream-messages` (default 10), paced
  by `--stream-rate`, and reports half-close to reply; bidi measures one round
  trip per iteration on a kept-open stream, with `--rate` or a per-stream
  `--stream-rate` giving coordinated-omission-corrected latency. Reports gain
  a `stream` block (additive). `scripts/grpctarget` adds `Stream`, `Collect`
  and `Chat` with delay and stall controls.
- **`.proto` sources for gRPC.** `--proto FILE --import-path DIR` parses
  `.proto` files in-process with `github.com/bufbuild/protocompile` (pure Go,
  no protoc). `--protoset` stays. CLI and config files only: the API, MCP and
  agents still refuse file paths.
- **Reflection v1alpha fallback** for servers without `grpc.reflection.v1`.
- **Distributed WebSocket and gRPC runs.** `brench ws`/`brench grpc` take
  `--agents`: connections and rate are split, `--proto`/`--protoset` travel
  as inline descriptors, stream totals and subscribe gaps merge exactly.
  Agents announce a `proto1` capability (protocol stays v2); older agents are
  refused for ws/grpc with a clear message.

- **Share links you host.** `brench share result.json --server URL` uploads a
  redacted run, comparison or LLM result to `brench share-server` and prints
  the link and a delete token; `--dry-run` prints the exact body and sends
  nothing, and nothing is uploaded without `--server`/`BRENCH_SHARE_SERVER`.
  `run`, `vs` and `llm` take `--share URL`. The server stores reports on disk
  (`--data`), redacts again, checks size and schema, rate-limits per address,
  can require an upload `--token`, serves `/r/{id}` with Open Graph and
  Twitter tags, PNG/SVG cards, poster, badge and JSON, and deletes with the
  token (hashed, constant-time compare). 128-bit IDs, CSP with no scripts,
  loopback by default.
- **PNG posters and cards without external tools.** A small pure-Go
  rasterizer (embedded Go fonts) draws the poster and Open Graph card:
  `brench report --png`, `--og-png`; `--share-dir` also writes `poster.png`
  and `og.png`. Adds the `golang.org/x/image` dependency.
- **Static site export.** `brench report --site DIR [--base-url URL]` writes
  `index.html` with link-preview tags plus cards, poster, badge and JSON,
  ready for GitHub Pages or any static host; docs/guide/share.md has a
  copy-paste Pages workflow.
- **Automatic correlation in `brench import har`.** Values a response hands
  out (JSON fields, headers such as `Location`, `Set-Cookie` cookies, hidden
  CSRF inputs and meta tags) that later requests send back become `extract`
  rules and `{{.Vars.NAME}}` references, so a recorded session replays
  without hand edits. Every correlation is listed on stderr and in the file's
  comment; short, boolean, timestamp and word-like values are never linked.
  `--no-correlate` replays values as recorded.
- **More extract sources.** `extract` takes `header:NAME`, `cookie:NAME` and
  `regex:PATTERN` (first capture group) besides JSON paths, and JSON paths
  index arrays (`items.0.id` or `items[0].id`). Bad rules are refused before
  the run.
- **Scenario cookie jar.** `scenario.cookies: true` gives every virtual user
  its own cookie jar, emptied at the start of each sequence iteration; the
  HAR importer sets it when the recording has `Set-Cookie` responses.
- **`scripts/sessionapp`**, a stateful test app (CSRF form, token login,
  session cookies, created ids) that records its own HAR, with an end-to-end
  test that imports and replays it.
- **`brench ws`: WebSocket load.** Three modes: `echo` (each connection
  sends `--message` and waits for the next message back; `--rate` schedules
  sends and measures from the intended send time, `--rate-per-conn` sets the
  rate per connection, `--expect` checks replies), `connect` (handshakes per
  second) and `subscribe` (messages per second and the gaps between them).
  Also as `protocol: websocket` in a config file.
- **`brench grpc`: unary gRPC load.** `--method package.Service/Method`,
  `--data` as protobuf JSON, message types by server reflection (v1) or
  `--protoset`, `-H` metadata, `--plaintext`/`--insecure`, `--connections`.
  Errors are counted by status code (`grpc Unavailable`, ...). Also as
  `protocol: grpc` in a config file.
- WebSocket and gRPC runs use the closed and constant-rate executors, the
  same coordinated-omission correction, per-second windows and reports;
  `environment.protocol` names the protocol. The private-address check runs
  on every connection as for HTTP, and messages are size-limited. Test
  servers: `/ws/echo` and `/ws/subscribe` in `scripts/target`, and
  `scripts/grpctarget`. New dependencies: `google.golang.org/grpc` and
  `google.golang.org/protobuf`.
- **WebSocket and gRPC in the web UI.** The run and compare forms have a
  protocol switch (HTTP / WebSocket / gRPC). WebSocket: URL, mode, message
  (text or binary), expect, rate per connection. gRPC: target, method with a
  **Discover** button, JSON data prefilled from the request type, metadata
  rows, plaintext/insecure. The form checks the API's rules first and its
  terminal line becomes `brench ws …` / `brench grpc …`. New endpoint
  `GET /api/grpc/methods?target=` lists a server's methods by reflection with
  a JSON template per request type (private-target rule, 5 s timeout, 30
  lookups per minute).
- Web and HTML reports speak the protocol: messages, handshakes or calls and
  `msg/s` / `calls/s`, a gRPC status table (OK and each code) or a WebSocket
  outcomes table instead of HTTP status codes, gap wording for subscribe
  runs, and no empty HTTP-only sections (status codes, phases).
- **OpenAPI import: external `$ref`s, Swagger 2.0, generated examples, form
  bodies.** `$ref`s to other files resolve relative to the file holding them
  (JSON pointers, recursive schemas guarded); `http(s)` refs are fetched only
  with `--allow-remote-refs`, under the run's private-address rules. Swagger
  2.0 specs are converted (host/basePath/schemes, body and formData
  parameters, consumes/produces, securityDefinitions). Parameters and bodies
  without examples get values generated from their schema (formats such as
  uuid, date-time and email, enums, bounds, required properties),
  reproducible with `--seed`; `--no-generate` skips them as before.
  `application/x-www-form-urlencoded` and `multipart/form-data` bodies are
  encoded from schemas.
- **`brench curl`: `-F` multipart, URL globbing, `--variable`, `-K`.** Forms
  become a multipart body with a content-derived boundary; `[1-10]`/`{a,b}`
  globs become one weighted step per URL (at most 20, `-g` to turn off);
  `--variable` and `--expand-<option>` follow curl 8.3+ (`{{name:trim}}`,
  `json`, `url`, `b64`, `64dec`, `%NAME` from the environment); `-K` reads
  curl config files.
- **`${env:NAME}` for `brench serve` and `brench mcp`, opt-in.**
  `--expand-env --env-allow NAME,...` fills placeholders in `POST /api/tests`
  configs and `run_benchmark` calls for the listed names only; other names
  are refused without being read. Results, history and reports keep the
  placeholders. Off by default: placeholders are sent as written.
- **Connection pacing in the web UI.** The run form and the compare form have
  an Advanced section with "New connections per second" (`maxDialsPerSec`:
  empty or 0 = default pacing, -1 = no limit, N = limit), checked with the
  same rule as the API; the run form's CLI line maps -1 to
  `--max-dials-per-sec 0`.
- **Exact per-second percentiles for distributed runs.** Agents send each
  published window's latency histogram (`windowLatency` in progress and
  result, an optional field within agent protocol v2), and the controller
  merges the same second from every agent, in the live view and the report.
  Before, a second's percentile was the worst agent's value.
- **`brench curl`.** Benchmarks the request a curl command describes, with
  every run flag: `brench curl -c 50 -d 30s -- curl -X POST https://… -H …`.
  Reads the URL, method, headers, the `-d`/`--data*`/`--json` family (and
  `@file`), `-u`, `-A`, `-b`, `-e`, `-G`, `-I`, `-m`; pasted commands from
  Chrome, Edge and Firefox "Copy as cURL" work in both the bash and the cmd
  format, as one argument or on stdin (`-`). `--print-config` prints the
  YAML config instead, with secrets as `${env:NAME}` placeholders unless
  `--show-secrets`.
- **`brench import har` and `brench import openapi`.** A browser HAR becomes a
  sequence scenario in recorded order with think time from the timestamps
  (`--weighted` for a traffic mix), static files, CORS preflights, other hosts
  (`--include-host`) and duplicates left out. An OpenAPI 3.0/3.1 spec (YAML or
  JSON) becomes a weighted scenario with one step per GET operation
  (`--methods`), filled from examples, defaults and `--param`; operations that
  cannot be filled are listed. Secrets and the spec's security schemes become
  `${env:NAME}` placeholders. Guide: docs/guide/import.md.
- **`${env:NAME}` in config files.** `url`, `headers` and `body` (top level
  and every step) are filled in from the environment when the CLI loads a
  file; an unset variable is a usage error before any load is sent;
  `$${env:NAME}` is the literal text.
- **Distributed runs, Sprint 4.** `brench run --agents` draws the live
  dashboard (merged exact percentiles plus a row per agent with status, rate,
  errors, p99 and clock offset) and writes `--share-dir`. TCP agents speak TLS
  1.3 by default with a self-signed certificate whose SHA-256 fingerprint the
  agent prints and the controller pins (`--agent-fingerprint` or
  `host:port#sha256:...`); the token is sent only after the pin checks out.
  Plaintext needs `--insecure` and `--agent-insecure`. Agent protocol v2:
  progress messages carry histogram increments; a version mismatch is refused
  with a clear error; handshake timeout and message size caps.
- **Connection pacing.** On Windows, new connections are paced by default (a
  burst of 50, then 500/s; Linux and macOS are unpaced unless asked, after a
  Linux re-measurement found no refusals there and a cost in concurrency;
  `--max-dials-per-sec N`, `0` for no limit, `maxDialsPerSec` in a config
  file or the API, where `-1` is no limit) so a pool that grows after a stall
  cannot overflow the target's accept queue ("connection refused" on Windows,
  which queues about 200). The wait counts in latency. `vs`, both gate modes,
  `serve`, `mcp` and distributed agents honour it; `run --agents` splits it
  across agents. `brench doctor` explains the Windows accept queue.
- **"Did you mean" for flags and commands.** `--concurency` suggests
  `--concurrency` in every command (including `--agents`, `--agent-fingerprint`
  and the TLS agent flags); bad values name the flag and the kind expected.
- **Site generator.** `go run ./scripts/sitegen` renders `site/docs/` (guides,
  tutorial, case studies, reference pages) from the Markdown in `docs/`;
  `-check` fails on a stale page or a broken link, and CI runs it.

- **Honest engine.** Every request is recorded in an HDR histogram (p50 to
  p99.9 plus the exact max, no sampling). Two load models, clearly labelled:
  fixed concurrency (closed loop) and fixed rate (`--rate`, open model) that
  measures latency from each request's intended send time, so coordinated
  omission is corrected. Warmup is run and excluded. Dropped requests, per-second
  windows and httptrace phases (DNS, connect, TLS, first byte) are reported.
  Sequence scenarios with extraction between steps.
- **CLI.** `brench run` (and the `brench <URL>` shortcut) with config files
  (YAML/JSON), assertions on p95/p99/p99.9/error rate/throughput, exit codes,
  `--json`, `--junit`, `--md` and a live one-line progress display.
- **Report schema v2**, documented in `docs/report-schema.md`. Schema 1 files
  from the original `api-benchmark` builds are still read.
- **`brench vs A B`.** Interleaved rounds, merged histograms per side,
  Mann–Whitney U test and bootstrap confidence interval, a one-sentence verdict;
  terminal, `--json` and `--md` output; `/api/compare` and `/ws/compare/{id}`.
- **`brench gate`.** Fails CI only on a statistically significant regression
  larger than `--max-regression` (default 10%); baseline files
  (`--save-baseline`); a composite GitHub Action (`action.yml`) with a cached
  baseline and one updated PR comment. Guide in `docs/ci.md`.
- **Interleaved gate.** `brench gate --baseline-target URL [--current-target URL]`
  measures the base and the PR build side by side in paired rounds
  (`--rounds`, default 8) and judges each metric on the per-round ratios with an
  exact Wilcoxon signed-rank test, so machine drift cancels out. A noise guard
  (`--max-noise`, default 20% CV of p50) reports "too noisy to judge" instead of
  passing (`--fail-on-noise` makes that exit 1). Sequential gates now warn about
  drift and default to a 25% threshold (10% interleaved). The GitHub Action
  gains `baseline-target`, `rounds`, `max-noise` and `fail-on-noise` inputs and
  `noisy`/`status` outputs; the example workflow builds and gates base and PR
  side by side. The `--json` report is documented in `docs/report-schema.md`.
- **`brench report` and `--share-dir`.** HTML report, SVG posters, OG cards,
  shields-style badges and Markdown from any saved run, comparison or LLM run;
  the same images from `/api/{tests,compare,llm}/{id}/{poster,og,badge}.svg`.
- **`brench llm`.** Streaming OpenAI-compatible chat completions: TTFT,
  inter-token latency, end-to-end latency and tokens/s over a concurrency sweep,
  knee detection, `/api/llm`. API keys are read from an environment variable and
  never stored or printed. A fake streaming server lives in `scripts/fakellm`.
- **`brench mcp`.** An MCP server over stdio with seven tools (run, compare,
  LLM benchmark, explain, list/get runs, regression check) for coding agents.
  Private targets need both the server flag and a per-call argument. Guide in
  `docs/agents.md`, project summary in `llms.txt`.
- **`brench agent` and `run --agents`.** Load from several machines over SSH
  stdio or TCP with a token, synchronized start with a clock-offset check, exact
  histogram merge, partial results labelled (exit code 3). Guide in
  `docs/distributed.md`.
- **Web UI** (`brench serve`, embedded, no build step): live per-second charts,
  honest final report with a coordinated-omission callout, printable HTML report
  laid out like the web report. Prometheus metrics at `/metrics`.
- **Web app v2.** A Compare view for `brench vs` results (side-by-side
  percentiles, ratio bars with confidence-interval whiskers, per-round dots,
  verdict), an LLM view (TTFT, inter-token latency and tokens/s against
  concurrency), one history for tests, comparisons and LLM runs, a share bar
  (download poster, OG card and badge, copy Markdown), keyboard shortcuts with a
  help dialog (`?`) and a command palette (Ctrl/Cmd+K), first-run hints and a
  collapsible run editor on narrow screens.
- **Live terminal dashboards** for `run`, `vs` and `llm` (`--live`, on by
  default when stdout and stderr are terminals; `--no-live` turns it off;
  monochrome with `NO_COLOR` or `--no-color`). Plain progress lines when the
  output is not a terminal. Not shown for distributed runs (`--agents`).
- **Verdict line** in the terminal report: one sentence on why p99 is what it
  is (queueing, generator lateness, falling behind the schedule, failures).
- **`brench doctor [URL] [--json]`.** Checks the machine before you trust a
  benchmark: build flags and version, CPUs and GOMAXPROCS, open-file limit,
  ephemeral ports, TIME_WAIT sockets, the measurement clock, power plan, and
  whether the target resolves and shares this machine or network. JSON schema `brench.doctor/v1`.
- **Docs for users and reviewers.** An examples cookbook (`examples/README.md`
  with runnable REST, SLO, vs, gate, LLM and MCP recipes), three case studies
  with real runs (`docs/case-studies/`), a first-benchmark tutorial and launch
  notes (`docs/launch/`), `docs/install.md`, `docs/performance.md` (the engine's
  own per-request cost), CONTRIBUTING, SECURITY and a code of conduct.
- **Website** in `site/` (landing page, docs, example gallery) with a GitHub
  Pages workflow.
- **Release tooling.** `brench version` and `/health` report version, commit,
  build date and Go version (stamped by `-ldflags`, with a fallback to the Go
  toolchain's build info for `go install`). goreleaser builds for
  Linux/macOS/Windows on amd64 and arm64 with checksums and SBOMs, a multi-arch
  image at `ghcr.io/samanx10/brench`, and Homebrew/Scoop manifests (published
  once the tap and bucket repositories exist). Install scripts
  `scripts/install.sh` and `scripts/install.ps1` verify the SHA-256 checksum.
  CI tests on Linux, macOS and Windows, runs the race detector, golangci-lint
  and govulncheck.

### Changed

- Markdown and JUnit name round trips, calls and messages; distributed
  progress and agent lines use the protocol's rate. Tiny latencies print
  0.003 ms (not 0.00300 ms) in the web UI and HTML report; the gRPC CLI
  line puts `--data` JSON on one line. Omission verdicts keep
  sub-millisecond values in ms ("0.629 ms", not "629 µs") and say "slow
  replies" on WebSocket and gRPC runs.
- Reference-tool comparison re-measured natively on macOS with the
  Sprint 8 engine (docs/case-studies/reference-tools.md).

- **Faster plain-HTTP path.** `http://` requests net/http would replay (GET,
  HEAD, OPTIONS, TRACE, or with an `Idempotency-Key`) go out on brench's own
  HTTP/1.1 connections, pooled across senders: about 48% less CPU per
  request and about 61 to 13 allocations per request on Windows (closed
  loop). Timestamps, httptrace phases and wire bytes are the same as through
  net/http (tests compare them); https, other POSTs, WebSocket and gRPC are
  unchanged. Steps with nothing templated reuse a prepared request.
- **One protocol vocabulary.** The terminal report (totals, load line,
  percentile hints, per-second row, omission block, verdict, `--quiet`
  line), the live dashboard, posters, cards, badges, vs reports, the HTML
  report and the web UI share one table (`internal/protowords`, mirrored by
  `protoOf` in the web UI): messages and msg/s for WebSocket, handshakes for
  connect, calls and calls/s for gRPC, and **round trips** for bidi streams
  (they were called calls).
- Renamed from `api-benchmark` to `brench` (module `github.com/samanx10/brench`).
  `/health` reports service `brench`; Prometheus metrics are `brench_*`
  (previously `api_benchmark_*`, update old dashboards). Requests now carry
  `User-Agent: brench/<version>` unless you set one.
- Throughput is reported per second window instead of a cumulative average.
- On Windows, latency, phases, pacing and LLM token timing use a
  `QueryPerformanceCounter` clock (0.1 µs steps) instead of Go's runtime clock,
  which moves in 0.3 to 1 ms steps there and read sub-millisecond latencies as
  0 ms. `BRENCH_CLOCK=runtime|qpc` forces a source; `brench doctor` reports the
  one in use. Explained in `docs/timing.md`.
- Building brench needs Go 1.27.5 or newer (`go.mod`, the Dockerfile and the
  CI floor job). Go 1.27.5 fixes standard-library vulnerabilities in net/http,
  HTTP/2, mime/multipart and encoding/json that govulncheck reported for 1.27.3.
- The container image is now distroless (`static-debian12:nonroot`) and has no
  shell; it no longer declares a Docker `HEALTHCHECK` (probe `GET /readyz`).
- CI: every GitHub Action is on its Node 24 major (checkout v7, setup-go v7,
  golangci-lint-action v10 with golangci-lint v2.16.0, goreleaser-action v7,
  docker actions v4, Pages actions v5/v6). The test matrix runs `go test
  -short` (with `-race` on Linux) and blocks; the full suite with real-network
  timing tests runs in a non-blocking `timing` job. The Pages workflow skips the
  deploy with a warning while Pages is disabled. Owner setup and the release
  checklist: `docs/maintainers.md`.

- Error messages name the value, the flag, the config field, any server cap
  and the fix. Config file errors give the line, the expected kind of value and
  a "did you mean" for misspelt fields. `brench serve` binds before it prints the
  URL and explains busy, reserved and invalid ports.

### Fixed

- Engines given the same TLS config (tests, embedders) no longer race on
  net/http's ALPN setup: each run clones it.
- A distributed agent whose start was delayed by the https probe numbers
  its windows from its real start.

- Scenario cookie jars now see `Set-Cookie` on redirects the client follows,
  and the followed request carries the jar's cookies.
- HAR multipart posts exported as `params` only are sent as multipart again.
- Distributed bidi `--stream-rate`: the agent table and
  `environment.agents[].rate` show the resolved schedule, not 0.
- The web live view shows a hand-typed bidi stream rate as a fixed-rate run
  (live snapshots carry the engine's `targetRps`); the fixed-rate tile shows
  completions against the target with "catching up" / "below target".
- Web and HTML reports, compare view, history, posters and cards no longer
  use HTTP words on WebSocket/gRPC runs; the HTML report names the gRPC kind;
  vs/llm pages no longer overflow a phone screen; the toast no longer
  swallows taps on Start.
- vs posters, OG cards and badges lead with the verdict's headline metric
  (not always p99); p-values print with two significant digits and are never
  rounded across 0.05 (`p = 0.053`, `p < 0.001`).
- The live constant-rate readout is labelled `completed` and names the
  target, so catching up after a stall no longer reads as overshoot.
- The `brench vs` table aligns by characters and sizes label columns to the
  terminal width.

- WebSocket subscribe runs no longer count one "timeout" per connection at the
  very end of a run (the read deadline sat exactly at the end on the wall
  clock while the run's end is on the measurement clock).
- The web UI's method discovery falls back to reflection v1alpha, as runs do.
- Comparisons of WebSocket and gRPC runs say msg/s or calls/s in their metric
  rows and hints, not req/s; the web UI's brand line is protocol-neutral.
- Stored and shared configs keep `.proto` file names only and drop
  `importPaths` and inline `descriptorSet` (serve history, `--json`,
  `brench share` and the share server).
- One service-time stall test (`p99 > 5x p50` and over 1 ms above it) is
  shared by the engine's omission verdict, the CLI verdict line and MCP
  `explain_result`.

- `brench gate` corrects for testing several metrics: only gated metrics can
  fail (`--metrics`, default `p50,throughput,errorRate`) and their p-values are
  Holm-adjusted together (`adjustedP`, `gated`, `options.gatedMetrics` in the
  JSON). In a seeded simulation of unchanged builds the false-fail rate fell
  from 6.7–8.6% to 0.4–1.4% while a 20% slowdown was still caught every time.
  Interleaved gates therefore need at least 7 rounds (default 8) and sequential
  gates 5 runs per side.
- A request still in flight when the drain grace ran out was recorded nowhere;
  it now counts as a failure `cut off at end of run`.
- A run stopped while it was still starting (`vs` stop, Ctrl-C right after
  start) could miss the stop and run its whole duration; found by `-race`.
- In a terminal of 60 columns or fewer the live dashboard wrapped every line
  and left each frame in scrollback; it now falls back to the progress line,
  which is cut to the terminal width.
- `brench llm` stored a level's `wallSeconds` rounded to milliseconds, so a
  very fast level could report 0 and an infinite tokens/s.
- Narrow terminals (down to 40 columns): the `vs` header and round lines, the
  llm progress line and the distributed header, warning and progress line no
  longer wrap; `scripts/ttycheck` knows the vs and llm report markers.
- A `vs` interrupted before both sides finished a round said "No finished
  rounds yet" next to a round row, and showed a 100% error rate for the side
  that sent nothing. The round is now marked "partial", the verdict says which
  side finished how many rounds, and a side with no requests shows n/a in the
  terminal, Markdown and web reports.
- A live view (the `vs` dashboard, agent progress) could read the engine's
  recorder while `Start` was still creating it; found by `-race` and fixed.
- The gallery's percentile table no longer clips its explanations at 375 px;
  case-study tables fit narrow screens.

- The coordinated-omission section no longer claims what a closed-loop tool
  "would report": service time is labelled "send to response", and a closed-loop
  tool typically reports less than both numbers. "No hidden queueing" now needs
  the two p99s within 10%, no request waiting for a sender, nothing dropped and
  no stall. A stall is blamed on the target only when time to first byte carries
  the tail; otherwise the report says the time went to the load generator
  (connection setup or CPU). Same wording in the terminal, Markdown, HTML and
  web reports and `brench mcp`'s explain tool.
- Tail latency was under-reported at fixed rates (coordinated omission) and
  percentiles were computed from samples; both are fixed by the new engine.
- Config files holding a second JSON object or YAML document are refused
  instead of silently ignoring the rest.
- `--json`, `--junit` and `--md` create missing parent directories.
- `brench llm` and `brench doctor` accept `--no-color` like the other commands.
- `brench gate`: a change of exactly `--max-regression` is no longer counted as
  a regression (floating-point edge), and the same fix applies to `vs`
  `--min-change`.
- `run --agents` refuses a `--max-in-flight` smaller than the number of agents
  (the cap used to be exceeded).
- Histogram decoding rejects bucket-count overflow and min > max (found by
  fuzzing); the MCP server's oversized-line marker can no longer be forged by a
  client.

### Security

- `brench serve` history (and every API response about a run) keeps
  WebSocket messages, expect texts and gRPC request data as their size only,
  as `--json` and share links already did; comparisons too. HTTP bodies are
  stored as before.
- Private, loopback and link-local targets are blocked unless
  `--allow-private` / `ALLOW_PRIVATE=true`. Sensitive headers are stripped from
  stored reports. See [SECURITY.md](SECURITY.md).
- Configs that arrive over the network never make brench read a local file:
  `POST /api/tests`, `POST /api/compare` and distributed-run agents refuse
  `grpc.protoset` (WebSocket and gRPC through the API take inline data and
  server reflection only), and the MCP tools take HTTP configs only.
- `--json`, `--share-dir`, `brench share` and the share server hide WebSocket
  messages and `expect` text and gRPC request data like request bodies (size
  only), and keep only the file name of a protoset path.
- `golang.org/x/net` v0.64.0 (GO-2026-7051, IDNA CPU use).

### Known limitations

- On Windows, timer wake-ups run about 0.3 to 0.6 ms late, so fixed-rate runs
  show a little more generator lateness than on Linux or macOS. Latency itself
  is timed with `QueryPerformanceCounter` (see `docs/timing.md`).
- Sequential `brench gate` (baseline files measured earlier) is still exposed to
  drift between the two measurements; prefer the interleaved mode in CI.
- Per-second percentiles of a distributed run were the worst agent's value (an
  upper bound) until the per-window histograms above; run-level percentiles
  were always exact.
- Controller and agents must run the same brench version (agent protocol v2).

[Unreleased]: https://github.com/samanx10/brench/commits/main
