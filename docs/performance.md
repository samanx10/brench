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
