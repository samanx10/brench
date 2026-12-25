# s7-fixes — bugs found while filming the launch video

Branch `s7/fixes`, cut from 614eafa. Local commits only, not pushed.

## Landed

| Commit | Fix | Test |
|---|---|---|
| 5a55530 | `fix(cli)`: the open-model `Verdict` line names a service-time stall (p99 > 5x p50 and more than 1 ms above it, the same test as `omissionVerdict` in the engine). If TTFB p99 is under half of service p99, it blames the load generator instead, as the omission section does. The MCP `explain_result` finding no longer says "Little queueing ... kept up" on a stall. | `TestRunVerdict` (stalled, client-slow cases), `TestExplainNamesAStall` |
| fdae18f | `fix(render)`: a non-significant vs headline no longer puts the ratio in giant type. Poster and OG card now say "No significant difference" in the big text, with "same p99, within noise" above it. The ratio, CI and p stay in the small stat line. | `TestVsNonSignificantRatioIsNotTheHeadline` (forces a 1.9x non-significant p99); goldens updated |
| 8a09e01 | `fix(render)`: posters and OG cards (SVG and PNG) use the trace mark (`M3 18h4l3-12 4 12 3-6h4`, the same as web/index.html and the favicon), drawn as a polyline that the PNG rasterizer already supports. Badges never had a mark. | `TestWordmarkIsTheTraceMark` (SVG shape, 6 points, accent stroke, and the PNG paints it); goldens updated |
| 29a7c89 | `fix(share)`: share pages (and `--site` exports, through `metaTags`) link an inline data: SVG icon, which the CSP's `img-src 'self' data:` allows. The share server also answers `GET /favicon.ico` with the trace SVG. | `TestShareServerFavicon` |
| a0e46e0 | `fix(ui)`: none of the UI's own API fetches send Content-Type on a GET. The header came from the run form's default `Content-Type: application/json` row (config.js `initConfig`), which went into every **target** request, GETs included. `collectConfig` now runs headers through a new `bodyHeaders()` that drops Content-Type when there is no body. That is a one-line change in form code. | `TestWebContentTypeOnlyWithBody` in internal/cli (reads `web.FS`; runs the function in node when node is installed, otherwise does a static check only). The test is not in `web/` because `//go:embed *` would ship it in the binary. |
| 365a499 | `docs`: regenerated docs/samples (from internal/render/testdata, as the samples README says), the case-study og/poster/badge (from each result.json) and the stall-open copy. The diffs only change the mark, plus the new hero on non-significant vs cards. | `sitegen -check` ok |

## Evidence

- Real reproduction: `scripts/target` on 127.0.0.1:18721, then `brench run "http://127.0.0.1:18721/stall?every=2&for=500" --rate 200 -d 8s --allow-private` printed:
  `Verdict   p99 is 483 ms because the target stalled: service time p99 is 839x its p50 (0.575 ms)`. Before the fix this line said "the target kept up, little queueing". The target was stopped by PID.
- gofmt clean; `go vet ./...` ok; `golangci-lint run` (v2.16.0) ok for GOOS windows, linux and darwin; `go test ./... -count=1` all ok; `go run ./scripts/sitegen` then `-check`: 35 pages up to date, links ok.
- Checked by eye: the vs-no-difference poster PNG and the OG light PNG both show the trace mark and the "No significant difference" headline.

## Notes for the next agent

- The PNGs in docs/samples (og.png, poster.png, og.light.png) were re-rendered with brench's own rasterizer (`--og-png`/`--png`). They used to be browser renders, so their fonts are the embedded Go fonts. Re-render them in a browser if that matters for the gallery.
- site/og.svg and site/favicon.svg already used the trace mark; they were not touched.
- The stall threshold (5x, 1 ms) is duplicated in cli, mcp and loadtest, because models/ belongs to the orchestrator. If it ever changes, change all three, or move it into a shared helper.

Status: done
