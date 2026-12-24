# Handoff: s3/clock (branch `s3/clock`, Windows dev box)

Date: 2026-12-24. Base: `8f86f80`. Machine: Windows 11 Pro, Go 1.27.3 windows/amd64, 8 CPUs, no cgo. During this work the box was shared with other agents' test runs and Defender (CPU at 80-100% much of the time), so the end-to-end numbers below are noisy. The clock-level numbers are not affected.

## Commits

| Hash | Commit |
|---|---|
| 4ce1168 | feat(clock): add a QueryPerformanceCounter-backed measurement clock for Windows |
| ff8ef8b | fix(engine): measure latency, phases and pacing on the measurement clock |
| 660f56d | fix(llm): time TTFT and inter-token gaps on the measurement clock |
| 5bcbe3c | perf(engine): finish an early timer wake-up by yielding instead of re-arming |
| 207ff7e | docs: explain the measurement clock and Windows timer behaviour (also adds `BenchmarkRequestTiming`) |

## Measured first (clock probe, scratch program, QPC via syscall LazyDLL)

| Source | Step min / p50 / p90 |
|---|---|
| `time.Since` (monotonic) | 0.30 / 0.55 / 1.06 ms |
| `time.Now().UnixNano()` (wall) | 0.30 / 0.56 / 1.4 ms |
| QPC (10 MHz) | 0.1 / 0.1 / 0.2 µs |

**The monotonic clock really is coarse**, not only the wall clock: Go on Windows reads the kernel's interrupt time for both. `timeBeginPeriod(1)` changed neither the step (~0.3-0.6 ms) nor the sleep overshoot (QPC-measured `time.Sleep(500µs)` p50 0.80-1.0 ms either way; timer fire minus due p50 ~0.36 ms, p90 ~0.6 ms). Runtime timers fire *early* compared with QPC in ~1% of 0.2-1 ms waits, by up to 0.8 ms.

## Design

- `internal/clock`: `Now() time.Time`, `Since`, `Until`, `Describe() Info{Source, RuntimeStep, Reason}`. On non-Windows `Now` is `time.Now` (inlined, no cost). On Windows `init` measures the runtime clock step (3 changes, gives up after 40 ms); if it's coarser than 10 µs, `Now` = start-up anchor `time.Time` + QPC elapsed (`anchor.Add` keeps the monotonic reading, so `Sub`/`Before` work as before). No overflow (`ticksToDuration`). `BRENCH_CLOCK=runtime|qpc` forces a source. No new dependency (stdlib `syscall`).
- Engine: run start, measured window, stop time, closed-loop intended time, send, completion, tracer origin and every httptrace mark, constant-rate lateness, `sleepUntil`, snapshots: all on `clock`. Wall timestamps (`createdAt`, `startedAt`/`endedAt` JSON, snapshot `Timestamp`) stay on `time.Now`.
- `sleepUntil` bug this exposed: timers run on the runtime clock, so they could fire before the slot on the QPC time line and send early (seen as corrected-latency min 0 at 2000 req/s). Now it keeps waiting until `clock.Now` has passed the slot. Remainders of 2 ms or less are spun off with `runtime.Gosched`, which only happens on ~1% of waits. Longer remainders re-arm the timer. Test: `TestSleepUntilNeverEarly`.
- `timeBeginPeriod(1)` is **not applied**: no measurable benefit in the probe or at 2000 req/s (see below).
- LLM: TTFT, inter-token gaps, e2e and run duration on `clock`.
- Dist: nothing changed. Agents send histograms of durations (clock-source independent), and start-at sync stays on wall clock (`time.Unix(0, StartAtNs)`, `nowNs()` = `time.Now().UnixNano()`).

## Evidence

**Test with a server that busy-holds each request 200 µs** (`TestSubMillisecondLatency`, closed, 2 workers, 1 s):
- before (old engine, same test): min **0.000**, p50 **0.000**, p90 1.020, p99 3.077 ms, TTFB p50 0.000. FAIL.
- after: min 0.251-0.260, p50 0.306-0.319, p90 0.37-0.40, p99 0.59-0.88 ms, TTFB p50 0.27 ms. PASS (one loaded run: p50 0.46).

