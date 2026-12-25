# Sprint 10 handoff: reports (make results valuable)

Branch `s10/reports` (from `sprint9` `82eec23`), worktree `../brench-wt/s10-reports`. Not pushed.

## What landed

| Commit | What |
|---|---|
| `0b4d243` | `internal/insights` (new, pure, unit-tested): `Analyze`/`AnalyzeWith(r, Extra{ClientCPUPct})` -> `Report{Verdict, Trust (high/medium/low), TrustWhy, Findings[], Next}`; `Finding{ID, Severity (info/warning/critical, JSON as text), Title, Detail, Next, Trust}`. Rules: run-failed, no-requests, errors (by class, first failure time from samples, per-class next step), timeouts, assertions, partial, rate-missed (ramp-aware, in-flight capacity estimate), queueing / client-bottleneck (same gap test as the engine's omission verdict; MaxQueueDelay >= gap/2 means queueing), stall / tail (`loadtest.ServiceStalled`, TTFB check for client-side time, periodic spike detection), saturation (first vs last third of windows), connection-churn, warm-up (with a recurrence guard so periodic stalls are not called warm-up), few-samples, short-run, cancelled, closed-loop, healthy. `LiveHint(Live)` for live views; `ReadComparison(c)` -> `VsReading{Headline, Confidence, Noisy, Noise}`. Thresholds are exported constants (rules.go, live.go, vs.go). Wording via protowords. |
| `c5425b9` | Terminal report: "What this means" block (top 3 findings, trust with reason, `Next:`) after Assertions, before the footer (`internal/cli/report_insights.go`, one call in `RenderReport`). Number+unit never split when wrapping. Markdown run summary: `#### What this means` list after the summary table (`render.FindingsMarkdown`/`RunFindingsMarkdown`, one call in `cli/markdown.go`). `--quiet` unchanged (tested). |
| `6ab4812` | `render.WindowsCSV`, `render.StepsCSV`, `render.RunCSV(w, r, "windows"|"steps")`, `ErrNoCSVData`, header vars. Step names neutralised against spreadsheet formulas. **Not wired to a flag**: the cli workstream owns flags; suggested `-o csv` (windows) and `-o csv:steps` or a `.steps.csv` sibling. |
| `45e7ca3` | HTML run report (`internal/server/report.go` + new `report_insights.go`): "What this means" card before the readouts (verdict sentence, key numbers, trust pill with reason, Next), Findings panel before the charts, flags and backtick spans set in `<code>`, native `<title>` tooltips per second on every time chart (with units), hover tint, hidden in print. Already had dark mode, 375 px layout and print CSS. |
| `08daf7b` | TUI: live hint replaces the footer line (frame height unchanged) while measuring; reads only closed windows (changes at most once a second); shortened at 60 cols (drops the advice, then the parenthetical). New goldens `run-behind-*` and `run-failing-*` at 60/80/120; all existing goldens unchanged. |
| `ba89cb9` | vs: "In short" line (difference in ms or rate unit, percent, confident / very confident / not sure; "small in absolute terms" under 0.1 ms) and a "Noise" line when per-round CV > 20%, in `compare.RenderText`, `compare.WriteMarkdown`, `render.VsMarkdown`, `render.VsHTML`. Goldens updated deliberately: `internal/compare/testdata/vs-text-*.txt`, `internal/render/testdata/golden/vs-*.{md,html}`, `llm-ollama.html` (shared CSS only). |
| `7809612` | `docs/guide/reading-results.md` (every section, every finding with its rule and constant, trust, live hints, vs reading, CSV columns), guide index row, sitegen page entry, `site/docs` regenerated (50 pages, links ok). |

## Files outside internal/render and internal/tui (keep in mind when merging)

- `internal/cli/report.go` (one line: `p.meaning(r)`), `internal/cli/markdown.go` (one line: `md.findings(r)`), new `internal/cli/report_insights.go` + test. cli owns these; conflicts should be trivial.
- `internal/server/report.go` (struct field `Insight`, `rptSvgSeries.Unit`, tooltip loop, CSS, two template blocks, `v.Insight = rptInsight(fr)`), new `report_insights.go` + test.
- `internal/compare/render.go` (In short / Noise lines).
- `scripts/sitegen/main.go` (one page entry), `docs/guide/README.md` (one row).

## For the integrator

- Wire `render.RunCSV` to `-o csv` (and steps). The doc's CSV section names the functions, not a flag; add the flag there when wired.
- SLO (cli's `--slo` + new `slo` block): a natural next rule in `insights` (critical finding "SLO missed: p99 X > Y") and a line in the HTML card; not done here because the block does not exist on this branch.
- Web UI / MCP can serve `insights.Analyze(r)` as JSON as is (`Report` marshals cleanly). `internal/mcp/explain.go` has an older, separate reading; consider switching it to insights.
- `Extra.ClientCPUPct` is unused until the engine records client CPU (contract request if wanted: an additive `environment.clientCpuPct` or similar).

## Verification

- `go test ./internal/insights ./internal/render ./internal/tui ./internal/compare ./internal/server ./internal/cli` pass; full `go test ./...` at the end: 26 packages ok, `internal/loadtest` failed once on `TestH1EngineHTTPSMatchesNetHTTP` (untouched code, machine loaded by other workstreams); it passed 3/3 on rerun (`-count=3`). gofmt clean, `go vet ./...` clean.
- Real runs against `scripts/target` on 127.0.0.1:19080 (stall `--rate 500`, closed `-c 20`, `/status?code=503`, `/sleep?ms=1500 --timeout 1s`, `/sleep?ms=20 --rate 2000 --max-in-flight 10`, and a `vs`): findings read as expected (stall 247x, 100% HTTP 503, 12 timeouts + few samples, rate missed 398/2000 with "--max-in-flight 75"), noisy vs flagged ("p99 of B varied 111%").
- Browser pass of the HTML report (Playwright, served from the scratchpad on :19081): 1440 light, 375 dark (no horizontal overflow, scrollWidth 360), print media; screenshots in the scratchpad (`behind-1440.png`, `err-findings-1440.png`, `behind-375-dark.png`, `stall-print.png`).
- Not done: a TTY pass of the live hint with `scripts/ttycheck` (goldens and unit tests only).

## Surprises

- On a busy machine, closed-loop loopback runs show p99/p50 of 15-50x; the closed-loop tail is deliberately never called a "stall" (latency there includes brench's own scheduling).
- The `run-constant` render fixture reads as client-bottleneck (TTFB p99 128 ms vs service p99 616 ms), which matches the engine's own rule 5.
- Full `go test ./internal/cli` once hit the 10 min timeout while other workstreams loaded the machine (same tests pass in ~2 min alone).
