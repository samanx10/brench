# Handoff: s8-browser (branch `s8/browser`, Windows)

Status: done

Date: 2026-12-25. Base: `sprint7` (1abb52f). Windows 11, Go 1.27.5. Ports used: 18860 (scripts/target), 18861 (scripts/grpctarget), 18862 (brench serve), 18863 (python http.server for `site/`). All four were stopped by PID. Local commits only, no AI trailers.

This was the first real browser pass of the Sprint 7 UI. It used the Playwright MCP browser at 1440 and 375 px, in light and dark.

## Commits

| Hash | Commit |
|---|---|
| 1fb0cc9 | fix(ui): live fixed-rate tile shows completions against the target, with catching up after a stall |
| fad83e9 | feat(ui): run gRPC streaming methods from the forms, with stream messages and stream rate per method kind |
| c1c5044 | fix(ui): web report omission block, reading tip and Streams panel speak the protocol's words |
| b888725 | fix(ui): compare view names the WebSocket mode or gRPC method, not GET, and drops doubled A · A labels |
| 622bb77 | fix(ui): history shows each run's own rate unit and warns when A and B are different protocols |
| 6f9b24f | fix(ui): HTML report names the gRPC call kind and method and words the omission check per protocol |
| 5ceabc9 | fix(render): posters, cards, badges and vs reports use msg/s or calls/s for WebSocket and gRPC |
| 2f21c12 | fix(render): vs and llm HTML pages no longer overflow a phone screen; the table scrolls |
| ee01ff1 | fix(render): run posters and cards say calls or messages in their notes for gRPC and WebSocket |
| 29fcae2 | fix(ui): taps pass through the toast, which covered the Start button on phones |
| af16f15 | docs: samples README says the PNGs come from brench's rasterizer, not a browser |
| b9c4ec0 | style(render): gofmt |

## Found and fixed

