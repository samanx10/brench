# Handoff: s4-quality (branch `s4/quality`)

Date: 2026-12-24. Windows 11, go1.27.5, 8 CPUs, no gcc, so **no `-race`**. Base `e2d2e09`. Local commits only, nothing pushed. Load for the flaky-test work came from `burn.exe` (8 spinning goroutines, started and stopped by PID) on top of other agents.

## Commits

| Hash | Commit |
|---|---|
| 1520bf7 | feat(gate): Holm-adjust the gated metrics and gate p50, throughput and error rate by default |
| 7766463 | test: assert what a busy machine cannot break in the load-sensitive tests |
| b809620 | feat(cli): did-you-mean for unknown flags and commands, clearer errors |
| bc41607 | fix(llm): store a level's wall time in microseconds, not milliseconds |
| b1078c7 | fix(engine): count requests cut off at the end of the run |
| ac28d45 | feat(engine): pace new connections so a growing pool cannot overflow the accept queue |
| 23f31a3 | test(engine): load-proof checks for slot accounting, warmup and connection reuse |
| cacfd18 | fix(gate): clearer wording for a not-gated metric that would have failed |
| (last) | docs(agents): s4-quality handoff and a contract request on the board |

## 1. Gate multiple comparisons

Design: **both**. Only gated metrics can fail (`--metrics`, default `p50,throughput,errorRate`; `p95`, `p99`, `all` opt in), and their p-values are **Holm–Bonferroni** adjusted together in both modes (`internal/gate/family.go`). p95/p99 are still measured and shown as `not gated`; if one would have failed on its own the report warns and prints the `--metrics` value that gates it.

- Consequence: under Holm the best metric must beat alpha/k, so the round/run minimums grew. Interleaved: 7 rounds minimum, **default 8** with the default three (6/7 for one metric, 8/9 for five); `--rounds` below the minimum is refused with the number to use. Sequential: 5 runs per side (was 4); the default `--runs 5` is now the minimum.
- Reports: `Metric.adjustedP`, `Metric.gated`, `options.gatedMetrics`, status `not-gated`. Terminal `p*` column is the p the gate decided on (adjusted for gated rows) with a footnote; Markdown has `p` and `Adjusted p` columns.
- Docs/inputs: docs/ci.md (method, flags, inputs), docs/report-schema.md (gate section), docs/guide/cli.md, README gate paragraph, `action.yml` (`rounds` default now empty, new `metrics` input), `scripts/gate/run.sh` (passes `--rounds`/`--metrics` only when set), example workflow `rounds: "8"` (6 would now be refused).
- Simulation (`internal/gate/sim_test.go`, seeded; realistic per-run scatter p50/throughput 4%, p95 10%, p99 30%, shared round drift 30%; worst case = no size threshold):

| case | trials | false-fail with Holm | uncorrected (5 metrics) |
|---|---|---|---|
| interleaved, default 3 metrics | 1200 | 0.0142 | 0.0667 |
| interleaved, all 5 | 1200 | 0.0125 | 0.0858 |
| interleaved, all 5, 10% threshold | 1200 | 0.0042 | 0.0267 |
| sequential, default 3 | 600 | 0.0133 | 0.0817 |
| sequential, all 5 | 600 | 0.0067 | 0.0567 |

  20% slower detected in 500/500 comparisons in both modes with the default options. The test asserts false-fail ≤ alpha + 3 binomial SE and power ≥ 0.9.

## 2. Load-sensitive tests (root causes)

