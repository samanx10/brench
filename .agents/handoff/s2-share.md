# Handoff: share workstream (`s2/share`)

Written 2026-12-23. Local commits only, nothing pushed.

## Commits

| Hash | Commit |
|---|---|
| 5e8e8f0 | feat(share): SVG posters, OG cards and badges for runs, comparisons and llm runs |
| 9bd0d98 | feat(share): brench report turns saved JSON into HTML, posters, badges and Markdown |
| d80b9ea | feat(share): poster, og and badge endpoints for tests, comparisons and llm runs |
| dfe8835 | docs(share): sample posters, cards, badges and summaries |
| (this) | docs(agents): share handoff and board ticks |

## What exists

- `internal/render/`: `Decode` (detects run / comparison / llm JSON, unwraps the `{"result":…}` API wrapper, rejects gate baselines), `RunOG/RunPoster`, `VsOG/VsPoster`, `LLMOG/LLMPoster` (1200x630 and 1080x1350, `Options{Theme:"dark"|"light"}`, dark default), `Badge` + `RunBadge/VsBadge/LLMBadge` (shields flat style, `textLength` pinned), `VsMarkdown/LLMMarkdown`, `VsHTML/LLMHTML` (self-contained page, both poster themes, follows prefers-color-scheme).
- Design: verdict and headline number dominate (p99 for runs; "Rust is 2.6× faster at p99" for vs; peak tok/s and TTFT for llm), raw values next to every ratio, 95% CI + p + "won N of M paired rounds", per-metric paired bars, percentile ladder, per-second p50/p99 chart, method line + environment footer, brench wordmark. Colours match the HTML report; side A blue / side B orange as in the EC2 Node-vs-Rust chart. Green only for passed assertions (badge and pill); "no significant difference" is grey.
- Safety: every user string goes through `esc`; targets shown as host+path only (no scheme, credentials, query, fragment); no links, images, scripts, styles or external `url()`; colours whitelisted. `TestEscapesEveryUserString` + structural `checkSVG` on every output.
- `brench report <file|-> [--html] [--svg] [--og] [--badge] [--md] [--share-dir DIR] [--theme]` in `internal/cli/cmd_report.go`; no output flags prints the terminal report (runs) or Markdown (vs/llm). Runs' `--html` uses the existing exported `server.RenderReport` (no `export.go` needed). Headers are redacted with `redactResult` before anything is written.
- `brench run --share-dir DIR` writes report.html, poster.svg, og.svg, badge.svg, summary.md, result.json. Exported `cli.WriteShareDir(dir, render.Doc)` / `cli.WriteShareDirRun` so `vs` and `llm` can add `--share-dir` with one call.
- Server: `GET /api/{tests,compare,llm}/{id}/{poster,og,badge}.svg`, `?theme=light`, `?download=1`; fetched in-process from `/api/tests/{id}/results`, `/api/compare/{id}`, `/api/llm/{id}`, so no coupling to the vs/llm stores. Compare/llm routes return 404 until those endpoints land.

## Evidence

- `go test ./internal/render ./internal/cli ./internal/server -count=1` ok. Goldens: `internal/render/testdata/golden/` (25 SVGs + 3 md + 3 html); `go test ./internal/render -update` regenerates. CLI test asserts `brench report --og/--svg/--badge` output is byte-identical to the goldens.
- `go test ./... -count=1`: everything passes except `internal/loadtest TestEngineConnectionRefused`, which fails on Windows on the untouched base (error-string classification of WSAECONNREFUSED), not caused by this branch. `-race` not run (no gcc on Windows).
- Visual check in headless Chromium, iterated 4 times: PNGs in `docs/samples/*/og.png`, `docs/samples/vs-node-rust/poster.png`, `docs/samples/run-closed/poster.png`, `docs/samples/vs-no-difference/og.light.png`.
- Real runs used for run fixtures against `scripts/target` on 127.0.0.1:18110 (stopped).

## Files touched outside ownership

- `internal/cli/app.go`: one dispatcher case, one help-topic case, one main-help line, `--share-dir` lines in run help.
- `internal/cli/flags.go`: `shareDir` field + `strVar(&o.shareDir, "share-dir")`.
- `internal/cli/run.go`: 6-line `--share-dir` block after the output writes.
- `internal/server/server.go`: one line `s.shareRoutes()`.

## Open issues / for others

- Social sites (X, LinkedIn, Slack) do not accept SVG for link previews. No pure-Go rasterizer without a dependency; docs say to convert with a browser or `rsvg-convert`. Suggest the ui workstream adds "Download PNG" (draw the SVG to a canvas client-side).
- Text widths are estimated (system fonts can't be measured); long labels truncate with an ellipsis. Fine on Segoe UI / SF / Roboto in checks; unusual fonts may overflow slightly.
- vs: posters assume `VsMetric.Ratio` = B/A and `Better` set only when significant, as documented in `models/compare.go`. The headline uses p99, else p50, else throughput; `Comparison.Verdict` is shown only when there are no metrics.
- llm: metric names in `Comparison` for llm (`ttft…`) are handled generically. The LLM poster picks the highest-tok/s level as "peak output" and the lowest concurrency for TTFT.
- vs/llm commands should call `cli.WriteShareDir` for their own `--share-dir`; docs/guide pages (site workstream) can link `docs/samples/`.
