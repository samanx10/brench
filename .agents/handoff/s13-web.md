# Handoff: s13-web (branch `s13/web`, from `sprint12` 8caf183, Windows)

Status: **done.** 2026-12-26. Windows 11, Go 1.27.5, node 22. Local commits only, no AI trailers, not pushed. Servers used (all stopped by PID): serve 19640, scripts/fakellm 19641, scripts/target 19642 (`/ws/echo`), scripts/grpctarget 19643. Browser closed.

## Commits

| Hash | Commit |
|---|---|
| d798b96 | feat(serve): POST /api/csv and /api/report.html export any result the UI holds |
| d27c013 | feat(ui): Share or download menu on the report; History opens a result file |
| c2095ff | fix(ui): Compare reads the progress frames, can be stopped, and offers the demo target |
| 9c39e6b | fix(ui): LLM report says why streams failed and what fixes it; no empty charts when all failed |
| 673f724 | fix(ui): first-run guide names Ctrl+/ for the field notes |
| 3ffdabf | fix(ui): a running LLM sweep keeps its id in the address and resumes after a reload |
| 0556ccb | docs: web UI guide for Share or download, Open a file, POST exports, compare demo and Stop, LLM failure reasons |
| 61d0e75 | fix(ui): History toolbar wraps at 375 px (Open a file pushed it wider) |
| 2390beb | docs: s13-web handoff |
| b24b31a | feat(compare): progress says when a side is warming up; the web view shows it |
| b69abd2 | feat(serve): HTML report and CSV for LLM runs, by id and posted back |
| a025c97 | fix(serve): LLM report axes use round tick labels and fit the chart |
| 856c58f | feat(ui): Share or download and What next on comparisons; LLM runs get the menu with HTML report and CSV |
| 2897bce | docs: comparison menu and What next, compare warmup progress, LLM HTML report and CSV |

## Follow-up round (coordinator's open items)

