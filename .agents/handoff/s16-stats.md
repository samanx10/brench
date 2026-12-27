# Sprint 16 — stats (branch `s16/stats`, from `sprint15` `9cc6310`)

Statistics and SLO work: sequential A/B, early abort on a broken SLO, per-step / per-status SLOs, live load controls. Built in three parallel lines: SLO + abort on `s16/stats`, `vs --until-confident` on `s16/stats-vs` and live controls on `s16/stats-live`. The last two were merged into `s16/stats` with `--no-ff`; their worktrees are removed and the branches kept.

## Landed

| Commit | What |
|---|---|
| `b243c00` | **SLO filters + `--abort-on-fail`.** `internal/slo`: `METRIC{step=NAME,status=CODE}` grammar. Commas and spaces inside braces are kept; names can be quoted with `"` or `'`; the canonical form round-trips. `step=` works on latency, error-rate, success-rate, rps, requests and failed, read from `steps[]`. `status=503`/`5xx` works on error-rate, requests and failed; latency by status is refused because there is no per-status histogram. `slo.Broken` judges a check early only on enough data: a pX needs max(100, 10/(1-X)) requests in scope, avg and rates need 100, and grow-only counts and max fail at once. rps and `>` counts are judged at the end only. `loadtest.ValidateConfig` refuses a step name the scenario lacks, and step= on a run without a scenario (`StepNames`). Engine `watchSLO` (`abort.go`) builds one result per second, starting `AbortAfter` (default 10 s) into the measured window; on a clear miss it records `FinalResult.Aborted` and calls `Stop()`, so status is `cancelled` and the numbers cover the part that ran. CLI flags: `--abort-on-fail` and `--abort-after D`; the latter implies the former, `0` means from the first second, and abort without `--slo` is a usage error. Exit code 1 (`exitFor`, `distExit`). `--agents`: the controller judges the merged live view (`abort_dist.go`), agents get the config without the abort, step= checks are judged at the end only. Reports: terminal Result line + red ■ sentence, `--quiet` "aborted at Ns by --abort-on-fail", Markdown badge + CAUTION note, HTML fail banner, CI annotation + `slo_aborted=true` output (action.yml), insights slo finding detail. `vs` and `gate` refuse both flags. |
| `2467238` | Docs: cli.md Thresholds (filter table, abort table, exit codes), config.md (`abortOnFail`, `abortAfterSeconds`), ci.md, report-schema.md, `brench help slo`, run help; man pages, completions and site regenerated. |
| `8d59560`, `bc7e069` | TTY live view closes cleanly on an abort (test). The run banner says "stops early on a failed SLO after 10 s". |
| `ebddc6a`, `e7f7811`, `f653218`, `df83c5b`, `74bd96f` (from `s16/stats-vs`) | **`brench vs --until-confident [--max-rounds N]`** (`internal/compare/sequential.go`). A look every `--rounds` rounds up to `--max-rounds` (default 30, max 100). Pocock-type Lan-DeMets spending alpha·ln(1+(e-1)t); each look tests at its increment (Bonferroni over looks, so FPR <= alpha). O'Brien-Fleming was rejected: about 1e-5 at look 1 can never be reached by Mann-Whitney with 6 rounds (min p 0.0022). The decision is on p99 only: Mann-Whitney at the look's alpha plus the existing min-change/CI rule. It stops on "difference", on "equivalent" (p99 ratio CI at 1-2α inside ±min-change, TOST style), at "max-rounds", or on "interrupted". The winner comes from p99 only. Models: `VsConfig.UntilConfident`, `VsConfig.MaxRounds`, `Comparison.Sequential`. Progress lines after each look; text/Markdown/HTML/JSON show looks and the stop reason. Serve `/api/compare` validates the fields; MCP `compare_targets` takes `untilConfident`/`maxRounds`. Round column padded past 9. |
| `ec59b20`, `93dae86`, `6e3fa21`, `ea7ba2c` (from `s16/stats-live`) | **Live controls.** Engine `Control` (`internal/loadtest/control.go`). Rate runs get a copy-on-write schedule with tails: slots due before a change never move, pause is rate 0, and a sender holding a slot re-reads its due time. Closed loop gets an active-worker cap between 1 and -c. Refused for stages, -n, ws subscribe, `--stream-rate`, agent shares and warmup. `FinalResult.controls` records every event. `FinalResult.segments` uses whole 1 s windows between changes; the window holding a change belongs to no segment but still counts in the totals; percentiles come from merged per-window histograms. Keys in `brench run` (dashboard on, stdin a TTY, no `--no-keys`/`BRENCH_NO_KEYS`): `+`/`-`/arrows ±10%, space/`p` pause, `q` stop (exit 130, "stopped early (q)"), `?` help. Cbreak mode on Windows console and termios, restored on every exit. Reports get a "Load changes" table. The saturation insight is skipped across a changed load. |
| `f4bdf8b` | Pre-existing bug, found by the vs line: the vs "In short" reading (`insights.ReadComparison`) took its amounts from merged values while the verdict uses round medians. A spike round made it say "fast is 78 ms faster" while the merged p99 showed the opposite. Amounts now come from round medians; goldens updated (`14.5 ms` became `13.5 ms`). |

