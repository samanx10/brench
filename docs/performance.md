# Performance of brench itself

A load generator that is slow, or that allocates on every request, becomes part of what it measures. This page shows what brench costs per request, measured with Go benchmarks in `internal/loadtest`, and what that means for your numbers.

## Machine

| | |
|---|---|
| CPU | 11th Gen Intel Core i5-1135G7 @ 2.40 GHz, 4 cores / 8 threads (laptop part) |
| RAM | 15.7 GB |
| OS | Windows 11 Pro 10.0.26300, power plan Balanced |
| Go | go1.27.3 windows/amd64, GOMAXPROCS 8 |
| Date | 2026-12-24, brench branch `s3/harden` |

## Results

`go test -run='^$' -bench=. -benchmem -count=5 ./internal/loadtest`, median of 5. **The machine was not quiet**: other test suites were running on it at the same time (CPU load reported 100%), so treat these as upper bounds. The "quiet" column is a single `-count=1` run taken a few minutes earlier with less background load.

| Benchmark | What it measures | ns/op (median of 5, loaded) | ns/op (quiet, 1 run) | B/op | allocs/op |
|---|---|---:|---:|---:|---:|
| `HistogramRecord` | one `Histogram.Record`, one goroutine | 12.1 | 8.9 | 0 | 0 |
| `HistogramRecordParallel` | `Record` on 8 goroutines, one histogram each (as shards do) | 3.3 | 2.9 | 0 | 0 |
| `RecorderRecord` | full per-request bookkeeping on one shard: two histograms, phases, status, per-second window, shard lock | 143 | 101 | 0 | 0 |
| `Record` | the same on 8 goroutines over 16 shards | 68.9 | 52.1 | 0 | 0 |
| `ScheduleAt` | due time of the next constant-rate slot | 4.1 | 3.1 | 0 | 0 |
| `ScheduleAtRamp` | the same during a ramp (square root) | 10.4 | 8.0 | 0 | 0 |
| `HistogramMerge` | merge a 100k-sample histogram (per shard per snapshot, per agent) | 21,100 | 15,100 | 1 | 0 |
| `HistogramEncodeDecode` | serialize and parse a histogram (distributed agents) | 248,000 | 82,500 | 114,912 | 23 |
| `HistogramStats` | all percentiles + mean/stddev from one histogram | 23,300 | 14,600 | 48 | 1 |

End to end, `EngineLoopback` runs the whole engine with 8 closed-loop workers for one second against an in-process `httptest` server that answers `ok`:

| | loaded (median of 5) | quiet (1 run) |
|---|---:|---:|
| requests/s | 7,562 | 33,587 |
| allocations per request | about 74 | about 74 |
| bytes allocated per request | about 6.7 KB | about 6.4 KB |

Client and server share the same 8 threads and the allocation figures include the server's side and Go's `net/http` client, so this is a floor for the engine on this laptop, not a limit of brench, and not a number for any real target.

## Linux, `-count=10` (Sprint 4)

The same benchmarks on Linux: `golang:1.27.5` in Docker Desktop's WSL2 VM (kernel 6.18, `tsc` clocksource, 8 vCPUs) on the same laptop, `go test -run='^$' -bench=. -benchmem -count=10 ./internal/loadtest`, summarised with `benchstat` (median ± 95% confidence interval over 10 runs). **This is still not a quiet machine**:
- The VM shares the laptop with Windows and with other agents' work.
- The load average inside the VM was 0.8 when the batch started and 4.3 when it ended, and `EngineLoopback` fell from about 50k to about 24k req/s within the batch.
- An earlier batch, taken while another host process held the CPU at 100% (load average 5 to 12), was 1.5x to 4x slower on every benchmark. It is kept in the evidence folder, not here.

Treat these as a second machine's view, not a clean baseline. A quiet bare-metal Linux run is still to do.

| Benchmark | ns/op (median ± CI) | B/op | allocs/op |
|---|---:|---:|---:|
| `HistogramRecord` | 8.3 ± 75% | 0 | 0 |
| `HistogramRecordParallel` | 1.8 ± 26% | 0 | 0 |
| `RecorderRecord` | 52.1 ± 65% | 0 | 0 |
| `Record` | 50.9 ± 32% | 0 | 0 |
| `ScheduleAt` | 1.8 ± 10% | 0 | 0 |
| `ScheduleAtRamp` | 3.8 ± 10% | 0 | 0 |
| `HistogramMerge` | 7,220 ± 4% | 1 | 0 |
| `HistogramEncodeDecode` | 62,400 ± 7% | 114,900 | 23 |
| `HistogramStats` | 8,710 ± 7% | 48 | 1 |
| `RequestTiming` (5 clock reads + tracer, one keep-alive request) | 372 ± 84% | 0 | 0 |

