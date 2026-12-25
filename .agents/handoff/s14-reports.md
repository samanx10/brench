# Handoff: s14-reports (branch `s14/reports`, from `sprint13` 1331d55, Windows)

Status: **done.** 2026-12-26. Windows 11, Go 1.27.5, node 22. Local commits only, no AI trailers, not pushed. Servers used (all stopped by PID): scripts/target 19820, serve 19821, TCP agents 19822/19823 (`--insecure`), scripts/fakellm 19824, controller `--prometheus` 19825. Browser closed.

## Commits

| Hash | Commit |
|---|---|
| 857fd1f | feat(serve): HTML report and CSV for comparisons; downloads named after the result |
| 6942543 | feat(cli): vs and llm write HTML reports and CSV like run |
| a47b68d | feat(ui): comparisons get Open report, HTML report, CSV and Rounds CSV in the menu |
| 92f91c3 | feat(report): brench CPU and an Agents table in the setup, web and HTML |
| 22cffc6 | feat(dist): agents stream check counts and data use (livechecks1) |
| 94af02f | docs: comparison and LLM HTML reports and CSV, live checks across agents, agents and brench CPU in reports |
| 91b84c5 | fix(report): comparison report shows both targets in full (redacted), chart sized like the LLM charts |
| 4bc30e5 | docs: s14-reports handoff |
| da2bf01 | feat(ui): Compare view shows brench CPU per side |
| 82231b7 | feat(dist): the plain progress line names the checks so far |
| 2e51551 | fix(cli): vs refuses the metrics exporters; completions leave out every flag vs refuses |
| 7aa6552 | refactor(render): drop the poster-page HTML writers; the comparison report speaks the protocol's units |
| 1a281b0 | fix(serve): one file-name rule for server downloads and the web UI |
| e896619 | fix(ui): Save setup shows the server's refusal and keeps nothing when refused |
| (this) | docs: s14-reports handoff, follow-up round |

## What landed

