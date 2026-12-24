# Handoff: s2-ui (branch `s2/ui`)

Date: 2026-12-24. Scope: `web/**`, `internal/server/report.go` and `report_test.go`.

## Done (this pass, on top of db1c046)

| Hash | What |
|---|---|
| cf22f99 | `fix(ui): llm levels as cards on small screens`. At ≤600px the per-level table is one card per concurrency level: "Concurrency N" (plus "highest total output" on the best level), then TTFT p99 ms and Total tok/s in larger type, then labelled pairs (Requests/Failed, TTFT p50, ITL p50/p99, E2E p50/p99, Stream tok/s p50). Desktop table unchanged. Files: `web/js/llm.js`, `web/views.css`. |
| 4bbf962 | `fix(report): keep the queueing delta label and distribution chart readable inside their panels`. The "+N ms" label in the omission check ran past the right edge at every width (web `span.t-delta`, HTML `span.delta`); both tracks now keep an 88px right gutter, so the shared scale is unchanged. In the HTML report at ≥1024px the distribution panel uses the narrow (taller) SVG variant with 10px axis text: before, the axis text was tiny, the chart short, and the p99/p99.9 labels overlapped. |
| 275c5e7 | `fix(ui): balanced first-run layout`. At ≥1281px wide and ≥860px tall the empty Run panel is sticky (top 68px), at least the viewport height (100vh - 88px), and the terminal-command block is its footer (margin-top auto plus a hairline). No illustration or invented data. |
| (this commit) | Refreshed `.agents/handoff/s2-ui-shots/` from the post-fix audit run, plus this file. |

## Verified

- Headless Playwright audit (scripts in the session scratchpad `rp/shots.mjs`, `rp/runs.mjs`): a fresh build, the target from `scripts/target` on 127.0.0.1:18171, and `brench serve --port 18172 --allow-private` with a fresh store. Covered empty, a constant-rate stall report, a closed report, the HTML report, compare and llm fixtures, and history at 320/375/768/1440 in light and dark, plus palette, help, history A/B, the share block and live. Result: **62 checks, 0 failing (scrollWidth ≤ innerWidth, nothing past the right edge), 0 console errors or warnings, no blank visible canvas.**
- Rendered text on every page and both reports: no NaN, undefined, null or Infinity.
- I looked at screenshots of the report and HTML report at 1440 and 375, the empty view at 1440x900, and the LLM cards at 320 and 375.
- `gofmt -l internal/ web/` clean; `go build ./...`, `go vet ./...` pass; `go test ./internal/server/ ./internal/cli/ -count=1` pass; `node --check web/js/llm.js` pass. `internal/loadtest` was skipped because it already fails on Windows at base.

## Notes and gotchas

- The audit script's `.share-bar` selector is stale: the element is now `.share-inline` (`mountShare` in `web/js/share.js`).
- A service p50 that reads "n/a" in the percentile table is intentional: a recorded 0 below histogram resolution is shown as n/a with a hint (`fmtLat` in `web/js/util.js`).
- The omission bar still draws the stacked hidden part and "+0.256 ms" when the verdict is "No hidden queueing" (the delta is under 10%). That is consistent with the facts, but it could be hidden when `same` is true. Not changed.

## Half-done

Nothing.

## Next steps (suggested)

- A final-record screenshot pass (owned by the later agent).
- Consider hiding the hidden-queueing bar segment when the verdict is "No hidden queueing".
- At 320 the LLM card pairs wrap their labels onto two lines ("E2E P99 / MS"). That is readable, but shorter labels would be tidier.