## Serve control API (for the webux agent)

The coordinator asked for `/api/runs/{id}/control`. The existing run prefix is `/api/tests/`, so the path is **`POST /api/tests/{id}/control`**:
- Bodies: `{"action":"rate","rate":N}`, `{"action":"pause"}`, `{"action":"resume"}`, `{"action":"stop"}`, plus `{"action":"workers","workers":N}` for closed-loop runs.
- 200 answer: `{"state":"running|paused|stopping","rate":N,"segment":K,"openModel":bool,"workers"?,"maxWorkers"?}`.
- 400: a bad body or action, rate < 1 or > MAX_RPS, or workers outside 1..-c.
- 404: unknown test.
- 409: finished, in warmup, rate on a closed run, workers on a rate run, or a run that cannot take controls.
- WebSocket snapshots carry `control: {...}` with the same shape.

Every serve run has controls enabled.

## Behaviour changes (additive otherwise)
- vs round column is padded (`9/30` lines up with `10/30`); unchanged for 1-9 rounds.
- `/ws/compare` progress `rounds` means max rounds when until-confident (new `look`/`looks`).
- vs "In short" amounts are round medians (were merged values).
- `+`/`-`/space/`q` keys are read during `brench run` when the dashboard is on and stdin is a terminal; `--no-keys` turns them off.
- Contract (orchestrator-owned, all additive omitempty): `TestConfig.abortOnFail`, `TestConfig.abortAfterSeconds`, `FinalResult.aborted` (`AbortInfo`), `SLOCheck.step`/`status`/`reason`, `FinalResult.controls`/`segments`, `VsConfig.untilConfident`/`maxRounds`, `Comparison.sequential`. All in `docs/report-schema.md`.

## Real-binary output (127.0.0.1:20500 scripts/target, 20501/20502 serve; all stopped by PID)