1. **Live rate (the TUI's "1,267 / 1,000" bug).**
   - The web tile showed `iv.rps`. Per-second windows count requests by their intended send time, so on a fixed-rate run the tile stayed at exactly the target the whole time. It read 200/200 through an 800 ms stall, which hides the stall.
   - Fixed-rate runs now show **Completed**: requests finished over the last second, taken from the running total (`completedRate`). The sub line reads `target N`. Above 105% of target it adds ` · catching up`; below 95% it adds ` · below target`. Both notes use the warn colour.
   - This is the same rule as the TUI's `rateReadout`. Closed-loop runs keep "Throughput".
   - Real run with `/stall?every=3&for=800` at 200/s: 200 → 144 below target → 256 catching up → 200.
   - A bidi stream rate (concurrency + `streamRate`, which the engine turns into constant-rate) is shown as a fixed-rate run with target rate × workers.
2. **gRPC streaming said "not supported" in the forms, but it has worked since Sprint 7.**
   - Discover lists each method's kind. This needed a new `kind` field on `GRPCMethodInfo` (engine file, additive JSON).
   - The run and compare forms have optional *Stream messages* and *Stream rate* fields. Each kind shows only the fields it uses.
   - Validation mirrors `checkStreamOptions` and the bidi-needs-concurrency rule. The CLI line gets `--stream-messages`/`--stream-rate`.
   - The segment sub-label now reads "calls and streams". docs/guide/web-ui.md is updated and the site regenerated.
   - Checked in the browser: bidi Chat at 20/stream × 5 → 100 calls/s; a server-stream comparison sent `streamMessages: 3`.
3. **HTTP words left in WebSocket/gRPC reports.**
   - The web omission block used "send to response" and "each request was due", plus HTTP hints, the late-starts line and the engine verdict. The reading tip and "From every request" did the same.
   - The HTML report did this too, and in addition always said **"gRPC unary"**, even for streaming runs. It now takes the kind from `environment.protocol`, and its title includes the method.
   - The Streams panel label read "Messages (messages received)". It is now "Messages received", and the stacked cells at 375 say "p50, ms".
4. **Compare view.**
   - "Method GET" appeared on WebSocket/gRPC comparisons. It now shows Mode or the gRPC method.
   - With default labels it showed "A · A", "Winner: A (A)" and "A A". Now it shows just "A".
5. **History.**
   - The "Req/s" column held msg/s and calls/s values. It is now "Throughput", with the unit in each cell.
   - Set A/B used req/s and "requests". It now uses the protocol's words and warns when A and B are different protocols.
6. **Static reports and posters (`internal/render`).**
   - The vs HTML/Markdown/poster for a WebSocket comparison, and run posters/cards/badges for gRPC, said req/s, rps and requests. New `internal/render/proto.go` (`unitsOf`, `withUnits`) handles this without changing the caller's data.
   - The vs/llm HTML page overflowed 28 px at 375. This was already there before this branch: the grid track grew with the table. Fixed with `minmax(0,1fr)` and a scrolling table wrapper; goldens updated.
7. **Toast covered the Start button at 375.** The first tap on "Start comparison" was swallowed. The toast now has `pointer-events: none`.

## Checked and fine

- Console: 0 errors in every pass.
- Horizontal overflow: 0 px on the form, live view, web report (HTTP, WebSocket, gRPC unary/server/bidi), compare form and result, history, and the HTML reports. This holds at 375 and 1440, light and dark (except item 6, now fixed).
- Contrast: a canvas-resolved scan found no visible text under 4.5:1 in either theme.
- Focus: `:focus-visible` styles exist. Form fields have labels; the unlabelled hits were inside closed `<details>`.
- docs/samples PNGs (brench's rasterizer, Go fonts) look clean; see vs-node-rust/og.png. The site gallery does not use them: it draws SVG charts from `site/gallery/data/*.json`. So no browser re-render is needed and no binaries were added. Only the samples README was wrong ("browser renders"), and it is fixed.

## Tests

- New: `internal/server/weblive_test.go`. It runs `web/js` functions in node and is skipped without node.
  - `TestWebLiveCompletedRate`: stall → below target → catching up.
  - `TestWebGRPCStreamFields`: protoError per method kind, plus the CLI flags.
- New: `TestHTMLReportOmissionSpeaksTheProtocol`. Extended: `TestHTMLReportShowsGRPCStreams` (kind, title, labels) and `TestGRPCMethodsDiscoversByReflection` (kinds).
- New: `internal/render/proto_test.go` `TestRenderSpeaksTheProtocol`.
- Final state: `gofmt -l` clean, `go vet ./...` clean, `go test ./... -count=1` all packages ok, `go run ./scripts/sitegen -check` 44 pages ok.

## Integration notes

- s8/proto also edited `web/js/proto.js`: Discover posts header rows, and `sampleClass` colours the scatter. My edits in proto.js touch the grpc field markup, the Discover result handling (the `found`/`knownKinds` and option labels inside the `try` after `fetch`) and readProto/applyProto/protoError/protoCli. Expect a small conflict around the Discover fetch. Keep both: their request and my result handling.
- Files outside UI ownership: `internal/loadtest/grpc_discover.go` (the `Kind` field), `internal/render/*` (share owner), `docs/guide/web-ui.md`, `docs/samples/README.md`, `site/docs/web-ui.html` (generated).

## Left

- The served HTML report's `+0.00300 ms` style (fmtMs keeps 3 significant figures for tiny deltas) is cosmetic and was left as is.
- The live view only treats a bidi stream rate as fixed rate when Discover found the method kind. A hand-typed bidi method with a stream rate shows "Throughput" live, but its report is correct.
- The gRPC CLI line shows `--data` with the template's newlines (multi-line quoted JSON). This was already there before this branch.
- The Playwright MCP wrote snapshot/console logs to `C:\Users\Admin\.playwright-mcp\` (shared folder, not cleaned).
