# Sprint board — Sprint 17: finish and harden for v0.2.0

Status 2026-12-28: **integrated on `sprint17`** and shipped as commit 15 on `main` with the CHANGELOG `[0.2.0]` section. Round 1: `s17/checks`, `import`, `find`, `web`, `lib`, `hunt-cli`, `hunt-engine`. Round 2: `s17/r2-cli`, `r2-engine`, `r2-import`, `r2-security`. Round 3: `s17/r3-envhosts`, `r3-surface`, `r3-fresh-cli`, `r3-fresh-web`, `r3-faker`, `r3-polish`. Handoffs: `.agents/handoff/s17-*.md` (each lists what it found but did not fix). Owner decision: `--expand-env` requires `--env-hosts`. Open after release: owner GitHub steps (`docs/maintainers.md`), the "found, not fixed" lists in the round-3 handoffs, `TestTraceExemplarsEveryPath` precondition under heavy local load.

# Sprint board — Sprint 16: a developer's daily loop

Status 2026-12-27: **integrated on local branch `sprint16`** (from `sprint15` `9cc6310`; Windows 11, Go 1.27.5). Not pushed, not tagged. Eleven workstream branches were cut from `9cc6310` and merged with `--no-ff` in this order: `s16/loop` (4ab34e9), `s16/import` (d639a2d), `s16/lib` (acd886f), `s16/webux` (f7f2871), `s16/docs` (102a94d), `s16/site` (a764b59), `s16/config` (33dfeb3), `s16/stats` (ea54d8a), `s16/insight` (63cb46d), `s16/trace` (178602d, with `s16/trace-mcp`), `s16/cliux` (054801d). Handoffs: `.agents/handoff/s16-*.md`. The landing page ("Lab" design) is merged onto `sprint16` by a separate builder after this integration.

| Workstream | State | What landed |
|---|---|---|
| loop | done | One default run history (`<UserConfigDir>/brench/runs.json`, old `data/runs.json` honoured) shared by run, serve, mcp and history; every CLI run saved with redacted command lines (`runs.commands.json`, `--no-save`); `brench last`, `again`, `diff`, `history list|show|rm`; `--watch`; `--exec`/`--wait-for`/`--exec-timeout` (run and vs); named benchmarks (`brench NAME`, `brench ls`); `--open`; `FileStore` re-reads a changed file (serve History is live) |
| import | done | `brench import http`, `postman`, `bruno`; HAR status checks and id suggestions; request items (`brench POST URL a=b`, `brench :8080/x`), `--print-curl`, `--show-secrets`; `init --template`, `init ci github|gitlab|circleci|jenkins` |
| lib | done | Public `bench` (Run, Compare, Result, ParseSLO) and `bench/brenchtest` (Run, assertions, Compare, `BRENCH_REPORT_DIR`); `Engine.SetLogger`; `examples/go-test/`; docs/guide/go-library.md |
| webux | done | Local targets switch (`/api/local-targets`), update check (`/api/version/check`), latency-by-percentile chart and heatmap (web and HTML), form in the address and per-tab draft, palette jumps, live controls UI, first-run preset fix, smaller first run |
| docs | done | troubleshooting, in-your-project, migration guides (k6, vegeta, oha/hey/wrk, Locust/Artillery), 26 recipes, sitegen drops HTML comments |
| site | done | sitegen owns changelog/roadmap/security/privacy/accessibility/badges/licence pages, 404, search, Atom feed, sitemap, `llms*.txt`, OG cards, footer; copy/share buttons; suggested robots.txt/security.txt |
| config | done | `./brench.yaml` discovery, `-f -`, environments + `-e`, `--env-file`, `baseUrl`, `vars`, duration strings, `allowPrivate`, `${env:X:-d}`/`${env:X:?m}`, `validate`, `schema` + `scripts/schemagen`, `--dry-run`, `--once`/`probe` (`Engine.Probe`) |
| stats | done | SLO `{step=,status=}` filters, `--abort-on-fail`/`--abort-after`, `vs --until-confident`/`--max-rounds`, live controls (engine `Control`, keys, `POST /api/tests/{id}/control`, `controls`/`segments`), vs "In short" from round medians |
| insight | done | Tail attribution (`phases.tail`), `tail-cause`/`littles-law`/`capacity` findings, USL fit, `brench find`, `scripts/target /cap`, LLM goodput (`--slo`) |
| trace | done | `--trace`/`--trace-url` exemplars, Server-Timing harvest, `--arrival poisson|burst:N` + `arrivalSeed`, `once: true` steps, agent caps `trace1`/`arrival1`/`once1`; `brench import mcp` + `scripts/fakemcp` (trace-mcp) |
| cliux | done | Template checks at plan time (exit 2), Content-Type sniffing, all-failed exit 1 with plain verdicts, preflight + early stop (exit 3), `timer-jitter`, gate/vs wording, flag aliases, `brench curl 'curl ...' flags`, help topic list |

Integration (sprint16 commits after the merges):
- Merge joins: import's bare-form dispatch after loop's named benchmarks (order: command, benchmark of ./brench.yaml, `:port`/`METHOD URL`, unknown); config's `configDoc` gained loop's `benchmarks` (each benchmark resolved through the same layer: environments, baseUrl, vars, durations), `schema` regenerated; trace's arrival positions and stats' live tails share `rateSchedule.atPos`; models union (`controls`, `segments`, `exemplars`, `serverTiming`, `aborted`); cliux preflight/early stop beside stats' keys and abort in run.go; one exit-code table. Generated files (site, packaging, schema, vs goldens) were regenerated, never hand-merged.
- `5372368` (found in review): the run log saved request items verbatim (`Authorization:...`, `password=...`, `token==...` in `runs.commands.json`); now redacted, `again` asks for the full command; unknown words suggest a benchmark name.
- `da26626`: sitegen also drops HTML comments from the Markdown copies and `llms-full.txt` (TODO notes leaked there).
- `3f2102b`: web live controls use the stats endpoint, have workers for closed-loop runs and say paused.
- `ec27111`, `b572e67`, `bb2898b`, `626ac64`, `4787e65`: short-run finding suggests `-n` for count runs; diff confidence once; web Compare ratio by labels and Copy CLI keeps `--arrival`/`--trace`/`--abort-on-fail`; examples/go-test keeps a generous p99; fakemcp test expects exit 1 (cliux semantics).
- `5279685`, `b492e67`, `1115755`: docs: all TODO(integrator) anchors filled, unified exit codes, findings list in report-schema.md.
- Phase 3 (coordinator decisions):
  - `3f0a5a9` (found in smoke): once steps at a fixed rate sent ~200 logins and no other step at 100 req/s (every early arrival landed on a new sender). Senders now start lazily for such plans (k6-style idle pool: one at the start, another only when an arrival is due and no sender is waiting or setting up); a new user runs its once steps before its first slot, outside the schedule. Tests: loadtest `TestOnceStepAtFixedRate` (weighted, sequence), dist `TestDistOnceStepsAtFixedRate`; config/tracing/import/Locust docs say how set-ups appear in the report.
  - `ee396f3`: vs and gate run the connect check on both targets (gate with a saved baseline: its one target); exit 3, same message; `--no-preflight` accepted by both (gate no longer refuses it). `TestPreflightVsAndGate`.
  - `e2d3033`: "Load changes" table in the in-page web report (as in the HTML report).
  - `dc289f5`: web run form Advanced: Arrivals (uniform/Poisson/bursts + size), Send trace context, Trace link; Run again and saved setups keep them.
  - `13d2e50`: `brench localhost:PORT` also suggests `brench :PORT`.
  - `--exec` loopback allowance kept (owner may veto); listed in the CHANGELOG behaviour changes.
- Docs: CHANGELOG (Added / Behaviour changes / Fixed, Sprint 16), HANDOFF, ROADMAP, this section.

## Sprint 16 verification

2026-12-27, Windows 11 (8 CPUs, Go 1.27.5), the machine shared with other builders (landing page work, a serve on 20720), so timing tests ran under load. Logs: `~\dev\brench-research\integrate\phase1.md`, `phase2.md`, `phase3.md`.
- Every phase: `gofmt -l` clean, `go vet ./...` clean, `schemagen -check`, `mangen -check`, `sitegen -check` (177 pages and files up to date, links ok).
- Full `go test ./... -count=1 -timeout 60m` after each phase. Phase 3 on `8c1382f` (with the docs below uncommitted): 34 ok, 3 FAIL: `bench` `TestCompare` (p50 6.8 ms vs 61.5 ms judged not significant: a starved machine), `internal/cli` `TestFindAgainstServer` (a fast target measured p99 273 ms at 40 req/s: starved), `scripts/sitegen` `TestSiteUpToDate` (the ROADMAP edit made during the run). Reruns alone: `bench -run TestCompare$` ok 8.8 s, `internal/cli -run TestFindAgainstServer` ok 10.9 s, `scripts/sitegen` ok after regenerating. Phases 1-2 had the same kind of timing flakes (`bench`/`brenchtest` TestCompare(Handlers), `examples/go-test`, `TestFindAgainstServer`), each ok alone (phase2.md). loadtest 257 s, dist 129 s, server 115 s, cli 254 s.
- New tests pass alone: `TestOnceStepAtFixedRate` (3 logins at 100 req/s against a fast server, every one of the 200 slots to the item step), `TestDistOnceStepsAtFixedRate`, `TestPreflightVsAndGate`, `TestUnknownHostPortHint`; existing once, constant-rate and control tests unchanged.
- Smoke, real binaries on 127.0.0.1:20540-20599 (scripts/target, fakellm, fakemcp, serve; all stopped by PID):
  - Phase 2: `validate` over benchmarks x environments, `run --dry-run -e staging slow`, `ls`, `again`, `diff`, `find`, `--abort-on-fail`, `vs --until-confident`, `--trace` exemplars and Server-Timing, `--arrival poisson`, `import mcp` against fakemcp, preflight on a dead port (exit 3 in about 1 s), all-failed exit 1 (see phase2.md).
  - Once steps, scenario login (`once`) + two weighted steps at 100 req/s for 4 s: before `3f0a5a9` 200 logins, 0 other requests; after: 8 logins, 203 + 197 other requests, 0 dropped, 400 slots + 8 set-ups = 408 requests. Closed loop (2 workers): 2 logins.
  - `vs` and `gate --baseline-target` with a dead side: `cannot connect to 127.0.0.1:20559: connection refused ... Nothing was sent. (--no-preflight skips this check)`, exit 3 for both.
  - `brench localhost:20551/`: suggests `brench http://localhost:20551/` and `brench :20551/`.
- Browser (Playwright, own tab, serve on 20550, target on 20551): run form Advanced with Bursts (5) + trace + trace link: the POST carried `arrival: burst:5`, `trace: true`, `traceUrl`; summary `burst:5 arrivals · trace context`; burst and trace link fields appear only when chosen; arrivals hidden for a concurrency run; after clearing the fields, Run again refilled all four and its POST carried them. A rate run changed from 40/s to 80/s at 3.5 s through `POST /api/tests/{id}/control`: the in-page report shows "Load changes" with `0–3 s rate 40/s 120 40.0 0% ...` and `4–8 s rate 80/s 320 80.0 0% ...`; no horizontal overflow at 375 px; 0 page errors. Screenshot `integrate\p3-segments-375.png`.

## Sprint 16 remaining

- [ ] Owner decisions: About page, contact email, socials and an AI-assistance disclosure for the site; robots.txt and security.txt need the site root (user-site repo or custom domain, docs/maintainers.md); `Host` header passthrough (Sprint 15 item: flags, config files, API and compare drop `Host`); `--exec` allowing a loopback target (kept; veto removes the rule in `internal/cli/runloop.go` and `cmd_vs.go`).
- [ ] `-race`: not run this sprint (no gcc on Windows, no Linux container pass). The lazy virtual-user pool, the live-control schedule (atomic pointer + change channel) and the tail buckets want `go test -race ./internal/...` on Linux or the Mac.
- [ ] MCP sessions are not renewed: a server that expires sessions mid-run shows 404s on tool steps (once steps do not re-run after they succeeded); `json` checks cannot read SSE bodies; no `notMatches` check.
- [ ] Library: `bench.LoadFile` (run a brench.yaml from Go), scenarios in `bench.Options`, an `apidiff` check for the semver promise.
- [ ] Imports: `.http` multipart and `$timestamp`, Postman scripts beyond set/status, Bruno folder-level headers and multipart, request-item nested keys and uploads; `init ci` GitLab/CircleCI/Jenkins files use `go install ...@latest` until a release exists and were not run on real runners.
- [ ] `find`: no `--agents`, no web UI or MCP tool; `littles-law` closed-loop warning never fired in a real run (unit-tested only).
- [ ] Live controls: not tried on `brench ws`/`grpc`; a rate set while paused records no event until resume; MCP `run_benchmark` has no slo/abort parameters; the live vs dashboard shows no look lines.
- [ ] Web: undo for deleting a setup or run; a loopback-only allow mode; an exact heatmap from per-second engine buckets (today sampled); no web form for `vs --until-confident`.
- [ ] `brench validate` does not warn about `{{.Vars.x}}` that no step extracts (the run does, exit 2).
- [ ] Open from Sprint 15: CI failures of the last push still to read via `citest` annotations; Homebrew/Scoop/action on real runners; serve reads history on change now (Sprint 15 item done by loop).

# Sprint board — Sprint 15: trends, engine, safety, CI

Status 2026-12-26: **integrated on local branch `sprint15`** (from `sprint14` `f1ef324`; Windows 11, Go 1.27.5; Linux parts in a `golang:1.27.5` container). Not pushed, not tagged. The four branches were cut from `f1ef324`; merged with `--no-ff` in this order: `s15/engine` (2b713f7), `s15/trends` (3c966dc), `s15/safety` (f10cc08), `s15/ci` (26a7b52). Handoffs: `.agents/handoff/s15-*.md`.

| Workstream | State | What landed |
|---|---|---|
| engine | done | Per-dial trace recorder (`phases.go` `dialRec`/`dialedConn`, `sender.pickTracer`, up to 8 tracers): DNS/connect/TLS and the new-connection count follow the connection to its first user, so net/http no longer drops a connection an abandoned dial pooled (counted as reused before: 2-4x too few new connections); h1 does I/O on the unwrapped conn (no CPU cost measured). install.ps1 extracts only brench.exe (ZipFile) and retries a locked copy for 5 s ("~1 min" not reproduced: 2-2.5 s per install; `TestInstallPs1` itself is the slow part). grpc/llm help examples within 80 columns. h1 wantConn hand-off: measured, not built (h1 wastes no dials; a limiter-aware variant is written up) |
| trends | done | `internal/trend` (targets, load shapes, per-step change + `baseline.Compare`, streak, reading), `brench history trend` (`--metric`, `--last`, `--latest`, `--dir`, `--history`/`--store-path`, `-o text|json|csv|md`, narrow layout, goldens), `run --history FILE` (ws/grpc/curl/`--agents` too; refused by vs and gate), `report --history`, `trend` insights rule (serve results/WS, stored-run HTML report, MCP), `GET /api/trends`, `/api/trends/compare`, web History > Trends (SVG chart, compare two, deep link), action `history` input, `brench help trends`, `brench-history.1`, docs/guide/trends.md, schema Trend section |
| safety | done | URL templates before the path get a clear refusal and `{{define}}`/`{{template}}`/`{{block}}` are refused in URLs (`checkURLTemplate`); engine renders a templated Host header (see the integration note: no input reaches it); import never templates a host; `brench llm` header/live view redacted; gate refuses the flags it ignored (`gateRefusedFlags`, completions from it); closed-loop verdict names a rate; controller holds agent reports to their config and cleans/bounds agent text (`internal/dist/agenttext.go`); install.ps1 `\z` tag check and https-only redirects (`Get-Https`); install.sh wget refuses http redirects; proxy 502 failover decided against (documented) |
| ci | done | `scripts/citest` (go test -json -> annotations; all ci.yml test steps), `scripts/ci-stress.sh`, maintainers "CI notes"; store lock: sharing violation / Access denied on a pending-delete lock = held, read retries, a save that cannot read returns an error (`lock_retry_test.go`); test hardening (cross-process store barrier, cut-short bounds, identical-target compare rerun, keep-alive connection count) |

Integration (sprint15 commits after the merges):
- Merges: engine, trends and safety merged without a conflict (git resolved `reading-results.md`, `install.ps1`, `internal/store/store.go`, completions and man pages); `sitegen -check` and `mangen -check` clean after each, nothing regenerated by hand. install.ps1 keeps engine's ZipFile extract and copy retry and safety's `Get-Https` and tag check. trends' `history` in `runOnlyFlags` flows into safety's `gateRefusedFlags`, so gate refuses `--history` and its completions drop it.
- `990682a`: gate's help and cli.md list `--history` among the refused flags.
- `bcf455e`: golangci-lint staticcheck QF1001 in ci's `runner_test.go` change.
- `d65ee69`: shellcheck SC2337 in `scripts/gate/comment.sh` (pre-existing, newly reported): `grep -q` reads `< <(head -n 1 ...)` instead of a pipe under pipefail.
- `8cf9358`, `054445d` (found in smoke): CLI run ids are `cli-<unix nanos>`, so the 8-character short id was `cli-1798` for every CLI run in `history trend`, the web Trends table and `/api/trends/compare`. `trend.ShortID` (the end of a `cli-` id, the start of a UUID) is used by all three; the web's `shortRunId` is checked against it (`TestWebShortRunIDMatchesGo`, `TestShortIDTellsRunsApart`).
- `f4ae16f` (found by Linux `-race`): `TestAccessLogCarriesRequestID` (Sprint 14) swapped the default slog handler to a plain `bytes.Buffer` while an engine started by an earlier server test still logged: a test-only race; the sink is now locked.
- `fe58bbc`: config.md said a `Host` header may hold a template. The CLI (flags and config files, `cleanHeaders`), the API and compare all drop `Host` before the engine, so neither a templated nor a plain `Host` is ever sent (checked on the wire with base `f1ef324` and `sprint15`). The sentence now says `Host` is dropped; the CHANGELOG has no templated-Host line. Safety's engine change stays (tested in loadtest) for when `Host` is let through.
- `87e6da3` (found by `ci-stress.sh --cpus=1`): `scripts/fakellm` timed a token after its write and flush returned, so a CPU-starved server could log a later TTFT than the client measured (`TestKneeFromSaturatedServer`, pre-existing test); the time is now taken before the write.
- Docs: CHANGELOG (Added / Behaviour changes / Fixed, Sprint 15), HANDOFF, ROADMAP.

