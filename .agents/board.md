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

- [ ] `-race` (needs gcc or the Mac / Linux CI).
- [ ] `goreleaser release --snapshot --clean` to completion and archive names vs install scripts; Homebrew tap and Scoop bucket repos and tokens; workflows have never run on GitHub.
- [ ] Interactive check of the live dashboard in Windows Terminal, conhost and a macOS terminal (only piped/non-TTY output was tested).
- [ ] Re-run docs/performance.md benchmarks and the clock throughput A/B on a quiet machine (ideally Linux, `-count=10`).
- [ ] Regenerate `site/docs/*.html` from `docs/guide/*.md` (no generator in the repo; site pages do not mention `--live`, doctor's clock check or the interleaved gate yet).
- [ ] Still load-sensitive, pass alone: `TestKneeFromSaturatedServer` (scripts/fakellm), `TestVsRealDetectsSlowerTarget` (p50 p ≤ 0.01 assertion), `TestReportV2Sections`, `TestLLMCommand`. One unexplained run of `TestConstantRateCountsQueueing` did not finish within 13 s and the test took 111 s; not reproduced in 14 later runs (looks like the whole process was starved).
- [ ] Gate: four metrics share alpha 0.05 without a multiple-comparison correction, so an unchanged build can fail on a noisy tail percentile; consider Holm or gating on p50 + throughput by default.
- [ ] Cold 1000 req/s run with connection refused on Windows (harden item 4; listen backlog during the dial storm), `--bogus` flag "did you mean", vs/report/llm error-message review.
- [ ] Distributed runs: no dashboard, no `--share-dir`, TCP agents unencrypted.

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
- (dist) `Environment.Agents []AgentEnv` (label "agent N", brenchVersion, os/arch/cpus, clockOffsetMs, rttMs, share rate/workers, requests, status, error) and `FinalResult.Partial bool`. Today the merged report carries the controller environment only and the partial label lives in `test.error`.

## Integration log
- 2026-12-23: Sprint 1 squashed into one commit on the Mac (`dev` branch). Sprint 2 base adds `internal/stats`, contract `models/compare.go` + `models/llm.go`.
- 2026-12-24: `s2/ui` merged into `sprint2` (clean merge). Smoke on Windows: `serve` /health and / OK, `run` and `vs` against `scripts/target` OK. Sprint 2 done.