- **Comparison report:** the Share or download menu is now one shared piece in `share.js` (`exportMenuMarkup`, `wireExportMenu`, POST fallback; images join through `mountShare` for run, compare and llm). Comparison menu: Copy Markdown, poster/card/badge, JSON (there is no HTML report or CSV writer for comparisons). **What next** (`compareNext`): no winner and under 10 rounds -> "Run again with N rounds" (double, at least 6, at most 50); otherwise "Run it again (to confirm)"; plus "Load-test X on its own" (the winner, else A) which fills the Run form. Comparison actions fill the Compare form (`fillCompareForm`: targets, labels, load, rounds, warmup; ws/gRPC fields keep the form's own) and leave Start to the user. Hidden for fixtures/opened files.
- **LLM HTML report and CSV:** `render.LLMLevelsCSV` (one row per level, 15 columns, lowest concurrency first) and `RenderLLMReport` (`internal/server/report_llm.go`: reuses the run report's stylesheet, inline SVG charts against evenly spaced levels, failure reasons, per-level table, setup with the endpoint host only and a custom prompt by its length). Routes `GET /api/llm/{id}/report.html[?download=1]`, `GET /api/llm/{id}/csv`; `POST /api/report.html` and `POST /api/csv` take an LLMRun too (a body with a `levels` list). Base URL run through `RedactURL`; same CSP and origin guard. The LLM view has **Open report** and the menu (HTML report, share images, JSON, CSV).
- **Compare warmup:** additive `compare.Progress.warmup` (from the running engine's snapshot phase); the page shows "Warming up A (not counted)…". Seen in the browser: Warming up fast -> Round 1 of 5 · measuring fast -> Warming up slower.
- Tests: `TestProgressWarmup` (compare), `TestLLMLevelsCSV` (render), `TestLLMReportAndCSV` (server: GET and POST, redaction of user info / api_key / prompt text, all-failed report without charts, 404s, cross-origin 403), `TestWebExportMenuCompareAndLLM`, warmup case in `TestWebCompareProgressLine`.
- Browser (serve 19640 + fakellm 19641): comparison menu + What next, LLM menu, LLM HTML report at 1440 light and 375 dark, downloads by GET (LLM html/csv) and by POST (LLM sample), "Run again with 6 rounds" fills the form and focuses Start, "Load-test fast on its own" fills the Run form; 0 console errors, no horizontal overflow at 375. Screenshots `s13b-*.png` (incl. `s13b-final-{run-menu,compare,llm}-{1440,375}-{light,dark}.png`, `s13b-llm-htmlreport-*.png`); downloaded files in `scratchpad\s13-web\downloads\`.
- Files outside ui ownership: `internal/compare/compare.go` (additive Progress field), `internal/render/llm_csv.go`, `internal/server/{csv.go,api_llm.go,report_llm.go}`.

## Goals

1. **CSV.** The server CSV endpoint for saved runs already existed (Sprint 11 config: `GET /api/tests/{id}/csv`, `render.WindowsCSV/StepsCSV`; `intervalsCsv` was gone). Gap closed: results the server does not hold (the sample, an opened file) had CSV/HTML disabled. New `POST /api/csv?kind=windows|steps` and `POST /api/report.html[?download=1]`: body a FinalResult (16 MiB cap), config redacted with `RedactCredentials`, same writers, other origins refused by the origin guard; `features` lists `export`. `TestPostedResultExports`.
2. **Accessibility.** Already in place from Sprint 11: `?` buttons out of the tab order (Ctrl+/), labels, focus-visible, reduced motion, the live line in a polite status region announced only on rule changes. Checked this sprint with real key presses: run form 31 stops from the top to Start run, Compare form, LLM form, the new Share or download menu (Enter opens, Tab walks the 7 items, Esc closes and returns to the summary, focus leaving closes it): every stop has a visible outline and a name. Contrast script (WCAG ratio for every visible text node over its composited background) on the report with the menu open and on Compare: 0 failures in light and dark. Compare progress text now rewrites only when the words change (it is `aria-live`). First-run copy names Ctrl+/.
3. **LLM view + Compare re-audit.** Compare: the follow view read top-level fields but `/ws/compare` sends `{type:'progress', progress}`, so it said "Starting…" for the whole comparison (and finished only through the poll fallback); fixed (`progressLine`, bar from step/steps, result frame opens the verdict). No Stop button existed: added. "Try it on the demo target" (5 ms vs 10 ms, 5 x 3 s rounds; 3 rounds can never reach p < 0.05). LLM: a sweep against a dead port showed only "Every request failed" plus empty charts; now a "Why every/some streams failed" panel (error kinds and non-2xx codes with a fix each), charts hidden when nothing was measured; a running sweep keeps `&id=` and resumes after a reload (clock from `createdAt`); summary chevron aligned. 375 px and dark: no overflow anywhere (History toolbar fixed).
4. **Live line.** Checked in the browser: WebSocket echo "Running at 99.4 msg/s as planned; 99% of messages under 20.98 ms; no errors so far"; gRPC unary "Running at 100 calls/s as planned; 99% of calls under 37.63 ms; no errors so far". The web UI cannot start distributed runs (agents are CLI-only); their terminal dashboard gets the LiveHint from the same rules (`tui.RunFrame`). Documented.
5. **Beginner value.** One **Share or download** menu replaces six header buttons (HTML report file, Copy Markdown, share images; JSON, CSV, Steps CSV; each with a one-line why). **Open report** opens the HTML report. History **Open a file…** shows a run/comparison/LLM JSON (not saved). "What next" already existed (summary.js), not duplicated.

## Tests

- New: `TestPostedResultExports`, `TestWebExportMenu`, `TestWebCompareProgressLine`, `TestWebLLMFailureReasons`.
- gofmt clean, `go vet ./...` clean, `go run ./scripts/sitegen -check` 53 up to date.
- Full `go test ./... -count=1`: at 61d0e75 exit 0, 29 packages ok; again after the follow-up round at 2897bce: exit 0, 29 packages ok, 0 failures. Package runs: internal/server, internal/compare, internal/render ok.

## Screenshots

`C:\Users\Admin\AppData\Local\Temp\claude\s\191997941827\scratchpad\s13-web\`:
- final pass, 0 console errors: `final-{start,live,report-menu,compare,llm,history}-{1440,375}-{light,dark}.png` (24 files)
- audit: before-start-1440, before-live-1440, before-report-1440, before-compare-1440, before-llm-1440, before-llm-allfail-1440, after-share-menu-1440, after-compare-result-1440, after-compare-result-375-dark, after-llm-allfail-1440, after-llm-report-1440, after-llm-report-375-dark (.png)

## Files outside ui ownership

`internal/server/csv.go`, `internal/server/api_ui.go` (routes, `export` feature), new tests in `internal/server/`.

## Open items

- Comparisons have no HTML report or CSV (only Markdown, images, JSON); `brench llm` has no `-o csv` flag yet (the renderer exists: `render.LLMLevelsCSV`).
- An LLM GET download is named by run id (`brench-llm-<id>.html`): the server's Content-Disposition wins over the link's name.
- Python edits on Windows: use `encoding='utf-8', newline=''` (default text mode wrote CRLF once; fixed before commit).