## Sprint 15 verification

2026-12-26, Windows 11 (8 CPUs, Go 1.27.5) plus `golang:1.27.5` containers (`git archive` of the commit unpacked in tmpfs, host module cache read-only, `GOPROXY=off`; `linux.sh` in the integrator scratchpad `s15-integrate\`):
- On `054445d`: `gofmt -l` clean; `go vet ./...` clean for windows, linux, darwin; golangci-lint 0 issues for GOOS=windows/linux/darwin (after `bcf455e`); actionlint 0 errors; shellcheck (`koalaman/shellcheck:stable`) on scripts/install.sh, scripts/action/{install,run}.sh, scripts/ci-stress.sh, scripts/gate/{comment,run}.sh clean (after `d65ee69`); `govulncheck ./...` no vulnerabilities; `go mod tidy -diff` clean; `sitegen -check` 54 pages up to date, links ok; `mangen -check` clean; cross-builds (CGO_ENABLED=0) linux/darwin/windows x amd64/arm64 OK. `87e6da3` (fakellm) re-linted and its package rerun.
- Package runs: after engine+trends (loadtest, cli, trend, insights, mcp, server, store, scripts/mangen, scripts/sitegen, root) ok; after safety (dist 98 s, loadtest, cli, importer, root; `TestInstallPs1` 6 subtests and `TestInstallPs1RefusesHTTPRedirects` PASS) ok.
- Windows full suite: run 1 through `go run ./scripts/citest -count=1 ./...` on `d65ee69`: 31 ok, exit 0 (citest works locally); run 2 `go test ./... -count=1` on `054445d`: 31 ok, exit 0. (A first attempt failed `TestActionInstall` with curl error 23 only because the integrator's shell exported `MSYS_NO_PATHCONV=1`; same on base `f1ef324`, passes without it.)
- Linux full `go test -race ./... -count=1`: on `d65ee69` 30 ok + server FAIL (3 `DATA RACE`, all in `TestAccessLogCarriesRequestID`, fixed in `f4ae16f`; server `-race -count=3` then ok); on `054445d`: 31 ok, 0 `DATA RACE`, exit 0. `TestInstallSh` (7 subtests) and `TestInstallShRefusesHTTPRedirects` (curl, wget) PASS in the container.
- `scripts/ci-stress.sh -c "1 2" -n 2` (short suite, `-p 4 -cpu 1,2`, GOMAXPROCS=4) on `054445d`: `--cpus=2` 31 ok, 0 failures; `--cpus=1` 30 ok, 1 FAIL `scripts/fakellm` `TestKneeFromSaturatedServer` (c=4 and c=8: brench TTFT p50 below the server's, because the server timed a token after its write+flush returned). Fixed in `87e6da3` (time taken before the write); `ci-stress.sh -c 1 -n 3 -p ./scripts/fakellm/`: `--cpus=1`, `-cpu 1,2 -count=3`: ok (110.6 s).
- Smoke, real binaries on 127.0.0.1:20100-20103 (scripts/target, a scratchpad counting server with HTTP + h1-only TLS and a settable delay, serve; all stopped by PID):
  - New connections vs the server's accept count, `-c 50 -d 3s` https, `BRENCH_HTTP_CLIENT=nethttp`, alternating: base `f1ef324` reported 19 / 20 new against 86 / 87 accepted; `sprint15` 60 / 60 against 69 / 71 (the rest are dials never used, not counted by design); h1 path 50 against 51 (50 + the probe).
  - `run --history hist.json` x3 at 5/10/20 ms (`-c 4 -d 6s`): the third run's terminal report and `--md` carry "p99 has risen 2 runs in a row, +216%"; the history holds no Authorization. `history trend --history` text (table, sparkline, reading "the last change was a real slowdown (p = 0.011, medium confidence)"), `-o md --metric p50`, `--latest` all right after `8cf9358` (before it every run read `cli-1798`).
  - `report run-20.json --history hist.json --html`: 79 KB, trend finding present; without `--history` absent.
  - `gate --history ... --baseline ...`: exit 2, "--history is a brench run flag gate does not use"; `vs --history`: refused.
  - `run 'http://.../x/{{define "a"}}z{{end}}{{template "a"}}'`: exit 2 with the {{define}} message; `run 'http://{{.Data.host}}/'`: the "scheme, host and port cannot come from a template" refusal.
  - `-H 'Host: {{.Data.vhost}}.example' --data v.csv` and `-H 'Host: fixed.example'`, h1 and net/http, base and sprint15: the server saw only `127.0.0.1:20101` (see `fe58bbc`).
  - serve on 20103 with that history: `GET /api/trends` lists the target (5 runs, 2 shapes); `?target=` reading and points; unknown target 404; `/api/trends/compare?a=&b=` a BaselineComparison (source names the run by its distinct short id after `054445d`). A run appended by `brench run --history` to serve's file while serve ran did not appear until serve restarted (remaining).
- Browser (Playwright, serve on 20103): deep link `#history/trends?target=...&metric=p99&last=10` opened History > Trends (the hash normalises to `GET+http...`), reading banner "p99 has risen 4 runs in a row, +363% ...", 6 runs with distinct ids, other-load run as a square; Compare on runs 1 and 6 rendered the older/newer baseline table. Screenshots in `scratchpad\s15-integrate\`: `trends-1440-light.png`, `trends-compare-1440-dark.png`, `trends-375-dark.png` (full page, compare table stacked), `trends-375-light.png`. No horizontal overflow (scrollWidth 1425 at 1440, 360 at 375). Console: 0 errors, 0 warnings.

## Sprint 15 remaining

- [ ] Host header: decide whether `-H 'Host: ...'` / `headers.Host` should be sent (vhost testing; curl sends it). Today flags, config files, the API and compare drop it; the engine already renders a templated Host per request and never changes where it connects.
- [ ] `brench serve` reads its history into memory: runs another process adds (`brench run --history` on serve's file) show in Trends and `/api/trends` only after serve's next save or a restart.
- [ ] CI: the failing test(s) of the 3bcc87f run are still unknown; after the next push read the `citest` annotations (`check-runs/<id>/annotations`) and reproduce with `scripts/ci-stress.sh -r`. Not simulated: elevated Windows runner, hosted-runner Defender, non-root Linux user. Full stress matrix (`-n 5`) not run.
- [ ] Engine: the limiter-aware h1 hand-off (s15-engine item 2) is optional; EngineLoopback on a quiet machine and `oha` were not run; `-race` on the Mac.
- [ ] Trends: every results/report read copies the whole store (up to 1000 runs) for the trend rule (not measured); `--latest` follows the newest completed run (after a failed CI run the summary trend is skipped); the action's `history` input has not run on a real runner; POST `/api/insights` reads the body alone (no history).
- [ ] Safety: the proxy guard still cannot be exercised end to end on one machine; escaping relies on text/template writing a TextNode in one `Write` (`TestURLTemplatesEscapeValues`); http:// through a proxy does not fail over on 502 (decided).
- [ ] Open from Sprint 14: Homebrew cask, Scoop, the action on GitHub runners, `version --check` against a real API and the multi-arch image push; GitHub Pages links in help; goreleaser draft-release ordering. Items done in Sprint 15: gate completions, grpc/llm help widths, closed-loop verdict wording, `brench llm` header redaction, install.ps1 speed, PSScriptAnalyzer (0 findings, s15-engine).

# Sprint board — Sprint 14: safety, reports, terminal, release

Status 2026-12-26: **integrated on local branch `sprint14`** (from `sprint13` `1331d55`; Windows 11, Go 1.27.5; Linux parts in a `golang:1.27.5` container). Not pushed, not tagged. The four branches were cut from `1331d55`; merged with `--no-ff` in this order: `s14/safety`, `s14/term`, `s14/release`, `s14/reports`. Handoffs: `.agents/handoff/s14-*.md`.

| Workstream | State | What landed |
|---|---|---|
| safety | done | URL template values escaped by place (`urlescape.go`: path segment -> `PathEscape`, query key/value -> `QueryEscape`, scheme/host/fragment as written; marker TextNodes, no extra allocations; `pathescape`, `queryescape`, `raw`; `brench import` writes `raw` where escaping would change a recorded value), create response of `POST /api/tests` redacted, proxy guard re-resolves every 30 s and fails over to the next checked address (CONNECT non-2xx crash fixed), `llm.CheckServerLimits`/`RunWithin` for API/MCP LLM runs, 4 result uploads at once (`bigPost`), saved setups 1 MiB each / 8 MiB in all, data note in ms, `TestEngineRecordsClientCPU` flake fixed; security pass of Sprints 12-13 (handoff table) |
| term | done | TERM=dumb wraps at 79, long tokens on their own line, gate/baseline load wording (`gate.LoadText`), ws/grpc/llm help grouped, `brench help` topics + "New here?", `TestHelpLinksExist`, quickstart/init alignment, doctor wrapping + Next line + `internal/clock` timing (`shortMs`), closed-loop CO section suggests `--rate` (`insights.NiceRate`), `--allow-private` retry line, help examples fit 80 columns |
| release | done | install.sh/.ps1 https only, `vX` tags only, install.ps1 keeps `REG_EXPAND_SZ` PATH entries; `install_test.go` (sh on Linux/macOS, ps1 on Windows) and `action_install_test.go` against a fake release; access log `rid` (middleware order), `compose.yaml` monitoring target up, release job `go test -short`, maintainers.md exact owner steps + local dry run (goreleaser snapshot, images, Grafana panels checked) |
| reports | done | Comparison HTML report and CSV (`server.RenderCompareReport`, `render.ReadVs`/`VsCSV`; GET routes, POST exports, `vs -o html|csv|csv:rounds`, web Open report + menu items, brench CPU per side), `brench llm -o csv|html|...` (written files redact the base URL), live checks/data across agents (`livechecks1`, `Engine.LiveChecks`, progress line, `metrics.FromDist`, TUI checks line), brench CPU + Agents table in web/HTML reports, one download file-name rule (Go `safeFileName` = util.js), vs refuses the metrics exporters/`--junit`, poster-page HTML writers removed, Save setup shows the server's refusal |

Integration (sprint14 commits after the merges):
- Merges: safety, term and release merged without a conflict (git resolved the overlaps; `sitegen -check`/`mangen -check` clean after each). reports conflicted in `internal/cli/cmd_llm.go` (term's grouped llm help vs reports' `-o`, `--html`, `--csv`: `-o` went under Output, `--allow-private` stays under Safety only), `docs/guide/web-ui.md` (saved setups: safety's 1 MiB / 8 MiB limits + reports' refusal sentence; POST exports: reports' Comparison body + safety's 4-uploads/503 sentence) and the generated `brench-llm.1` / `web-ui.html` (regenerated). Hello caps: `proto1, stages1, conn1, seedcount1, data1, stagecap1, proxy1, livechecks1`. Composition: `bigPost` still wraps the POST exports that now take comparisons; release's logging/request-id swap sits outside every route; the escaping applies to URLs only, so reports' outputs are unaffected.
- `41155b6`: `brench help data` says URL values are escaped by place and `{{raw}}` keeps URL syntax (term's topic predates safety's change).
- `df133a2`: docs/maintainers.md: the `main` ruleset (block force pushes, require a PR) is created only after the final pre-release force-push (`main` is rewritten on purpose until then), in the checklist and in section 4.
- `03eb146`: golangci-lint misspell flagged `C:\other` in release's new `install_test.go` (`\o` + "ther"); the PATH entry is `C:\tools`.
- `2b56d58` (found in smoke): a saved setup over 1 MiB got `400 invalid JSON: http: request body too large`, because the 1 MiB body cap fired before safety's 413 check. A body over the cap now gets `413` with the limit; `TestProfilesAreCappedInTotalSize` covers it (fails without the fix).
- `30b536b` (found in the browser pass): the Compare view called a comparison created through the API without `executor` "0 req/s fixed rate"; the engine runs it as a closed loop (an empty executor is fixed-rate only with a rate). It now reads "4 concurrent clients".
- Docs: CHANGELOG (Added / Behaviour changes / Fixed, Sprint 14; URL escaping first), HANDOFF, ROADMAP.

## Sprint 14 verification

2026-12-26, Windows 11 (8 CPUs, Go 1.27.5) plus a `golang:1.27.5` container (`git archive` of `30b536b` unpacked in tmpfs, host module cache read-only, `GOPROXY=off`; `linux.sh` in the integrator scratchpad):
- `gofmt -l` clean; `go vet ./...` clean for windows, linux, darwin; golangci-lint: 1 finding (misspell, `03eb146`), then 0 issues for GOOS=windows/linux/darwin; actionlint: 0 errors; shellcheck (`koalaman/shellcheck:stable`) on scripts/install.sh, scripts/action/install.sh, run.sh: clean; `govulncheck ./...`: no vulnerabilities; `go mod tidy -diff` clean; `sitegen -check`: 53 pages up to date, links ok; `mangen -check` clean; cross-builds (CGO_ENABLED=0) linux/darwin/windows x amd64/arm64 OK (C: had 29 GB free).
- Phase 1 package runs (baseline, cli, gate, importer, insights, llm, loadtest, server) ok after safety+term; after release: root package (`TestInstallPs1`, `TestActionInstall`; `TestInstallSh` skips on Windows) and server (`TestAccessLogCarriesRequestID`) ok.
- Windows full `go test ./... -count=1`: run 1 on `03eb146` 29 ok, exit 0; run 2 on `30b536b`: 29 ok, exit 0.
- Linux container on `30b536b`: gofmt/vet clean, full `go test -race ./... -count=1` 29 ok, 0 `DATA RACE` (first `-race` run for all four branches); `TestInstallSh` and `TestActionInstall` PASS there (-v).
- Smoke, real binaries on 127.0.0.1:19900-19910 (a python request-line logger, scripts/target, serve, scripts/fakellm, two `--insecure` TCP agents; all stopped by PID):
  - `'/users/{{.Data.name}}?q={{.Data.q}}' --data rows.csv` with `Ann Lee`/`shoes & socks` and `a/b`/`x#y?z`: the server saw `/users/Ann%20Lee?q=shoes+%26+socks` and `/users/a%2Fb?q=x%23y%3Fz`; `'/raw?{{raw .Data.qs}}&n={{.Data.name}}'` with `a=1&b=2`: `/raw?a=1&b=2&n=Ann+Lee` and `/raw?c=3&n=a%2Fb`.
  - serve: `POST /api/tests` with `user:pw@` and `?token=` in the URL, an Authorization header and a proxy login: the 201 response shows `http://redacted@...?token=redacted`, `[redacted]`, `http://redacted@...` (proxy). Six slow 400 KB uploads to `/api/insights` plus a `/api/csv` POST: 4 x 200, the rest `503` with `Retry-After: 1`. Saved setups: 8 x ~1000 KiB 201, the 9th `409 saved setups hold at most 8 MiB together`; a 1.2 MiB setup `400 invalid JSON` before `2b56d58`, `413 ... at most 1024 KiB` after.
  - `vs -d 4s -o vs.html --csv vs.csv`: 23.7 KB HTML, metrics CSV (header + p50 38.07x, p = 0.0022 ...); `-o csv:rounds` to stdout; `vs --junit`: "--junit is not available for vs"; `vs --prometheus`: exit 2.
  - `llm --base-url http://u:pw@127.0.0.1:19904/v1 -c 1,2 -n 6 -o csv` against fakellm (ttft 20 ms, itl 2 ms): 2 rows, 0 failed, TTFT p50 21.0/20.3 ms; `-o llm.json --html llm.html`: `baseUrl` `http://redacted@...`, no `pw@` in either file.
  - Two agents, `/status?code={{.Data.code}}` with codes 200,200,200,503, `--rate 200 -d 8s --check status=200 --prometheus`: scrape at ~5 s `brench_checks_total{outcome="pass"} 452`, `fail 150` (live, from both agents), progress line `checks 75.05% passed (250 failed)`, 800 requests per agent, `cpu <1%`.
  - `doctor URL --allow-private`: "connected in 2.26 ms, GET answered 200 in 0.824 ms" and a Next line; `ws -h`: Modes, Basics, Load shape, Output, Safety groups.
  - TERM=dumb in ConPTY (scripts/ttycheck) at 120 columns: the report wraps, widest line 78 characters.
- Browser (Playwright, serve on 19909/19910), screenshots in `scratchpad\s14-integrate\`: comparison view with brench CPU per side ("28% of the CPUs it may use") and the Share or download menu (HTML report, Copy Markdown, JSON, CSV, Rounds CSV) at 1440/375 (`compare-menu-*.png`); comparison HTML report via Open report at 1440/375 (`compare-report-*.png`, brench CPU in its setup); Save setup at the 8 MiB limit shows "Not saved: saved setups hold at most 8 MiB together: delete some first." and keeps nothing in localStorage (`setup-refused-1440.png`); Rerun of a proxied run: Proxy field `http://127.0.0.1:19901` without the login, the page asks for the proxy login (`proxy-rerun-*.png`). No horizontal overflow (scrollWidth 360 at 375, 1425/1440 at 1440). Console: 0 errors from the app (one network log line for the deliberate 409).

## Sprint 14 remaining

- [ ] `-race` on the Mac (the Linux container run is clean); Homebrew cask, Scoop, the action on GitHub runners, `version --check` against a real API and the multi-arch image push were not run.
- [ ] GitHub Pages is not enabled, so help keeps `docs/...` repo paths; once Pages is live map `docs/guide/X.md` to `https://samanx10.github.io/brench/docs/X.html` and extend `TestHelpLinksExist`.
- [ ] Release: goreleaser pushes `:latest`, the cask and the Scoop manifest while the release is still a draft (404 URLs until published): documented in maintainers.md, not changed. The `main` ruleset goes on only after the final pre-release force-push. install.ps1 takes ~1 min per install on PS 5.1 (download/first-run scan; not investigated). PSScriptAnalyzer not run.
- [ ] Safety: an `http://` request through a proxy re-resolves on TTL but does not fail over on a proxy 502 (it can be the target's answer); the proxy guard still cannot be exercised end to end on one machine; templates before the path (`http://{{.Data.host}}/`) and `{{define}}`/`{{template}}` inside a URL stay raw; the escaping relies on text/template writing a TextNode in one `Write` (`TestURLTemplatesEscapeValues` guards it).
- [ ] Reports: `brench gate` completions still list run flags it may ignore (unchecked).
- [ ] Term: 5 grpc and 2 llm help examples stay over 80 columns (kept whole); the closed-loop verdict line still says "--rate N shows it".
- [ ] `brench llm`'s terminal header prints the base URL as typed (login included) on the user's own terminal; written files are redacted.
- [ ] Open from Sprint 13: see "Sprint 13 remaining" below (items done in Sprint 14: proxy pin TTL, comparison HTML/CSV, `llm -o csv`, LLM/comparison download names, TERM=dumb, ws/grpc/llm help, long tokens, gate wording, create-response redaction, data note).

# Sprint board — Sprint 13: engine, safety, web, terminal

Status 2026-12-26: **integrated on local branch `sprint13`** (from `sprint12` `7321f8c`; Windows 11, Go 1.27.5). Not pushed, not tagged. The four branches were cut from `8caf183`; merged with `--no-ff` in this order: `s13/engine`, `s13/safety`, `s13/web`, `s13/term`. Handoffs: `.agents/handoff/s13-*.md`.

| Workstream | State | What landed |
|---|---|---|
| engine | done | `-n` with `--stages` (rate: schedule ends after N, over the total refused; workers: N or the end), `--max-rate` with worker stages (one limiter; split across agents, `stagecap1`; refused with rate stages), client CPU (`environment.clientCpuPct`, `agents[].clientCpuPct`, `cpu*.go` without cgo, GOMAXPROCS denominator), measured `client-bottleneck` finding (> 85%, `Finding.direct` replaces timing guesses), footer `brench CPU N%`, HTML environment row. h1 wantConn hand-off investigated and not built (no measurable gain) |
| safety | done | Config-file paths relative to the file (`resolveConfigPaths`), stored `caPem` as `[redacted: N bytes, sha256 …]` (placeholder refused on the way back, web rerun asks), `--proxy` private-address guard (`proxyguard.go`: brench resolves, CONNECT/request line/SOCKS5 to the checked IP), proxy URLs through API/MCP/agents/web form (`env` refused remotely), store change detection by SHA-256 under the lock |
| web | done | Share or download menu (run, comparison, LLM; `share.js`), History Open a file, `POST /api/csv` and `POST /api/report.html`, LLM HTML report and CSV (`report_llm.go`, `render.LLMLevelsCSV`), compare progress fixed, warmup (`compare.Progress.warmup`), Stop, demo target, What next; LLM failure reasons, resume after reload; 375 px History toolbar |
| term | done | Word-wrapped errors/notes (`termwrap.go`, consoles only) and report prose, `--baseline` as a report section, `brench help TOPIC` (stages, slo, checks, data, metrics, baseline) with did-you-mean and completions, grouped run help, `TestHelpExamplesParse`, `--no-color` progress, init key cleaning, "1 agent" |

Integration (sprint13 commits after the merges):
- Merges: all four merged without a conflict (git resolved the overlaps in `internal/cli`, `engine.go`, `models.go`, the guides and generated pages); `sitegen -check` and `mangen -check` were clean after each merge, and both were rerun after the doc edits. Engine's `--max-rate`/`--stages` help lines and safety's proxy help survived term's regrouping; every `cli.md#` anchor still resolves.
- Schema (`77cef16`): report-schema.md `tls` row (caPem placeholder, config-relative paths), `connection` row (proxy URL accepted remotely, `env` refused, guard); `models.go` TestConfig/ConnectionOptions comments no longer call the proxy local-only. `clientCpuPct` rows came with engine.
- `proxy1` (`6af749a`, `f9e4266`): a Sprint 12 agent refuses any proxy, so the controller now refuses it first ("does not send through a proxy (connection.proxy, --proxy) ..."). Hello caps: `proto1, stages1, conn1, seedcount1, data1, stagecap1, proxy1`. `TestDistProxyNeedsProxyCap` (two real agents send every request to the proxy, none direct; an agent without `proxy1` refused). distributed.md said `--proxy` was refused for agents: fixed.
- LLM history (`2aaa881`, found in the composition check): `llm-runs.json`, `GET /api/llm[/id]` and MCP `benchmark_llm` history kept a base URL's `user:pass@` and `api_key` (since Sprint 2). Now redacted with `RedactURL` when kept, served and saved; old runs on load. `TestLLMHistoryRedactsTheBaseURL` (fails without the fix), `TestAppendLLMRunRedactsTheBaseURL`.
- Baseline note (`5af309a`): "rate=0" for a closed loop is now "closed loop, 4 workers" / "closed loop, 4 workers capped at 50/s" / "constant rate 200/s, 10 workers". `TestConfigDiffNamesTheLoadModel`. (`internal/gate` still prints `executor=... rate=...` in its warning.)
- Composition web x safety: POST exports go through `RedactCredentials` -> `RedactClientOptions` (a posted raw caPem/proxy login comes back redacted; cross-origin 403); an opened file's Run again uses the same `rerun()` that asks for the CA and proxy login.
- Docs: CHANGELOG (Added / Behaviour changes / Fixed, Sprint 13), HANDOFF, ROADMAP.

## Sprint 13 verification

2026-12-26, Windows 11 (8 CPUs, Go 1.27.5), tree of `5af309a` plus docs:
- `gofmt -l` clean; `go vet ./...` clean for windows, linux, darwin; golangci-lint: 0 issues for GOOS=windows/linux/darwin; actionlint: 0 errors in 5 workflows; `govulncheck ./...`: no vulnerabilities; `go mod tidy -diff` clean; `sitegen -check`: 53 pages up to date, links ok; `mangen -check` clean.
- Cross-builds **skipped**: C: had 1.2-1.3 GB free (rule: only above 1.5 GB). Docker is not running here, so no Linux container and **no `-race`**: run it on the Mac (engine/safety/term all ask for loadtest, dist, cli, store).
- Package runs after phase 1 (cli, loadtest, dist, server, store, mcp, insights) ok. Full `go test ./... -count=1` on `5af309a`: run 1 29 ok, exit 0; run 2 29 ok, exit 0.
- Smoke, real binaries on 127.0.0.1:19710-19715 (serve, scripts/target with TLS and a self-signed CA, a second target as an HTTP proxy, fakellm, one `--insecure` TCP agent; all stopped by PID):
  - `--stages 1s:40,1s:40 -n 30`: 30 requests in 1.25 s, windows 20/10, note "the schedule ends after 30 requests, 1.25s into the stages' 2s"; `-n 61` on a 45-slot schedule: exit 2 "the stages schedule only 45 requests in all".
  - `--stages 2s:8w,2s:8w --max-rate 100 --csv -`: 100/100/100/100; `--stages 1s:10 --max-rate 5`: exit 2 "rate stages already set the rate".
  - `GOMAXPROCS=1 -c 64 -d 3s`: footer `brench CPU 100%`, finding "brench itself was busy: 100% CPU"; `-c 8 -d 2s` JSON `clientCpuPct` 29.8.
  - Config in `cfgdir/` with `data.file: data/ids.csv`, run from a sibling directory: 3 rows used, exhausted, exit 0.
  - serve API: https run with inline `caPem` -> 5,968 ok, stored `[redacted: 631 bytes, sha256 547bdb5d18ce7f42]`; sending that back: 400; `connection.proxy: env`: 400; proxy URL with a login: 201, 7,421 ok, stored `http://redacted@127.0.0.1:19713`; runs.json has no PEM and no login.
  - Agent: `--proxy env` exit 2 (refused); `--proxy http://127.0.0.1:19713`: 12,864 ok, 0 failed; through a dead proxy: 551 of 551 failed (the agent really used the proxy).
  - `brench help stages|slo|checks|data|metrics|baseline` exit 0; `help slp`: "did you mean 'brench help slo'?" exit 2; `--concurency`: "did you mean --concurrency?".
  - `NO_COLOR=1` to a file and a plain pipe: 0 ESC, 0 CR.
  - `POST /api/csv` 200 (CSV header), `POST /api/report.html` 200 (186 KB), cross-origin POST 403; LLM sweep (base URL with `user:pw@`, concurrency 1 and 2): 4 and 8 streams, 0 failed, API shows `http://redacted@...`, report.html and csv 200 without the login, `llm-runs.json` without it.
- Browser (Playwright, serve on 19710), screenshots in `scratchpad\s13-integrate\`: comparison verdict + What next ("Run it again to confirm", "Load-test fast on its own") at 1440/375 (`compare-*.png`); LLM view with Open report and the menu (`llm-*.png`), LLM HTML report (`llm-htmlreport-1440.png`); proxied run report with the Share or download menu (`run-menu-*.png`); Run again of the proxied run: Proxy field holds the URL without the login and the page asks for the proxy login (`proxy-*.png`). No horizontal overflow (scrollWidth 360 at 375). Console: 0 errors from the app (one 404 from an id I mistyped).

## Sprint 13 remaining

- [ ] `-race` for loadtest, dist, cli, store (Mac); cross-builds and goreleaser snapshot not run here (disk).
- [ ] Engine: h1 wantConn hand-off needs a per-dial trace recorder first (s13-engine.md item 4); `brench serve` runs sharing the process add up in `clientCpuPct`; the web UI does not show `clientCpuPct` (findings do).
- [ ] Safety: the proxy guard pins one IP per host:port for the run (no TTL, IPv4 preferred); it cannot be exercised end to end on one machine (a local proxy needs `--allow-private`, which turns it off); the store still writes unlocked after 3 s of lock contention (by design).
- [ ] Web: comparisons have no HTML report or CSV; `brench llm` has no `-o csv` (renderer exists); LLM GET downloads are named by id; no per-step data or checks in the form.
- [ ] Term: TERM=dumb gets no word wrapping; ws/grpc/llm help keeps one flag list; long unbreakable tokens hard-wrap.
- [ ] `internal/gate`'s load warning still says `executor=closed ... rate=0`.
- [ ] The create response of `POST /api/tests` echoes the caller's own config (headers, proxy login, caPem) unredacted; it is not stored, but could be redacted too.
- [ ] Data-exhausted note reads "ended after 0.0 s of the measured window" for a very short run.
- [ ] Open from Sprint 12: see "Sprint 12 remaining" below.

# Sprint board — Sprint 12: test data, checks, CI, metrics export, install

Status 2026-12-26: **integrated on local branch `sprint12`** (from `sprint11` `fb76817`; Windows, Go 1.27.5; Linux parts in a `golang:1.27.5` container). Not pushed, not tagged. The four branches were cut from `423649e`; merged with `--no-ff` in this order: `s12/data`, `s12/ci`, `s12/metrics`, `s12/install`. Handoffs: `.agents/handoff/s12-*.md`.

| Workstream | State | What landed |
|---|---|---|
| data | done | Test data feeders (`--data`, `--data-mode`, `data:`/`steps[].data`, CSV/TSV/JSON/text/inline; sequential, random, unique, per-worker; `onEnd`; dealt across agents, `data1`), response checks (`--check`, `check:`, `checks[]`, SLO `checks`), extract lists, `CheckRemoteConfig`/`CheckAgentConfig`, redaction (names and counts only), MCP `data`/`check`, HTML Checks table, `examples/data-login.yaml` |
| ci | done | `internal/baseline`, `run --baseline/--save-baseline/--fail-on-regression` (`baseline` in the report, insights rule), CI output (step summary, `$GITHUB_OUTPUT`, annotations, `--github-summary`, `--no-ci-output`), general `action.yml` + `scripts/action`, `action-test.yml`, `gate.Holm` exported, CI guide rewritten |
| metrics | done | `internal/metrics` (Prometheus text, OTLP/HTTP JSON, Influx line protocol, textfile), `Engine.MetricsView`, `--prometheus`/`--otlp`/`--influx`/`--metrics-*`, dist live histograms, `examples/grafana` |
| install | done | `version --check`/`--json`, `scripts/mangen` (man pages + completions, goreleaser extra files and cask), install.sh/.ps1 (`--dry-run`, opt-in `--sudo`, PATH with consent), serve `--allowed-hosts`, Dockerfiles `ALLOWED_HOSTS=loopback`, `.gitattributes` |

Integration (sprint12 commits after the merges):
- Merges: data clean, but `examples/data/users.csv` had never been committed (the `data/` ignore rule hid it; `TestCSVUsersLogIn` failed in the merged tree): `!examples/data/` + the file (`29e5b67`). ci conflicted in `internal/models/models.go` (FinalResult: `Checks`, `Data`, then `Baseline`), `internal/cli/flags.go` (data + baseline/CI fields), `docs/report-schema.md` (data's SLO line with `checks`, the `checks`/`data` rows, ci's `baseline` row) and the generated schema page. metrics conflicted in `internal/cli/run.go` and `cmd_agent.go` (exit code, then CI output, then the metrics linger; `distExit` kept). install merged clean. Dist hello caps: `proto1, stages1, conn1, seedcount1, data1`. Man pages, completions and the site regenerated after the last merge (`a366fbd`).
- Metrics (`6662845`): `MetricsView.Checks/Data` (live check counters merged per scrape; data reports), `Snapshot.Checks/Data`, families `brench_checks_total{step?,check,outcome}`, `brench_data_rows{source}`, `brench_data_rows_used_total`, `brench_data_exhausted` (Prometheus, OTLP `brench_checks`, Influx). Distributed: at the end only (agents do not stream check counts). `brench serve` `/metrics` now uses `internal/metrics` with a `test_id` label (old `brench_requests_total{test_id,status}`, `brench_rps`, `brench_latency_ms` gone; CHANGELOG behaviour change). Tests: `TestChecksAndDataFamilies`, `TestMetricsViewCarriesChecksAndData`, `TestServeMetricsUseRunNames`.
- CI (`0576e27`): `checks_pass_rate` in `$GITHUB_OUTPUT` (percent of check evaluations passed, empty without checks, never rounded up to 100 with a failure) and as an action output. `TestRunWritesChecksPassRate`.
- Reports (`93d45b0`): `baseline.Rows` (display texts); HTML report "Compared with the baseline" table (metric, baseline, this run, change, test, limit, status pill, notes); web report the same table plus Checks and Test data panels (`web/js/results.js`, pure; `TestWebBaselineAndChecksMatchGo` runs it under node against `baseline.Rows` and the HTML check rows).
- Web form (`e551c35`, `8caf183`): Test data (pasted CSV, order, rows run out, columns to keep) and Checks (one `--check` line or a JSON object per line) sections with Ctrl+/ notes (`web/js/datachecks.js`); Copy CLI emits `--check`, inline rows point at the config file; reruns of a saved run with hidden rows ask to paste them (`redactedParts` kind `data`). `TestWebDataAndChecks` (lines parse like `ParseCheckFlag`, the API takes the form's fields, CLI text, redaction).
- Serve guards (`5568c32`): on a loopback listener `--allowed-hosts` adds names (localhost kept); `*` logs a warning; cross-origin writes still need `--cors`; `/demo` answers only a peer on loopback or the listener's own address, whatever `--allowed-hosts`/`--cors` say; `/api/capabilities` `demo.url` (the web UI uses it). `TestAllowedHostsOnLoopbackListener`, `TestDemoAnswersThisMachineOnly`.
- `.gitattributes` (`1419da2`): `* text=auto eol=lf` (raw captures `-text`). A `git clone -c core.autocrlf=true` (Git for Windows' system default) had failed 6 tests (SVG/text goldens, a web JS regex) before; after, the fresh clone passes the full suite. `git add --renormalize .` changed nothing.
- Docs (`79dbdd0` and the docs commit): llms.txt and guide links name the "CI and load gates" guide; web-ui.md, metrics.md, ci.md, cli.md, install.md; CHANGELOG, HANDOFF, ROADMAP.
- Lint (`1064c8f`): 6 golangci-lint findings from the merged branches fixed (the 2 QF1001 s12-ci saw were already fixed on sprint11).

## Sprint 12 verification

2026-12-26, Windows 11 (8 CPUs, Go 1.27.5) plus a `golang:1.27.5` container (repo read-only mount copied into tmpfs, host module cache read-only, `GOPROXY=off`; `linux.sh` in the integrator scratchpad):
- `gofmt -l` clean; `go vet ./...` clean for windows, linux, darwin; golangci-lint v2.16.0: 6 findings fixed, then 0 issues for GOOS=windows/linux/darwin; actionlint: 0 errors in 5 workflows (incl. `action-test.yml`); `govulncheck ./...`: no vulnerabilities; `go mod tidy -diff` clean; `sitegen -check`: 53 pages up to date, links ok; `mangen -check` clean; cross-builds (CGO_ENABLED=0) linux/darwin/windows x amd64/arm64 OK; `goreleaser check` (local `goreleaser/goreleaser` image): config valid. No snapshot build here.
- Windows `go test ./... -count=1`: touched packages after each merge; run 1 in a fresh `autocrlf=true` clone of `1419da2`: 29 ok; run 2 in the integration tree: 29 ok (`8caf183`).
- Linux container (tree of `1419da2`; later commits: web UI and docs only): gofmt/vet clean, full `go test` 29 ok, full `go test -race` 29 ok, 0 `DATA RACE` (first `-race` run for all four branches).
- Smoke, real binaries on 127.0.0.1:19500-19507 (scripts/target, scripts/sessionapp, a python OTLP collector, two `--insecure` TCP agents, serve; all stopped by PID):
  - `examples/data-login.yaml` (ports moved) `--data-mode unique --slo 'checks>99%'`: 40 requests (8 users x 5 steps), 11 checks 8/8 each, `data` 8 rows used, exhausted, completed, SLO met, exit 0; no user name or password in the JSON.
  - `--check status=2xx --slo 'checks>99%,p99<500ms'` with `GITHUB_ACTIONS=true`, `GITHUB_STEP_SUMMARY`/`GITHUB_OUTPUT` at temp files: exit 0, `checks_pass_rate=100`, `slo_pass=true`; `--check status=404`: exit 1, `checks_pass_rate=0`, `::error title=brench SLO::SLO missed: checks 0%25 ...`, summary has the Checks section.
  - `--save-baseline` on `/sleep?ms=2` (first run: note "no baseline yet", saved), then `/sleep?ms=8 --baseline --fail-on-regression 10%`: p50 +186%, p95 +156%, p99 +99% significant, REGRESSION, exit 1; HTML report has the table.
  - `--prometheus 127.0.0.1:19502 --metrics-linger 6s` at 300/s with a check: mid-run scrape phase measure, 770 ok = 770 check passes; linger scrape phase done, 1,200 ok, p99 gauge 0.001298 = JSON p99 1.298 ms, checks 1,200.
  - `--otlp` to the collector, 1 s interval: 3 pushes to `/v1/metrics`, 19 metrics, `brench_checks` sum 600 pass / 0 fail.
  - Two agents, 41 CSV rows `--data-mode unique`, 2 checks, `--prometheus`: 41 requests (21 + 20), each row once, checks 41/41, final scrape `brench_checks_total` and `brench_data_rows_used_total` 41.
  - `brench version`; `version --check`: "No brench release has been published yet." exit 0; `--json` ok.
  - serve `--allowed-hosts bench.lan` on loopback: Host 127.0.0.1, localhost, bench.lan 200, evil.example 403; `demo.url` `http://127.0.0.1:19506/demo`; idle `/metrics` "# no active test"; an API run with inline rows (public `plan`) and 3 checks: serve `/metrics` with `test_id`, `brench_checks_total`, `brench_data_rows_used_total`; stored config keeps `plan` only + rowCount/columns; `data.file` 400.
- Browser (Playwright, serve on 19506): run form Test data + Checks at 1440 (5 help buttons `tabindex=-1`, Ctrl+/ in Checks opens its note, summaries "3 rows · sequential", "3 set", Copy CLI points at the config file) (`form-1440.png`, `data-1440.png`); a web run with inline rows and checks: Checks panel 200/100/66.67% (the row `"lin, us"` put a space in the URL; the target refused it) and Test data panel (`checks-report-1440.png`); the CLI baseline run from History: baseline table at 1440 and 375 (cards, no horizontal overflow, scrollWidth 360) (`baseline-1440.png`, `baseline-375.png`); form at 375 (`form-375.png`). First pass found a mojibake separator in the data summary and a cramped 3-column options row: fixed (`8caf183`).

## Sprint 12 remaining

- [ ] Templates are not URL-escaped: a data value with a space or `&` breaks a URL (`{{urlquery .Data.x}}` works); consider a hint or an auto-escaping helper for URLs.
- [ ] Distributed runs publish check counters and data use at the end only (agents' progress messages do not carry them).
- [ ] The action-test workflow and the release download path of `action.yml` have not run on GitHub; goreleaser snapshot (archives with man/ and completions/), install.sh/.ps1 end to end and the container image build were not run here (lead runs the snapshot elsewhere).
- [ ] Grafana compose example not exercised (no Prometheus/Grafana containers run here).
- [ ] Web form: no per-step data or checks (config file / API only); `baseline` is CLI-only (like `slo` before it reached the API).
- [ ] Open from Sprint 11: see "Sprint 11 remaining" below.

# Sprint board — Sprint 11: load shapes, client options everywhere, second audit, UX

Status 2026-12-26: **integrated on local branch `sprint11`** (from `sprint10` `cb08932`; Windows, Go 1.27.5; Linux parts in a `golang:1.27.5` container). Not pushed, not tagged. Merged with `--no-ff` in this order: `s11/load`, `s11/config`, `s11/recheck`, `s11/ux`. Handoffs: `.agents/handoff/s11-*.md`.

| Workstream | State | What landed |
|---|---|---|
| load | done | `--seed` for `randInt`/`randString`/`uuid`/`randItem` (per-worker PCG), worker stages (`Stage.workers`, `IntervalStat.workers`), `--stages` across agents as interleaved shares (`stages1`, `Message.share`, `Partial.targetRps`, `AgentEnv.schedule`), `-n` with any `--rate` (`schedule.limit`, `CountDuration`) |
| config | done | `TestConfig.tls/http/connection` (`client_config.go`; remote subset: inline `caPem`, no files/keys/proxy), config files, agents (`conn1`), `GET /api/tests/{id}/csv`, MCP safe subset, web Advanced > TLS & connection, CSV button uses the server |
| recheck | done | second audit, 18 fixes (handoff table): agent session slot, vs redaction (+ stored), bounded error kinds, exact small-n Mann-Whitney, ramp target, doctor guard, resolve case + early refusal, private proxy refusal, shell quoting, empty-run SLO, saved setups path/cap, share-server /64, Swagger scheme, `-o` == `-f` |
| ux | done | web live line (`insights.LiveStatus`, `live` in WS frames), help buttons out of the tab order (Ctrl+/), `ttycheck script`, init wrap/Ctrl-C/atomic write, `internal/cli/reflow.go`, narrow vs table, TUI colours, LLM run form, theme follows the system |

Integration (sprint11 commits after the merges):
- Merges: load clean. config conflicted in `internal/dist/{agent,protocol}.go` (hello caps: kept `CapProto, CapStages, CapConn`; both constants and both checks kept). recheck conflicted in `internal/loadtest/export.go` (merged target: sum of each part's own `targetRps` when every part sends one, which already includes a ramp in the window; recheck's ramp recomputation only for older agents), `internal/loadtest/stages.go` (`targetRPS`: ramp-in-window or stages -> scheduled average, else rate x share) and `site/docs/web-ui.html` (regenerated). ux conflicted in `internal/compare/render.go` (narrow width + the new insecure note).
- Cross-branch (`6c0f2c1`): `render.WindowsCSV` adds a `workers` column only for runs with worker stages; HTML report and web report draw scheduled workers (dashed) in the In flight chart with a "workers scheduled" legend; insights `workers` rule (warning when p50 rose 1.5x + 1 ms while throughput grew less than 80% of the worker ratio; info when throughput kept up). Tests: `TestWindowsCSVWorkersColumn`, `TestRenderReportWorkerStages`, `TestWebPerSecondWorkersLegend` (node), `TestWorkersLatencyRose`, `TestWorkersNotWithoutStages`.
- `--seed`, `-n` and the TLS/connection flags with `--agents` (`39c5254`, `eee668c`): new capability `seedcount1`, `Message.seed`/`maxRequests`, `dist.Options.Seed/MaxRequests`. Agent i gets seed+i; merged `environment.seed` is the user's seed. A fixed-rate `-n` (an empty executor with a rate counts as fixed-rate) sends every agent the whole rate plus a share and the global N (the share's slots below the limit), so the windows are the single-machine ones; a closed-loop `-n` is split like workers (`CheckRequests` refuses N < agents). TLS/connection flags map into `tls`/`http`/`connection` (`runOptions.withClientFlags`; flags win per field; `--cacert` read into `caPem`; `--cert/--key`, `--proxy` refused by `CheckRemoteConfig`). Tests: `TestDistRequestsAtARateInterleave`, `TestDistClosedRequestsAndSeed`, `TestClientFlagsForAgents`, refusals in `TestConnectionFlags`.
- Recheck follow-ups (`27cd5bf`): `environment.insecureTls` set by the engine (`Engine.insecureTLS`), so vs/gate/serve/agents record `-k`; the comparison env is marked when either side was insecure and vs text/Markdown say so; `runBoolFlags` derived from the run flag set (vs misparsed `-k`, `--http1`, `--disable-keepalive` as taking a value: `vs URL -k URL` failed with "needs exactly two URLs"); `grpc --list` takes `--cacert`, `--cert/--key`, `--sni`, `--tls-min` (`GRPCDiscoverOptions.TLS`); bash completion `-o csv:steps`; store: `runs.json.lock` (O_EXCL, 3 s wait, 15 s stale, never blocks a save), unique temp file, rename retried on Windows "Access is denied". API/MCP still refuse `connection.proxy` (confirmed by smoke). Tests: `TestInsecureTLSIsRecordedByTheEngine`, `TestVsInsecureIsRecorded`, `TestGRPCListCACert`, `TestConcurrentWritersKeepEveryRun`, completion check.
- ux follow-ups (`1f21b6a`): Ctrl+/ notes for the 7 TLS & connection fields (`data-help`, HELP entries); `?code=` with a number of up to three digits is kept by `RedactURL` (OAuth/one-time codes are longer or not numeric: still redacted; report-schema.md documents the list; `TestRedactURLCodeParameter`); LLM verdict "201 ms"; live line p99 via `insights.pageMs`, the Go twin of web `fmtMs` (`TestPageMsMatchesTheWebFormatter` runs both); web-ui.md TLS sentence.
- init/examples (`31de3b9`): `brench init` writes commented `tls`/`http`/`connection` sections (HTTP-only fields only for HTTP) and names `--seed` (`TestInitCommentsClientOptions` uncomments and loads them); `examples/tls-connection.yaml` (minVersion, http 1.1, connection; CA via `--cacert`, inline `caPem` shown as a comment since the examples test validates PEM) and a README recipe.
- Verification fixes: staticcheck QF1001 in recheck's shell quoting (`abe93f7`); the distributed live view's first frame is drawn before the handshakes (`0e9f81d`; the Linux container saw "starting" first).

- Test robustness found in verification: `TestH1EngineHTTPSMatchesNetHTTP` on the net/http side (`2af0d58`, `06cb4c3`): under `-race` net/http started a worker on a handed-over connection (3 new for 4 workers), and on a loaded Windows run it dialled a connection no request used (5 handshakes for 3 new). h1 must still dial exactly 4 (+ probe); net/http needs 1-4 new connections, one handshake each, and at least as many server handshakes as new connections.

## Sprint 11 verification

2026-12-26, Windows 11 (8 CPUs, Go 1.27.5) plus a `golang:1.27.5` container (repo copied from a read-only mount into a tmpfs, host module cache read-only, `GOPROXY=off`, build cache in tmpfs; script `linux.sh` in the integrator scratchpad):
- `gofmt -l` clean; `go vet ./...` clean for windows, linux, darwin; golangci-lint v2.16.0: 2 QF1001 in recheck's shell quoting, fixed (`abe93f7`), then 0 issues for GOOS=windows/linux/darwin on the touched packages; actionlint clean; `govulncheck ./...`: no vulnerabilities; `go mod tidy -diff` clean; `go run ./scripts/sitegen -check`: 52 pages up to date, links ok; cross-builds (CGO_ENABLED=0) linux/darwin/windows x amd64/arm64 OK.
- Windows `go test ./... -count=1`: after the ux merge 25 ok (touched packages re-run after each merge); final runs: run 1 on `2af0d58` 25 ok; run 2 (alongside the Linux container) 24 ok + `TestH1EngineHTTPSMatchesNetHTTP` (5 handshakes, assertion relaxed in `06cb4c3`); run 3 on `06cb4c3` 25 ok.
- Linux container: first pass (`eee668c`) full `go test` 24 ok + `TestLiveMergesAgentHistograms` (first live frame "starting", fixed `0e9f81d`), full `-race` 24 ok + `TestH1EngineHTTPSMatchesNetHTTP` (fixed `2af0d58`), 0 `DATA RACE`. Final pass on `2af0d58` (later commits: one test assertion, docs): gofmt/vet clean, full `go test` 25 ok, full `go test -race` 25 ok, 0 `DATA RACE`.
- Smoke, real binaries on 127.0.0.1:19300-19306 (scripts/target with `-tls-addr`/`-tls-cert`, python http.server as a request log, two `--insecure` TCP agents, serve, fakellm; all stopped by PID):
  - `--seed 42 -c 1 -n 25` with `randInt`/`randString`/`uuid` in the URL, twice: the 25 logged requests identical; `--seed 43` different.
  - `-n 250 --rate 100`: 250 in 2.50 s, windows 100/100/50 (last `t_s` 2.5); `--stages 1s:200,1s:400,1s:0 --csv -`: 100/300/200; `--stages 2s:8w,2s:8w,2s:0w` on `/sleep?ms=5`: CSV `workers` 2.5/6.5/8/8/6.5/2.5, in_flight 4/8/8/8/5/0, finding "Throughput grew with workers (206 req/s at ~2.5 to 769 at ~8) and p50 held".
  - Two agents: `--stages 2s:500,1s:0` -> 125/375/250, share lines `1/2 of stages ... (slot 1 of every 2)`, 375 each; `-n 251 --rate 101` -> 251, windows 101/101/49 (`t` 2.485), target 101, lines `126 of 251 requests at 101/s (slot 1 of every 2)` / `125 of 251 ...` (before `eee668c` the shares were split by rate: right totals, wrong lines); `-c 4 -n 41 --seed 7` -> 41 (21 + 20), `environment.seed` 7; `https://... --cacert ca.pem --http1 --tls-min 1.2 -c 2 -d 2s` -> 50,836 ok, 0 failed, config `tls {minVersion, caPem (631 B)}`, `http 1.1`; `--proxy` -> exit 2 "connection.proxy is refused ...".
  - TLS: config file `tls.caFile` + `minVersion 1.3` + `maxConns 2` 38,652 req 100% ok; `--cacert` 38,992 100% ok; untrusted: the `--cacert`/`-k` hint. serve `POST /api/tests` with `tls.caPem` + `http 1.1` + `maxConns 2` -> 201, 25,106 ok 0 failed; `/api/tests/{id}/csv` 200 `t_s,requests,...`; `tls.caFile` -> 400, `connection.proxy` -> 400. MCP `run_benchmark` with `tls.caFile` -> isError "caFile is local-only ... give a CA inline as tls.caPem".
  - Recheck/ux: `--resolve example.com:80:127.0.0.1` refused before the run; `vs -k` on https: "certificate checks were off", `environment.insecureTls` true; vs with `u:pw@` and `?api_key=`/`?token=`: 0 secrets in vs.json; serve history keeps `/status?code=503`; `init -o -` has the commented `tls:` block and `--seed`.
- Browser (Playwright, serve on 19305): Advanced > TLS & connection at 1440: 7 `?` buttons all `tabindex=-1`, skip-verify warning shows, Ctrl+/ in the SNI field opens its note (`adv-tls-1440.png`); live view of a demo run: live line "Running at 99.0 req/s as planned; 99% of requests under 26.09 ms; no errors so far" (4 digits like the tiles) (`live-1440.png`); the worker-staged run from History: In flight chart with dashed "workers scheduled" at 1440 and 375 (no horizontal overflow, scrollWidth 360) (`workers-report-1440.png`, `workers-report-375.png`); LLM list verdict "TTFT p50 201 ms", per-level cards at 375 without overflow (`llm-375.png`); 0 console errors. Browser closed.

## Sprint 11 remaining

- [ ] `-n` with `--stages` and `--max-rate` with worker stages are still refused (engine could do both).
- [ ] Reports keep an inline `tls.caPem` in `test.config` (a public certificate, but up to 64 KiB per stored run); consider storing its size only like bodies.
- [ ] Config file paths (`tls.caFile`, `grpc.protoset`) resolve from the current directory, not the config file's.
- [ ] `--proxy` stays CLI-only: through a proxy the private-address guard sees only the proxy (recheck); a server-side guard would be needed to open it to the API.
- [ ] A CLI error line longer than the terminal still hard-wraps (ux); `reflow` is heuristic (check new report layouts at 60 columns with ttycheck).
- [ ] Open from earlier sprints: `Extra.ClientCPUPct` unused; h1 wantConn hand-off; wrk2 reference run; Linux bare metal; CI on GitHub after the push; owner setup and v0.2.0.

# Sprint board — Sprint 10: make results valuable, the first hour easy, audit

Status 2026-12-25: **integrated on local branch `sprint10`** (from `sprint9` `82eec23`; Windows, Go 1.27.5; Linux parts in a `golang:1.27.5` container). Not pushed, not tagged. Merged with `--no-ff` in this order: `s10/cli`, `s10/reports`, `s10/start`, `s10/web`, `s10/audit`. Handoffs: `.agents/handoff/s10-*.md`.

| Workstream | State | What landed |
|---|---|---|
| cli | done | `--slo` (internal/slo, models `slo`), `--stages` (staged constant-rate), TLS/connection flags (`--cacert`, `--cert/--key`, `-k`, `--sni`, `--tls-min`, `--http1/2`, `-x/--proxy`, `--resolve`, `--connect-to`, `--connect-timeout`, `--max-conns`, `--disable-keepalive`), request helpers (`-u`, `--bearer`, `--header-file`, `--content-type`), `-n`, `--max-rate`, `--seed`, `-o FORMAT|FILE`, `--html`, `--csv`, `brench completion`, grouped help, `compare.SetEngineSetup` |
| reports | done | `internal/insights` (ranked findings, trust, next; live hints; vs reading), terminal "What this means", Markdown findings, HTML verdict card + Findings + chart tooltips, TUI live hint, vs "In short"/Noise, `render.WindowsCSV/StepsCSV`, docs/guide/reading-results.md |
| start | done | `brench quickstart` (internal/demotarget), `brench init` wizard, `brench doctor URL` (connects once; battery, machine, proxy, reachable; `fail` status, exit 1), start screen, glossary, recipes, examples |
| web | done | first-run guide with `/demo` and presets, field help, actionable errors, Run again / Rerun, body from file, `/api/capabilities`, expert fields |
| audit | done | 21 fixes (handoff table): serve origin guard + loopback Host check + same-origin CORS, credential redaction in history, LLM key host list, OpenAPI local-file `$ref`, h1 userinfo Basic auth, h1 unsolicited bytes, `[::]`/100.64/10 private, dead-build gate, vs tiny error gap, one-test race, WS ping leak, store lost update, dist rate fixes, LLM tok/s and SSE CR, curl import fixes, `steps[].needsCookies`, `AgentReport.RPS` |

Integration (sprint10 commits after the merges):
- Merges: cli clean; reports conflicted in `internal/cli/report.go` (kept `p.slo(r.SLO)` then `p.meaning(r)`); start conflicted in `internal/cli/app.go` (command list, help topics, main help: kept init/quickstart/demo and completion), `cmd_doctor.go` (start's text and exit codes, cli's Examples plus a `--offline --json | jq` example) and `site/docs/concepts.html` (regenerated); `init`/`quickstart`/`demo` added to `brench completion`; web clean; audit merged with no textual conflicts (models: `Step.NeedsCookies`, `AgentReport.RPS`, `SLO`, `Stages` all kept; report-schema.md has all). The branch was rebuilt once before web/audit because the first conflict resolutions were written with CRLF line endings; the resolutions are identical.
- One reading (`f3950fc`, `9c9fe01`, `2c0704d`): the engine evaluates `TestConfig.slo` (`c4fb741`, `loadtest.EvaluateSLO`; ValidateConfig refuses a bad spec), so serve/MCP runs get `slo`; `/api/tests/{id}/results` and the WS `final` frame add `insights` (a `resultView` beside the unchanged schema), `POST /api/insights` reads any result (16 MiB cap, same-origin guard); MCP `explain_result` is insights (trust high/medium/low, structured `insights`, `slo`); web `summary.js` renders the reading and maps finding ids to form actions (no own rules), fetching POST /api/insights for samples/old files. `TestWebPlainSummary` feeds real `insights.Analyze` output to the page code and compares verdict, trust and every finding.
- Insights rules (`b938ce8`): `slo` (critical, missed checks via `slo.Describe`), `insecure-tls` (info; new additive `environment.insecureTls` set by `brench run -k` on https/wss). HTML report and web report render the SLO block (pill + ok/miss list).
- CSV (`d6c6bd2`): `-o csv`, `--csv`, `-o FILE.csv` -> `render.WindowsCSV` (header only for a run without windows); `-o csv:steps` / `-o FILE.steps.csv` -> `render.StepsCSV` (error naming scenario runs when there are no steps). Columns changed from cli's interim `second,rps,...` to `t_s,throughput_per_s,...` (docs updated).
- Web forms (`44d8fef`): Stages field (fixed rate; `--stages` syntax, sets duration/peak, clears ramp/warmup), SLO field; Ramp up preset = `20s:200,20s:200`; Copy CLI emits `--stages` and `--slo` and turns every gate except allowed status codes into slo checks (`p99<=X ms`...), so only scenarios and status-code gates need `brench.json`. TLS/connection options stay CLI-only.
- Audit interactions: reruns of redacted history (`5b9ba72`: `redactedParts`/`withoutRedacted`; Run again fills the form without placeholders and asks for the credentials instead of starting); `-u` vs URL userinfo on h1, net/http and with transport options (`89bb630`); CHANGELOG "Breaking and behaviour changes" (CORS default, `BRENCH_LLM_API_KEY_HOSTS`, redaction, XFF, private ranges, MCP trust values, doctor exit 1, `--timeout 0`). Under serve's new origin rules the same-origin UI, `/api/capabilities`, `/demo` (still loopback + `--allow-private`, knobs capped), presets, rerun and the browser pass work; cross-origin POST and foreign Host get 403 (smoke).
- Start's open items: closed-loop terminal report says the omission point once (`8f9ac80`: engine verdict in the section, `closed-loop` finding not repeated in What this means); `brench grpc HOST:PORT --list` (`af9f389`, `loadtest.DiscoverGRPC` with `-H` metadata); a config ramp longer than `-d` clamps with a note (`c8afddf`; an explicit `--ramp` is still refused); cli.md sections for init, quickstart and the new doctor (`2822498`), doctor advice now names `--cacert`/`--proxy`.
- quickstart `--both` (closed p99 ~0.5-4.6 ms vs fixed-rate p99 ~186-189 ms): intended. `/stall?every=2&for=200` holds every request that arrives in the window until it ends; at 200 req/s ~10% of requests land in a stall (p99 ~ top of the window), while the closed loop sends tens of thousands of fast requests and only 10 per stall are slow (~0.03%), so its p99 never sees it. The explanation text says exactly this; no change.
- Tests made robust: `TestMaxRequestsClosed` allowed for durationSec's ms rounding (`bf99246`); distributed CLI tests on free ports (were 18308-18312), `TestH1EngineHTTPSMatchesNetHTTP` p50/TTFB ceiling 150 ms (floor 19 ms unchanged) (`c554ef3`).
- Lint: removed the old explain's unused helper (`7ac4e9b`).

## Sprint 10 verification

2026-12-25, Windows 11 (8 CPUs, Go 1.27.5) plus a `golang:1.27.5` container (host module cache read-only, `GOPROXY=off`, repo copied into a tmpfs, build cache in tmpfs), final code tree `baf9e1a` (later commits: this board only):
- `gofmt -l` clean; `go vet ./...` clean for windows, linux, darwin; golangci-lint v2.16.0: 0 issues for GOOS=windows/linux/darwin (one `unused` fixed in `7ac4e9b`); actionlint clean; `govulncheck ./...`: no vulnerabilities; `go mod tidy -diff` clean; `go run ./scripts/sitegen -check`: 52 pages up to date, links ok; cross-builds (CGO_ENABLED=0) linux/darwin/windows x amd64/arm64 OK.
- Windows `go test ./... -count=1`: after the merges (`85e1e7f`) 25 ok; run 1 on `7ac4e9b` 25 ok; run 2 on `baf9e1a` 25 ok (0 failures in any run).
- Linux container: `d9aaae3` full `go test` 25 ok and full `go test -race` 25 ok, 0 `DATA RACE`; final `baf9e1a`: gofmt/vet clean, full `go test` 25 ok, full `go test -race` 25 ok, 0 `DATA RACE`.
- Smoke, real binaries on 127.0.0.1:19100-19104 (scripts/target with `-tls-addr`/`-tls-cert`, grpctarget, serve; all stopped by PID), run alongside the container so numbers are noisy:
  - `brench` start screen (17 lines); `quickstart --both`: fixed-rate p99 186 ms vs closed p99 0.465 ms, explanation matches; `init URL -y --mode rate -d 3s` -> `run -f` 300 requests, 100 req/s, assertions passed, exit 0.
  - `doctor URL --allow-private`: target WARN (loopback), exit 0; `doctor` on a closed port: `FAIL reachable ... connection refused`, exit 1.
  - `--slo 'p99<500ms,error-rate<1%'` -> "SLO met" exit 0; `/sleep?ms=5 --slo p99<1ms` -> "SLO MISSED (p99 6.37ms (want < 1ms))" exit 1. `--stages 1s:200,1s:400,1s:0 --csv -` -> windows 100/300/200 (`t_s,requests,throughput_per_s,...`). `-n 500` -> exactly 500.
  - TLS: untrusted https 0% ok + the `--cacert`/`-k` hint; `--cacert ca.pem` 12.9k req/s 100% ok; `--cacert --http2` 100% ok; `-k` 100% ok with `environment.insecureTls: true`. `-o csv` to stdout; `--html` 185 KB with "What this means".
  - `vs` / vs `/sleep?ms=2`, 4 rounds: "A is 11x faster than B at p99 (p = 0.029)", "In short A is 3.28 ms faster at p99 (93% lower), confident", Noise line. ws echo 67.7k msg/s 100% ok. `grpc --list --plaintext --allow-private`: 4 methods with kinds, types and templates; gRPC unary 12.1k calls/s 100% ok. HAR: `import har` (3 steps) -> `run -f ... -o har.steps.csv` 24 requests 100% ok, steps CSV written. `completion powershell` 40 lines with the new flags.
  - serve: `/api/capabilities` lists insights/slo/stages; `POST /api/tests` against `/demo` with `slo` -> results carry `slo` (p50 check missed) and `insights` (verdict "SLO missed: p50 2.55ms (want < 0.001ms).", trust medium (short run), findings slo/few-samples/short-run); `report.html` shows the SLO block; cross-origin text/plain POST 403; `Host: evil.example` 403.
- Browser (Playwright, serve on 19104): first-run guide at 1440 (presets, demo, no overflow); Ramp up preset fills Stages `20s:200,20s:200`, load summary "2 stages · peak 200/s · 40s", terminal line `brench run '.../demo?...' --stages 20s:200,20s:200 --name demo --slo 'p99<500ms,p50<0.001ms' --allow-private` (no config file); a staged run from the UI -> SLO block (ok p99, miss p50), In plain words with the insights verdict, trust, CRITICAL slo + notes, demo note, What next; the saved run from History at 375 dark: no horizontal overflow, findings readable; 0 console errors. Screenshots `guide-1440.png`, `report-1440.png`, `report-375-dark.png` in the integrator scratchpad.

## Sprint 10 remaining

- [ ] Web CSV button still has its own JS writer (`intervalsCsv`); columns differ from `render.WindowsCSV`. Serve a CSV endpoint or align the columns.
- [ ] `--seed` does not cover `{{randInt}}`; stages are rate-only and not split across agents; `-n` with `--rate` needs a multiple of the rate.
- [ ] `Extra.ClientCPUPct` unused until the engine records client CPU (contract request).
- [ ] Audit's unproven suspicions (handoff list): abandoned-dial trace callbacks, `categorizeError` server bytes, `compare.Redact` query secrets in targets, serve profiles map, TCP agent session slot, share-server limiter, small-n Mann-Whitney with ties, HAR `postData.params`, Swagger 2.0 default scheme, store write race without a file lock.
- [ ] h1 wantConn hand-off (audit: needs a per-dial trace recorder); wrk2 reference run; Linux bare metal; CI on GitHub after the push.
- [ ] Web: live view has no plain-English line while running; ~30 help buttons are tab stops; LLM view not re-audited; the interactive init wizard untested in a real ConPTY.

# Sprint board — Sprint 9: h1 for https and POST, HAR redirects and weighted waits, distributed stream rows, proof

Status 2026-12-25: **integrated on local branch `sprint9`** (from `sprint8` `f169861`; Windows, Go 1.27.5; Linux parts in a `golang:1.27.5` container). Not pushed, not tagged. Merged with `--no-ff` in this order: `s9/har`, `s9/h1`, `s9/streams`, `s9/proof`. Handoffs: `.agents/handoff/s9-*.md`.

| Workstream | State | What landed |
|---|---|---|
| har | done | HAR import folds a recorded 3xx and its follow-up into one step (at most 2 hops, method/body rules of the redirect; `--keep-redirects`); weighted steps wait for the `.Vars` they use (`plan.linkNeeds`, `pickReady`), deferred picks counted in additive `StepStats.skipped` / `PartialStep.Skipped`; weighted imports emit plain `{{.Vars.x}}` |
| h1 | done | direct HTTP/1.1 path for `https://` (probe handshake per host before the clock, HTTP/2 hosts stay on net/http, `errH2` switch) and every method (bodies up to 64 KiB, chunked, net/http's retry rule, socket poll before a non-replayable reuse: `h1_gone_*.go`); `scripts/target -tls-h1`; `BenchmarkEngineExternal` method/body/CA |
| streams | done | agents send `Progress.Stream`, distributed live view and TUI draw stream rows; Markdown/JUnit/protocol notes and distributed lines speak the protocol; sub-ms formatter; compact gRPC `--data`; live `grpcKind`; phone tile fix |
| proof | done (wrk2 pending) | reference tools re-measured natively on the Mac with the sprint8 tree and the s9/h1 build: docs/case-studies/reference-tools.md Sprint 9 section, performance.md Mac note, README/faq/case-studies one-liners, raw output under `reference-tools/raw/s9/` |

Integration (sprint9 commits after the merges):
- Merges: all four clean. har and h1 both touched `sender.go` (different hunks), `docs/guide/cli.md` and `site/docs/cli.html` (different rows); proof and h1 both edit `docs/performance.md`: both notes kept (proof's Mac note first, h1's Windows Sprint 9 note after; they measure different machines, so nothing overlapped to override). `sitegen -check` ok after each merge (44, then 49 pages). The sessionapp e2e (sequence, `--keep-redirects`, weighted) passes on h1 and nethttp, with h1 now carrying the POSTs.
- Skipped in every step table (`e38fec7`): HTML report (`rvStep.Skipped`, `StepSkipped`, note in the step hint) and web report `stepsMarkup` add a Skipped column only when a run has any, like terminal/Markdown. History/compare: the field is `omitempty` and compare never reads steps; store round trip and old-file load tested. Tests: `TestRenderReportSkippedStepsColumn`, `TestWebStepsSkippedColumn` (node), `TestStoreKeepsSkippedSteps`, `TestMergePartialsSumsSkippedSteps` (two partials over JSON: 7+4 = 11, skipped not in requests).
- https probe on agents and in vs/gate (`8fc72a4`): each `Engine.Start` probes before `runStart`, so agents and every vs/gate round probe once per run, outside the measured window. The agent computed its late-start window offset before `Start`; it now does it after, so a slow probe is counted. New `Engine.SetTLSConfig` (test hook for a local CA; `dist.testAgentTLS`). Tests: `TestDistHTTPSAgentsProbeOutsideTheWindow` (two agents: 4 measured connections and 4 TLS handshakes, server accepted 6 = 4 + 2 probes, all HTTP/1.1), `TestVsHTTPSProbeIsOutsideEachRound` (2 rounds x 2 sides: 2 measured connections per round, server 6 each).
- Found by the new dist test under `-race` (`ac603b4`): two engines given the same `*tls.Config` raced in net/http's `configureHTTP2` (ALPN added in place). Production never shares one (nil -> new config per run), but `SetTLSConfig` is exported, so `newHTTPClient` now clones a caller's config.
- Lead's extra (`d7daf8a`): `loadtest.fmtDur` keeps sub-millisecond values in ms (`0.629 ms`, `<0.001 ms`), so a verdict never mixes ms and µs; `protowords.Say` and web `say` rewrite "slow responses" (and web `say` now also "send to response"/"its response", like Go). `TestFmtDurKeepsMilliseconds`, `TestWebSayMatchesGoSay`.
- Verification fixes: golangci-lint QF1001 (h1 retry condition) and QF1008 (`t.Tree.Root`) (`fe3c49b`); `TestKneeFromSaturatedServer` flaked in the Linux container ("95 streams, want 96"): the handler records a stream after its last write, so the test now closes the server (waits for handlers) before counting (`13ff434`).

## Sprint 9 verification

2026-12-25, Windows 11 (8 CPUs, Go 1.27.5) plus a `golang:1.27.5` container (host module cache read-only, `GOPROXY=off`, repo copied into a tmpfs), code tree `ac603b4`:
- `gofmt -l` clean; `go vet ./...` clean for windows, linux, darwin; golangci-lint v2.16.0: 0 issues for GOOS=windows/linux/darwin (after `fe3c49b`); actionlint clean; `govulncheck ./...`: no vulnerabilities; `go mod tidy -diff` clean; `go run ./scripts/sitegen -check`: 49 pages up to date, links ok; cross-builds (CGO_ENABLED=0) linux/darwin/windows x amd64/arm64 OK.
- Windows `go test ./... -count=1`: two consecutive full runs on `fe3c49b`, 23 packages ok each (run 2 alongside the Linux container), and a third on the final code tree `ac603b4`: 23 ok.
- Linux container: first full run (`d7daf8a`) 22 ok + the fakellm flake above; `-race` there found the TLS-config race in the new dist test (fixed). Final tree `ac603b4`: `go test -count=1 ./...` 23 ok, gofmt/vet clean; full `go test -race -count=1 ./...` 23 ok, 0 `DATA RACE`.
- Smoke, real binaries on 127.0.0.1:18960-18966 (target with `-tls-h1`, sessionapp, grpctarget, two `--insecure` TCP agents, serve; all stopped by PID). Run alongside the container, so absolute numbers are noisy; the two modes ran back to back:
  - HTTP `-c 20 -d 4s`: GET h1 70.6k req/s p50 0.271 ms p99 0.909 ms / nethttp 54.9k, 0.337, 1.252; POST (JSON body) h1 61.3k, 0.309, 1.029 / nethttp 49.2k, 0.375, 1.40; 0 failures, all 200.
  - HTTPS (`BenchmarkEngineExternal`, `BRENCH_BENCH_CA`, 50 workers 4 s; `brench run` cannot trust a self-signed cert): GET nethttp 48.7k req/s p50 0.843 ms p99 5.14 ms (32 new conns) / h1 59.6k, 0.721, 3.93 (50); POST nethttp 45.5k, 0.907, 5.24 / h1 60.0k, 0.710, 3.80; 0 failed. `brench run https://...` against the untrusted cert: both modes fail every request with "TLS failure" (h1's probe fails, so the host stays on net/http).
  - `vs` / vs `/sleep?ms=2`, 4 rounds: "A is 5.1x faster than B at p99 (p = 0.029)", ABBA order. ws echo `-c 4 3s`: ~45k msg/s, verdict "p99 0.176 ms" (ms only). gRPC unary `-c 4 3s` 12.7k calls/s 0 failed; server stream (`count 3`) 35,446 streams, 106,338 messages, 0 failures.
  - Distributed gRPC stream, two TCP agents, `-c 4 -d 4s`: 62,357 streams, 187,071 messages, 0 failures, agent lines say calls. `--live` under `scripts/ttycheck` at 120 cols: dashboard in place, 0 wraps, stream rows (`streams 54,698 · messages 164,094 received · msg/s 48,191`, gap row), agent header `calls/s`; the "report" check fails only because a gRPC report has no "Responses" section (as before).
  - HAR: `sessionapp -record` -> `import har` (folded `GET /welcome -> /home`, 7 steps) -> `run -f` sequence `-c 4 -d 3s`: 7 steps x 24, 0 failed on h1 and nethttp; weighted: h1 60,329 requests, nethttp 40,150, skipped > 0 on the steps that need values, `GET /api/items` 0 failed, the rest the stateful 403/404s the har handoff describes, 7-11 x 401 on the cookie-only `/welcome` step. `report --html`/`--md` show the Skipped column.
  - serve: `/health` ok, `POST /api/tests` (POST with JSON body, 4 workers 2 s) completed, 64,968 requests 0 failed, `/results` and `/report.html` 200. The weighted HAR result loaded into serve history: web report step table shows the Skipped column and note; no overflow at 1440 or 375 (cards), 0 console errors (screenshots `steps-1440.png`, `steps-375.png` in the integrator scratchpad).

## Sprint 9 remaining

- [ ] wrk2 (closed loop + second stall run) still unmeasured: needs a source build or Docker, and the owner's OK.
- [ ] A `brench run` way to trust a self-signed certificate (HTTPS smoke and the Mac proof run through the engine benchmark).
- [ ] h1 pool lacks net/http's wantConn hand-off: closed runs report more new connections on h1 (50 vs 19-45); TLS post-handshake messages on an idle socket cost a POST one extra handshake.
- [ ] Weighted mode: cookie-only needs (a step that needs only a cookie does not wait); values only in a folded 3xx's own response are not extracted.
- [ ] Distributed per-agent lines on closed-loop runs read "share 2 workers, 0 calls/s" (the share's configured rate); say nothing or the measured rate instead.
- [ ] Linux bare-metal numbers; CI on GitHub after the push (still unpushed since sprint5's changes).

# Sprint board — Sprint 8: faster HTTP path, protocol and importer gaps, browser pass

Status 2026-12-25: **integrated on local branch `sprint8`** (Windows, Go 1.27.5; Linux parts in a `golang:1.27.5` container). Not pushed, not tagged. Merged with `--no-ff` in this order: `s8/import`, `s8/proto`, `s8/browser`, `s8/engine`. Handoffs: `.agents/handoff/s8-*.md`.

| Workstream | State | What landed |
|---|---|---|
| import | done | `import openapi <URL>` (guarded fetch, own-host `$ref`s, relative servers), `pattern`/`uniqueItems`/XML bodies; HAR absolute `Location` via `relpath`, weighted-mode correlation, cookie jar sees `Set-Cookie` on followed redirects, multipart `params` |
| proto | done | protocol words in terminal percentile hints, live stream rows, resolved bidi `--stream-rate` on agents, `Sample.ok`/`error` (scatter colours failures), discovery with metadata (`POST /api/grpc/methods`), `${env:}` in `websocket.message`/`grpc.data` |
| browser | done | first browser pass of the Sprint 7 UI (1440/375, light/dark): streaming methods in the forms (`kind` from Discover), live fixed-rate tile shows completions vs target, protocol words in web/HTML reports, compare, history, posters/cards/badges, phone overflow and toast fixes |
| engine | done | direct HTTP/1.1 path (`h1.go`) for replayable `http://` requests, shared idle pool, prepared request copy and pre-formatted wire bytes; `BRENCH_HTTP_CLIENT=nethttp`; `BenchmarkSendLateness` |

Integration (sprint8 commits after the merges):
- Conflicts: `docs/guide/web-ui.md` (proto's POST discovery + browser's kinds and stream fields: combined, one API row with `headers` and `kind`), `internal/server/report_proto_test.go` (both new tests kept), `site/docs/web-ui.html` (regenerated). `web/js/proto.js` and `internal/loadtest/grpc_discover.go` auto-merged: proto's POST with header rows and metadata, browser's `kind` and result handling are both in. `s8/engine` merged clean; `transport.go`/`sender.go`/`plan.go` keep import's redirect-cookie hook and `relpath` with engine's h1 hot path (the h1 client uses the same `CheckRedirect`).
- One vocabulary (`0fa0e6e`): three Go copies (cli `unitWordsOf`, render `unitsOf`, server `rptWordsOf`) replaced by `internal/protowords` (`Of`, `Say`, `RateLabel`); `protoOf` in web/js keeps the same table, checked by `TestWordsMatchWebProtoOf` (node). Decision: gRPC server/client streams are **calls** (one stream is one call), bidi records are **round trips** (they were "calls" in web/render/HTML). The terminal totals line, load line, `--quiet` line, per-second label, omission block and verdict now speak the protocol too (proto had only done the percentile hints).
- TUI (`0421279`): rate cell, closed-loop latency hint ("message sent to reply", "gap since the previous message"), counters, backlog/queueing lines and per-second row use the protocol's words; `RunFrame.Words`; stream goldens updated. `TestRunFrameSpeaksTheProtocol`.
- Hand-typed bidi with a stream rate (`72409a4`): live snapshots carry the engine's resolved `targetRps`; the live view switches to the fixed-rate tiles when it arrives. `TestLiveSnapshotCarriesResolvedTarget` (real gRPC target, 20/stream x 2 = 40).
- `TestDistWSSubscribeMergesGaps` (`02ce125`): a timing-bound test bug. The server's push schedule catches up after a stall, so bursts make the median gap tiny (0.02 ms seen); the test now brackets the mean gap (depends only on how many messages arrived) and caps the median. 5/5 after.
- h1 + import (`e85881e`): `BRENCH_HTTP_CLIENT` is read at each run start (was at process start) so one test process can use both clients; `TestCookieJarRedirects` and the sessionapp e2e replay run on h1 and nethttp, both pass.
- Found in verification: golangci-lint QF1001 in `internal/importer/har.go` (`7ff5449`); full `-race` run failed `TestGRPCMethodsSendsMetadata` once with "EOF": a server that refuses reflection at once can make `Send` return `io.EOF`, and the status must then come from `Recv` (grpc-go's documented contract). Fixed in discovery and in run-time reflection (`24455e2`); not reproducible in 300 isolated `-race` runs before or after, so the fix rests on the contract. Smoke found the bidi start line still said calls/s (the kind was unknown before the engine started) and "Round trips300" / "Handshakes12" with no space (`b7cd876`), and the plain (non-TTY) progress line still said req/s (`eda2eb6`).
- Docs: `BRENCH_HTTP_CLIENT` in cli.md's environment table; a Sprint 8 note in performance.md and reference-tools.md (CPU per plain-HTTP request about 48% lower on Windows, reference re-measure pending; the old "less than half the CPU" claims were not restated). CHANGELOG Unreleased, ROADMAP, HANDOFF updated. `site/docs` regenerated (44 pages).

## Sprint 8 verification

2026-12-25, Windows 11 (8 CPUs, Go 1.27.5) plus a `golang:1.27.5` container (host module cache read-only, `GOPROXY=off`, repo copied into a tmpfs):
- `gofmt -l` clean; `go vet ./...` clean for windows, linux, darwin (also on the final tree); golangci-lint v2.16.0: 0 issues for GOOS=windows/linux/darwin (after QF1001; changed packages re-linted on the final tree); actionlint clean; `govulncheck ./...`: no vulnerabilities; `go mod tidy -diff` clean; `go run ./scripts/sitegen -check`: 44 pages up to date, links ok; cross-builds (CGO_ENABLED=0) linux/darwin/windows x amd64/arm64 OK.
- Windows `go test ./... -count=1`: two consecutive full runs after the engine merge, 23 packages ok each (22 + the new `internal/protowords`), and a third on the final code tree (`eda2eb6`, run alongside golangci-lint) 23 ok.
- Linux container: `go test -count=1 ./...` 23 ok (gofmt and vet clean there too); full `go test -race -count=1 ./...`: first run 22 ok + `TestGRPCMethodsSendsMetadata` (EOF, fixed above), rerun on the fixed tree (`24455e2`; the two later commits are CLI wording only) 23 ok, 0 `DATA RACE`; `go test -short -race -count=1 ./...` 23 ok.
- Smoke with real binaries on 127.0.0.1:18880-18886 (target, grpctarget, grpctarget with `-reflection-token`, sessionapp, python http.server for the spec, serve, a second target for the A/B; all stopped by PID): `run -c 10 3s` 106,715 requests 0 failed p50 0.252 ms; `vs` 3 rounds exit 0; `ws` echo 10 ms `--rate 200` 600 messages, 200.0 msg/s, p50 12.1 ms, report says "Messages ... msg/s", "half of messages"; grpc unary `--rate 300` 900 calls 0 failed p50 0.82 ms ("Calls ... calls/s"); server stream `-c 5` 50,730 calls 0 failed, `environment.protocol` grpc server-streaming; bidi `-c 5 --stream-rate 20` 100 round trips/s fixed rate, report "Round trips 200 in 2 s · 100.0 round trips/s"; ws connect `--rate 50` "Handshakes 100 ... 50.0 handshakes/s"; HAR: `sessionapp -record` -> `import har` (7 correlations) -> `run -f seq.yaml -c 4 -d 3s`: 8 steps x 20, 0 failed, codes 200/201/204 only (`GET /welcome` -> 303 + cookie -> `GET /home` 200); OpenAPI from `http://127.0.0.1:18884/spec.yaml`: refused without `--allow-private` (exit 2), with it 2 steps incl. XML body `<pet id="89"><name>golf</name></pet>`, the GET step ran 30,541 requests 0 failed; serve: `/health` ok, GET discovery of the token server 502, POST without headers 502 with the metadata hint, POST with `authorization: Bearer tok123` lists Chat/Collect/Echo/Stream with kinds; token not in the serve log.
- HTTP client A/B and engine before/after, same target (`scripts/target` :18886), `-c 50 -d 5s`, 3 interleaved rounds of sprint7 binary / sprint8 h1 / sprint8 `BRENCH_HTTP_CLIENT=nethttp`, CPU = process user+sys: CPU per 100k requests base 6.22/8.70/8.92 s (median 8.70), h1 4.69/4.53/4.54 (median 4.54, **-48%**), nethttp 8.41/9.14/8.99 (median 8.99, same as base); req/s median 43.3k / 58.0k / 43.1k; p50 median 0.951 / 0.731 / 0.941 ms; p99 5.31 / 4.16 / 5.81 ms; 0 failures in all 9 runs. (Base r1 ran faster than the rest: 60.9k req/s, 6.22 s.)
- Engine benchmarks on the merged tree (`-count=3`): `BenchmarkNewRequest/static` 412-421 ns, 3 allocs; `/parse` 1,040-1,084 ns, 6 allocs; `BenchmarkSendLateness` p50 337-397 µs, p99 1.09-1.15 ms, max 1.4-2.0 ms (unchanged, as the engine handoff says: the Go timer quantum); `BenchmarkEngineLoopback` 86.7k req/s.
- Not run: Mac, oha/ghz re-measure, a browser pass of the integration's live-view change (`adoptTarget`; covered by the server test and `node --check`), ttycheck of the reworded live view (goldens and `TestRunFrameSpeaksTheProtocol` only).

## Sprint 8 remaining

- [ ] Owner actions and v0.2.0 release (open since Sprint 5): Pages, tap/bucket repos and tokens, ruleset, push, tag.
- [ ] Re-measure against oha/k6/vegeta/wrk2/ghz with the h1 engine on a quiet host (Mac or Linux bare metal), then restate the CPU claims in `docs/case-studies/reference-tools.md` and `docs/performance.md` (tables there predate Sprint 8); quiet-host rerun of the wrk2 batch.
- [ ] Direct path for https (HTTP/1.1 ALPN) and POST (needs a stale-connection check); open-model send lateness is the Go timer quantum (~0.35 ms p50 on Windows) and unchanged.
- [ ] Distributed live view has no stream rows (`dist.Live` carries no stream counters).
- [ ] Browser pass of the live view switching to fixed rate for a hand-typed bidi method; the live pill still says "gRPC unary" for an undiscovered method until the switch.
- [ ] HAR redirects replay as two steps (3xx step follows, then the recorded follow-up runs again); weighted correlation cannot order steps (needs a "setup once per user" contract change).
- [ ] Protocol notes in `--json`/Markdown/JUnit outputs still define a "request" per protocol (`protocolNote`); the Markdown/JUnit tables keep `req/s` column names.

---

# Sprint board — Sprint 7: streaming gRPC, protocol UI, share-server ops, proof

Status 2026-12-25: **integrated on local branch `sprint7`** (Windows, Go 1.27.5; Linux parts in a `golang:1.27.5` container). Not pushed, not tagged. Merged in this order: `s7/shareplus`, `s7/grpc`, `s7/uiproto`, `s7/proof`, `s7/fixes`, `s7/filmfix`. Handoffs: `.agents/handoff/s7-*.md`.

| Workstream | State | What landed |
|---|---|---|
| shareplus | done | share-server `--max-age`/`--expires`, `--max-reports`/`--max-total-bytes`, admin list/delete (`--admin-token`), `--trusted-proxies`, access log, PNG cache + ETag, `report --badge-png`, systemd unit and compose file |
| grpc | done | server/client/bidi streaming (`FinalResult.stream`, `--stream-messages`, `--stream-rate`), `--proto`/`--import-path` (protocompile), reflection v1alpha fallback, ws/grpc on agents (`proto1` capability, inline descriptors) |
| uiproto | done | protocol selector and ws/grpc fields on run and compare forms, `GET /api/grpc/methods` discovery with JSON templates, protocol-aware web and HTML reports, history redaction of ws/grpc payloads |
| proof | done | macOS live view (6/6), pacing (macOS stays unpaced) and clock checks, Mac benchmarks, reference comparisons with oha/k6/vegeta/wrk2/ghz, claims fixed |
| filmfix | done | vs cards lead with the verdict's headline metric, p to two significant digits (`stats.FormatP`, never rounded across 0.05), case-study gate section current, `--share-dir` help names badge.png (PNGs were already written), live constant-rate readout labelled `completed` with the target and "catching up", vs table aligned and sized to 80/120 columns (goldens) |
| fixes | done | stall named in the open-model verdict, non-significant vs never headlined, trace mark on cards, share favicon, Content-Type only with a body, samples re-rendered with brench's rasterizer |

Integration (sprint7 commits after the merges):
- Conflicts: CHANGELOG (shareplus/grpc, both kept), `internal/cli/outputs.go` (grpc's redaction vs uiproto's move to `loadtest.RedactProtocol`: kept the move, folded grpc's new fields into it), `site/docs/grpc.html` (regenerated), `web/js/config.js` (uiproto's protocol fields + fixes' `bodyHeaders`). `site/docs` regenerated (44 pages).
- Cross-branch: Streams panel (`FinalResult.stream`: streams, messages, msg/s, time to first message, gaps, half-close to reply) in the web report (`streamPanel`) and the HTML report (`rptStreamView`); Discover lists services with v1alpha fallback (`TestDiscoverGRPCFallsBackToV1Alpha`); compare result rows and hints say msg/s / calls/s; `protoOf` names the gRPC kind from `environment.protocol`; brand tag "honest load benchmarks"; `RedactProtocol` keeps `.proto` names only and drops `importPaths` and `descriptorSet` in history, CLI outputs and share-server scrub (`TestShownConfigRedactsProtoSources`, `TestScrubDocRedactsProtoSources`, extended `TestRedactProtocolConfigs`); API refuses `protoFiles`/`importPaths` (extended `TestAPIRefusesProtosetPath`; MCP stays HTTP-only by its strict decoder). Discovery test updated for the new streaming methods.
- `loadtest.ServiceStalled` is the single stall test (engine omission verdict, CLI verdict, MCP explain), `TestServiceStalled`.
- Found in verification: `TestWSSubscribeCountsMessages` failed with one `timeout` per connection: the subscribe read deadline was set on the wall clock to exactly the run's end, which is on the measurement clock (QPC), so it could fire just before the end. Padded by 100 ms (reads past the end are not counted); 8/8 after.

## Sprint 7 verification

2026-12-25, Windows 11 (8 CPUs, Go 1.27.5) plus a `golang:1.27.5` container (host module cache read-only, no network):
- `gofmt -l` clean; `go vet ./...` clean for windows, linux, darwin; golangci-lint v2.16.0: 0 issues for GOOS=windows/linux/darwin; actionlint clean; `govulncheck ./...`: no vulnerabilities; `go mod tidy -diff` clean; `go run ./scripts/sitegen -check`: 44 pages up to date, links ok; cross-builds (CGO_ENABLED=0) linux/darwin/windows x amd64/arm64 OK.
- Windows `go test ./... -count=1`: the last two full runs on the final code, 22 packages ok each. Earlier runs found `TestWSSubscribeCountsMessages` (real bug, fixed in the engine) and `TestVsRealIdenticalTargetsNoDifference` (a cold first round tipped p50 at the smallest p four rounds allow; the test now tolerates a <15% median shift there).
- Linux container: `go test -count=1 ./...` 22 ok; `go test -short -race -count=1 ./...` 22 ok, 0 `DATA RACE`. Earlier container runs while another agent was testing on all CPUs failed only timing bounds (no race reports) plus two test bugs, fixed: `TestSequenceThinkTime` lower bound, and `TestDistProtoRefusesAgentWithoutCapability` whose stub could send ready before hello.
- Smoke with real binaries on 127.0.0.1:18730-18736 (target, grpctarget, two TLS agents, share-server, serve; all stopped by PID): `run` -c 10 3 s 125,390 requests; `vs` 3 rounds exit 0; `ws` echo 10 ms `--rate 200` p50 10.8 ms; grpc unary 900 calls 0 failed p50 5.96 ms; server stream 60 streams, 600 msgs, 200 msg/s, first p50 21.1 ms, gap p50 5.55 ms; bidi `--stream-rate 20 -c 10` 600 round trips at 200/s; `--proto` client stream, stored config `protoFiles: ["target.proto"]`, no descriptorSet; distributed grpc `--proto` stream over two pinned TLS agents: 60+60 calls, 120 streams, 600 msgs, exit 0, no agent address or fingerprint in the JSON; share-server `--max-age 1h --admin-token --token`: two uploads (one `--expires 10m`), `--list` showed both with expiry, stored ws/grpc payloads `[redacted: N bytes]`; `report --badge-png` 372x40 PNG; `run --share-dir` wrote badge/og/poster PNG+SVG; serve: `/health` ok, `/api/grpc/methods` listed Chat/Collect/Echo/Stream, gRPC Stream run via `POST /api/tests` completed, HTML report has the Streams panel, history holds `[redacted: 48 bytes]` and the `stream` block, `protoFiles` config → 400.
- Not run: browser pass of the new Streams panel and compare wording (tests and `node --check` only), Mac, ttycheck of the changed live readout (TUI goldens updated by filmfix).

## Sprint 7 remaining

- [ ] Owner actions and v0.2.0 release (still open from Sprint 5/6): Pages, tap/bucket repos and tokens, ruleset, push, tag.
- [ ] Browser pass (1440/375, light/dark) of the Streams panel and the compare wording; done only by tests and `node --check` here.
- [ ] Terminal report for ws/grpc still uses request wording in percentile hints ("half of requests were faster").
- [ ] Discovery sends no metadata (servers that need auth for reflection cannot be listed); ws/grpc samples carry no outcome bit (scatter is one colour).
- [ ] `${env:NAME}` in `websocket.message` and `grpc.data`; HAR absolute `Location`, weighted-mode correlation, cookies on redirects; OpenAPI spec as a URL, `uniqueItems`/`pattern`, XML bodies.
- [ ] Quiet-host rerun of the proof batch 2 (wrk2 throughput and second stall run); brench's open-model send lateness (~0.8 ms p50 at 2,000/s) and 2.2x oha's CPU per request are engine work candidates.
- [ ] Live view has no stream rows; bidi `--stream-rate` agent table shows the sent share, not the resolved schedule.
- [ ] docs/samples PNGs are now rendered with brench's rasterizer (Go fonts); re-render in a browser if the gallery needs system fonts.

---

# Sprint board — Sprint 6: share links, HAR replay, WebSocket/gRPC, import gaps

Status 2026-12-25: **integrated on local branch `sprint6`** (Windows, Go 1.27.5; Linux parts in a `golang:1.27.5` container). Not pushed, not tagged. Merged in this order: `s6/share`, `s6/har`, `s6/proto`, `s6/gaps`. Handoffs: `.agents/handoff/s6-*.md`.

| Workstream | State | What landed |
|---|---|---|
| share | done | `brench share` + self-hostable `brench share-server` (redacts again, CSP, hashed delete tokens, rate limit), `--share` on run/vs/llm, `report --site/--png/--og-png`, pure-Go PNG rasterizer |
| har | done | `extract` from `header:`/`cookie:`/`regex:` and JSON array paths, `scenario.cookies` jar per virtual user, automatic correlation in `import har` (`--no-correlate`), `scripts/sessionapp` + end-to-end replay test |
| proto | done | `brench ws` (echo/connect/subscribe) and `brench grpc` (unary, reflection v1 or `--protoset`) on the closed and constant-rate executors with the same CO correction; `protocol:` in config files; `scripts/grpctarget` |
| gaps | done | OpenAPI external `$ref`s, Swagger 2.0, schema-based examples, form/multipart bodies; curl `-F`, URL globbing, `--variable`/`--expand-*`, `-K`; opt-in `${env:}` for serve and mcp (`--expand-env --env-allow`) |

Integration (sprint6 commits after the merges):
- Conflicts: CHANGELOG (all four, both sides kept), `internal/cli/app.go` (command list and help topics: share, share-server, ws, grpc), `internal/loadtest/sender.go` (proto session + har cookie jar in `newSender`), go.mod/go.sum (x/image + grpc/protobuf; `go mod tidy` clean), `internal/server/handlers.go` and `internal/mcp/run.go` (remote-config check before gaps' env expansion). `site/docs` regenerated (35 pages).
- Contract (`internal/models`, all additive, schema v2): `Scenario.cookies`, extract sources; `TestConfig.protocol/websocket/grpc`; `Environment.protocol`. Checked against `docs/report-schema.md`, which now also says where protocol configs are accepted and lists the Sprint 6 contract changes.
- Security: `loadtest.CheckRemoteConfig` refuses `grpc.protoset` (the only file path in a TestConfig) for `POST /api/tests`, `POST /api/compare` (`base`), MCP `run_benchmark` and agents (`agent refused the config`). Decision: WebSocket/gRPC stay allowed through the API with inline data and server reflection (UI has no fields yet); MCP tools are HTTP-only by construction (strict decoder: `protocol`/`grpc` are unknown fields). Tests: `TestCheckRemoteConfigRefusesLocalFiles`, `TestAPIRefusesProtosetPath`, `TestAgentRefusesProtosetPath`, MCP case in the tools test. Real serve: protoset config → 400, inline gRPC config → completed, 12,626 calls, 0 failed.
- Redaction gap found: `--json`/share outputs kept WebSocket `message`/`expect` and gRPC `data` (bodies were redacted, these were not) and a full protoset path. `redactProtocol` now keeps sizes only and the protoset file name; it runs in `redactResult` and for a comparison's base, so `--json`, `--share-dir`, `brench share` and the share server (scrubDoc) all apply it. gRPC metadata is `headers` and was already redacted. Test `TestRedactProtocolConfigs`; real share-server: no secret in stored files, also for a raw unredacted upload.
- `--share`: works for `brench ws` and `brench grpc` (they go through `runOrDist` with the run flags); verified with a real ws run uploading to share-server. `--agents` stays refused for ws/grpc with a clear message.
- Coexistence: gaps moved `${env:}` into `internal/envexpand`; har's importer placeholders and correlation tests pass unchanged; `${env:}` covers url/headers/body (so gRPC metadata) but not `websocket.message`/`grpc.data` (documented limitation, below).
- Did-you-mean checked with the real binary: `--share`, `--message`, `--protoset`, `--method`, `--expand-env`, `--env-allow`, `--no-correlate`, `--server`, `--site` all suggested; curl's own options now also suggest `--expand-*` and the unknown-option message lists `-F`, `--variable`, `--expand-*`, `-K`.
- Load-proof: `TestWSEchoRecoversServerDelay` (p50 35.3 > 35 under the parallel suite) and `TestWSSubscribeCountsMessages` (bursty gaps, p50 0.08 ms on a starved box) now assert invariants (service p50 ≥ the 20 ms delay, corrected ≥ service, mean gap 4–6.5 ms).
- govulncheck found GO-2026-7051 in `golang.org/x/net` v0.60.0 (pulled by grpc, called through net/http IDNA): bumped to v0.64.0. golangci-lint QF1001 in har's correlate.go fixed.

Evidence: see "Sprint 6 verification" below.

## Sprint 6 verification

2026-12-25, Windows 11 (8 CPUs, Go 1.27.5) plus a `golang:1.27.5` container (host module cache read-only, no network):
- `gofmt -l` clean; `go vet ./...` clean for windows, linux, darwin; golangci-lint v2.16.0: 0 issues for GOOS=windows/linux/darwin (after fixing QF1001 in correlate.go and a misspell in a new test); actionlint clean; `govulncheck ./...`: no vulnerabilities (after x/net v0.64.0); `go run ./scripts/sitegen -check`: 35 pages up to date, links ok; `go mod tidy -diff` clean.
- Windows `go test ./... -count=1`: the first run after the merges failed `TestWSCommand` (it asserted the unredacted `expect`, now redacted by design) and two load-sensitive ws tests; after the fixes two consecutive full runs, 22 packages ok each (run 1 alongside golangci-lint on all CPUs).
- Linux container: `gofmt`, `go vet` ok; `go test -count=1 ./...` all 22 ok; `go test -short -race -count=1 ./...` first failed only `TestGRPCRecoversServerDelay` (timing bound under -race, no data race reported), after the invariant fix all 22 ok, no `DATA RACE`.
- Cross-builds (CGO_ENABLED=0) linux/darwin/windows x amd64/arm64 OK.
- Smoke with real binaries on 127.0.0.1:18580-18586 (target, grpctarget, sessionapp, share-server, two agents, serve; all stopped by PID): `run` -c 10 3 s 11,778 requests 0 failed; `vs` / vs /sleep?ms=2 3 rounds exit 0; `ws` echo delay 10 ms `--rate 200 -c 20 -d 3s` 600 messages, 200.0/s, p50 10.8 ms, p99 12.8 ms; `grpc` Echo delay 5 ms `--rate 300` 900 calls, 0 failed, p50 5.91 ms, `environment.protocol` "grpc unary", `-H authorization` and `data` redacted in `--json`; `import har` of a fresh sessionapp recording (6 correlations incl. 2 cookies) + replay `-c 4 -d 3s`: 168 requests, 0 failed, codes 200/201/204 only; `curl -F f=@up.txt -F n=1` 53,867 POSTs 0 failed, body size only in JSON; `--print-config` with `[1-2]` glob → 2 weighted steps; Swagger 2.0 spec for the target (`--methods get,post`) → 3 steps incl. a generated query value and a urlencoded form, 7,090 requests 0 failed; share-server with `--token`: `brench share grpc.json` and `brench ws ... --share` both returned links, `/r/{id}/og.png` 200 image/png 115 KB, og:image absolute, CSP/nosniff headers, no ws/grpc/auth secret in stored files (also for a raw unredacted POST to /api/share); `report --site --base-url` 9 files with absolute og:image; distributed run with two TLS agents pinned by fingerprint `--rate 400 -d 3s --share-dir`: 1,200 requests (600 per agent) 0 failed, no agent port or fingerprint in the JSON or share files; `ws --agents` refused with a clear message; serve: `/health` ok, protoset config → 400, inline gRPC config → completed 12,626 calls 0 failed.
- Not run: Mac, oha/ghz reference comparison, ttycheck (no dashboard code changed in Sprint 6).

## Sprint 6 remaining

- [ ] Owner actions and v0.2.0 release (Sprint 5 remaining, still open): Pages, tap/bucket repos and tokens, ruleset, push, tag.
- [x] Web UI fields for WebSocket and gRPC runs (S7 uiproto).
- [x] gRPC: streaming RPCs, `.proto` parsing (protocompile), reflection v1alpha fallback; distributed ws/grpc runs (S7 grpc).
- [ ] `${env:NAME}` in `websocket.message` and `grpc.data` (today url, headers, body only).
- [ ] HAR: absolute-URL `Location` values, correlation in weighted mode, cookies set on followed redirects.
- [x] Share server: retention/expiry, admin listing, optional X-Forwarded-For trust, PNG cache; badge PNG (S7 shareplus).
- [ ] OpenAPI: spec as a URL, `uniqueItems`/`pattern`, XML bodies.
- [x] serve history redacts ws/grpc payloads to sizes (S7 uiproto).
- [~] Mac checks (dashboards, pacing) and oha/ghz reference comparison done in S7 proof; quiet-machine rerun of batch 2 still open.

---

# Sprint board — Sprint 5: CI after the first push, polish, import

Status 2026-12-24: **integrated on local branch `sprint5`** (Windows, Go 1.27.5; Linux parts in a `golang:1.27.5` container). Not pushed, not tagged. Merged in this order: `s5/ci`, `s5/polish`, `s5/import`. Handoffs: `.agents/handoff/s5-*.md`.

| Workstream | State | What landed |
|---|---|---|
| ci | done | golangci-lint findings fixed, two load-sensitive engine tests on invariants, every action on its Node 24 major, `-short` test matrix (Linux `-race`) blocking + non-blocking full `timing` job, Pages workflow skips deploy while Pages is off, `docs/maintainers.md` |
| polish | done | exact per-second percentiles for distributed runs (protocol v2, optional fields), ttycheck vs/llm markers and narrow-terminal fixes, web UI `maxDialsPerSec`, default dial pacing Windows-only after a Linux re-measurement, gallery from a clean build, 375 px case-study tables |
| import | done | `brench curl` (pasted bash/cmd "Copy as cURL"), `brench import har` and `brench import openapi` (3.0/3.1), `${env:NAME}` placeholders in config files, secrets as placeholders, docs/guide/import.md |

Integration (sprint5 commits after the merges):
- Merges: only CHANGELOG.md conflicted (polish vs import Unreleased entries; both kept). `site/docs/` regenerated with `go run ./scripts/sitegen` after the merges (33 pages, no diff against the merged tree).
- Cross-branch: import's code had two golangci-lint v2.16.0 findings (misspell on a typo test input, S1016 struct conversion), fixed. `${env:NAME}` is filled by `runOptions.testConfig` → `LoadConfigFileEnv`, the single path used by run, `run --agents`, vs, both gate modes and curl (curl builds its base config in place of a file); no other CLI path reads a config file. Pacing: importer and curl never set `maxDialsPerSec`, so generated configs get the platform default (Windows-only pacing), and `--max-dials-per-sec` still overrides.
- `vs` interrupted during round 1: the round row is marked "partial: A only", the verdict says "No round finished on both sides yet: fast (A) finished 1, slow (B) none, so nothing is compared.", and a side with no requests shows n/a (values, B/A, p) in the terminal, Markdown and web reports; JSON unchanged (`docs/report-schema.md` says so). Test `TestInterruptedFirstRoundShowsPartialAndNA`; seen in a real ConPTY run stopped at 3 s.
- `TestEngineClosedThrottle` asserts the limiter's bounds (≤ 105 of 50/s × 2 s, ≥ 25, no failures, no window over 60) instead of 90–110.
- Gallery percentile table at 375 px: the explanation moves under its numbers (was 193 px clipped inside the frame, now 0; no document overflow at 375/1440, light/dark, 0 console errors).
- `-race` (container) found a real engine race: `MetricsSnapshot`/`Live`/`LiveHistograms` read `e.rec` while `Start` was creating it (vs live dashboard). Live readers now wait for `startedAt`, set under the lock after setup. Also a test-only race in `TestLLMCommand`'s handler.

Evidence: see "Sprint 5 verification" below.

## Sprint 5 verification

2026-12-24, code at `9969e95` (the docs commit after it changes only Markdown outside `docs/`):
- `gofmt -l` clean; `go vet ./...` clean for windows, linux and darwin; golangci-lint v2.16.0 (the CI pin): 0 issues for GOOS=windows/linux/darwin; actionlint clean; `govulncheck ./...`: no vulnerabilities; `go run ./scripts/sitegen -check`: 33 pages up to date, links ok.
- Windows `go test ./... -count=1`: four full runs over the integration, the last two on the final code, every package ok each time (the container ran in parallel, so under load).
- Linux `golang:1.27.5` container (host module cache read-only, no network): `gofmt`, `go vet`, `go test -short -race -count=1 ./...` and `go test -count=1 ./...` all 20 packages ok on the final code. Before the fixes, `-short -race` failed `TestLLMCommand` (test race) and, 3 of 3 times, `TestVsLiveDashboard` (engine race); after: 3/3 clean on `internal/cli`, `-count=2` clean on loadtest/dist/compare/server.
- Cross-builds (CGO_ENABLED=0) linux/darwin/windows × amd64/arm64 OK.
- ttycheck (ConPTY, 80 columns): run, vs and llm PASS (in place, widest live column 79, 0 wraps, report markers found, exit 130). The vs capture was stopped at 3 s, inside round 1 B, and shows the new partial row and n/a column.
- Smoke with real binaries on 127.0.0.1:18441–18445 (all stopped by PID): `serve` `/health` (service brench, build info); `run` -c 10 3 s: 99,683 requests, 0 failed; `vs` / vs /sleep?ms=2 3 rounds: exit 0, B/A 2.3x (p 0.100, too few rounds by design); `brench curl` with a pasted bash "Copy as cURL" (Bearer header, `--compressed`): 59,968 requests, 0 failed, note about `--compressed`, the token absent from `--json`; `--print-config` writes `Bearer ${env:TOKEN}`; `import har` (3 entries, Authorization) → sequence config with `${env:TOKEN}`; run without TOKEN exit 2 naming `scenario.steps[1].headers.Authorization`; with TOKEN 99 requests (33 per step), 0 failed, secret absent; `import openapi` (3.0, apiKey scheme, one op without a path example) → 2 weighted steps + "skipped GET /items/{id}: pass --param id=VALUE", run 4,826 requests, 0 failed; interleaved gate same route exit 0, /sleep?ms=20 exit 1; distributed run with two TLS agents pinned by fingerprint, `--rate 400 -d 3s --share-dir`: 1,200 requests (600 per agent), 0 failed, per-second windows 400/400/400, no agent address or fingerprint in the JSON or share files.
- Gallery at 375/1440 px, light and dark (chromium via playwright-core): percentile table clipped 193 px before, 0 after; no document overflow; 0 console errors.

## Sprint 5 remaining

- [ ] Owner actions (docs/maintainers.md): enable GitHub Pages (Source: GitHub Actions); create `samanx10/homebrew-tap` and `samanx10/scoop-bucket` and add `HOMEBREW_TAP_GITHUB_TOKEN` / `SCOOP_BUCKET_GITHUB_TOKEN`; after the first release make the GHCR package public; add the `main` ruleset with the listed required checks (not the timing jobs); then push and tag v0.2.0.
- [ ] Confirm on GitHub after the push: ci.yml green on three OSes with the new action majors and no Node 20 warning; how the non-blocking `timing` jobs behave on shared runners; the pages 404 skip; release.yml with goreleaser-action v7 / docker v4 on the tag.
- [ ] macOS: measure connection pacing (the 128 accept queue) and check the dashboards in a macOS terminal.
- [ ] Quiet-machine benchmark rerun (bare-metal Linux) for docs/performance.md.
- [ ] HAR import: automatic `extract` chaining (find a token in a response and reuse it in later steps); today users add `extract` by hand.
- [ ] OpenAPI import: external `$ref`s, Swagger 2.0, schema-based example values, multipart bodies.
- [ ] curl: `-F` multipart, URL globbing, `--variable`, `-K`.
- [ ] `${env:NAME}` in `brench serve`/`brench mcp` configs (they take configs verbatim today; documented).
- [ ] A "fell back to worst agent" marker per interval for mixed-version distributed runs (contract request, only if mixed versions matter).
- [ ] Partial `vs` rounds beyond round 1: a side's extra finished round still counts in its merged values and the test (unpaired); consider comparing paired rounds only.

---

# Sprint board — Sprint 4: quality, distributed, site, release

Status 2026-12-24: **integrated on local branch `sprint4`** (Windows, Go 1.27.5). Not pushed, not tagged. Merged in this order: `s4/quality`, `s4/dist`, `s4/site`, `s4/release`. Handoffs: `.agents/handoff/s4-*.md`.

| Workstream | State | What landed |
|---|---|---|
| quality | done | Holm-adjusted gate with `--metrics`; load-proof engine/vs/llm tests; `internal/flagx` did-you-mean; `cut off at end of run`; connection pacing `--max-dials-per-sec`; llm `wallSeconds` precision |
| dist | done | agent protocol v2, live dashboard for `run --agents`, `--share-dir`, TLS 1.3 TCP agents pinned by fingerprint, threat model docs |
| site | done | `scripts/sitegen` (+ `-check`, CI job, `TestSiteUpToDate`), guides brought up to date, landing page, report-schema top half restored |
| release | done | `-race` in a Linux container (race fixed), goreleaser snapshot, install scripts verified, `scripts/ttycheck` ConPTY harness, narrow-terminal dashboard fix, benchmark reruns |

Integration (sprint4 commits after the merges):
- `TestConfig.maxDialsPerSec` (contract request from s4-quality): CLI flag → config, engine reads it, serve API validates it (< -1 rejected), vs/interleaved gate get it through the base config, `run --agents` splits it (the default too) across agents, MCP `run_benchmark` takes it. Tests: `TestDialRateFromConfig`, `TestValidateMaxDialsPerSec`, `TestSplitConfigSplitsDialPacing`, `TestMaxDialsPerSecReachesTheConfig`, `TestCreateTestMaxDialsPerSec`.
- did-you-mean knows `--agent-fingerprint`, `--agent-insecure`, `--tls-cert`, `--tls-key`, `--insecure`, `--max-dials-per-sec`.
- docs/report-schema.md checked field by field against `internal/models`: full TestConfig, Assertions, Scenario/Step, MetricsSnapshot tables, error categories (incl. `cut off at end of run`, `invalid request`, `blocked: private address`); gate section already had `adjustedP`, `gated`, `options.gatedMetrics`.
- More load-proof tests: clock bracket checks, fakellm mean ITL, dist slot invariant and live window, engine ramp/warmup/intervals/codes, vs starved-round detection, gate slow route may be "too noisy".
- Progress line and its header cut/wrapped to the terminal width (release leftover: at 50 columns the line wrapped and stacked).
- Guides: CI guide on Holm and 8 rounds, distributed guide (dashboard, share-dir, TLS, limits), landing page dist example pins fingerprints; site regenerated.

Evidence: `go test ./... -count=3` with an 8-goroutine burner (PID started and stopped by the integrator): all 19 packages ok (run 4, after three rounds of fixes; runs 1–3 found the tests fixed above). `go test ./... -count=2` on the final tree, gofmt, `go vet` (also GOOS=linux/darwin), staticcheck, govulncheck ("No vulnerabilities found"), actionlint clean; cross-builds for linux/darwin/windows × amd64/arm64. Smoke with real binaries on 127.0.0.1:18360–18364: `serve` /health and API (maxDialsPerSec -2 → 400, 20 → 201), `run`, `report --share-dir`, `vs`, `doctor`, `llm` vs fakellm, interleaved gate (8 rounds, gatedMetrics p50/throughput/errorRate), distributed run with two pinned TLS agents (`--share-dir`, 1,200 requests, 200/s per agent, no agent port or fingerprint in the outputs), wrong pin → exit 3 "the token was not sent". ttycheck (ConPTY): dist dashboard PASS at 80/120; vs and llm dashboards in place with no wraps and exit 130 (the harness's report check looks for the run report's "Verdict + Responses" and so flags them); progress line at 50 columns PASS, 40 columns no wraps and nothing scrolled.

## Sprint 4 remaining

- [ ] Push, then the first GitHub run of ci.yml, pages.yml and release.yml; tag v0.2.0. (main d2457da was pushed and its first CI run failed; the fixes are in Sprint 5 `s5/ci`. Still needs a push of sprint5 and the owner actions below.)
- [ ] Homebrew tap and Scoop bucket repos and tokens; `brew install` of the generated cask on a Mac, `scoop install` from the manifest. (Steps now in docs/maintainers.md.)
- [x] `-race` on the final tree: Sprint 5 ran `go test -short -race ./...` in `golang:1.27.5` on the integrated sprint5 tree; it found two races (engine recorder read during Start, llm test handler), both fixed, then clean.
- [~] Quiet-machine benchmark rerun (bare-metal Linux) still open. Dial pacing re-checked on Linux (s5-polish: 84 runs, 0 refusals, pacing cost concurrency) → default pacing is now Windows-only; macOS unmeasured.
- [x] Exact per-second percentiles for distributed runs (s5-polish 4fbb2bb: per-window agent histograms, merged per second; old v2 agents fall back to the worst agent).
- [~] `scripts/ttycheck` knows the vs/llm report markers (s5-polish 93d24ac, 12/12 PASS at 40/80/120). macOS terminal check still open.
- [x] Gallery JSON from a clean release-ldflags build; case-study tables and (sprint5) the gallery percentile table fit at 375 px.
- [x] Web UI field for `maxDialsPerSec` in the run and compare forms (s5-polish d705c7f).
- [x] CI fixes from the first GitHub run and Node 24 action bumps (s5-ci: lint findings, two load-sensitive tests, `-short` blocking + non-blocking `timing` job, Pages 404 skip, golangci-lint v2.16.0).

---

# Sprint board — Sprint 3: harden, release prep, live terminal, launch docs

Status 2026-12-24: **integrated on local branch `sprint3`** (Windows, Go 1.27.5, no `-race`: no gcc). Not pushed, not tagged. Six workstreams merged in this order: `s3/harden`, `s3/release`, `s3/tui`, `s3/launch`, `s3/clock`, `s3/gate`. Handoffs: `.agents/handoff/s3-*.md`.

| Workstream | State | What landed |
|---|---|---|
| harden | done (stopped early, leftovers below) | `brench doctor`, error messages with flag/field/fix, strict config files, fuzz targets and fixes (histogram decode, MCP framing), gate/stats epsilon, dist max-in-flight check, `--json/--junit/--md` mkdir, `--no-color` for llm/doctor |
| release | done (snapshot not seen to finish) | `internal/buildinfo`, `/health` build info, User-Agent, distroless Dockerfile, goreleaser v2, install scripts, CI on three OSes, CHANGELOG/SECURITY/CONTRIBUTING |
| tui | done | live dashboards for run/vs/llm (`--live`/`--no-live`), report verdict line |
| launch | done | examples cookbook, three case studies, launch drafts, reviewer brief, README top |
| clock | done | `internal/clock`: QueryPerformanceCounter measurement clock on Windows, engine and llm timing on it, `docs/timing.md` |
| gate | done | interleaved gate (paired rounds, Wilcoxon, noise guard), honest coordinated-omission wording, load-generator vs target stall attribution |

Integration fixes on `sprint3` (orchestrator): `--no-color` + `--live` both kept in `llm`; `loadDescription` restored (harden removed it, the dashboard uses it); doctor's build check prints the buildinfo line and its clock check reports `clock.Describe()`; live view reads the measurement clock; web and HTML reports show "No hidden queueing" only when the engine verdict does, and print the verdict otherwise; gate options JSON in camelCase; `docs/report-schema.md` documents the omission rules and the gate JSON; Go 1.27.5 in go.mod, Dockerfile and docs (govulncheck clean); staticcheck and shellcheck clean; load-sensitive tests fixed by root cause (interval stall chosen by arrival order, gate real runs in ABBA order plus a 50% threshold, queueing test checks sender capacity before bounding drops).

Verification (2026-12-24, commit at the end of the integration): `go build ./...`, `go vet ./...` (also GOOS=linux/darwin), `gofmt -l` clean; `staticcheck ./...` clean; `govulncheck ./...` no vulnerabilities; actionlint clean; shellcheck (docker `koalaman/shellcheck:stable`) clean on scripts and workflow/action run steps; cross builds linux/darwin/windows × amd64/arm64 OK; `docker build` with Go 1.27.5 OK; `go test ./...` twice: run 1 all pass, run 2 one load failure (`TestConstantRateCountsQueueing`, since fixed and passing 6/6 alone and 8/8 under parallel load). Smoke with the real binary: serve `/health` and `/`, run, vs, report `--share-dir`, doctor, llm against `scripts/fakellm`, interleaved gate (same route PASS exit 0, 20 ms route exit 1, private target exit 2 with one message).

## Sprint 3 remaining

- [x] `-race`: run on `s4/release` in `golang:1.27.5` (Linux container); one data race found and fixed (a9e3b83, Stop during Start), 0 races in two full runs after it. Evidence: `.agents/handoff/s4-release.md`, `s4-release-evidence/`.
- [~] goreleaser: `release --snapshot --clean --skip=publish` completed (6 archives, checksums, SBOMs, cask, scoop, images), archive names match the install scripts, install.sh/install.ps1 verified against them. Still open: tap and bucket repos and tokens, the first GitHub run of the workflows, `brew`/`scoop install`.
- [x] Interactive live dashboard: `scripts/ttycheck` (ConPTY on Windows, `script` on Linux) passes at 80 and 120 columns for run, and in sprint4 for `run --agents` with two TLS agents and the vs and llm dashboards (in place, no wraps, exit 130). macOS terminal not checked.
- [~] Benchmarks re-run (Linux `-count=10`, clock A/B on Linux and Windows) in docs/performance.md, but not on a quiet machine.
- [x] `scripts/sitegen` generates `site/docs/` from `docs/`; CI and `TestSiteUpToDate` check it.
- [x] Load-sensitive tests rewritten to assert invariants (s4-quality, then sprint4): `go test ./... -count=3` passes with an 8-goroutine CPU burner.
- [x] Gate: Holm–Bonferroni over gated metrics (default p50, throughput, errorRate).
- [x] Connection pacing for the cold-start storm (`--max-dials-per-sec`), "did you mean" for flags/commands, error-message review.
- [x] Distributed runs: live dashboard, `--share-dir`, TLS-pinned TCP agents.

---

# Sprint board — Sprint 2: the complete app (done)

Status 2026-12-24: all eight workstreams merged into `sprint2`; `go build`, `go vet`, `gofmt -l`, `go test ./...` pass on Windows (no `-race`: no gcc). Sprint 3 is assembled on branch `sprint3`.

Development happens on this Windows machine: repo `~\dev\brench`, base branch `sprint2`. Each workstream has a worktree `~\dev\brench-wt\<ws>` on branch `s2/<ws>`. Go 1.27 is on PATH (`go`). The Mac is not used by workstreams. No `-race` on Windows unless gcc exists (skip it, say so). Sprint 1 (honest engine, CLI, UI) is done: read `.agents/handoff/{engine,cli,ui}.md` for what exists.

Shared rules: AGENTS.md principles; contract files in `internal/models/` (`models.go`, `compare.go`, `llm.go`) are fixed — add new contract needs to "Contract requests" below and work around them. `internal/stats` (Mann–Whitney U, bootstrap median-ratio CI, `Compare`) is ready for use. **CLI commands**: add your command in its own file `internal/cli/cmd_<name>.go` and register it with exactly one `case` line in the dispatcher plus one line in help; the orchestrator resolves those tiny conflicts. **Server endpoints**: put them in your own file `internal/server/api_<name>.go`, register routes with one line in `server.go`. Commit locally on your branch, Conventional Commits, no AI attribution, never push. Write `.agents/handoff/s2-<ws>.md` at the end with evidence.

Ports per workstream for local tests (127.0.0.1 only, never 0.0.0.0): vs 18100–18109, share 18110–18119, gate 18120–18129, llm 18130–18139, mcp 18140–18149, dist 18150–18159, site 18160–18169, ui 18170–18179.

## vs — `brench vs A B`
Owns `internal/compare/`, `internal/cli/cmd_vs.go`, `internal/server/api_compare.go`.
- [x] Interleaved rounds (A,B,B,A,…; order alternates), shared base config (all `run` flags), warmup per side once, `--rounds`, `--round`, `--label-a/b`, `--alpha`, `--min-change`.
- [x] Merge histograms across rounds per side (exact, not averaged); per-round summaries; `VsMetric` for p50/p95/p99/p999/throughput/errorRate via `stats.Compare` (lower-is-better flips for throughput); `Winner` + one-sentence `Verdict` with CI and p.
- [x] Terminal report (side-by-side table, ratio bars, verdict), `--json`, `--md`, exit code 0 always unless error (gate does pass/fail).
- [x] Server: `POST /api/compare` (same safety rules/limits as tests, one active run at a time shared with tests), `GET /api/compare/{id}`, `GET /api/compare` list, `WS /ws/compare/{id}` progress; persisted in the store (new file or new key; don't break test history).
- [x] Tests incl. a real vs of two local servers with different latency where B is reliably detected slower, and two identical servers giving "no significant difference".

## share — posters, badges, `brench report`
Owns `internal/render/`, `internal/cli/cmd_report.go`, `internal/server/api_share.go`.
- [x] Pure-Go SVG renderers: run poster (1200×630 OG card + tall 1080×1350 poster) and vs poster (like a Node-vs-Rust benchmark poster: title, verdict, headline ratio, bars for p50/p99/throughput, environment, method line), shields-style badge SVG (`p99 12ms @ 5k rps`). System font stack, no external requests, light/dark.
- [x] `brench report <run.json|vs.json> [--html out] [--svg out] [--og out] [--badge out] [--md out]` auto-detects Run vs Comparison vs LLMRun JSON. `--html` reuses the server's HTML report (export a function from a new file `internal/server/export.go` wrapping `serveReportHTML`'s renderer; do not edit report.go beyond exporting if unavoidable).
- [x] `brench run`/`vs` gain `--share-dir DIR` writing html+svg+og+badge+json there (one line each in cmd files — coordinate via the dispatcher only if needed; otherwise implement in `report` only and document).
- [x] Server: `GET /api/tests/{id}/poster.svg`, `/og.svg`, `/badge.svg`, and the same for compare. Golden-file tests for SVG output; XML-escape every user string.

## gate — CI regression bot
Owns `internal/gate/`, `internal/cli/cmd_gate.go`, `action.yml` (repo root, composite GitHub Action), `.github/workflows/brench-gate-example.yml`, `docs/ci.md`.
- [x] `brench gate --baseline base.json --current cur.json` or `brench gate --baseline-url URL --config file --runs N` (runs N times itself). Compares per-run p50/p95/p99/throughput/errorRate distributions with `stats.Compare`; regression only when significant and > `--max-regression` (default 10%). Outputs terminal + `--md` PR-comment (table with ratio, CI, p, verdict emoji-free) + `--json`; exit 1 on regression, 0 otherwise.
- [x] Baseline file format: `{schemaVersion, runs: [FinalResult...]}` (`brench gate --save-baseline out.json --runs N`).
- [x] `action.yml`: installs brench (go install at the action ref), runs the target command, restores/saves a baseline via actions/cache keyed on default branch, posts/updates one PR comment (uses `gh` CLI with GITHUB_TOKEN), fails on regression. Document clearly in docs/ci.md with a copy-paste workflow.
- [x] Tests: synthetic baselines (same → pass, 20% slower → fail, noisy but same → pass).

## llm — `brench llm`
Owns `internal/llm/`, `internal/cli/cmd_llm.go`, `internal/server/api_llm.go`, `scripts/fakellm/` (fake OpenAI-compatible streaming server for tests).
- [x] Streams `POST {base}/chat/completions` with `stream:true` (SSE), measures TTFT, inter-token latency, e2e, per-stream and aggregate output tokens/s, using HDR histograms from the engine package (reuse it; export what you need via a small exported API in a new file in internal/loadtest only if needed — list in handoff). Concurrency sweep `--concurrency 1,4,16`, per level `--duration` or `--requests`. `--api-key-env NAME` reads the key from an env var (never stored, never printed). Usage tokens when the server sends `stream_options.include_usage`, else estimate and flag.
- [x] Prompt sets short/medium/long built in, `--prompt`/`--prompt-file`. Same private-IP safety as run (Ollama on localhost needs `--allow-private`).
- [x] Terminal report per level (TTFT p50/p99, ITL p50/p99, tok/s), knee detection in the verdict ("throughput stops scaling after concurrency 8"), `--json`, `--md`.
- [x] Server endpoints `POST /api/llm`, `GET /api/llm/{id}`, list; persisted.
- [x] `scripts/fakellm` with configurable TTFT/ITL/tokens and tests that check brench recovers the configured TTFT/ITL within 10%.

## mcp — agents use brench
Owns `internal/mcp/`, `internal/cli/cmd_mcp.go`, `docs/agents.md`, `llms.txt` (repo root).
- [x] `brench mcp` = MCP server over stdio (JSON-RPC 2.0, protocol 2025-06-18, initialize/tools/list/tools/call, no external deps). Tools: `run_benchmark` (config → summary + report path), `compare_targets` (vs), `benchmark_llm`, `explain_result` (plain-English reading of a report JSON incl. omission verdict), `list_runs`/`get_run` (reads the store), `check_regression` (gate). Each tool enforces the same safety limits; private targets only with an explicit `allowPrivate` argument AND server started with `--allow-private`.
- [x] Results are concise structured JSON (no giant histograms unless asked). Tool descriptions written for agents.
- [x] Tests driving the server over pipes. `docs/agents.md`: setup snippets for Claude Code, Claude Desktop, Cursor, Codex; JSON-output recipes for agents using the CLI directly. `llms.txt` describing the project for LLMs.

## dist — load from many machines
Owns `internal/dist/`, `internal/cli/cmd_agent.go`, and the `--agents` flag wiring (one line in run's flag set; coordinate by adding it in `cmd_agent.go` via an exported hook the run command calls — if impossible, document a `brench run-dist` command instead).
- [x] `brench agent --listen 127.0.0.1:PORT --token T` worker mode, and controller `brench run ... --agents host1:port,host2:port --agent-token T` (or `--agents ssh://user@host` which starts `brench agent --stdio` over ssh and talks over stdin/stdout — preferred, no open ports). Controller splits rate/concurrency across agents, starts them in sync (start-at timestamp), collects serialized HDR histograms + counters + intervals, merges into one FinalResult with `environment` per agent.
- [x] Clock-skew check and warning; agent failures reported, partial results labelled.
- [x] Tests with two in-process agents over pipes producing a merged result equal (counts) to the sum.
- [x] `docs/distributed.md`.
  Evidence: `.agents/handoff/s2-dist.md`. `--agents` is stripped in `cmd_agent.go` (`runOrDist`), one dispatcher line changed.

## site — website and docs
Owns `site/` (static site, no build step, deployable to GitHub Pages), `.github/workflows/pages.yml`, `docs/guide/` (markdown guides). Use the Banger kit (Full track landing page; Lean build, one Verified browser pass).
- [x] Landing page: one-line pitch, 30-second quickstart, the "honesty" story with an interactive coordinated-omission demo (pure JS simulation: closed vs open load against a server that stalls; shows the hidden p99), feature sections (run, vs, share, gate, llm, mcp, dist), comparison table vs k6/oha/vegeta/wrk2 (factual), install, FAQ.
- [x] Docs pages (HTML, rendered from hand-written content, shared layout): Getting started, Concepts (percentiles, coordinated omission, open vs closed load, warmup, why per-second windows) written for freshers, CLI reference, Config reference, Web UI, Compare, CI gate, LLM, MCP/agents, Distributed, FAQ/troubleshooting. Content must match the code (read cmd files and README).
- [x] Example report gallery using real JSON produced by brench (run `go run . run …` against `scripts/target`).
- [x] Lighthouse-quality basics: responsive 375–1440, dark mode, accessible, fast, no external fonts/CDNs, OG tags.

## ui — web app v2
Owns `web/`, `internal/server/report.go`. Banger Standard track; reach ≥ 85 on an independent critique (Sprint 1 scored 76: mobile 5, expert credibility 6, web vs HTML report consistency 6).
- [x] Verify every view against REAL engine output (run `go run . serve` + `scripts/target`, start runs from the UI). Fix any mismatch with fixture assumptions.
- [x] Collapsible "edit run" panel on ≤1080 px, better empty state, consistent web vs HTML report.
- [x] New views: **Compare (vs)** consuming `models.Comparison` (side-by-side, ratio bars with CI whiskers, per-round dots, verdict), **LLM** consuming `models.LLMRun` (TTFT/ITL/tok/s vs concurrency charts), share buttons (download poster/og/badge via the share endpoints, copy Markdown), history listing tests + comparisons + llm runs. Build against fixtures `web/fixtures/compare.json`, `web/fixtures/llm.json` that match the contract exactly; endpoints land in parallel (`/api/compare*`, `/api/llm*`, `/api/tests/{id}/poster.svg` etc.).
- [x] Keyboard shortcuts (r = run, s = stop, ? = help), command palette-lite, onboarding hints for first-time users.
  Evidence: `.agents/handoff/s2-ui.md` (62 Playwright checks at 320/375/768/1440, light and dark, 0 failing, 0 console errors). Merged into `sprint2` 2026-12-24.

---

## Contract requests
- [x] (s4-quality, done in sprint4) `TestConfig.MaxDialsPerSec int` (0 = engine default 500/s after a burst of 50, -1 = no limit), so `serve`, `vs`, `gate --baseline-target` and agents can set connection pacing; today only `run` and sequential `gate` take `--max-dials-per-sec` (`Engine.SetDialRate`), everything else uses the default. Also an error-category list in the schema doc that includes `cut off at end of run`.
- (dist) `Environment.Agents []AgentEnv` (label "agent N", brenchVersion, os/arch/cpus, clockOffsetMs, rttMs, share rate/workers, requests, status, error) and `FinalResult.Partial bool`. Today the merged report carries the controller environment only and the partial label lives in `test.error`.

## Integration log
- 2026-12-23: Sprint 1 squashed into one commit on the Mac (`dev` branch). Sprint 2 base adds `internal/stats`, contract `models/compare.go` + `models/llm.go`.
- 2026-12-24: `s2/ui` merged into `sprint2` (clean merge). Smoke on Windows: `serve` /health and / OK, `run` and `vs` against `scripts/target` OK. Sprint 2 done.
