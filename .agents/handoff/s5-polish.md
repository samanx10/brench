# Handoff: s5-polish (branch `s5/polish`)

Status: done

Date: 2026-12-24. Windows 11, Go 1.27.5, no gcc (no `-race`), Docker for the Linux parts. Cut from `dbc9a15`. Local commits only, nothing pushed, no AI trailers.

## Commits

| Hash | Commit |
|---|---|
| 4fbb2bb | feat(dist): exact per-second percentiles from per-window agent histograms |
| 93d24ac | fix(ttycheck): report markers for vs and llm, and narrow terminals that redraw one line |
| d705c7f | feat(ui): maxDialsPerSec in the run and compare forms |
| 9e25ccf | feat(engine): pace new connections by default only on Windows |
| 1785e31 | docs(site): gallery from a clean release-ldflags build; case-study tables fit at 375 px |
| (this) | docs(agents): s5-polish handoff |

## 1. Exact per-second percentiles for distributed runs (4fbb2bb)

- The engine keeps each published window's latency histogram when `Engine.KeepWindowHistograms()` is called (agents only). The histograms are encoded under the same lock as the intervals.
- Agents send them with each progress message (`Progress.windowLatency`, aligned with `intervals`) and in the result (`Partial.windowLatency`). They also send `windowOffset`, which is non-zero only if an agent's engine started 1 s or more after the synchronized start (a late run message). Its windows are then shifted so the same wall-clock second lines up.
- `loadtest.MergeWindows` is used by both the live view (`dist/live.go`) and `MergePartials`. Counts add up. Percentiles come from the merged histograms of that second. A second where some agent sent no histogram falls back to the old worst-agent value.
- **Protocol stays v2.** The new fields are optional JSON, and an old v2 agent gets the fallback described above.
- Tests:
  - `TestMergeWindowsEqualsOneHistogramOfAllSamples` (loadtest): two agents with 1 ms and 20 ms latency, one starting 1 s late. Every merged second is exactly equal (p50/p95/p99/max/T) to one histogram of all samples, and p50 is the fast one, not the worst agent's 20 ms. It also covers the fallback and the limit.
  - `TestEngineKeepsWindowHistograms`.
  - `TestDistWindowsAreExactAcrossAgents` (dist): two in-process pipe agents. The target answers one connection in 1 ms and the other in 15 ms. Each report window is checked against a histogram rebuilt from the report's samples (all requests are sampled), within one bucket plus 1 µs because samples are rounded to µs. The last live frame equals the report exactly.
- Real binaries: two plaintext agents and `scripts/target`, `--rate 400 -d 4s /sleep?ms=2`. Per-window p50/p95/p99 from the report: 2.879/3.563/5.247, 2.899/3.499/4.635, 2.953/3.433/3.683, 2.917/3.371/4.195. Recomputed from the 1,600 samples: 2.88/3.563/5.244, 2.9/3.498/4.632, 2.953/3.433/3.683, 2.918/3.37/4.192. The match is to bucket resolution.
- Docs updated: distributed.md (both), report-schema.md (one sentence, orchestrator-owned), CHANGELOG, ROADMAP (item removed), HANDOFF (gap removed).

## 2. scripts/ttycheck (93d24ac)

- Report markers per kind:
  - run: `Verdict` + `Responses`
  - vs: `Verdict` + `Side by side`
  - llm: `At concurrency` + `ITL: gap`
  - `-kind run|vs|llm|auto`; auto reads the kind from the command.
- In-place check: it now only requires that the live phase scrolls fewer lines than the screen height. It reports the mode it saw: `dashboard` (CSI moves), `progress line` (≥ 3 CR rewinds, counted by the VT) or `log`. The old rule required cursor moves, which flagged the correct 40-column `\r` progress line. Unit tests are in `scripts/ttycheck/main_test.go`.
- Running it found real wraps at narrow widths, which are now fixed in the CLI (`internal/cli`):
  - vs header and round lines are wrapped by hand.
  - The llm progress line is cut to the width.
  - The dist `--agent-insecure` warning and header are wrapped, and the dist progress line is now a `\r` line cut to the width on a TTY.
  - Helpers `App.lineWidth` and `App.printWrapped` are new; test `TestPrintWrappedFitsNarrowTerminals`.
- Final matrix (ConPTY, Windows), **all 12 PASS** (run, vs, llm and dist, each at 40/80/120). Frames are in `docs/samples/tty/conpty-{run,vs,llm,dist}-{40,80,120}.*`. The old `conpty-{80,120}` run captures were removed, and `docs/samples/README.md` was updated. The `script-linux-*` captures were kept.
  - 40 columns: run, llm and dist use the progress line or a small llm frame, vs uses the log. 0 scrolled, 0 wraps.
  - 80/120: dashboard, widest column 79/119.

## 3. Web UI maxDialsPerSec (d705c7f, hint text updated in 9e25ccf)

- The run form has a new "Advanced" section with "New connections per second" (`#maxDialsPerSec`). The summary shows defaults / no connection pacing / N new conns/s.
- The compare form has an "Advanced" disclosure with `#cfDials`. The value goes into `base.maxDialsPerSec`.
- Validation matches the API:
  - empty or 0 means the default; the field is omitted;
  - -1 means no limit;
  - any positive whole number is a limit;
  - anything else is marked `aria-invalid`, the start is refused with a message, and the mark clears as soon as the value is valid.