| Test | Root cause | Now asserts |
|---|---|---|
| `TestKneeFromSaturatedServer` | At c=4 a slot idles while the client turns a finished stream into the next request; at c=8 a queued request takes it at once. A starved client makes that idle time large, so c=8 really is >10% faster and the knee moves. | tok/s never above the 4-slot capacity (streams are paced on an absolute schedule); ≥ 1/3 of c=8 requests queued (fakellm now records `Queued`); brench TTFT ≥ server TTFT; brench knee = knee from the server's own records when no ratio is within 5% of the threshold. |
| `TestVsRealDetectsSlowerTarget` | p ≤ 0.01 needs 6/6 rounds separated; a starved box can push a fast round's queueing-corrected p50 past 50 ms. | every slow round ≥ 50 ms; reported p = Mann–Whitney of the listed rounds; decisive verdict required whenever rounds separate (the normal case), else slow must not win. |
| `TestReportV2Sections` | Expected exactly 5000 samples from 6000 scheduled slots; a loaded box drops slots (seen 4508). | samples = min(5000, requests sent); first/last sample inside the first/last busy interval. |
| `TestLLMCommand` | **Not load**: a level against a fast local server can finish in < 0.5 ms and `wallSeconds` was rounded to 3 decimals → 0 (2 of 150 runs). Fixed in the runner (6 decimals) + unit test. | unchanged; 300/300 after the fix. |
| `TestConstantRateCountsQueueing` | The drop bound assumed senders are scheduled whenever service time is fast (seen: 610 sent in 3 s with service p50 0.15 ms). The 111 s stall: no code path blocks forever (every wait has ctx or a timer; drain cancels), but a waitDone timeout left the engine running and the test server's `Close` waiting. Also found a real accounting hole (below). | drops are the tail of the schedule (each earlier window sent all its slots, none after the first drop); corrected p99 ≥ 200 ms; service p99 < corrected/2. |

Also: `waitDone` now dumps all goroutines, stops the engine and fails within 5 s; `hardDeadline` (limit + 30 s) panics with every stack, so the next hang is diagnosable instead of a 111 s mystery; stall handlers return when the client goes away.

**Engine fix found on the way (b1078c7):** a request still in flight when the drain grace ran out was aborted and recorded nowhere (neither request nor dropped). Seen under load: a "completed" run accounted for 532 of 1000 slots. It is now a failure `cut off at end of run`; `TestDrainCutRequestsAreCounted` forces it with a shorter `drainSlack`.

## 3. Cold-start connection refused (Windows)

- Probe (scratch program): a Go listener on Windows that is not accepting queues exactly **200** connections; 300/500/1000 simultaneous dials → 100/300/800 `connection refused` (Windows resets; Linux/macOS drop the SYN and the client retries). Raising the backlog from Go on Windows is not possible (`listen` on a listening socket keeps the old backlog; no `FileListener`), so `scripts/target` is unchanged.
- Cause: both. The target's queue is the OS limit; the storm is brench's: after a stall a constant-rate run opens up to `--max-in-flight` (default 1000) connections at once.
- Fix: new connections are paced, burst 50 then 500/s (`--max-dials-per-sec N`, 0 = no limit; `Engine.SetDialRate`). The wait is inside the request, so it counts in latency/service time. Warmup already grows the pool before the measured window (documented as the first remedy). `doctor` has a Windows `accept-queue` info check; FAQ and CLI docs explain it.
- Deterministic test (`TestDialPacingBoundsTheStorm`, server accepts nothing for 300 ms, 1000 req/s, loaded box, 6 runs): unpaced 411/275/101/194/96/92 refused, paced 0/39/1/0/0/0. Asserts the token-bucket bound (connections ≤ burst + rate × elapsed) and slot accounting; refusal counts are logged, not asserted.
- Real binary vs `scripts/target`, cold (fresh target per run), `--rate 1000 -d 5s /stall?every=2&for=500`, 10 interleaved pairs under the burner: **before** refused in 9/10 runs, 1873 refused total (9–546 per run); **after** refused in 4/10 runs, 498 total (34–239). When the whole box is starved for seconds (p50 in seconds) the target's accept loop does not run at all and no pacing helps; without the burner the unpaced binary was not refused in 8 cold runs (5 on `/`, 3 on the stall route), so this only shows on a loaded machine.

## 4. CLI UX

