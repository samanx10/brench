# Handoff: s3-tui (branch `s3/tui`)

Date: 2026-12-24. Base `8f86f80`. Windows dev box, Go 1.27. Stopped early when the coordinator asked. Everything listed under "Landed" is committed locally and nothing was pushed.

## Landed

| Hash | Commit |
|---|---|
| 3b6fc98 | feat(engine): read-only LiveView accessor for live dashboards |
| a6ffef3 | feat(tui): ANSI live dashboards for run, vs and llm |
| 4cc1063 | feat(cli): brench run --live dashboard, on by default at a terminal |
| c3e8e86 | feat(cli): live vs dashboard with running A/B medians |
| a55dec6 | feat(llm): live per-level TTFT and tok/s dashboard (also holds `internal/cli/live_test.go` for all three) |
| eb8b1d9 | feat(cli): one-line verdict in the terminal report |
| ab63dbb | docs: live dashboard in the CLI guide and a captured terminal frame |

## What exists

- `internal/tui/` (new, stdlib only, no new dependencies):
  - `RenderRun`, `RenderVs` and `RenderLLM` are pure functions from a frame struct and `Options{Width, Height, Color}` to text. Width is clamped to 60–120 and frames are cut to Height-1 lines.
  - `Screen` redraws in place: cursor up, `\x1b[K`/`\x1b[J`, hidden cursor, no alternate screen, one write per frame.
  - `Detect` checks for a char device, `TERM=dumb` and `NO_COLOR`. On Windows it turns on VT processing with `SetConsoleMode` through a kernel32 LazyDLL and reads the size with `GetConsoleScreenBufferInfo`. On unix it reads the size with the `TIOCGWINSZ` ioctl.
- **New engine accessor**, in a new file only: `internal/loadtest/export_live.go` adds `Engine.Live() LiveView`. It returns the snapshot plus service-time stats, the histogram so far, the published intervals, the backlog (slots due but not claimed, `countBefore(now) - nextSlot`) and TargetRPS. It locks each shard once, like MetricsSnapshot. The hot path is untouched.
- **New llm hook**: `llm.Options.Observe func(level int, s llm.Sample)`, with the `Sample` type in the new file `internal/llm/live.go`. `runner.go` changed by 3 lines: the field, the extra `runLevel` parameter and the call.
- **CLI glue**, in new files `internal/cli/live.go`, `live_vs.go`, `live_llm.go` and `report_verdict.go`. Minimal edits to shared files:
  - `flags.go`: the `live` and `noLive` fields and their 2 flags.
  - `run.go`: uses the `runDisplay` interface, and on Ctrl-C the dashboard shows "stopping" instead of printing a line.
  - `cmd_vs.go`: `runBoolFlags` gets live/no-live, plus dash start, interrupt and close.
  - `cmd_llm.go`: the flags, dash and Observe.
  - `app.go` and `cmd_vs.go`: help lines.
  - `report.go`: one `p.verdict(r)` call.
- **When the dashboard is on**:
  - **By default:** stdout and stderr are both terminals, no `-` (stdout) machine output, no `--quiet`, and `NO_COLOR` is unset.
  - **With `--live`:** whenever stderr is a terminal, monochrome if `NO_COLOR` is set.
  - **With `--no-live`:** never.
  - **Otherwise:** the old progress line, which gives plain lines when not a TTY or when `TERM=dumb`.
- **Live rate** is requests completed over the last second (`rateMeter`). The per-second windows count by intended send time, so they still read the target rate during a backlog.
- **Report verdict line**, for example: `Verdict   p99 is 491 ms because requests queued; service time p99 is 32.0 ms; 412 scheduled requests never went out (raise --max-in-flight)`. It also covers these cases: kept up, generator lateness, fell behind the schedule, ≥5% failures, closed loop, and fewer than 100 requests.
- **Docs**:
  - `docs/guide/cli.md` has a new "Live dashboard (`--live`)" section, and the vs/llm flag tables have new rows.
  - The README line about live output is updated.
  - `docs/samples/terminal-live.txt` and `.ansi` are a real frame from a `--rate 1000 --max-in-flight 10` run against `scripts/target /stall?every=2&for=500` on 127.0.0.1:18220 (rate 566/1000, backlog 443, corrected p99 474 ms vs service 21.2 ms).

## Verified

- `go vet ./...` is clean, `gofmt` is clean, and `GOOS=linux`/`darwin` vet/build pass for tui and cli.
- These test packages pass: `go test ./internal/tui ./internal/llm ./internal/loadtest`, and `./internal/cli -run 'Live|LLM|Verdict|RateMeter|RunFrame|TestReport|TestRun'`.
- Golden files are in `internal/tui/testdata/`: run (stall/closed/warmup), vs and llm, each at 60/80/120 columns, plain and colour. Tests also check that no line exceeds the width, that plain output has no escapes, and that colour changes only style. Regenerate with `go test ./internal/tui -update`.
- `TestLiveViewShowsBacklogAndServiceTime` checks the backlog (> 100) and that service p99 is below corrected p99.
- CLI tests cover:
  - the decision table (10 cases)
  - a real dashboard run, then the report, with the cursor restored
  - Ctrl-C with the dashboard: shows stopping, then the report, exit 130
  - `--live` on a non-TTY: zero escape codes
  - vs and llm dashboards end to end
- Real binary with piped output: 0 escape bytes and plain progress lines; the verdict prints.
- The target process I started (PID 44214, port 18220) was killed; nothing listens on 18220.

## Not verified / leftovers

- **No interactive console test.** The dashboard was never seen in a real Windows Terminal, conhost or macOS terminal: this session has no TTY. The VT enable and size code compiles and is simple, but a human should run `brench run http://127.0.0.1:18090/ --allow-private --rate 1000 -d 10s` in Windows Terminal and on the Mac. I was about to build a ConPTY harness (x/sys v0.51 is in the module cache) when told to stop.
- **Windows clock granularity (engine finding, important).** Go's monotonic clock on this box advances in about 0.35–0.5 ms steps (measured: min nonzero `time.Now()` step 348.8 µs). Sub-ms latencies on Windows are quantized: service p50 shows as 0, and min corrected is 0.001 ms. The dashboard prints `0 ms` when count > 0. The engine and report should probably flag this on Windows; the engine owner should decide.
- **Pre-existing flaky tests.** `TestGateRealRuns` (and once `TestLLMCommand`) fail intermittently in a full `./internal/cli` run, also on base `8f86f80` (1 of 3 base runs failed gate). They pass in isolation. This is not caused by this branch.
- **Site out of date.** `site/docs` was not touched (off limits), so the site's CLI page does not mention `--live` or the verdict until it is regenerated from `docs/guide`.
- **Distributed runs.** `run --agents` (`runOrDist`) does not use the dashboard; it keeps its own output.
- **Final frame.** The dashboard is erased before the report; the final report is the lasting output.
- **llm timing approximations.** Live tok/s per level is approximate (marked ≈), and a level is shown as running until the next level's first request finishes.
- **Not done:** a board entry for s3-tui (`.agents/board.md` has no Sprint 3 section on this branch), and an asciinema recording (optional).
