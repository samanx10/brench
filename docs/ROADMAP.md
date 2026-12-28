# Roadmap

brench is young. This is the plan, in order. Items move to the README only when
they exist in the code; until then they live here. Dates are targets, not promises.

## Done

- **Sprint 1, honest engine and a truthful repo.** HDR histogram over every
  request, a `constant-rate` executor that measures from the intended send
  time, dropped-iteration counting, warmup excluded, per-second windows,
  httptrace phases, ordered scenarios, a coordinated-omission report; the CLI
  (`run`, `serve`, `version`, `--json`, `--junit`, `--md`, exit codes); the
  web UI built around the honest report.
- **Sprint 2, compare, share and reach.** `brench vs` (interleaved A/B rounds,
  Mann–Whitney U and a bootstrap CI), `brench report` and `--share-dir`
  (HTML report, poster, social card, badge, Markdown), `brench gate` and a
  GitHub Action, `brench llm` (TTFT, inter-token latency, tokens/s),
  `brench mcp` for coding agents, distributed runs with `brench agent` and
  `brench run --agents`, web UI views for comparisons and LLM runs, and a
  static site with docs and a gallery.

- **Sprint 3, hardening and release prep.** `brench doctor`, live terminal
  dashboards, an interleaved `brench gate` (paired rounds, Wilcoxon signed-rank,
  noise guard), honest coordinated-omission wording, a QueryPerformanceCounter
  measurement clock on Windows, version stamping, goreleaser, install scripts,
  CI on three OSes, fuzzing, case studies and an examples cookbook.

- **Sprint 4, distributed and quality.** Live dashboard, `--share-dir` and
  pinned TLS for distributed agents, a Holm-corrected gate over chosen
  metrics, connection pacing, "did you mean" for flags, a docs generator for
  the site, a full release snapshot and a terminal test harness.
- **Sprint 5, import and a green CI.** `brench curl`, `brench import har`
  and `brench import openapi` with `${env:NAME}` secrets, exact per-second
  percentiles across agents, pacing on by default only on Windows, CI green
  on Linux, macOS and Windows.
- **Sprints 11-17**, released together as v0.2.0: load shapes, client
  options, CI gates, metrics, test data, install, trends, config files and the
  dev loop, imports, a Go library, find and traces, live controls, a new site,
  and three rounds of bug hunting before release (see the CHANGELOG).
- **Sprints 6-10**: share links, HAR
  replay, WebSocket and gRPC, a faster HTTP/1.1 path, one reading of a result
  (`internal/insights`), `--slo`/`--stages`/TLS flags, a beginner path
  (`quickstart`, `init`, `doctor URL`) and a security audit. Details under
  Next.

## Next

1. **Release v0.2.0.** Owner steps first (see [maintainers.md](maintainers.md)):
   enable GitHub Pages (source: GitHub Actions), create `samanx10/homebrew-tap`
   and `samanx10/scoop-bucket` with the `HOMEBREW_TAP_GITHUB_TOKEN` and
   `SCOOP_BUCKET_GITHUB_TOKEN` secrets, optionally a ruleset on `main`. Then:
   check the live dashboards in a macOS terminal, measure pacing on macOS,
   `brew install` from the generated cask, rename the CHANGELOG section, tag
   `v0.2.0`, watch the release workflow and review the draft release.
2. **Launch.** Drafts are in [launch/](launch/): Show HN post, the
   coordinated-omission article, a short thread, a reviewer brief and a
   beginner tutorial; optionally a short launch film. Benchmarks for the
   launch posts rerun on a quiet Linux machine first.
