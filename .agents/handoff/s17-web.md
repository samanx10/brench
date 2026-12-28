# s17-web handoff

Branch `s17/web`, cut from sprint17 `124883c`. Scope: the "Sprint 16 remaining" web items.

## Contract changes (orchestrator-owned files, minimal and additive)

- **`internal/models/models.go`**:
  - `Limits.AllowLoopback bool`. This is a runtime limit and is never stored.
  - `IntervalStat.HeatBand0 int` (`heatBand0,omitempty`) and `IntervalStat.Heat []int64` (`heat,omitempty`): per-second latency band counts, 4 bands per decade, from the engine histogram. They sum to the second's requests. **This is a report-schema addition.** `IntervalStat` is no longer comparable with `==`. `intervals_test.go` now uses `reflect.DeepEqual`.
- **`docs/report-schema.md`**: one sentence on `heatBand0`/`heat`, and one note that a rate or workers change made while paused is recorded when it is set.
- `schemagen -check` passes.

## What landed (oldest first)

| Commit | What |
|---|---|
| 343a649 | `--allow-loopback` / `ALLOW_LOOPBACK` for run, vs, gate, llm and serve. It allows 127.0.0.0/8, `::1` and `localhost` only. Other private ranges and names that resolve to them stay blocked, through the dialer, redirects, proxy, `--resolve`/`--connect-to` and preflight. The web local-targets switch has scopes: `POST /api/local-targets {"allow":true,"scope":"loopback"\|"private"}`. |
| c21acde | Undo for deleting a saved run or setup. Deletes go to a server-side trash: 60 s window, at most 50 items, `GET /api/trash`, `POST /api/trash/restore` (410 when expired, 409 on a setup name clash). **The confirm dialogs are gone**: delete shows an Undo toast. A reload inside the window offers the undo again. |
| c99c1e0 | Exact heatmap. The web and HTML reports draw it from the per-second band counts ("Every one of the N requests"), and fall back to samples for old reports. |
| 779ae89 | gofmt |
| 2f14b19 | Compare form: "Stop as soon as the answer is clear" (`--until-confident`) plus Max rounds. Progress shows the look, the result shows the rounds used and the stopping look, and What next offers "Run again with up to 2N rounds". |
| bda7d39 | Engine: a rate or workers change made while paused is recorded as an event when it is set. The load applies at resume. |
| 1ef42a6 | The live `vs --until-confident` dashboard shows "round N of up to M" and the last looks. |
| 9be2a44 | Success shows n/a instead of 0% when a run had no requests (WebSocket subscribe with nothing pushed). |
| fa893cc, 75504f2 | A paused run no longer reads as "below target". The live line says "Paused: nothing is sent until you resume" (new LiveLine id `paused`). The Completed tile says "paused · resumes at N". A rate set while paused says it applies at resume. |
| 0457ae8 | The heatmap tooltip says "1 request" instead of "1 requests". |
| e25bf9a | gRPC and WebSocket HTML reports: the heat note, load-change note and percentile/sample hints say calls or messages instead of requests. |
| 54734d0 | Closing the Undo toast (Esc or Undo) returns focus to the redrawn list instead of `<body>`. |
| bcd8b25 | The terminal command lines in Run, Compare and LLM name the narrowest flag (`--allow-loopback` for loopback only). Compare and LLM used to check their own short lists of ranges and missed 172.16/12, 169.254, 100.64, 0.0.0.0 and fd00::, so the copied command was refused. A refused loopback proxy now names `--allow-loopback`. |
| def56b2 | Web hints and toasts offer `--allow-loopback` for this machine. |
| 8873aea | staticcheck De Morgan fix |
| 539d7dc | docs: local-targets scope fields and the LLM form flag |
| 6b00ebc | CLI: the "If the server is yours" retry line uses `--allow-loopback` for a loopback target. Under `--allow-loopback`, a private-network target gets `--allow-private` in its place. |

