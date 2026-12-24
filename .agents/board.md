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