`EngineLoopback`: 45,100 req/s ± 34% (23,605 to 51,458 over the 10 runs), 72 to 75 allocations and about 6.5 KB per request in every run. The allocation figures match Windows, so they are a property of `net/http`, not of the OS. The recording path allocates nothing on either OS.

On Linux `clock.Now` is `time.Now` itself. `BenchmarkNow` (39.5 ns ± 7%) and `BenchmarkTimeNow` (140 ns ± 32%) do the same work. The gap is the load rising during the batch, because Go runs each benchmark's 10 repetitions back to back. Both figures are slow for a `tsc` vDSO read, which is usually 20 to 30 ns, another sign that the host was busy.

**Clock A/B on Linux.** The engine before the measurement clock (commit `8f86f80`) and the current one, closed loop `-c 50 -d 10s` against `scripts/target` in the same container, 10 interleaved pairs, taken during the 100% CPU period (so both sides were slowed alike): median 15,776 req/s before and 16,362 after. The median paired change was +1.7%, and an exact paired permutation test gave p = 0.69, so there is no difference. p50 was 0.84 ms against 0.83 ms (p = 0.59). On Linux the clock change costs nothing measurable, as expected: the code path is the same `time.Now`.

**Clock A/B on Windows.** The cost the measurement clock adds where it is actually used: the same current binary with `BRENCH_CLOCK=runtime` (Go's coarse clock) and with the default QueryPerformanceCounter. These runs came after the other process on the host had finished, but the box still had other agents' work going (total CPU 30 to 40% before the runs), and throughput moved by 2x during the batch.
- One clock read: `clock.BenchmarkNow` 6.7 ns ± 13% (runtime) vs 69 ns ± 14% (QPC), 10 runs each. `time.Now` itself was 5.5 to 6.4 ns in both.
- The clock work of one keep-alive request (`BenchmarkRequestTiming`, five reads plus the tracer): 154 ns ± 46% vs 437 ns ± 15%. So QPC adds about 0.3 µs per request.
- End to end, closed loop `-c 50 -d 10s` against `scripts/target` on 127.0.0.1, 10 interleaved pairs: median 28,817 req/s (runtime) vs 32,244 req/s (QPC). The median paired change was +0.7%, and an exact paired permutation test gave p = 0.88. p50 was 1.24 ms vs 1.12 ms (p = 0.61). The 0.3 µs per request is below what this box can resolve: at about 30k req/s over 50 connections, each request takes about 1.6 ms of wall time per connection. An earlier batch ran while the 100% CPU load ended partway through, so it went from 1.4k to 50k req/s. It showed no QPC slowdown either: the QPC median was +23% (p = 0.07), which is load drift, not a speed-up.

Raw output for both machines: `.agents/handoff/s4-release-evidence/bench-*.txt`.

## Connection pacing on Linux (Sprint 5)

Question: do the connection pacing defaults (a burst of 50, then 500 new connections per second), chosen for Windows, help or hurt on Linux? Setup: a `golang:1.27.5` container on the Windows dev box (WSL2 kernel 6.18, 8 CPUs), brench and `scripts/target` as Linux binaries in the same container, a fresh target per run (cold, no pooled connections), each run 3 s, 7 interleaved pairs (paced = default, unpaced = `--max-dials-per-sec 0`) per scenario. Two batches: the container's default listen queue (`somaxconn` 4096) and `--sysctl net.core.somaxconn=128` (the macOS default size). Medians of 7; "first second" is the first per-second window of the report.

| Scenario | Queue | Pacing | Failed | Connections opened | First second: requests | First second: p99 | Run p99 |
|---|---|---|---|---|---|---|---|
| closed `-c 1000` on `/` | 4096 | on | 0 | 47–121 | 11,438 | 352 ms | 301 ms |
| | 4096 | off | 0 | 314–762 | 12,530 | 556 ms | 364 ms |
| | 128 | on | 0 | 46–73 | 26,648 | 109 ms | 145 ms |
| | 128 | off | 0 | 441–687 | 37,032 | 156 ms | 120 ms |
| `--rate 1000` on `/` | 4096 | on | 0 | 14–303 | 1,000 | 39.8 ms | 25.5 ms |
| | 4096 | off | 0 | 15–213 | 1,000 | 16.2 ms | 9.4 ms |
| | 128 | on | 0 | 15–28 | 1,000 | 9.3 ms | 6.2 ms |
| | 128 | off | 0 | 14–25 | 1,000 | 9.4 ms | 4.8 ms |
| `--rate 1000` on `/stall?every=2&for=500` | 4096 | on | 0 | 238–317 | 1,000 | 152 ms | 523 ms |
| | 4096 | off | 0 | 438–911 | 1,000 | 27.5 ms | 480 ms |
| | 128 | on | 0 | 262–313 | 1,000 | 10.3 ms | 476 ms |
| | 128 | off | 0 | 498–502 | 1,000 | 9.2 ms | 475 ms |

- **No refusals on Linux, paced or not**: 0 failed requests in all 84 runs, even with a 128-entry queue, and no connect time near the 1 s SYN retry in the 128 batch (connect max 137 ms). Linux drops a SYN it cannot queue and the client retries; with these queue sizes it never came to that.
- **Pacing changes what a closed run measures.** With 1000 workers and a fast local server, a freed connection is handed to a waiting request before the paced dial is due, so the run settles on 50–120 connections instead of 450–760: the server sees far less concurrency than `-c 1000` asks for. That is a different experiment, not a fix.
- **Open runs**: pacing makes no difference to failures and, if anything, adds to the first second's tail.
- Batches are not comparable with each other (the machine's other load differed between them, which shows in the closed-loop throughput); compare paced and unpaced inside one batch, where the runs were interleaved.

Decision: the default pacing now applies only when brench runs on Windows (`loadtest.DefaultDialPacing`), where a listener's queue of about 200 refuses the rest (see the FAQ). Linux and macOS run unpaced unless `--max-dials-per-sec`/`maxDialsPerSec` asks for pacing. macOS was not measured; its default queue is the 128 of the second batch. Summaries and the script: `.agents/handoff/s5-polish-evidence/`.

## What it means

- **Recording is not on the critical path.** Everything brench does per request (two HDR histograms, phase timings, status counters, the per-second window) costs about 0.05 to 0.15 µs and allocates nothing. At 33,587 req/s over 8 workers, one loopback request takes about 240 µs per worker, so bookkeeping is under 0.1% of each request. Against a real network target the share is smaller still.
- **The schedule cannot drift.** A constant-rate slot's due time is computed from the run start in 3 to 10 ns, so even 100k req/s spends well under 0.1% of one core on scheduling.
- **Allocations come from `net/http`, not from the engine.** The about 74 allocations per request in the end-to-end benchmark are the HTTP client and the in-process server; the recording path has zero.
- **Snapshots and merges are cheap.** Merging and reading percentiles costs tens of microseconds per histogram, once per live update or per agent, not per request.

## Caveat: the clock on Windows

On this machine Go's `time.Now` advances in steps of 0.3 to 16 ms (measured: smallest step about 300 µs, median about 540 µs; `time.Sleep(50µs)` takes about 730 µs), because on Windows Go's clock follows the system timer interrupt. Benchmark timings above are averages over millions of iterations, so they are unaffected. Request latencies are not timed with `time.Now` on Windows: brench uses `QueryPerformanceCounter` (0.1 µs steps) for every latency, phase and pacing timestamp, so sub-millisecond latencies are measurable there too. Each counter read costs more than `time.Now` (roughly 80 ns idle, more under load), and timer wake-ups still run about 0.3 to 0.6 ms late, so fixed-rate runs show a little more generator lateness than on Linux or macOS. `brench doctor` reports which clock is in use. Details and measurements: [timing.md](timing.md).

## Reproduce

```bash
go test -run='^$' -bench=. -benchmem -count=5 ./internal/loadtest | tee bench.txt
# compare two commits (golang.org/x/perf/cmd/benchstat):
benchstat old.txt bench.txt
```

For numbers worth comparing: close other programs, plug in a laptop, use a performance power plan or `performance` governor (`brench doctor` checks this), and run `-count=10` or more so benchstat can report variance. Single-core and laptop results vary run to run by 20% or more; the loaded and quiet columns above differ by up to 3x for the allocation-heavy benchmarks.