- `internal/flagx`: rewrites `flag` parse errors for run, vs, gate, report, llm, doctor, agent, serve, mcp. Unknown flag → `unknown flag --concurency (did you mean --concurrency?)` (Levenshtein with transpositions, case/dash/underscore-insensitive, prefixes); candidates include flags another parser handles for the command (vs flags, gate flags, `--agents`). Missing/bad values name the flag with dashes and the kind (`want a whole number, for example 10`, custom `Kind()` for durations and headers). Unknown command → `Did you mean 'brench run'?`.
- doctor and mcp used to print the whole help on a bad flag (or nothing); now one line + "Run 'brench help X'". doctor `-h` prints help to stdout (mcp keeps stderr: stdout is the protocol).
- Messages reviewed: report (missing/dir/not-JSON input says what to pass), gate (baseline file errors, `--baseline-url` HTTP status, "need a baseline" lists the 3 options, unknown flags caught before reading baselines), llm (no `--base-url`/`--model` with examples, `-c` list, `--api-key-env` unset says `export`, prompt file), vs (flag kinds, out-of-range values name the flag and the fix), write errors for `--json/--md/--save-baseline`.
- Tests: `internal/flagx/flagx_test.go` (distance, suggestions, every error form), `internal/cli/suggest_test.go` (15 unknown-flag cases across all commands, unknown commands, 17 message cases incl. no raw OS/strconv text).

## Verification

- `gofmt -l` clean (minus .agents), `go vet ./...` clean, `go build` ok.
- `go test ./... -count=3` with the 8-goroutine burner running (all packages in parallel, so far harsher than one test at a time):
  - Run 1 (before 23f31a3): failures in tests outside the brief — `TestEngineWarmupExcluded`, `TestPhasesOverTLS`, `TestConstantRateSendsEverySlot` (fixed in 23f31a3), dist `TestConstantRateSplitsTheRate` (not touched: internal/dist is another agent's), fakellm `TestBrenchRecoversConfiguredLatency` ×2 — and `TestReportV2Sections` once (a starved run with only one busy window; check relaxed in 23f31a3).
  - Run 2 (final tree): **every package ok except** `internal/clock` `TestTracksRuntimeClock` 1/3 (QPC 223 ms vs runtime 506 ms across a sleep: the goroutine was preempted between the two reads) and fakellm `TestBrenchRecoversConfiguredLatency` 2/3 (client starved, tokens read in bursts: ITL p50 0.2 ms vs the server's 9.7 ms; it already retries 3 times). Both are outside the brief and noted below.
  - The five tests in the brief passed 3/3 in run 2: `TestKneeFromSaturatedServer`, `TestVsRealDetectsSlowerTarget`, `TestReportV2Sections`, `TestLLMCommand`, `TestConstantRateCountsQueueing`. Separately under the burner: `TestConstantRateCountsQueueing` 6/6 (with 1–350 drops logged), `TestLLMCommand` 300/300, `TestVsRealDetectsSlowerTarget` 3/3, loadtest package 3/3.
- No `-race` (no gcc). Not run: GitHub Action end to end (inputs changed: `rounds` default empty, new `metrics`).

## Leftovers

- Still load-sensitive, outside this brief: `internal/clock TestTracksRuntimeClock` (read both clocks back to back, or compare against the smaller of two orderings), fakellm `TestBrenchRecoversConfiguredLatency` (ITL p50 when the client is starved; the per-stream tok/s and TTFT still match, so a mean-gap check would be load-proof), dist `TestConstantRateSplitsTheRate` (asserts ~400 sent; should use the sent + dropped invariant like the engine tests).

- Contract request added to `.agents/board.md`: `TestConfig.MaxDialsPerSec` so serve, vs, interleaved gate and agents can set pacing (they use the default today).
- docs/report-schema.md has no list of run error categories; `cut off at end of run` is new (mentioned in docs/guide/cli.md and the FAQ).
- `site/docs/*.html` not regenerated (site/ not touched).
- Pacing defaults (50 burst, 500/s) are a judgement: a closed run with `-c 1000` now needs ~2 s to open every connection (visible in the first second unless `--warmup`). Re-check on Linux/macOS where backlogs are larger; maybe make the default Windows-only or adaptive.
- The scratchpad is shared with other sessions; my binaries are `*-s4.exe`.

Status: done
