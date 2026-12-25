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

Development happens on this Windows machine: repo `C:\Users\Admin\dev\brench`, base branch `sprint2`. Each workstream has a worktree `C:\Users\Admin\dev\brench-wt\<ws>` on branch `s2/<ws>`. Go 1.27 is on PATH (`go`). The Mac is not used by workstreams. No `-race` on Windows unless gcc exists (skip it, say so). Sprint 1 (honest engine, CLI, UI) is done: read `.agents/handoff/{engine,cli,ui}.md` for what exists.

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
