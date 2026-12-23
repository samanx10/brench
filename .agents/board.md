# Sprint board — Sprint 1: honest engine + truthful repo (roadmap weeks 1–2)

Integration branch: `chore/foundation` (module renamed, contract v2 in `internal/models`, agent workspace).
Each workstream branches from it in `../brench-wt/<workstream>`.

Goal of the sprint: every number brench prints is defensible, the repo tells the truth about itself, and the UI shows the honest report beautifully.

---

## Workstream `engine` — branch `feat/honest-engine`

Owns `internal/loadtest/`, `internal/store/`, `scripts/` (new), engine-side wiring in `internal/server/` (non-report). Read: benchmark-methodology, go-hot-path, verify-brench.

Acceptance:
- [x] HDR-style histogram (own small log-linear implementation or `github.com/HdrHistogram/hdrhistogram-go`; justify in handoff), mergeable, used for every LatencyStats incl. p99.9, exact max, stddev, count.
- [x] Recording without a global per-request mutex (sharded per worker), `go test -race` clean, `BenchmarkRecord` added with ns/op + allocs/op in handoff.
- [x] `constant-rate` executor: dispatcher with absolute slots, bounded senders (`maxInFlight`), dropped iterations counted, latency from intended start, service time tracked separately, rate ramp when `rampUpSeconds` > 0. Default executor rule from the contract (`rate > 0` → constant-rate).
- [x] `closed` executor keeps today's behaviour (optional throttle), fixed status lifecycle: duration end → `completed`, user stop → `cancelled`.
- [x] Warmup excluded from all numbers; `durationSec` = measured window.
- [x] Per-second `IntervalStat` windows (non-cumulative) in `FinalResult.Intervals` and in live `MetricsSnapshot.Interval`; cumulative fields stay correct.
- [x] httptrace `PhaseStats` (DNS/connect/TLS/TTFB/transfer, connReusePct, newConns).
- [x] `OmissionReport` filled for both executors, with a plain `verdict` sentence.
- [x] `Histogram` buckets (~60–100 log buckets) and `Samples` (true uniform reservoir, ≤5000).
- [x] Scenarios: `mode: sequence` runs steps in order per iteration with `extract` → `{{.Vars.x}}`, `thinkTimeMs`; weighted mode unchanged; legacy `extractor`/`{{.Prev.x}}` still work; `StepStats` per step.
- [x] `Environment` filled; `SchemaVersion` = 2; store loads schema-1 history without crashing.
- [x] `scripts/target` test server (routes in verify-brench) and all 7 verify-brench checks run with numbers recorded in the handoff.
- [x] Engine API used by server/cli unchanged or updated in the same commit (`NewEngine`, `Start`, `Stop`, `Wait`, `MetricsSnapshot`, `FinalResult`).

## Workstream `cli` — branch `chore/cli-and-repo-truth`

Owns `main.go`, `internal/cli/`, `internal/config/`, `cmd/` (delete), `README.md`, `FUTURE.md` (→ `docs/ROADMAP.md`), `docs/` (except report-schema.md), `examples/`, `.github/`, `Makefile`, `Dockerfile`, `compose.yaml`, `.goreleaser.yml`, `api-benchmark.service` (rename), `prometheus.yml`, `LICENSE` (new), `.golangci.yml`.