1. **Comparison HTML report and CSV.** `render.ReadVs` (the comparison in the poster's words: headline metric, factors, results) and `render.VsCSV` (`metrics`: `metric,unit,lower_is_better,a,b,ratio_b_over_a,ci_low,ci_high,p,significant,better`; `rounds`: `side,label,round,started_at,throughput_per_s,error_rate_pct,p50_ms,p90_ms,p95_ms,p99_ms,p999_ms,max_ms`). `server.RenderCompareReport` (`internal/server/report_compare.go`): run report stylesheet, verdict + stat line + rounds line + insights "In short", readouts (B/A per metric), every-metric table, round-by-round SVG (headline metric) and table, setup (targets redacted, header names only, alpha, min change, brench CPU per side). Routes `GET /api/compare/{id}/report.html[?download=1]`, `GET /api/compare/{id}/csv?kind=metrics|rounds`; `POST /api/report.html` and `POST /api/csv` recognise a Comparison (object `a` + `metrics` list) and run `compare.Redact`. Same CSP and origin guard.
   CLI: `vs` takes `-o FORMAT|FILE` (json, md, html, csv, csv:metrics, csv:rounds, text, quiet; `FILE.rounds.csv`), `--html`, `--csv` (`vsRefusedFlags` replaces `runOnlyFlags` for vs; completion drop lists per command). `brench report --html` and `--share-dir`'s `report.html` now write the full comparison/LLM reports instead of the poster page (the poster-page writers were removed in the follow-up round).
   Web: `cmpExportItems(c, served)`: HTML report, Copy Markdown, JSON, CSV, Rounds CSV (GET for saved, POST for opened files/sample, off when no metrics/rounds); **Open report** button.
2. **`brench llm -o csv`** (and `-o json|md|html|text`, `-o FILE.ext`, `--html`, `--csv`), via `server.RenderLLMReport` and `render.LLMLevelsCSV` (cli already imported server, nothing moved). Written outputs (JSON too, a behaviour change) redact the base URL (`loadtest.RedactURL`).
3. **Live checks/data across agents.** `Engine.LiveChecks()` (cheap: shard check counters + data reports), `loadtest.MergeCheckStats/MergeDataReports`. `Progress.checks/.data` (additive in v2), cap `livechecks1` (`agentCaps`). Controller keeps the latest per agent, takes an older agent's from its result, `Live.Checks/Data/ChecksPartial` (partial while a running agent without the cap is in a run with checks/data). `metrics.FromDist` exports them; `tui.RunFrame.Checks/Data/ChecksPartial` draw a `checks` line above the errors (single-machine runs too, via `LiveChecks`). Old caps unchanged; old agents still run.
4. **Download names**: `safeFileName` (one rule with util.js, see the follow-up round): run HTML/CSV `brench-<name|id>`, LLM `brench-llm-<name|model|id>`, comparison `brench-vs-<name|A-vs-B|id>`.
5. **clientCpuPct**: web report Setup *brench CPU* + **Agents** table (`results.js` `agentRows`, `cpuText`); HTML report the same (`rptAgents`, top-level brench CPU already existed); comparison report per side.

## Tests

- New: `TestCompareReportAndCSV`, `TestWebAgentsAndClientCPUMatchGo` (node vs Go rows), `TestVsCSV`, `TestReadVs`, `TestVsOutputTargets`, `TestLLMCommandCSVAndHTML`, `TestDistLiveChecksAndData`, `TestMergeLiveChecksFromOlderAgents`, `TestRenderRunChecksLine`, `TestFromDistCarriesLiveChecks`; extended `TestVsRealRunWritesOutputs` (--html, --csv, -o FILE.rounds.csv), `TestWebExportMenuCompareAndLLM`, `TestMetricsViewCarriesChecksAndData` (LiveChecks), `TestLLMReportAndCSV` (file name now `brench-llm-laptop-sweep.html`, deliberate).
- No goldens changed (TUI goldens have no checks; a frame without checks is unchanged).
- gofmt clean, `go vet ./...` clean, `sitegen -check` 53 up to date, `mangen -check` clean. Full `go test ./... -count=1` at 91b84c5 (run once, at the end): exit 0, 29 packages ok, 0 failures.
- `-race` not run (no cgo toolchain here); `LiveChecks` locks shards like `MetricsView`.

## Real runs

- Distributed: 2 TCP agents, `--rate 200 -d 8s --data codes.csv (200,200,200,503) --check status=200 --prometheus`: a scrape at ~4 s showed `brench_checks_total{outcome="pass"} 449`, `fail 148` (live, before the end); final 1,200 ok / 400 503; agent lines `cpu <1%`; `brench report dist.json --html` has the Agents table.
- `brench vs ... -o vs.html --csv vs.csv`, `-o csv:rounds` to stdout: OK. Serve: comparison via `POST /api/compare` (Authorization header): report/CSV GET with `brench-vs-node-vs-rust*.{html,csv}` names, no secret in the HTML; `POST /api/report.html` with the CLI's `vs.json` -> `brench-vs-fast-vs-slow.html`; LLM CSV `brench-llm-laptop-sweep.csv`; run HTML `brench-checkout-api.html`.

## Screenshots

`C:\Users\Admin\AppData\Local\Temp\claude\s\191997941827\scratchpad\s14-reports\shots\`: `compare-menu-1440-light.png`, `compare-menu-375-dark.png`, `compare-report-1440-light.png`, `compare-report-375-dark.png`, `dist-agents-1440-light.png`, `dist-agents-375-dark.png`, `run-setup-cpu-1440-light.png`, `run-setup-cpu-1440-dark.png`, `llm-menu-375-light.png`. 0 console errors; no horizontal overflow at 375 (scrollWidth 360) or 1440.

## Files outside usual ownership

`internal/loadtest/export_checks.go` (new engine accessor + merges), `internal/dist/{protocol,agent,controller,live}.go`, `internal/metrics/snapshot.go`, `internal/tui/run.go`, `internal/render/vs_report.go`. No `internal/models` change (no new report fields, so `docs/report-schema.md` untouched); `docs/distributed.md` documents `livechecks1`.

## Follow-up round (coordinator's open items)

1. **Compare view brench CPU**: `results.js` `sideCpuRows` (keys/texts as the comparison HTML report: `brench CPU · node`, `<1% of the CPUs it may use`) in the "How this was measured" list. `TestWebCompareSideCPUMatchesGo`.
2. **Plain distributed progress line**: `dist.Options.OnProgress` sums now carry the merged `Checks`; the line adds `  checks 98.50% passed (12 failed)` / `checks all N passed` (`checksProgress`, `fmtCheckPct`, never 100% with a failure). `TestChecksProgress`; `TestDistLiveChecksAndData` asserts OnProgress carries counts.
3. **vs completions**: `vsRefusedFlags` now also holds `junit`, `prometheus`, `prometheus-public`, `otlp`, `influx`, `metrics-*`; vs refuses `--metrics-*` alone too (before: silently ignored). Completion drops come from that list; mangen regenerated (vs man page never listed run flags). `TestVsCompletionsMatchRefusedFlags`. Note: that test landed in 82231b7, one commit before the list grew (2e51551); only the tip is green for it.
4. **Poster-page writers removed**: `render.VsHTML`, `LLMHTML`, `htmlPage` (`internal/render/html.go`) and the three `.html` goldens deleted; only render tests used them (share-server, badges, site do not). `TestMarkdownAndHTMLGolden` -> `TestMarkdownGolden`; the ws-units check now reads `ReadVs`. The comparison report's meta line uses `ReadVs().Method` (protocol units) instead of `compare.Method` (always req/s); `TestCompareReportSpeaksTheProtocol`.
5. **One file-name rule**: Go `safeFileName` (csv.go) and web `safeFileName` (util.js): runs of other characters -> `-`, cut to 60, then `-`/`.` trimmed at both ends, `run` when empty. Name pickers match the menus (`runFileName`: name || id; `llmFileName`: name || model || id; `compareFileName`: name || `A-vs-B` from side labels). `TestFileNameRuleMatchesWeb` runs 13 cases through both under node plus the comparison and LLM menu file names.
6. **Saved setups** (`web/js/config.js` `saveProfile`): POST first; a refusal (409 limit, 400 name, 413/limits from s14/safety) shows `Not saved: <server error>.` and nothing is written to localStorage; success also keeps it locally; only an unreachable server keeps it in the browser alone (and says so). `TestWebSaveProfileShowsRefusal` runs it under node against a real `httptest` server: first save, the 201st refused with the server's words and no local copy, replacing an existing name at the limit still works, offline, empty name. web-ui.md updated.
- Checks after the follow-up round: gofmt clean, `go vet ./...` clean, `sitegen -check`/`mangen -check` clean; touched packages (render, server, cli) ok; full `go test ./... -count=1` at e896619: exit 0, 29 packages ok, 0 failures.
- Browser (serve 19821, same store): Compare view at 1440 light and 375 dark shows both brench CPU rows, no overflow (scrollWidth 1425/360), 0 console errors. Screenshots `shots\compare-cpu-1440-light.png`, `shots\compare-cpu-375-dark.png`. Browser closed, serve stopped.

## Open items

- `-race` not run here (no cgo toolchain).
- `brench gate` completions still list run flags it may ignore (not checked this round).