- The run form's CLI line maps -1 to `--max-dials-per-sec 0`, and N to `--max-dials-per-sec N`.
- Playwright pass (chromium-1248 via the global @playwright/cli playwright-core; the MCP browser was busy in another session), served by `brench serve` on 127.0.0.1:18412, at 375 and 1440, light and dark:
  - 0 console errors and no horizontal overflow on either form.
  - The run form gives the expected value, CLI flag, summary and error for '', -1, 250, -2 and 1.5.
  - The compare form with -2 posts nothing and opens the section.
  - A compare with -1 completed, and the server's stored config had `"maxDialsPerSec":-1`.
  - The API refuses -2 with the same rule.
- Screenshots: `.agents/handoff/s5-polish-shots/{run,compare}-{375,1440}-{light,dark}.png`.

## 4. Site (1785e31)

- Gallery JSON and MD were regenerated from brench `9e25ccf`: a `git archive` export of HEAD, built with `-trimpath -ldflags "-s -w -X main.version=9e25ccf -X main.commit=9e25ccf -X main.date=2026-12-24T10:57:31Z"`.
  - Version is `git describe --tags --always`, as in the Makefile, because there is no tag yet. Date is the commit date, as in goreleaser.
  - The six commands from the page were run against `scripts/target` in a `golang:1.27.5` container, so timestamps are UTC (no local offset).
  - Ports moved to 18410/18411 in the page commands and YAML.
- Reports now show `brench 9e25ccf`, with no `dirty`.
- The page's quoted numbers follow the new runs:
  - closed p99 3.60 ms, open p99 483 ms, p90 303 ms;
  - the closed-loop p99.9 (26.1 ms) also misses the stall, so the text now points at max 511 ms;
  - closed-fast about 29,000 req/s with seconds from 15,252 to 44,823;
  - error-mix 27%.
- Case-study tables at 375 px: `docs.css` lets narrow-screen headers wrap and tightens cell padding.
  - The p99-hiding comparison table no longer scrolls (it was 77 px over); neither do is-it-faster (202) or cli/config.
  - Only the 9-column llm-knee data table still scrolls 44 px inside its frame, which is acceptable for a data table.
  - Playwright at 375/1440, light and dark: 0 document overflow, 0 console errors; the gallery report renders the clean version.
- `go run ./scripts/sitegen -check`: 32 pages and files up to date, links ok. `TestSiteUpToDate` passes.

## 5. Connection pacing defaults on Linux (9e25ccf)

- Setup: `golang:1.27.5` container (WSL2 6.18, 8 CPUs), Linux brench and target, cold target per run, 3 s runs, 7 interleaved paced/unpaced pairs. Scenarios: `-c 1000` on `/`, `--rate 1000` on `/`, and `--rate 1000` on `/stall?every=2&for=500`. Batches at `somaxconn` 4096 and 128.
- **0 failed requests in all 84 runs**, paced or not, and no SYN-retry second in connect times (max 137 ms at queue 128).
- Pacing turned closed `-c 1000` into 47–121 connections instead of 314–762. A freed connection is handed to a request waiting for a paced dial, so the server sees far less concurrency than requested.
- Open runs: no benefit. First-second p99 on `/` was 39.8 vs 16.2 ms in the 4096 batch.
- Full table: docs/performance.md "Connection pacing on Linux (Sprint 5)". Evidence and script: `.agents/handoff/s5-polish-evidence/`.
- **Change:** the default pacing (burst 50, then 500/s) now applies only when brench runs on Windows (`loadtest.DefaultDialPacing`). Elsewhere it is unlimited unless `--max-dials-per-sec` or `maxDialsPerSec` is set.
  - `SplitConfig` no longer turns an unset value into a split 500. Each agent uses its own platform default; a set value is still split.
  - `TestDialPacingBoundsTheStorm` now passes the rate explicitly, so it holds on every OS. New test: `TestDefaultDialPacingIsWindowsOnly`.
  - Docs updated: FAQ, performance, cli, config, distributed, report-schema, CHANGELOG. Help, doctor, MCP tool text and UI hints updated too.
- macOS was not measured (it has the 128 queue of batch 2).

## Checks (final tree, before this note)

- `gofmt -l` clean. `go vet ./...` clean for windows and `GOOS=linux`. `GOOS=darwin go build ./...` ok.
- ttycheck module: vet and test ok.
- `go test ./... -count=1`: **every package ok** (one run).
  - Earlier, a parallel run of the touched packages failed `TestEngineClosedThrottle` once (85 of ~100 requests while 5 packages ran at once). It passed 3/3 alone and passed in the full run. It is load-sensitive and was not changed by this branch.
- No `-race` (no gcc).

## Files outside a single owner (minimal)

- `internal/models/models.go`: comment only.
- `docs/report-schema.md`: two sentences.
- `internal/mcp/tools.go`: description string.
- `HANDOFF.md`: known-gap line and roadmap item 3.

## Leftovers

- vs at 80 columns, interrupted during round 1 B: the report printed "Verdict No finished rounds yet." while the Rounds table listed round 1 with only A, and B (0 requests) showed errorRate 100.00%. A side with zero requests should show n/a. Not fixed (internal/compare report).
- The gallery report's percentile table at 375 px clips its "Meaning" column inside its frame. This predates the branch.
- A protocol-v2 agent from before this branch still works, with worst-agent per-second percentiles. Nothing tells the user which seconds fell back, so a "fell back" marker could be added to IntervalStat (contract request) if mixed versions matter.
- Pacing on macOS is unmeasured. Revisit if a Mac run shows refusals or SYN-retry seconds.
- The board (`.agents/board.md`, orchestrator-owned) is not updated. These "Sprint 4 remaining" lines can be ticked:
  - exact per-second percentiles;
  - the ttycheck vs/llm markers;
  - gallery `-dirty` and the 375 px table;
  - the web UI field;
  - the pacing re-check on Linux (macOS still open).