3. **Sprint 6** (integrated on branch `sprint6`, not yet released), ranked by reach:
   - [x] **Share links.** `brench share` publishes a report and returns a URL
     whose preview is the social card; a self-hostable `brench share-server`,
     plus a static export for any host (`brench report --site`).
   - [x] **HAR replay that just works.** Tokens, ids and cookies from one
     response flow into later requests automatically (`extract` from
     headers, cookies and regexes; a cookie jar per virtual user).
   - [x] **WebSocket and gRPC load**, with the same honest latency model
     (`brench ws`, `brench grpc`; unary only, reflection or `--protoset`).
     Sprint 7: gRPC server/client/bidi streaming, `--proto` parsing,
     reflection v1alpha fallback, ws/grpc on distributed agents, web UI
     fields with method discovery, and a Streams panel in the reports.
   - [x] **Import gaps.** OpenAPI external `$ref`s and Swagger 2.0, curl `-F`
     multipart, URL globbing, `--variable` and `-K`, opt-in `${env:}` in
     `serve` and `mcp` (`--expand-env --env-allow`).
   - [x] **PNG export** of posters and social cards, in pure Go
     (`--png`, `--og-png`, `--share-dir`, share server).

4. **Sprint 7** (integrated on branch `sprint7`, not yet released):
   - [x] gRPC streaming (server, client, bidi), `.proto` sources, reflection
     v1alpha fallback (runs and the web UI's method discovery), distributed
     WebSocket and gRPC runs.
   - [x] WebSocket and gRPC in the web UI: protocol selector, fields, method
     discovery, protocol-aware web and HTML reports with a Streams panel.
   - [x] Share server operations: retention (`--max-age`, `--expires`),
     quotas, admin listing and delete, trusted proxies, PNG cache; badge PNG.
   - [x] Proof: macOS live view, pacing and clock checks; reference
     comparisons with oha, k6, vegeta, wrk2 and ghz.
   - [x] Terminal wording for ws/grpc percentile hints, the Sprint 6
     leftovers (`${env:}` in ws/grpc payloads, HAR redirects, OpenAPI by URL):
     done in Sprint 8.
   - [ ] Open: quiet-host rerun of the wrk2 batch.

5. **Sprint 8** (integrated on branch `sprint8`, not yet released):
   - [x] Importers: OpenAPI by URL, `pattern`/`uniqueItems`/XML bodies; HAR
     absolute `Location`, weighted-mode correlation, cookies on redirects,
     multipart `params`.
   - [x] WebSocket/gRPC: discovery with metadata, `${env:}` in payloads,
     live stream rows, sample outcomes, resolved bidi schedule on agents.
   - [x] Browser pass of the Sprint 7 UI: streaming methods in the forms,
     protocol words in every report, phone layout fixes.
   - [x] Engine: direct HTTP/1.1 path for replayable `http://` requests,
     about half the CPU per request (`BRENCH_HTTP_CLIENT=nethttp` to compare).
   - [x] One protocol vocabulary for every report (bidi counts round trips).
   - [x] Done in Sprint 9: re-measure against oha, wrk, k6, vegeta and ghz
     with the new engine (native macOS); the direct path for https (HTTP/1.1
     ALPN) and POST; stream rows in the distributed live view.
   - [ ] Open: wrk2 (closed loop and the second stall run) still needs a
     source build or Docker.

6. **Sprint 9** (integrated on branch `sprint9`, not yet released):
   - [x] Engine: the direct HTTP/1.1 path also takes `https://` (one probe
     handshake per host before the clock; HTTP/2 hosts stay on net/http) and
     every method with a body up to 64 KiB, with net/http's retry rule.
   - [x] HAR: a recorded redirect and its follow-up fold into one step
     (`--keep-redirects` to keep them apart); weighted steps wait for the
     values they use (`steps[].skipped`, shown in every step table).
   - [x] Distributed: agents send live stream counters, so `--agents`
     streaming runs show stream rows; protocol words in distributed lines,
     Markdown and JUnit.
   - [x] Proof: reference tools re-measured on the Mac (docs/case-studies/reference-tools.md).
   - [ ] Open: wrk2; Linux bare-metal numbers; a `brench run` flag to trust
     a self-signed certificate (HTTPS smoke still goes through the engine
     benchmark); cookie-only needs in weighted mode; net/http's wantConn
     hand-off in the h1 pool (new-connection counts differ). (Sprint 10
     closed the self-signed flag, `--cacert`, and cookie-only needs.)

7. **Sprint 10** (integrated on branch `sprint10`, not yet released): make
   results valuable and the first hour easy.
   - [x] One reading of a result (`internal/insights`): terminal, Markdown,
     HTML, MCP `explain_result` and the web UI show the same ranked findings,
     trust and next step; the API serves it (`insights`, `POST /api/insights`).
   - [x] `--slo` (CLI, config, web form, API/MCP via the engine), `--stages`,
     TLS and connection flags (`--cacert`, `-k`, `--http2`, `--proxy`,
     `--resolve`, ...), `-n`, `-o FORMAT|FILE`, CSV through one writer,
     `brench completion`, `brench grpc --list`.
   - [x] Beginner path: start screen, `brench quickstart`, `brench init`,
     `brench doctor URL` connecting once, glossary, recipes, web first-run
     guide with a built-in demo target and field help.
   - [x] Audit: 21 bugs fixed (serve cross-origin writes, DNS rebinding,
     credentials in history, LLM key exfiltration, OpenAPI local-file read,
     h1 Basic auth, dead-build gate pass, ...); CHANGELOG lists the
     behaviour changes.
   - [ ] Open: see "Sprint 10 remaining" in `.agents/board.md`.

8. **Sprint 11** (integrated on branch `sprint11`, not yet released): load
   shapes, client options everywhere, second audit, UX.
   - [x] Worker stages; `--seed` for template randomness; `-n` with any
     `--rate`; stages, `--seed`, `-n` and the TLS/connection flags across
     agents (exact interleaved shares).
   - [x] `tls`/`http`/`connection` in config files, the API, MCP and agents
     (safe subset), web Advanced > TLS & connection, server CSV endpoint.
   - [x] Second audit: 18 fixes (agent session slot, vs redaction, error
     kinds, exact small-n Mann-Whitney, ramp target, doctor guard, ...).
   - [x] Web live line, keyboard help, LLM run form; init wizard in a real
     ConPTY; reports re-wrap below 80 columns.
   - [ ] Open: see "Sprint 11 remaining" in `.agents/board.md`.

9. **Sprint 12** (integrated on branch `sprint12`, not yet released): test
   data, checks, CI, metrics export, install.
   - [x] Test data feeders (`--data`, CSV/JSON/text/inline, sequential,
     random, unique, per-worker; across agents) and response checks
     (`--check`, `checks` SLO metric), extract lists.
   - [x] CI: `run --baseline/--save-baseline/--fail-on-regression`, automatic
     GitHub summary, outputs and annotations, a general GitHub Action.
   - [x] Metrics export: Prometheus, OTLP, InfluxDB, textfile, Grafana
     example; serve `/metrics` uses the same names.
   - [x] Install: `version --check`, man pages and completions, safer install
     scripts, `--allowed-hosts`.
   - [x] Web: Test data and Checks in the run form; baseline table in the
     HTML and web reports.
   - [ ] Open: see "Sprint 12 remaining" in `.agents/board.md`.

10. **Sprint 13** (integrated on branch `sprint13`, not yet released): engine,
   safety, web, terminal.
   - [x] `-n` with `--stages`, `--max-rate` with worker stages (across
     agents: `stagecap1`), client CPU in the report and the
     `client-bottleneck` finding.
   - [x] Safety: config-file paths relative to the file, stored `caPem` as
     size and fingerprint, the `--proxy` private-address guard, proxy URLs
     through the API, MCP, agents (`proxy1`) and the web form, store change
     detection by content; LLM history without URL logins or keys.
   - [x] Web: Share or download menu on every report, Open a file, POST
     exports, LLM HTML report and CSV, compare warmup, Stop and What next.
   - [x] Terminal: word wrapping for errors and report prose, `brench help
     TOPIC`, grouped run help with tested examples, `--no-color` progress.
   - [ ] Open: see "Sprint 13 remaining" in `.agents/board.md`.

11. **Sprint 14** (integrated on branch `sprint14`, not yet released): safety,
   reports, terminal, release.
   - [x] Safety: URL template values escaped by place (`{{raw}}` to opt
     out), proxy guard re-resolution and failover, create-response
     redaction, LLM server limits, bounded uploads and saved setups.
   - [x] Reports: comparison HTML report and CSV, `brench llm -o csv|html`,
     live check counts across agents (`livechecks1`), brench CPU and agents
     in reports.
   - [x] Terminal: grouped ws/grpc/llm help, tested help links, TERM=dumb
     wrapping, doctor next steps, the `--allow-private` retry line.
   - [x] Release: https-only install scripts with tests, install.ps1 PATH
     fix, exact owner steps and a local release dry run.
   - [ ] Open: see "Sprint 14 remaining" in `.agents/board.md`.

12. **Sprint 15** (integrated on branch `sprint15`, not yet released): trends,
   engine, safety, CI.
   - [x] Trends: `brench history trend`, `run --history`, `report
     --history`, web History > Trends, `/api/trends`, the `trend` finding
     and the action's `history` input.
   - [x] Engine: dial phases and new-connection counts follow the
     connection (net/http counts match the server); faster install.ps1.
   - [x] Safety: URL templates that pick the host or define sub-templates
     refused, gate refuses ignored flags, agent reports validated, install
     scripts refuse redirects to http.
   - [x] CI: failing tests as annotations (`scripts/citest`), a shared-runner
     stress script, the Windows history lock race fixed.
   - [ ] Open: see "Sprint 15 remaining" in `.agents/board.md`.

13. **Sprint 16** (integrated on branch `sprint16`, not yet released): a
   developer's daily loop.
   - [x] Dev loop: one run history by default, `brench last`, `again`,
     `diff`, `history list|show|rm`, `--watch`, `--exec`, named benchmarks
     (`brench NAME`, `brench ls`), `--open`.
   - [x] Config: `./brench.yaml` discovery, environments, `baseUrl`, `vars`,
     duration strings, `--env-file`, `validate`, a JSON Schema, `--dry-run`,
     `--once` and `probe`.
   - [x] Imports: `.http` files, Postman, Bruno, MCP servers; HAR checks;
     request items and `--print-curl`; `init` templates and CI files.
   - [x] Go library: `bench` and `bench/brenchtest`.
   - [x] Statistics and control: SLO filters per step and status,
     `--abort-on-fail`, `vs --until-confident`, live load controls.
   - [x] Tracing: `--trace` exemplars, Server-Timing, Poisson and burst
     arrivals, once steps per virtual user.
   - [x] Insights: `brench find`, tail cause, Little's law, capacity, LLM
     goodput.
   - [x] Errors: connect check and early stop (exit 3), all-failed exit 1,
     template typos before the run, Content-Type sniffing.
   - [x] Web UI, docs and site: local targets from the page, percentile and
     heatmap charts, form in the address; troubleshooting, migration guides,
     recipes; site search, changelog, legal pages, feed, social cards.
   - [ ] Open: see "Sprint 16 remaining" in `.agents/board.md`.

## Later

- **`brench cloud`.** Short-lived spot instances in your own AWS account as
  agents, torn down after the run.
- **Public leaderboard** of reproducible benchmarks, each with its config,
  environment and raw report.

## Not planned

Stealth features, IP rotation, CAPTCHA or WAF bypasses, or anything else meant
for systems you do not own. brench stays a tool for testing your own services.

Ideas and pull requests are welcome; see [AGENTS.md](../AGENTS.md) for how
work is organised.