Live controls on `brench ws` and `brench grpc`, checked through the API:
- ws echo with a fixed rate: rate, pause and resume all work and the segments are correct.
- gRPC closed model: workers, pause and resume all work.
- ws subscribe refuses clearly: "live controls are not available for this run: --mode subscribe schedules no requests". No change was needed.

## Real output

```text
$ brench http://127.0.0.1:20661/ -n 5 -q
brench: 127.0.0.1 is a private or loopback address: ... pass --allow-private (...); to allow only this machine, pass --allow-loopback (ALLOW_LOOPBACK=true)
If the server is yours:
  brench run http://127.0.0.1:20661/ -n 5 -q --allow-loopback          (exit 2)
$ brench http://127.0.0.1:20661/ -n 5 -q --allow-loopback
brench: GET http://127.0.0.1:20661/ completed, 5 requests ..., 100.00% ok     (exit 0)
$ brench http://10.0.0.1/ -n 5 -q --allow-loopback
brench: 10.0.0.1 is a private or loopback address: only loopback targets are allowed (--allow-loopback); ...
If the server is yours:
  brench run http://10.0.0.1/ -n 5 -q --allow-private                  (exit 2)
```

Live web run: 50/s, then up, then pause, then rate 80 set while paused, then resume.
- Recorded controls: `rate 55 @2.42s, pause @3.70s, rate 80 @4.53s, resume @6.26s`.
- The note while paused: "Rate set to 80.0 req/s. It applies when you resume."
- The report heat hint: "Every one of the 332 requests, counted by second from the engine's histograms."

Until-confident from the web: the progress line reads "Round 3 of up to 12 · look 1 of up to 4 · measuring B". The result shows "12 rounds, stopped at look 4 of 4". What next offers "Run again with up to 24 rounds".

## Browser pass (headless Edge, 1440 and 375)

Screenshots are in `C:\Users\Admin\dev\brench-research\s17-shots\web\`. The Playwright MCP browser is shared and another agent took over its tab, so I ran my own headless Edge through playwright-core.

Covered:
- Run (empty), report, compare, LLM report fixtures, history, compare form, LLM form and a real LLM sweep against `fakellm`, trends.
- Live run with controls, share menu, Ctrl+K palette, `?` shortcuts, Tab order, Undo toast and Esc.
- Server down: history shows "Could not load history" with Try again, and a run shows "did not start" with what to do.
- HTML reports for HTTP with load changes, WebSocket subscribe, gRPC and compare.

Results: no horizontal overflow, no unnamed controls, one h1 per view, no duplicate ids, no console errors. HTML reports load nothing external.

The bugs I found are fixed in the commits above: 9be2a44, fa893cc, 0457ae8, e25bf9a, 54734d0, bcd8b25, def56b2, 6b00ebc.

## Checks

The following pass on the tip:
- `gofmt -l .` is empty.
- `go vet ./...` and `golangci-lint run` (0 issues).
- `go test ./... -count=1`, with cli, loadtest and scripts rerun after the last commits. `TestFindAgainstServer` failed once while two package suites ran at the same time. It is a load-timing test and passed 3 of 3 when run alone.
- `sitegen -check`, `mangen -check` and `schemagen -check`.

## For the integrator

- **Likely conflicts**: `internal/cli/app.go` help, `flags.go`, `docs/guide/cli.md`, `docs/guide/web-ui.md`, completions, man pages and `site/`. Regenerate them (`go run ./scripts/mangen`, `go run ./scripts/sitegen`) rather than hand-merging.
- `preflightDial` now takes `models.Limits` instead of a bool. Any other workstream calling it needs the new signature.
- The `loadtest` internals take an `addrPolicy` instead of `allowPrivate bool`: `checkTarget`, `checkHost`, `newProxyGuard`, `TransportOptions.apply/checkPrivate`. New exported helpers: `BlockedIP`, `AllowFlag`, `ValidateTargetFor`, `NewGuardedClientFor`. Use `llm.ValidateWith` instead of `llm.Validate`.
- Not done (minor): the "Load changes" count includes a rate set while paused as its own change, for example "changed 4 times" for up, pause, rate, resume. That is accurate to the events, so I left it.
