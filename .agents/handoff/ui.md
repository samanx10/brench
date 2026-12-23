# Handoff: ui (branch `feat/ui-honest-report`)

Date: 2026-12-22. Track: Banger Standard (adopted the existing vanilla stack: HTML, CSS and ES modules served by `go:embed`, no framework, no CDN, no build step).

## Commits (on top of `469a534`)

| Hash | What |
|---|---|
| 214d18d | `web/fixtures/report-v2.json` + generator `_gen_report_v2.mjs` (underscore = not embedded) |
| eb70587 | Design tokens and identity (`web/style.css`) |
| b2948aa | New `index.html`, config panel, `js/{util,hints,config,main}.js`; `app.js` removed |
| d985c8b | Live per-second canvas charts (`js/charts.js`, `js/live.js`) |
| f3e7dc0 | Final report + coordinated-omission callout (`js/report.js`, `js/normalize.js`) |
| 2dfd639 | History and A/B compare (`js/history.js`) |
| 7e16576 | `internal/server/report.go` self-contained HTML report + `report_test.go` |
| 12acadb | **Outside my area:** `internal/server/hijack.go` (+ test). Fixes a bug that was already there: `loggingMiddleware`'s responseWriter did not implement `http.Hijacker`, so every WebSocket upgrade returned 500 and live view never worked. New file only, `server.go` not touched. |

Checks after every commit: `go build ./...`. Before the last commit: `go vet ./...`, `go test ./... -count=1` (all pass), `gofmt -l` clean on my files, `node --check` on every JS module.

## Design in one paragraph

The look is a bench instrument. Warm paper (light) or graphite (dark) surfaces, hairline rules, small-caps labels, and every number in tabular monospace. There is one cobalt accent. Status colours have fixed meanings, and green appears only when a gate passed. The signature element is the "truth bar" in the omission callout: service-time p99 against user-felt p99, with the gap hatched. Fonts are system stacks only, because the page must make zero external requests. Tokens are CSS custom properties at the top of `web/style.css` (OKLCH). I did not create a `design/` folder, because it is outside ui ownership. The design notes live in the CSS header comment instead.

Measured contrast (light / dark):

| Pair | Light | Dark |
|---|---|---|
| ink on bg | 15.5 | 16.2 |
| muted on surface | 8.0 | 8.6 |
| subtle on surface | 5.4 | 6.3 |
| accent on surface | 6.9 | 7.8 |
| warn on warn-subtle | 4.9 | 7.7 |
| fail on fail-subtle | 5.6 | 5.2 |
| pass on pass-subtle | 5.2 | 7.3 |

Everything is AA. Every interactive element has an accessible name (checked by script). There is an sr-only h1, the tabs use ARIA with arrow-key support, there is a skip link, a polite live region announces run phases, and canvases have `role=img` plus aria-label summaries.

## Acceptance checklist and evidence

Screenshots are in `.agents/handoff/ui-shots/`. More full-page shots are on the agent's Windows scratchpad and are not needed.

- [x] **Identity, tokens, light and dark, 1440 and 375, keyboard and screen reader.** `report-1440-light.png`, `report-1440-dark.png`, `r1-report-375-*.png`. No horizontal page overflow at 375: `scrollWidth` 360 with a scrollbar; only the per-step table scrolls inside its own wrapper.
- [x] **Config panel speaks v2.**
  - Fixed rate vs concurrency, each with an explanation.
  - Rate, max in-flight, workers/throttle, warmup, ramp and timeout.
  - Scenario builder with sequence or weighted mode, and per-step name, extract rows and think time. Weight shows only in weighted mode; think time only in sequence mode.
  - Gates include p99.9 and min req/s.
  - curl import uses a real tokenizer; profiles and share link still work.
  - Old profiles with no `executor` load as closed + throttle, which is what they meant.
