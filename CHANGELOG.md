# Changelog

All notable changes to brench are recorded here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and the project uses
[Semantic Versioning](https://semver.org/). Before 1.0, minor versions may
change flags and the report format; the report carries `schemaVersion` so old
files stay readable.

## [Unreleased]

## [0.2.0] - 2026-12-28

The first release of brench under this name.

### Added (Sprint 17)

- `brench find` runs across distributed agents (`--agents`), in the web UI (a
  Find tab) and over MCP (`find_rate`); MCP `run_benchmark` takes `slo`,
  `abortOnFail` and `abortAfterSeconds`.
- `--allow-loopback` / `ALLOW_LOOPBACK`: allow only this machine
  (127.0.0.0/8, `::1`, `localhost`) without opening other private ranges.
- `brench serve`/`brench mcp` `--env-hosts`: `${env:NAME}` values are filled
  only into requests to the listed hosts (required with `--expand-env`);
  redirects to unlisted hosts are refused.
- Checks: `notMatches`; json checks and extract read `text/event-stream`
  bodies; checks and extract read gzip/deflate bodies; MCP sessions that expire
  mid-run are renewed and counted (`sessionRenewals`).
- Go library: `bench.LoadFile`, scenarios in `bench.Options`, and an API
  compatibility test for the semver promise.
- Imports: `.http` multipart and time variables, Postman/JetBrains assertions
  as checks, Bruno folder headers/auth and multipart, httpie-style nested keys
  and `field@file` uploads in request items, HAR skips preflight/blocked/cached
  entries (`--keep-*` to keep them), and faker variables (all 118 Postman
  `$random*`, JetBrains `$random.*`, REST Client `$dotenv`).
- Templates: `fake "KIND"` (100 kinds, seeded, example-only values),
  `randAlpha`, `randHex`, `randFloat`, `timestamp`, `now`, `localNow`.
- Web UI: undo for deleting runs and setups (server-side trash), an exact
  latency heatmap from per-second band counts, the `--until-confident` compare
  form, an optional "Stop after" request count.
- Reports count what used to be silent: bodies cut at the size limit,
  check templates that failed, extracts that found nothing, and requests the
  HTTP/1.1 path resent on a reset connection (`resent`), each with a finding.
- `-o` can be repeated; `last~N` run references; `-n` runs record their count
  (`test.config.requests`) so trends and gates compare like with like.

### Breaking and behaviour changes (Sprint 17)

- `--expand-env` without `--env-hosts` is a usage error (exit 2).
- Exit 2 instead of running: `vs`/`gate` with `--dry-run`/`--once`;
  `-d 0`, `duration: 0s`, `vs --rounds 0|1|2` (without `--until-confident`);
  YAML fractions in whole-number fields; YAML `yes`/`no` booleans; a check
  template typo; `*` in a json check path; a `{{.Vars.x}}` only a later step
  extracts; gRPC unknown method or bad `--data` (was 3); two outputs pointed at
  one file.
- `POST /api/tests`, `/api/find`, `/api/compare`, `/api/llm` refuse unknown
  keys with 400; stopping a finished run answers 200 with its status.
- `brench llm` exits 1 when every request failed.
- `equals: ""` means the empty string (it used to mean "exists").
- `-n` counts iterations without once (set-up) steps in a closed loop too.
- Help text fits 80 columns, also when piped.
- Comparison history, MCP report files and `--exec` logs are 0600; more
  secrets are redacted in the run log, reports and error messages; imported URL
  logins and signature headers become `${env:}` placeholders.
- Imported env names keep camelCase word breaks (`ADMIN_TOKEN`).
- The web UI deletes without a confirm dialog (Undo instead).
- Comparison CSV: `ratio_b_over_a` is now `median_round_ratio_b_over_a`
  (the median of per-round ratios), next to a new `merged_ratio_b_over_a`
  (b / a); `POST /api/compare` and MCP `compare_targets` refuse fewer than 3
  rounds before any load, as the CLI does.
- The API answers a wrong method with 405 and `Allow`; MCP sends no response
  to a cancelled call (the partial run is still saved to history).

### Fixed (Sprint 17)

Three rounds of bug hunting fixed more than 150 proven bugs, each with a test.
Among them: `vs --dry-run` and `gate --dry-run` sent the whole load; the gate
said PASS when it had too few runs to test; `-o a.json -o b.md` dropped a
file; checks read compressed bytes when `Accept-Encoding: gzip` was set;
sequence scenarios sent `<no value>` for a value a later step extracts;
`-n` with burst arrivals sent fewer requests than asked; a ramp's live target
and the Little's law warning ignored the ramp; rate advice counted requests
instead of iterations in sequence scenarios; an unbuildable later step
reported 292-year latencies; MCP ran two load tools at once; files with a
UTF-8 BOM or UTF-16 (Windows) failed to load; `--print-curl` could not send
uploads; OpenAPI arrays and objects were serialized wrong; `.http` Basic auth
was sent unencoded; the API capped a rate-only run at 10 in flight; the badge
stayed blue when the SLO failed; private IPv4 addresses in NAT64 form passed
the private-address guard; Markdown let HTML through in names.

### Added (Sprint 16)

- **A dev loop.** Every CLI run (`run`, `curl`, `ws`, `grpc`, `run
  --agents`) is saved to one run history that `serve`, `mcp` and `history`
  share. `brench last [-o text|json|md|html] [--open]` shows the newest run;
  `brench again [RUN] [flags]` repeats a run (flags you add override the saved
  ones) and compares it with the previous one; `brench diff [A] [B]` tests two
  runs against each other (per-second windows, Holm-adjusted); `brench history
  list|show|rm` (`brench history` alone lists). RUN is a short id, a prefix,
  `last` or `~N`. Saved command lines are redacted: secrets are never stored,
  and `again` asks for them. `--no-save` / `BRENCH_NO_SAVE=1` opt out;
  `MAX_HISTORY` caps the file (1000).
- **`--watch [PATHS]`** reruns on every change to the config, data, body or
  header files (or the paths given) with a compact before/now table;
  **`--exec CMD`** starts your server, waits until it answers (`--wait-for`,
  `--exec-timeout`), runs, and stops it (also for `vs`); **`--open`** opens
  the HTML report (`last`, `report`) or the UI (`serve`).
- **Named benchmarks**: a `benchmarks:` map in `brench.yaml`, run with
  `brench NAME` or `brench run NAME`, listed with `brench ls`.
- **Config files**: `brench run` with no URL uses `./brench.yaml` (`.yml`,
  `.json`) and says so; `-f -` reads stdin; `environments:` with `-e NAME`,
  `--env-file FILE` (dotenv, opt-in), `baseUrl`, `vars`, Go durations for
  `duration`/`warmup`/`rampUp`/`timeout`, `allowPrivate: true`, `$schema`;
  `${env:NAME:-default}` and `${env:NAME:?message}`; `BRENCH_ALLOW_PRIVATE=1`.
  `brench validate [FILE...]` (every environment, line numbers, did-you-mean),
  `brench schema` and a committed JSON Schema (`schema/brench.schema.json`;
  `init`, `import` and `curl --print-config` add the `yaml-language-server`
  line). `brench run --dry-run` prints the resolved config; `brench run
  --once` (`--debug`) and `brench probe URL` send one request (or one pass
  through the steps) with curl -v style output, timings, extracts and checks.
- **Imports and request shortcuts**: `brench import http` (JetBrains/VS Code
  `.http` files and their environments), `brench import postman` (v2.0/v2.1,
  `-e ENV`, `--folder`), `brench import bruno DIR`, `brench import mcp URL`
  (a weighted scenario over an MCP server's tools, set up once per virtual
  user). HAR imports get a status check per step and id suggestions.
  Request items: `brench run [METHOD] URL Header:value field=value
  field:=json param==value`, `brench :8080/x` for localhost, `brench POST
  URL ...`. `--print-curl` prints the resolved request and sends nothing.
  `brench init --template api|scenario|llm|ws|grpc` and `brench init ci
  github|gitlab|circleci|jenkins` (`--gate` for a PR gate).
- **Go library**: the public package `github.com/samanx10/brench/bench`
  (`bench.Run`, `bench.Compare`, results with `JSON()`, `EvaluateSLO`) and
  `bench/brenchtest` for `go test` (`Run(t, handlerOrURL, opts...)`,
  `AssertP99Below`, `AssertSLO`, `AssertNoRegression`, `BRENCH_REPORT_DIR`);
  `examples/go-test/`, docs/guide/go-library.md. Semver for both packages.
- **Statistics and control**: SLO filters `p99{step=login}<300ms`,
  `error-rate{status=5xx}<1%`; `--abort-on-fail` / `--abort-after D` stop a
  run on a clear SLO miss (exit 1, `aborted` in the report); `brench vs
  --until-confident [--max-rounds N]` stops when p99 is clearly different or
  clearly equivalent (alpha-spending looks). Live load controls: `+`/`-`,
  space and `q` in the `brench run` dashboard (`--no-keys`), `POST
  /api/tests/{id}/control` and buttons in the web UI; the report gets
  `controls`, `segments` and a "Load changes" table (terminal, HTML report,
  web report).
- **Tracing and arrivals**: `--trace` sends a W3C `traceparent` per request
  and lists the slowest and failed trace ids (`--trace-url` makes them
  links); Server-Timing headers are read automatically ("Server says");
  `--arrival poisson|burst:N` (seeded, `arrivalSeed` recorded); `once: true`
  scenario steps for per-user set-up (login, MCP `initialize`). `brench help
  tracing`, docs/guide/tracing.md. The web run form has Arrivals, Burst size,
  Send trace context and Trace link fields.
- **Insights**: `brench find` (the highest fixed rate that meets an SLO,
  doubling then binary search, USL fit); findings `tail-cause` (what the
  slowest 1% spent their time on, also a "Slowest 1%" line and chart),
  `littles-law`, `capacity` (USL over stages/ramp runs), `timer-jitter`,
  `server-timing`, `traces`; `brench llm --slo 'ttft<500ms,itl<50ms'`
  goodput per level.
- **Errors you can act on**: a connect check before every run, `vs` and
  `gate` (exit 3 in about a second with the reason; `--no-preflight`), an
  early stop when the first 3 s are all connection errors, template typos
  caught before the run (`{{.Data.nmae}}` suggests the column), body
  Content-Type sniffed (JSON, form, text) and taken from `-b @file`'s
  extension, plain verdicts for all-failed runs ("check the auth header"),
  `brench localhost:3000` suggests `http://` and the `:3000` shorthand.
  Aliases: `vs -d`, `serve --history`, `mcp --history`, `grpc -k`, `grpc
  --message`.
- **Web UI**: allow local targets from the page (`/api/local-targets`), an
  update check (`/api/version/check`), latency-by-percentile chart and
  heatmap (web and HTML report), the form in the address (`?config=`, secrets
  left out) and a per-tab draft, command palette jumps and recent runs, live
  controls.
- **Docs and site**: troubleshooting (every common message and the fix), brench
  in your project (task runners, hooks, compose, CI), migration guides from
  k6, vegeta, oha/hey/wrk and Locust/Artillery, 26 task recipes, dev loop,
  find, tracing; the site gains changelog, roadmap, security, privacy,
  accessibility, badges and licence pages, a 404, docs search, an Atom feed,
  sitemap, `llms.txt`/`llms-full.txt`, social cards and copy/share buttons.

### Breaking and behaviour changes (Sprint 16)

- **Exit 1 when every request failed**, or a `--check` failed on every
  response (was 0). Checks that fail on only some responses do not change the
  exit code.
- **Exit 3 before any load** when a target's port refuses, its name does not
  resolve or the connect times out, for `run`, `vs` and `gate` (both
  targets); and exit 3 with a partial report when the first 3 s of a run are
  all connection errors. `--no-preflight` restores the old behaviour.
- **Exit 2 for template typos** (`{{.Data.x}}` with no column x, `{{.Vars.x}}`
  no step extracts, a malformed action); they were sent as `<no value>` or
  literally. Applies to serve, MCP and agents too.
- **Body Content-Type is sniffed**: form and text bodies are no longer sent as
  `application/json` (CLI, config files, serve API, MCP). An explicit header
  still wins.
- **CLI runs are saved to the run history by default** (`--no-save`,
  `BRENCH_NO_SAVE=1`). The default history moved from `data/runs.json` in the
  current folder to `<UserConfigDir>/brench/runs.json` (mcp's old default); an
  existing `data/runs.json` in the folder is still used, with a note. Docker
  and compose set `STORE_PATH=/data/runs.json` and are unaffected. A running
  `serve` now sees runs other processes add or remove.
- **`--exec` allows a literal loopback target**: with `--exec`, a target on
  `localhost`, `127.x` or `::1` gets `--allow-private` added with a note,
  because brench started that server itself. Private LAN addresses still need
  the flag. (Pending the owner's decision; may be reverted before release.)
- `brench run` with no URL runs `./brench.yaml` when it exists (was "missing
  URL"); also `gate` and `run --agents`. `brench NAME`, `brench :8080/x` and
  `brench POST URL ...` run instead of "unknown command"; `brench run URL
  a=b` takes request items instead of "expected one URL".
- `brench history` with no subcommand lists runs (was help and exit 2).
- `duration`, `warmup`, `timeout`, `rampUp`, `baseUrl`, `vars`,
  `environments`, `allowPrivate` and `$schema` are valid config keys (were
  "unknown field"). `init`, `import` and `curl --print-config` output starts
  with a `# yaml-language-server` line; `brench import har` writes a `check:`
  per step (`--no-checks` for the old file) and prints `summary:` and
  `suggestion:` lines.
- `vs -d` sets the round length (was ignored). The vs "In short" amounts
  come from round medians (they used merged values and could contradict the
  verdict). vs text: `In short:` layout, ratio column named by the labels,
  `id` footer, padded round column. gate text: a headline, aligned table and
  ratios (`p50 20x (95% CI ...)`) instead of `+2152.3%`; JSON unchanged.
- **Once steps at a fixed rate**: in the open model, virtual users now start
  as the rate needs them (as k6's arrival executors grow their pool), and a
  new user runs its `once` steps before its first arrival, outside the
  schedule. Set-up requests take no arrival slot, are measured from their
  actual send, appear under their own step and count in the run's totals;
  every scheduled slot goes to the other steps. At 100 req/s against a fast
  server the login runs a handful of times.
- New findings may appear on existing runs: `tail-cause`, `littles-law`
  (closed-loop warning, lowers trust to medium), `capacity`, `timer-jitter`,
  `server-timing` (whenever the target sends Server-Timing); `stall` needs a
  p99 of at least 20 ms. A run against a target that sends Server-Timing gains
  a "Server says" section.
- Rates of 1,000 req/s and more print without a decimal.
- The web form's first run is 10 s at 20/s with a 2 s warmup (was 30 s at
  100/s with 5 s); the page address follows the form (`?config=`) and the tab
  (`?view=`); `/api/capabilities` has `localTargets`. `brench serve` prints a
  line when local targets are blocked.
- The site generator owns more files (changelog, roadmap, legal pages, search,
  sitemap, feed, `llms*.txt`, social cards, the footer of hand-written
  pages); `sitegen -check` also checks absolute site URLs.

### Fixed (Sprint 16)

- The run log redacted flags but not request items: `Authorization:...`,
  `password=...` and `token==...` would have been saved in
  `runs.commands.json`; they are now redacted and `brench again` asks for the
  full command.
- Once steps at a fixed rate: every early arrival landed on a new virtual
  user, so a 100 req/s login flow sent about 200 logins and no other step.
- The web live controls called the right endpoint only for rate runs; they now
  use `POST /api/tests/{id}/control`, have workers for closed-loop runs and say
  paused.
- The short-run finding suggested `-d 30s` for a run that ended on its request
  count; it now suggests a larger `-n`.
- Web Compare named the ratio B/A; it now uses the labels (`pr/main`) like the
  CLI. Copy CLI keeps `--arrival`, `--trace`, `--trace-url` and
  `--abort-on-fail`.
- `brench diff` printed its confidence twice.
- sitegen printed HTML comments as visible text and copied them into the
  Markdown copies and `llms-full.txt`.
- vs "In short" amounts could disagree with the verdict after a spike round.
- `brench help nope` missed the trends topic; `brench localhost:PORT`
  suggested `https://`.

### Added (Sprint 15)

- **Trends: "is my service getting slower?"** `brench history trend
  [TARGET|--name N] [--metric p99|p50|rps|errors] [--last N] [-o
  text|json|csv|md]` reads the run history as per-target series: runs are
  grouped by target and load shape, each step from one comparable run to
  the next is tested (the `--baseline` test over per-second windows,
  Holm-adjusted), and the reading says how long a streak has lasted and
  whether its last step was significant. A table, a sparkline and a
  narrow layout below 64 columns; `--latest` picks the target of the newest
  completed run; `--dir DIR` reads saved `-o json` results, baselines and
  history files; `brench help trends`; man page `brench-history.1`.
- **`brench run --history FILE`** (also `ws`, `grpc`, `curl` and `run
  --agents`) reads a history before the run and adds the redacted result to
  it afterwards (the `brench serve` format, under its lock, at most 1000
  runs); **`brench report FILE --history FILE`** adds the trend finding to a
  saved run's terminal, `--html` and `--md` reports.
- **Web History > Trends**: a target's runs as a chart with significant
  slowdowns marked and runs under another load shown apart, metric chips,
  last N, a reading banner, open any run, or compare any two (baseline table
  or side by side); deep link `#history/trends?target=&metric=&last=`.
- **`GET /api/trends`** (targets), `GET /api/trends?target=|name=&metric=&last=`
  (one trend) and `GET /api/trends/compare?a=&b=` (two runs, redacted);
  `Trend` documented in the report schema (additive).
- **`trend` finding** (warning or info): this run continues a worsening
  streak (2 or more steps) among the target's last 10 same-shape runs. Shown
  where the history is read: serve results and the WebSocket final frame,
  the HTML report of a stored run, MCP `run_benchmark`, `get_run` and
  `explain_result`, and `brench run --history`.
- GitHub Action **`history` input**: adds `--history FILE` to run, ws, grpc
  and curl and the target's trend (`brench history trend --latest -o md`) to
  the job summary; docs/guide/ci.md has the `actions/cache` recipe.
- CI: `scripts/citest` runs `go test -json` and turns every failing test into
  an annotation readable through the check-runs API (all `go test` steps use
  it); `scripts/ci-stress.sh` reruns the suite in a CPU-limited container like
  a shared runner; docs/maintainers.md "CI notes".

### Breaking and behaviour changes (Sprint 15)

- **`brench gate` refuses the run flags it used to ignore**: `--junit`,
  `--share`, `--share-dir`, `--live`, `--no-live`, `--metrics-*` and
  `--history` (one message); its completions drop them and list gate's own
  `--baseline` and `--save-baseline` again.
- **URL templates**: a template before the path (scheme, host, port or
  login) gets a refusal that says why and what to do instead (it was a parse
  error); `{{define}}`, `{{template}}` and `{{block}}` are refused in URLs
  (their output skipped escaping). Bodies and headers keep them.
- `brench import` never puts a variable in a URL's host or port.
- **Distributed: the controller validates what agents report.** Check counts
  and data use are held to the checks and data sources of the config each
  agent got (controller's names, counts >= 0); agent text (errors, notes,
  columns, phase, environment, version) is cleaned of control characters and
  bounded; at most 64 error kinds per agent (the rest under "other kinds")
  and 64 status codes (0-999); result steps only the config's; samples at
  most 5,000.
- `brench llm`'s terminal header and live view show the base URL redacted,
  like its written files.
- The closed-loop verdict names a rate to rerun with ("--rate 46 shows it")
  instead of "--rate N".
- **install.ps1 is faster**: it extracts only `brench.exe` (ZipFile, not
  Expand-Archive) and retries a copy blocked by antivirus for up to 5 s. It
  follows redirects itself and refuses one to plain `http://` (Windows
  PowerShell 5.1 followed it), and refuses a tag with a trailing newline.
- install.sh with wget (no curl) throws away a download redirected to plain
  `http://`, with "redirected to plain http"; its API fetch no longer hides
  curl's error.
- History saves on Windows: when another process holds `runs.json` for more
  than 1 s, a save returns "reading the history before saving: ..." instead
  of writing over runs it could not read (the run stays in memory and the
  next save writes it).

### Fixed (Sprint 15)

- **net/http new-connection counts now match the server.** A connection
  dialled for one request and handed to another (net/http reports it as
  reused) was never counted as new and its DNS, connect and TLS samples were
  dropped; on the net/http path the count was 2-4x too low (measured with
  `BRENCH_HTTP_CLIENT=nethttp` against an HTTP/1.1 server). Baselines taken before this change show the jump. Dial
  phases now follow the connection to the first request that uses it.
- Two brench processes sharing a history on Windows could lose runs: a lock
  file pending deletion read as "no lock".
- `brench grpc --help` and `brench llm --help` examples fit in 80 columns.
- Flaky tests under CPU starvation (dial-phase, cross-process store,
  identical-target comparison, keep-alive connection count, the fake LLM
  server's TTFT), a test-only race in the access-log test, and a pipefail
  race in the gate comment script (`scripts/gate/comment.sh`).

### Added (Sprint 14)

- **Comparison HTML report and CSV**: `brench vs -o
  html|csv|csv:metrics|csv:rounds|FILE.ext`, `--html`, `--csv` (`FILE.rounds.csv` for the rounds); `GET
  /api/compare/{id}/report.html` and `/csv?kind=metrics|rounds`; `POST
  /api/report.html` and `/api/csv` take a comparison too. The web Compare
  view gets **Open report**, HTML report, CSV and Rounds CSV in its menu, and
  brench CPU per side.
- **`brench llm -o csv`** (and `-o json|md|html|text`, `-o FILE.ext`,
  `--html`, `--csv`), the same report and per-level CSV as the server.
- **Live checks across agents**: agents stream their check counts and data
  use (capability `livechecks1`), so a distributed `--prometheus` scrape,
  the live dashboard and the plain progress line (`checks 98.50% passed (12
  failed)`) show them during the run, not only at the end.
- **brench CPU and an Agents table** in the web and HTML reports' setup.
- Template functions `pathescape`, `queryescape` and `raw` (see below).
- Grouped help for `ws`, `grpc` and `llm` (Basics, Load shape, Output,
  Safety; ws/grpc name the run flags they refuse); `brench help` lists the
  help topics and a "New here?" line; a test checks that every docs path and
  `brench help X` named in help exists.
- After the private-address refusal, `brench run` prints the same command
  with `--allow-private` under "If the server is yours:".
- `brench doctor` says what to do next and wraps on a terminal; the
  closed-loop coordinated-omission section suggests a concrete `--rate`
  (about 70% of the throughput reached).
- install.sh / install.ps1 tests against a fake GitHub release (dry run,
  upgrade, PATH consent, tampered archive, plain http, bad tag), and an
  action install test; `docs/maintainers.md` lists the exact owner steps and
  a local no-publish dry run of the release.

### Breaking and behaviour changes (Sprint 14)

- **Values in URL templates are escaped by place.** A value in a path
  segment is path-escaped (`/` becomes `%2F`), a value in a query key or
  value is query-escaped (`Ann Lee` -> `Ann%20Lee` in the path,
  `shoes & socks` -> `shoes+%26+socks` in the query); scheme, host and
  fragment are left as written. A config that puts URL syntax in a value (a
  whole query string `a=1&b=2`, several path segments `items/42`) needs
  `{{raw .Data.x}}`. Actions that already pick an encoding (`urlquery`,
  `pathescape`, `queryescape`, `relpath`, `slice`, `raw`) are left alone;
  bodies, headers and checks are not escaped. `brench import` writes
  `{{raw .Vars.x}}` where the recording sent a value escaping would change.
- The `--proxy` guard re-resolves each target every 30 s and checks every
  address again (a move to a private address is refused); when the proxy
  cannot open a tunnel to one address it tries the next checked one.
- `POST /api/tests` answers with the config redacted like history (headers,
  proxy login, URL secrets, `caPem`).
- `POST /api/llm` and MCP `benchmark_llm` keep the server's limits: no level
  above `MAX_WORKERS` streams, and a `requestsPerLevel` sweep stops at
  `MAX_DURATION` (status `cancelled`, the error names the limit).
- `POST /api/insights`, `/api/csv` and `/api/report.html`: at most 4 uploads
  are read at once; more get `503` with `Retry-After: 1`.
- Saved setups (`/api/profiles`): each at most 1 MiB (413) and all together
  at most 8 MiB (409); the web page shows the server's refusal and keeps
  nothing in the browser.
- `brench report --html` and `--share-dir`'s `report.html` write the full
  comparison and LLM reports (the poster-style HTML page is gone); file
  names follow one rule (`brench-<name|id>`, `brench-llm-...`,
  `brench-vs-<A-vs-B>`) in the server and the web UI.
- `brench llm` output files (JSON too) strip a base URL's login and key.
- `brench vs` refuses `--junit`, the metrics exporters and `--metrics-*`
  (they were ignored before).
- Distributed capabilities are now `proto1, stages1, conn1, seedcount1,
  data1, stagecap1, proxy1, livechecks1`; older agents still run (their
  check counts arrive at the end and the live counts are marked partial).
- `brench gate`'s load warning names the load model (`closed loop, 4
  workers`) instead of `executor=closed ... rate=0`.
- TERM=dumb terminals get word wrapping (at 79 columns, no redraws); a token
  too long to wrap (a URL, a path) gets a line of its own instead of being
  split.
- install.sh / install.ps1 download over https only (`BRENCH_ALLOW_HTTP=1`
  is for tests) and refuse tags that are not `vX...`.

### Fixed (Sprint 14)

- A proxy that answered CONNECT with a non-2xx status crashed brench (nil
  connection closed).
- install.ps1 wrote the user PATH back expanded, freezing entries such as
  `%USERPROFILE%\AppData\Local\Microsoft\WindowsApps`; it now keeps the raw
  `REG_EXPAND_SZ` value.
- serve access log lines said `rid=<nil>` (middleware order).
- `compose.yaml --profile monitoring`: the Prometheus target was down (403
  from the Host guard); `ALLOWED_HOSTS=loopback,brench`.
- The release workflow ran the timing tests CI keeps non-blocking; it runs
  `go test -short` like the required checks.
- The data-exhausted note read "ended after 0.0 s" for a short run; it now
  says milliseconds (or "as the measured window started").
- `brench doctor` timed its probe with the wall clock ("connected in 0 ms" on
  Windows) and printed "1 warning(s)"; quickstart's meaning column and
  init's comments were misaligned; `init -o -` told you to run a file it had
  not written.

### Added (Sprint 13)

- **`-n` with `--stages`**: rate stages end after N scheduled requests (a
  count above the stages' total is refused with that total); worker stages
  end at N or when the stages end, whichever comes first. Across agents too.
- **`--max-rate` with worker stages** (or `requestsPerSecond` next to worker
  stages in a config): one limiter caps the running workers; split like a
  rate across agents (`stagecap1`). With rate stages it is refused.
- **Client CPU**: `environment.clientCpuPct` and `agents[].clientCpuPct`
  (brench's own CPU over the measured window, against the CPUs it may use,
  so a capped container reads as saturated); terminal footer `brench CPU N%`,
  agent lines `cpu N%`, HTML report environment row. The `client-bottleneck`
  finding now uses the measured value (above 85%) and replaces the
  timing-based guesses.
- **Help topics**: `brench help stages|slo|checks|data|metrics|baseline`,
  "did you mean" for an unknown topic, topics in the completions and in
  `brench.1`; run help grouped (Basics, Load shape, Test data and checks,
  Advanced: TLS, Advanced: connection, Thresholds, Baseline, Output, Safety);
  every Examples line is parsed by a test.
- **Web**: one **Share or download** menu on run, comparison and LLM reports;
  History **Open a file…** (run, comparison or LLM JSON, not saved);
  `POST /api/csv` and `POST /api/report.html` export a result the server
  does not hold; LLM runs get an HTML report and CSV
  (`GET /api/llm/{id}/report.html`, `/csv`); comparisons get What next;
  Compare shows warmup (`compare.Progress.warmup`), can be stopped and offers
  the demo target; the LLM view says why streams failed and resumes a
  running sweep after a reload; Advanced > Proxy field.
- **Proxy for the API, MCP, agents and the web form**: a `connection.proxy`
  URL is accepted remotely (`env` stays local only); agents need `proxy1`.

### Breaking and behaviour changes (Sprint 13)

- Paths in a config file (`tls.caFile/certFile/keyFile`,
  `grpc.protoset/protoFiles/importPaths`, `data.file`) are relative to the
  config file, not the working directory (flag paths stay relative to the
  working directory). `protoFiles` without `importPaths` import from the
  config's directory.
- Stored runs keep an inline `tls.caPem` only as
  `[redacted: N bytes, sha256 <16 hex>]` (older stored runs are redacted on
  read); a config that sends the placeholder back is refused, and the web
  rerun asks for the CA again.
- With `--proxy URL` and without `--allow-private`, brench resolves each
  target itself, refuses private addresses and gives the proxy only the
  checked IP. A name that only the proxy can resolve now fails as a DNS
  error. `--proxy env` is not guarded this way and stays local only.
- `run --agents --proxy URL` sends the proxy to the agents (each applies the
  guard under its own `--allow-private`). Agents need the same version:
  capabilities are now `proto1, stages1, conn1, seedcount1, data1,
  stagecap1, proxy1`; an older agent is refused for a capped worker-staged
  run (`stagecap1`) or a proxied run (`proxy1`) with a message naming its
  version.
- Errors, notes and report prose wrap on words at the terminal width (pipes,
  files and CI are never wrapped); `--baseline` is a report section before
  "What this means".

### Fixed (Sprint 13)

- `--proxy` bypassed the private-address guard (the dialer only saw the
  proxy).
- History writes: another writer's save of the same size in the same clock
  tick looked unchanged and could be erased; change detection now uses the
  file's SHA-256 under the lock.
- LLM history (`llm-runs.json`, `/api/llm`, MCP `benchmark_llm`) kept a base
  URL's login and `api_key`; it now keeps the redacted URL (old runs are
  redacted on load).
- `--no-color` was ignored by the progress bar; distributed narrow progress
  line overlap; "1 agents"; `brench init` keeps arrow-key escapes out of
  answers and explains end of input.
- Web Compare read the wrong progress fields and said "Starting…" for the
  whole comparison; the History toolbar overflowed at 375 px.
- The baseline load-difference note said `rate=0` for a closed loop; it now
  names the load model ("closed loop, 4 workers").

### Added (Sprint 12)

- **Test data**: `--data users.csv` (CSV, TSV, JSON, text) or `data:` in a
  config feeds `{{.Data.column}}`; `--data-mode sequential|random|unique|per-worker`,
  `onEnd: wrap|stop` (the run ends, `completed`, when rows run out). Steps
  have their own `data`. Distributed runs deal the rows to agents
  (`data1`). Reports keep only the source name, row count, columns and use
  (`data[]`), never values. API, MCP and the web form take inline rows (up
  to 10,000 / 1 MiB); `data.file` is refused remotely.
- **Response checks**: `--check status=2xx`, `json=data.id`, `contains=...`,
  `header=Name~text`, `max-ms=500` or `check:` in a config (per step too);
  counted per check (`checks[]`), shown in the terminal, Markdown, JUnit,
  HTML and web reports; SLO metric `checks` (`--slo 'checks>99%'`).
  Extract lists (`items[*].id`, `{{randItem .Vars.ids}}`).
- **Baselines in CI**: `run --save-baseline FILE`, `--baseline FILE`,
  `--fail-on-regression 10% | p99:10%,rps:-5%` (exit 1 on a regression;
  Mann-Whitney over per-second windows with Holm); `baseline` in the report,
  a comparison table in the HTML and web reports and a `baseline` finding.
- **Automatic CI output** in GitHub Actions: Markdown appended to
  `$GITHUB_STEP_SUMMARY`, `p50_ms`, `p99_ms`, `rps`, `error_rate`,
  `slo_pass`, `checks_pass_rate`, `baseline_regressed`, ... in
  `$GITHUB_OUTPUT`, `::error` annotations; `--github-summary FILE`,
  `--no-ci-output`, `BRENCH_CI_OUTPUT=off`. The GitHub Action runs any
  brench command, downloads a verified release and uploads the reports.
- **Metrics export**: `--prometheus ADDR` (`/metrics` during the run,
  `--metrics-linger`), `--otlp URL`, `--influx URL`, `--metrics-label`,
  `--metrics-buckets`, `brench report --prometheus-textfile`; `brench_*`
  families include `brench_checks_total{step,check,outcome}` and test-data
  rows used/exhausted. `examples/grafana/` dashboard with Prometheus compose.
- **Install**: `brench version --check` (opt-in release check) and
  `--json`; man pages and shell completions in the archives and the
  Homebrew cask (`scripts/mangen`); install scripts with `--dry-run`, opt-in
  `--sudo` and PATH changes only with consent.
- Web run form: **Test data** (pasted CSV rows, order, when rows run out,
  columns to keep) and **Checks** sections with Ctrl+/ notes; Copy CLI emits
  `--check` (inline rows point at the config file).

### Breaking and behaviour changes (Sprint 12)

- `brench serve`'s `GET /metrics` now publishes the same families and labels
  as `brench run --prometheus` (`brench_requests_total{outcome="ok|failed",protocol,run?}`,
  `brench_latency_seconds` histogram, quantile gauges, `brench_checks_total`,
  ...) plus a `test_id` label. The old series
  `brench_requests_total{test_id,status="success|failed"}`, `brench_rps` and
  `brench_latency_ms{quantile}` are gone: update dashboards and alerts.
- `--allowed-hosts` / `ALLOWED_HOSTS` (new) refuses other `Host` names on any
  listener; the container images set `loopback`. On a loopback listener the
  list adds names and loopback names keep working.
- The built-in `/demo` target answers this machine only (loopback, or the
  listener's own address), whatever `--allowed-hosts` and `--cors` allow;
  `/api/capabilities` names its URL (`demo.url`), which the web UI uses.

### Fixed (Sprint 12)

- `examples/data/users.csv` was hidden by the `data/` ignore rule, so
  `examples/data-login.yaml` and its test had no data in a clone.
- Generated man pages, completions and shell scripts are LF on every
  checkout (`.gitattributes`), so `mangen -check` passes in a Windows clone.

### Added (Sprint 11)

- **Worker stages**: `--stages 30s:10w,1m:50w,30s:0w` shapes a closed loop's
  concurrency (`Stage.workers`); windows carry the scheduled `workers`
  (JSON, CSV column, HTML and web in-flight charts), and a `workers` finding
  says whether latency rose and throughput kept up as workers were added.
- **`--seed` covers templates**: `randInt`, `randString`, `uuid`, `randItem`
  repeat per worker; `environment.seed` and the footer record it.
- **`-n` with `--rate`, any count**: the schedule sends exactly N measured
  requests and the window ends when request N+1 would be due.
- **Distributed**: `--stages` (rate and worker) run as interleaved shares, so
  the merged load is exactly the single-machine schedule (`stages1`);
  `--seed` (agent i gets seed+i) and `-n` (fixed-rate: interleaved shares of
  N slots; closed loop: split like workers) (`seedcount1`); the TLS and
  connection flags travel in the config (`conn1`).
- **TLS, HTTP and connection options in config files and the API**
  (`tls`, `http`, `connection` in TestConfig); the API, MCP and agents take a
  safe subset (inline `tls.caPem`; no files, client keys or proxy). Web UI:
  Advanced > TLS & connection with Ctrl+/ notes.
- `GET /api/tests/{id}/csv?kind=windows|steps`; the web CSV button uses it.
- Web live view: a plain-English live line (`live` in WS frames, from
  `insights.LiveStatus`); help buttons leave the tab order (Ctrl+/ opens a
  field's note); a **New LLM run** form; theme follows the system.
- `brench grpc --list` takes `--cacert`, `--cert/--key`, `--sni`, `--tls-min`;
  `brench init` writes commented `tls`/`http`/`connection` sections and names
  `--seed`; `examples/tls-connection.yaml`; `ttycheck script`.

### Fixed (Sprint 11)

- Second audit (`.agents/handoff/s11-recheck.md`): an unauthenticated TCP
  peer no longer holds an agent's session slot; `vs` targets' userinfo and
  query secrets are redacted (also in stored comparisons); error kinds no
  longer repeat server bytes (bounded); Mann-Whitney is exact for n <= 10
  with ties; a ramp reaching into the measured window lowers `targetRps`;
  doctor uses the run's private ranges and never contacts a private target
  without `--allow-private`; `--resolve`/`--connect-to` match the host case
  insensitively and a private destination or proxy is refused at start;
  printed commands are shell-quoted; an SLO on a run with no requests fails;
  saved setups follow `--store-path` and are capped; share-server limits key
  IPv6 by /64; Swagger 2.0 without `schemes` uses the document's scheme;
  `-o` may not overwrite the `-f` config.
- `environment.insecureTls` is set by the engine, so `vs`, `gate`, serve and
  agents record `-k` too; `vs` no longer misreads `-k`, `--http1` and other
  boolean run flags as taking a value.
- History writes hold a lock file across read-merge-rename (serve and mcp in
  two processes), use a unique temp file and retry a blocked Windows rename.
- `?code=503` (a number of up to three digits) is no longer redacted in
  history; OAuth and one-time codes still are. The LLM verdict writes
  "201 ms"; the live line's p99 uses the page's digits.
- `init` cancels cleanly on Ctrl-C and writes atomically; reports, vs and the
  start screen re-wrap on words below 80 columns.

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

[Unreleased]: https://github.com/samanx10/brench/compare/v0.2.0...HEAD
[0.2.0]: https://github.com/samanx10/brench/releases/tag/v0.2.0