```
$ brench run 'http://127.0.0.1:20500/status?code=503' --allow-private --rate 300 -d 2m \
    --slo 'p99<250ms,error-rate{status=5xx}<1%' --abort-on-fail --abort-after 3s --no-live
  Result    stopped early by --abort-on-fail: numbers cover the part that ran
  Requests  993 in 3.32 s  ·  299.3 req/s
  ...
  SLO  ✗ 2 of 2 checks missed
    ✗ p99 279.3ms (want < 250ms)
    ✗ error-rate{status=5xx} 100% (want < 1%)
    ■ Stopped early at 0:03 by --abort-on-fail: error-rate{status=5xx}<1% missed (100% after 898 requests); the numbers cover the time that ran.
exit=1
```
(The ■ line is now wrapped to the terminal width; the engine's log line became Info, so it no longer prints.)

```
$ brench run -f flow.yaml --allow-private --rate 150 -d 4s --no-live --slo 'p99{step=login}<20ms,p95{step="GET /items"}<50ms,error-rate{status=5xx}<1%,failed{step=broken,status=502}<1,requests{status=404}>0'
  SLO  ✗ 3 of 5 checks missed
    ✗ p99{step=login} 186.5ms (want < 20ms)
    ✓ p95{step="GET /items"} 10.34ms (want < 50ms)
    ✗ error-rate{status=5xx} 34.17% (want < 1%)
    ✗ failed{step=broken,status=502} 205 (want < 1)
    ✓ requests{status=404} 176 (want > 0)
exit=1
$ brench run -f flow.yaml --allow-private -d 1s --slo 'p99{step=logon}<20ms'
brench: slo: p99{step=logon}<20ms: no step named "logon" (steps: login, GET /items, broken)   (exit 2)
$ brench run http://127.0.0.1:20500/ --allow-private -d 1s --slo 'p99{status=5xx}<20ms'
brench: --slo: SLO check "p99{status=5xx}<20ms": p99 cannot be narrowed to a status: brench keeps no latency per status code; use error-rate{status=5xx}, requests{status=5xx} or failed{status=5xx}   (exit 2)
```

Serve abort: `POST /api/tests` with `"slo":"error-rate<1%","abortOnFail":true,"abortAfterSeconds":1` against a 500 route gave status `cancelled`, `aborted` = `{check: error-rate<1%, actual: 100, atSeconds: 1, requests: 200, reason: ...}`, slo pass false.

vs (merged branch, loaded machine):
```
$ brench vs 'http://127.0.0.1:20500/sleep?ms=2' 'http://127.0.0.1:20500/sleep?ms=30' --allow-private --label-a fast --label-b slow --rate 50 --round 1s --until-confident --max-rounds 18 --no-live
  look 1 of 3 after 6 rounds: p99 p = 0.39, needs p < 0.023; next look at 12 rounds
  look 2 of 3 after 12 rounds: p99 p = 0.030, needs p < 0.016; next look at 18 rounds
  look 3 of 3 after 18 rounds: p99 p = 0.0016, needs p < 0.012; the difference is clear, stopping
  Verdict  fast is 2.3x faster than slow at p99 (95% CI 1.12x–3.0x, p = 0.0016). Stopped after 18 rounds per side (look 3 of 3): the p99 difference was clear (p = 0.0016, below this look's alpha 0.012).
  Looks    3 of 3 (18 of up to 18 rounds per side); p99 tested at alpha 0.012 at this look, so peeking keeps the false-positive rate at 0.05 or below (Pocock-type alpha spending)
```
The stats-vs builder also ran: 2 ms vs 40 ms stopped at look 2 of 5 (12 rounds); identical targets with `--min-change 20%` stopped as "No difference larger than 20% ... look 3 of 5"; on a noisy box, identical targets ran to `--max-rounds` with no winner.

Live controls through serve (merged branch): rate 300 → 200 `{"state":"running","rate":300,"segment":1,"openModel":true}`; pause, resume and stop → 200; pause after the end → 409; unknown id → 404. The result had segments `rate 100/s 0-3 (300 req)`, `rate 300/s 4-6 (600)`, `paused 7-9 (0)`, `rate 300/s 10-12 (533)` and 4 control events with `atSec`. Keys were driven through the ConPTY harness (`scripts/ttycheck`) on the stats-live branch: `+ ? p p - q` passed all 18 steps with exit 130, and the Load changes table was right.

## Simulation evidence (sequential vs, seeded, `internal/compare/sequential_test.go`)

| Case | Result |
|---|---|
| Null, min-change 0, spending | FPR 2.45% and 2.43% (4000 runs each, two noise levels) |
| Null, alpha 0.05 at every look (naive) | 9.48% and 9.38%: shows why the correction matters |
| Null, 5% margin | 4/800 named a difference; 750/800 stopped "equivalent", mean 18.4 rounds |
| B 15% slower | never called equivalent (0/600) |
| B 25% slower | found 398/400, mean 11.2 of 30 rounds |

## Checks
- `gofmt -l` clean; `sitegen -check` (54 pages, links ok) and `mangen -check` clean on `f4bdf8b`.
- On `f4bdf8b` (machine shared with other agents): `go vet ./...` clean; `go test ./... -count=1 -timeout 50m` gave 30 ok and 1 FAIL, `scripts/fakellm` `TestKneeFromSaturatedServer`: at c=4 brench's TTFT p50 was 24.5 ms against the server's 28.1 ms. That is the CPU-starved flake known since Sprint 15, in a package not touched here; rerun alone it was ok (18.9 s).
- Package runs during the work: slo, insights, server, cli, loadtest and root all ok on `b243c00`. After the merges: compare, render and insights ok on `f4bdf8b`. A first full run after the merges had 30 ok and 1 FAIL: `TestMCPBinaryOverPipes` failed only because I edited `insights` mid-run and the test rebuilds the binary; the rerun is below.
- `-race` was not run (Windows has no gcc).

## Left / for the integrator
- Likely conflicts: `internal/cli/cmd_vs.go` (`vsRefusedFlags` now has abort-on-fail, abort-after, no-keys), `cmd_gate.go`, `flags.go`, `app.go` run help, `docs/guide/cli.md`, completions and man pages (regenerate them), `internal/models/*`, `docs/report-schema.md`.
- Web UI: no buttons for controls and no until-confident form fields (webux builds the buttons on the API above). The HTML "Load changes" table has had no browser pass.
- vs: the live vs dashboard shows rounds but not look lines; the poster/badge can lead with a throughput metric while the verdict names a p99 winner; `gate` keeps fixed rounds.
- Abort: in distributed runs step= checks are judged at the end only. A Ctrl-C during a run that `--abort-on-fail` already stopped stays an abort, not an interrupt. MCP `run_benchmark` has no `slo`/abort parameters.
- Live controls: not checked with keys on `brench ws` or `brench grpc`. A rate set while paused applies on resume and records no event until then. `-race` on Linux is needed for the schedule change (atomic pointer + change channel).
- Pre-existing, noted only: report-schema says "the API and web UI do not evaluate [slo] yet", but the engine already evaluates it for serve runs.