- [x] **Live view plots `interval`.** Deduplicated by `t`. Charts: RPS with target and dropped bars, p50/p95/p99/max, and failed/s with in-flight. `r1-live-1440-light.png` is the fixture replayed through the live path (`?fixture=report-v2&live=1`). Against the current (old) engine there is no `interval`, so the UI derives RPS from totals and says so on screen. I checked this with a real 8 s run against a local `python3 -m http.server`.
- [x] **Final report.** Includes everything listed on the board, plus the callout text "A closed-loop tool would report p99 = 215 ms. Your users waited 1,970 ms."
- [x] **Plain hints.** Every readout, percentile row, phase, error class and omission fact has an inline one-sentence hint (`js/hints.js`). No hover-only hints.
- [x] **History and compare.** Tested with a store seeded with two v2 runs and one hand-made schema-1 run. Schema-1 runs get a "v1" badge and a banner. Their cumulative series are labelled as running averages, and they are always treated as closed-model (the old engine had nothing else). Compare warns when modes, targets or schemas differ and that one run per side is not significant. Changes are shown as "better/worse" text, not colour alone. Evidence: `history-compare-1440-light.png`.
- [x] **`report.go`.**
  - Uses `html/template` (auto-escaped), inline CSS, and inline SVG charts: per-second ×3, scatter as path segments, histogram.
  - Sends `Content-Security-Policy: default-src 'none'; style-src 'unsafe-inline'; img-src data:`.
  - Prints header names only, never values or bodies. Has print CSS. `?download=1` sends it as an attachment.
  - Helpers are prefixed `rpt*` so they cannot clash with other code in package `server`.
  - Tests: fixture render, no external refs or scripts, XSS escaping, header values hidden, schema-1 and empty results. Evidence: `htmlreport-1440.png`.
- [ ] **Re-verify against real engine output.** Only the fixture half is done. The real v2 engine output has not been seen yet.

## Independent critique

A fresh design-critic subagent saw only the screenshots: **76/100**. Lowest scores: responsive 5, expert credibility 6, web vs HTML consistency 6. That is below the Banger Standard pass of 85, so this is **not "done" by Banger's definition**.

Fixed after the critique:

- Compare deltas now use thousands separators and better/worse text.
- Added a fade so the scrolling config panel no longer ends on a half-cut field.
- Step names no longer wrap.
- HTML report:
  - Per-second charts and the histogram are stacked full-width, so labels are readable.
  - Added the failed/in-flight chart.
  - Line legends now use line swatches.
  - Dates use the same style.
- Web timestamps show the time zone.
- Legends label the right axes.
- The scatter note says the slowest request may not be among the samples. This explains the max-vs-scatter "contradiction" the critic saw.

A second critic round was not run.

Left open from the critique:

1. On ≤1080 px the config form sits under the report, so the page is long. A collapsible "edit run" summary or separate tabs would be better.
2. The empty state at 1440 leaves space unused.
3. The "Compare looks fake" point came from my seeded test data (B was A scaled), not from shipped code.

## Assumptions about engine data (please confirm at integration)

- `MetricsSnapshot.phase` is `"warmup"` or `"measure"`, and `elapsedSeconds` restarts at 0 when measuring begins. The progress bar uses `warmupSeconds` and then `durationSeconds`.
- `interval` is the last closed 1 s window. The UI deduplicates on `t`, so sending the same window twice is fine.
- `omission.corrected=true` only for constant-rate. The callout switches to "Queueing is not visible" for closed runs.
- `phases.*.count` = requests that paid for that phase. The phase bar weights DNS, connect and TLS averages by count/total.
- Errors map: network categories only. HTTP 4xx and 5xx appear only in `statusCodes`, and the UI does not double-count them.
- `samples[].t` is the intended start in seconds; `histogram` uses `leMs` upper bounds.
- Schema detection: `schemaVersion >= 2` means v2. Anything else is treated as v1 (closed model, cumulative `timeSeries`).
- Gate failure strings come from the engine as-is, e.g. "1970.3 ms" with no thousands separator.

## Open issues and notes for the next agent

- Mobile layout for a long report (above). The live view's mode pill shows what was requested, even when an old engine ignores it.
- The current engine on this branch still marks finished runs `cancelled`. That is the engine's bug, and the UI shows it faithfully.
- `?fixture=NAME` loads `web/fixtures/NAME.json` (name must match `[a-z0-9-]`). It is harmless in production: it only reads the embedded file, and it shows a "Fixture data, not a real run" banner and disables the HTML-report link.
- There is no automated JS test harness (no build step by design). The Go tests cover `report.go`.
- Verification used Playwright through an SSH tunnel to `127.0.0.1:18181`. Server, tunnel, local target and temporary files were all removed afterwards.