Acceptance:
- [x] Commands: `brench run [URL] [flags]`, `brench <URL> [flags]` (shortcut for run), `brench serve` (web UI), `brench version`, `brench help`. No-args prints help. `cmd/server` removed.
- [x] Run flags (keep old long names as hidden aliases): `-c/--concurrency` (alias `--workers`), `-d/--duration` (Go duration or seconds, default 10s), `-r/--rate` (alias `--rps`), `-m/--method`, `-H/--header` (repeatable), `-b/--body`, `--body-file`, `--timeout`, `--warmup`, `--ramp`, `--max-in-flight`, `--executor`, `-f/--config` (alias `--config`), `--json FILE`, `--junit FILE`, `--md FILE`, `--allow-private`, `--quiet`, `--no-color`, `--name`. Ctrl-C stops the run gracefully and still prints/writes the (cancelled) report.
- [x] Live terminal progress line (rps, p99, errors, elapsed) that degrades to plain lines when not a TTY.
- [x] Final terminal report built from schema v2: summary, latency table incl. p99.9 with one-line beginner hints, a compact histogram bar chart, phases, status codes/errors, the coordinated-omission callout, assertions pass/fail. `--quiet` prints one line. Colours off when not a TTY or `--no-color`/`NO_COLOR`.
- [x] `--md` writes a GitHub-flavoured Markdown summary suitable for a PR comment.
- [x] Exit codes: 0 pass, 1 assertions failed, 2 usage/config error, 3 run failed.
- [x] `go 1.24` or newer in go.mod; version injected via ldflags (`-X main.version`), `brench version` prints version, commit, Go version.
- [x] Repo truth: README rewritten from scratch (pitch, 30-second quickstart, why honest numbers, CLI reference, UI, config reference, safety, how it compares to k6/oha/vegeta/wrk2 — factual, no invented claims), roadmap in `docs/ROADMAP.md` (from our plan: weeks 1–2 honest engine; 3–4 `brench vs` + share links; then PR regression bot, `brench llm`, agents/cloud, leaderboard), MIT `LICENSE` (copyright 2026 Saman Pandey), no references to files that don't exist.
- [x] CI: gofmt check, vet, `go test -race`, build, golangci-lint, and a smoke run of the binary against a local target. Goreleaser: binary `brench`, owner `samanx10`, linux/darwin/windows × amd64/arm64. Dockerfile: `brench serve`. Makefile targets updated.
- [x] `examples/` updated to the new flags/config fields (incl. a constant-rate example and a sequence scenario), each one validated by a test that parses it.

Evidence and open issues: .agents/handoff/cli.md. Not verified: GitHub Actions runs, golangci-lint, goreleaser, docker build (tools absent, nothing pushed).

## Workstream `ui` — branch `feat/ui-honest-report`

Owns `web/`, `internal/server/report.go`. Uses the Banger kit (Standard track, redesign of an existing app: adopt the current vanilla stack, no frameworks, no build step). Lean mode while building; one Verified browser pass before the final commit.

Acceptance:
- [x] Redesign with a distinct, credible "instrument" identity (not a generic admin form): design tokens in CSS custom properties, light + dark, 1440 and 375 px layouts, keyboard and screen-reader friendly.
- [x] Config panel speaks the new contract: mode switch "Concurrency (closed)" vs "Fixed rate (open)" with one-line explanations, warmup, max in-flight, scenario builder with weighted/sequence mode, per-step `extract` and think time.
- [x] Live view plots per-second `interval` data (RPS, p50/p95/p99, errors, in-flight, dropped), not cumulative values.
- [x] Final report: big honest summary, latency percentiles incl. p99.9, histogram, request scatter over time from `samples` (status-coloured), phase breakdown bar, per-step table, status/errors, environment, and the coordinated-omission callout ("closed-loop tools would show p99 = X; users waited Y").
- [x] Every metric has a beginner hint (tooltip or inline), written plainly.
- [x] History + diff still work with schema 2 runs and do not crash on schema 1 runs.
- [x] `report.go` renders a self-contained, good-looking HTML report from schema v2 (inline CSS/SVG, no external requests), printable.
- [ ] Works with a hand-written schema-v2 fixture (`web/fixtures/report-v2.json`) before the engine lands; verified again against real engine output at integration. _(fixture half done; real v2 engine output not yet seen — see .agents/handoff/ui.md)_

---

## Contract requests

(Workstreams: add requests here — field, type, why. Orchestrator decides and updates `internal/models` + `docs/report-schema.md`.)

- cli: a way to stamp `Environment.BrenchVersion` from the binary for runs started by `brench serve` (e.g. `loadtest.Version` set by cli at start-up). Not a schema change. Workaround: the CLI fills it when empty or `dev`.
- engine: `OmissionReport.backloggedPct` (number, %): share of constant-rate requests whose slot was already overdue when a sender became free, i.e. they waited because every sender was busy. `lateStartsPct` also counts generator timer jitter; this field separates target queueing from generator lateness. The engine computes it today and uses it only for the verdict wording.
- engine: `MetricsSnapshot.backlog` (int): constant-rate slots due but not yet sent, live. `droppedIterations` is only known at the end (unsent backlog when the window closes), so the live view has no queueing signal besides p99.

## Integration log

(Orchestrator: merges, conflicts resolved, verification results.)