**2000 req/s, `-c 50 -d 5s`, `scripts/target` on 127.0.0.1:18280, before/after binaries interleaved.** Quiet runs:
- before: service p50 **0** (p99 0.93-2.8 ms), TTFB p50 **0**, corrected p50 0.36-0.40, min 0, late starts 1.5-3.8%.
- after: service p50 **0.20-0.21 ms** (p99 1.05-1.13), TTFB p50 0.13 ms, corrected p50 0.34-0.35, min 0.098+, late starts 0.95-1.3%.
- Loaded runs (most of them) were dominated by CPU contention for both binaries: service p99 tens to hundreds of ms, some dropped slots. Rate held at 2000.0 in most runs of every variant.
- `timeBeginPeriod(1)` build (temporary init in main, not committed), 5 runs interleaved: late-start median 17.1% vs 14.7% before / 12.6% after in the same loaded batch. No benefit within the noise.

**Closed `-c 50 -d 10s` throughput A/B** (3 interleaved pairs): 38.9k/34.6k, 20.1k/16.2k, 9.9k/5.5k req/s (before/after). Throughput fell steadily over the batch for both binaries as load from other processes rose, so this does **not** measure the clock cost. Re-run on a quiet box. Expected cost from the microbenchmarks: under 1%.

**Benchmarks** (`go test -bench`, 0 allocs in every case):
- `clock.BenchmarkNow` (QPC) 76-91 ns/op idle (174-265 loaded) vs `BenchmarkTimeNow` 6.5-7.5 ns/op idle (13-16 loaded). With `BRENCH_CLOCK=runtime`, `Now` is 11.7-13 ns.
- `loadtest.BenchmarkRequestTiming` (the clock work of one keep-alive request: 5 reads, tracer reset/result): runtime 421-455 ns/op vs qpc 1.6-2.0 µs/op, measured **under load**. This means QPC reads take ~250 ns each when the box is busy (the cost is `syscall.SyscallN`'s entersyscall path). Re-measure when the box is idle.
- `BenchmarkRecord` is unchanged (it reads no clock).

**Checks:** `gofmt -l` clean (CRLF in `internal/render/testdata/*.json` predates this branch), `go vet ./...` clean, `go test ./... -count=1` all ok. Cross builds ok: `GOOS=linux go vet`, darwin/arm64 and windows/arm64 `go build`. **`go test -race` was not run** (it needs cgo, and this box has no gcc). Run it on the Mac.

## brench doctor (lives on s3/harden, not edited here)

Doctor should call `clock.Describe()` and print one of:
- Windows with QPC: `clock: QueryPerformanceCounter (0.1 µs steps); Go's runtime clock steps <RuntimeStep> here, so brench does not use it for latency. Timer wake-ups on Windows run ~0.3-0.6 ms late: expect fixed-rate runs to show a little generator lateness.`
- Windows forced runtime (`BRENCH_CLOCK=runtime`): `warning: clock forced to the runtime clock, which steps <RuntimeStep>: latencies below that are quantized (p50 can read 0 ms). Unset BRENCH_CLOCK.`
- Windows, QPC failed: `warning: <Reason>`
- Other OS: `clock: runtime monotonic (nanosecond resolution)`.

## Left / notes

- Not done: re-running throughput and pacing A/B on a quiet machine, `-race`, and an `oha` comparison (no `oha` on this box).
- Files outside engine ownership: `internal/clock/` (new), `internal/llm/runner.go` (clock calls only), `docs/timing.md` (new), one bullet in `docs/guide/faq.md` (cli-owned).
- To merge: every new latency point must use `clock.Now`. Code that subtracts a `time.Now()` value from engine times (`runStart`, `measureStart`, `intended`) mixes clocks on Windows.
- A user-space QPC read (rdtsc + KUSER_SHARED_DATA in Go asm) would avoid the syscall cost, but it has to handle Hyper-V's reference TSC page. Judged too fragile, so not done.

Status: done
