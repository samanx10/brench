# Handoff: engine (branch `feat/honest-engine`)

Date: 2026-12-22. Base: `469a534` (chore/foundation). All commits build, `go vet ./...` clean, `go test ./...` and `go test -race ./internal/...` pass.

## Commits

| Hash | Commit |
|---|---|
| cf7981e | feat(engine): add HDR-style log-linear latency histogram |
| 6fa27a5 | feat(engine): add mergeable uniform request reservoir |
| 860b5b9 | feat(engine): add absolute-slot arrival schedule with linear ramp |
| 7ee3fe4 | feat(engine): add scripts/target verification server |
| 10a9168 | feat(engine): record every request into sharded HDR histograms (also: lifecycle fix, warmup, measured window, error categories) |
| 3c19bd7 | feat(engine): add constant-rate executor with coordinated-omission correction (also: v2 config validation/defaults) |
| d9ecac1 | feat(engine): publish per-second interval windows |
| f508866 | feat(engine): break request time into httptrace phases |
| cf979af | fix(engine): check private addresses at dial time and on redirects |
| 737d365 | feat(engine): fill the schema v2 report (histogram, samples, environment, omission, schemaVersion 2) |
| e650ace | feat(engine): run sequence scenarios with extracted variables |
| 12af2a4 | fix(store): load schema-1 history and skip damaged runs |
| cf7b8ea | fix(server): do not persist a run that was deleted while running |
| 69aae28 | fix(engine): tell generator lateness apart from target queueing |

The lifecycle fix and warmup landed inside 10a9168 rather than as their own commit: the engine was rebuilt around the recorder in that commit and splitting it would have meant writing throwaway code.

## Design in one page

- **Histogram** (`histogram.go`): our own HdrHistogram layout, no dependency. Unit 1 µs, 1024 linear sub-buckets per power of two (< 0.1% error), 1 µs to ~2.4 h, counters allocated lazily in 8 KB segments. Exact count/min/max/mean/stddev tracked beside the buckets. Percentile = top of the bucket holding the ceil(q*n)-th value, clamped to the exact min/max (p100 = exact max). Merge is exact. Why own code: ~250 lines, 2 ns/op, zero allocs, lazy segments keep per-shard and per-window memory small, and we need only Record/Merge/Quantile/Buckets.
- **Recorder** (`recorder.go`): shards = min(workers, 2*GOMAXPROCS, 64); each worker is pinned to one shard and takes only that shard's (barely contended) mutex. Readers lock one shard at a time and merge. Status codes in a `[600]int64`, errors map only on the error path.
- **Closed executor** (`engine.go`): as before, optional throttle (`executor: closed` + rate, x/time/rate, burst 1), ramp starts worker i at i/N of the ramp.
- **Constant-rate executor** (`constant_rate.go`): no dispatcher goroutine. Slot k is due at `runStart + sched.at(k)` (absolute, ramp-aware). maxInFlight senders claim slots from one atomic counter (≤ 10k rps, so contention is irrelevant), sleep until due, send. When all senders are busy, overdue slots form an implicit FIFO backlog and are sent late; latency is measured from the due time. Slots due inside the measured window but never sent by its end are **dropped iterations** (also per interval).
  - **Deviation from go-hot-path** ("drop when no sender is free"): dropping immediately removes exactly the requests that would queue in real life, so with the contract default `maxInFlight = workers` the honesty test would show a small p99 and a large drop count. The wrk2-style backlog counts their wait instead. Every scheduled arrival is either measured with its full queue delay or counted as dropped.
- **Lifecycle** (one place, `finish`): measured window ran out → `completed`; `Stop()` or a cancelled parent context before the window ends → `cancelled`; invalid config → `failed` (Wait never blocks). Senders stop starting work at `measureEnd`; in-flight requests get `timeout + 1 s` to finish, then they are aborted. Aborted requests are never counted as errors.
- **Warmup**: requests whose intended start is before `measureStart` run (including scenario extraction) but are never recorded. `durationSec` = measured window (partial when cancelled), `warmupSec` = warmup that ran.
- **Intervals** (`intervals.go`): a request belongs to the 1 s window of its intended start. Senders publish the window they are working on; a collector publishes a window once no sender (and, for constant-rate, no unclaimed slot) can still land in it, with a one-window lag. Live intervals are therefore final when they appear. The in-flight gauge is sampled at each window end.
- **Phases** (`phases.go`): one tracer per sender with its ClientTrace attached to the sender context once: no per-request allocation. Dial phases are captured at GotConn (anything later belongs to another dial). Timestamps are atomics because net/http calls hooks from other goroutines.
- **SSRF** (`transport.go`): `net.Dialer.Control` checks the IP each connection attempt really uses (after DNS, every happy-eyeballs attempt, every redirect hop). That covers names, DNS rebinding and lookups that failed during validation. `CheckRedirect` also refuses non-http(s) schemes and obviously private redirect hosts. Errors never carry addresses (`innermost` unwraps to the syscall error).
- **Report** (`result.go`, `omission.go`): schemaVersion 2, 80 log bars, 5000-request bottom-k uniform sample (shard reservoirs merge exactly), environment, omission report with verdict for both executors.
- **Scenarios** (`plan.go`, `sender.go`): URL, body and header values compiled once as templates; `{{.Vars.x}}` from `extract` (per iteration), `{{.Prev.x}}` and flat keys from the legacy `extractor` (per worker, as before). Text with `{{` that does not parse is sent literally. A missing variable renders `<no value>` (the dependent request fails visibly). In a constant-rate sequence only step 1 has a slot; later steps are due when the previous step and its think time finished.

## Verification (Apple M5, 10 cores, `scripts/target` on 127.0.0.1:18090, oha installed)

| # | Check | Result |
|---|---|---|
| 1 | Throughput, closed `-c 50 -d 10s` vs `oha -c 50 -z 10s` | Run 1: brench 137,547 req/s vs oha 166,465 (82.6%). Run 2: brench 143,623 vs oha 158,753 (90.5%). Within 25%. brench p99 1.23 ms (oha 0.86/0.96 ms). Before this work: 141k vs 179k (79%). |
| 2 | Rate accuracy `rate 2000 -d 10s` | 20,000 requests, throughput 2000.0, dropped 0, all 10 intervals exactly 2000 requests. |
| 3 | Honesty `/stall?every=2&for=500` at 1000 rps | **Closed `-c 10`**: p99 0.308 ms, max 501 ms, RPS alternates 95k / 45k per second (the dip), verdict says queueing is hidden. **Constant-rate (maxInFlight 10)**: p99 **482.0 ms** vs service p99 **0.909 ms**, hiddenP99Ms 481.1, maxQueueDelayMs 490.8, lateStartsPct 25.82, dropped 0; interval p99 491 / 322 ms in every window (stalls straddle windows). **oha `-q 1000 -c 10 --latency-correction`**: p99 481.5 ms, p99.9 498.7 ms (brench 499.2 ms). Uncorrected oha p99 0.76 ms. Agreement within 0.1%. |
| 4 | Percentiles `/sleep?ms=20` at 500 rps | p50 20.447, p90 20.511, p99 21.711, p99.9 22.623, max 23.853 ms (service p99 20.831). oha corrected: p50 20.30, p99 20.89, p99.9 22.26, slowest 24.72 ms (separate run). |
| 5 | Status and errors | `/status?code=503`: 131,640 requests, all failed with 503, status completed. Closed port: 113,966 × `connection refused`, status code 0. Stop via `POST /api/tests/{id}/stop` after 2.5 s: status `cancelled`, durationSec 2.566, 3 intervals, no errors. Duration end: `completed` (every run above). Ctrl-C in the CLI is the cli workstream's (old `run` has no signal handling); the engine side is covered by `TestEngineParentContextCancelIsCancelled`. |
| 6 | Sequence `/json` extract id, token → `/sleep?ms=1&id={{.Vars.id}}` + Bearer header, 200 it/s, 5 s | Steps "get id" 1000 / "use id" 1000 requests, 0 failed, dropped 0. Correct substitution is asserted by `TestSequenceScenarioExtractsAndOrdersSteps` (server checks id and token). |
| 7 | Phases | `https://example.com/` at 2 rps for 5 s (10 requests): newConns 1, connReusePct 90, dns/connect/tls count 1 each (0.36 / 33.3 / 50.0 ms), ttfb and transfer count 10. Local TLS: `TestPhasesOverTLS` (httptest TLS, 4 workers): dial phase counts equal newConns, reuse ≥ 95%. The CLI cannot trust the target's self-signed cert (macOS ignores SSL_CERT_FILE), so the local TLS check runs as a Go test. |

Benchmarks: `BenchmarkRecord` (parallel, 10 goroutines, 16 shards) **19–23 ns/op, 0 B/op, 0 allocs/op**; `BenchmarkHistogramRecord` **2.0 ns/op, 0 allocs**.

All processes started for verification (target, server) were killed; nothing listens on 18090/18443/18077.

## Files outside internal/loadtest

- `internal/server/server.go`: `persistEngine` checks, under `s.mu`, that the engine is still registered before saving, so a run deleted while running is not saved back. This was the cause of the flaky `TestListAndReportAndDelete` ("expected 404 after delete got 200"): delete stopped the run and the persist goroutine re-inserted it. 3× `-race` runs pass.
- `internal/store/store.go`, `store_test.go`: per-entry decode, schema-1 runs marked `schemaVersion: 1`, damaged entries skipped with a warning; test file gofmt-clean.
- `scripts/target/` (new).
- No changes to `internal/cli` or `main.go`: the engine API (`NewEngine`, `Start`, `Stop`, `Wait`, `Status`, `Error`, `Config`, `ID`, `MetricsSnapshot`, `FinalResult`, `ValidateConfig`, `EvaluateAssertions`) is unchanged. `Engine.TimeSeries()` was removed (nobody called it). `loadtest.Version` can be set by the binary (`loadtest.Version = version`) so `environment.brenchVersion` matches `brench version`; it defaults to the module build info, else "dev".

## Orchestrator items (from the cli workstream)

1. SSRF: done (cf979af), with tests for names resolving to private addresses and for redirect targets. I used `Dialer.Control` rather than resolving in the dialer: it sees every resolved address the transport actually dials, so the same guarantee without reimplementing happy eyeballs. Redirects to public names that resolve to private IPs are caught by the dialer.
2. `MaxP999Ms` and `MinRPS` are enforced in `EvaluateAssertions` (tests in `transport_test.go`). `MinRPS` compares the final snapshot's `requestsPerSecond`, which is the measured-window throughput.
3. Server race: fixed (cf7b8ea), see above.
4. `internal/store/store_test.go` is gofmt-clean. `internal/server/report.go` (ui-owned) is still not gofmt-clean on this branch.

## Contract requests (added to board)

- `OmissionReport.backloggedPct`: share of requests that waited for a free sender. The engine already uses it to word the verdict (lateness without a backlog is generator jitter, not the target).
- `MetricsSnapshot.backlog`: live count of due-but-unsent slots (dropped is only known at the end).

## Known gaps and things to know

- **Generator jitter is in corrected latency.** At 2000 rps on an idle target, corrected p99 was 1.6 ms vs service 0.5 ms, with 1% late starts: timer and scheduler wake-ups, not the target. The verdict now says so when no request waited for a sender, but the number itself includes it (wrk2 and oha behave the same). Spinning for the last ~100 µs before a slot would reduce it at a CPU cost; not done.
- **Dropped iterations are known only at the end.** Live snapshots report `droppedIterations: 0` and intervals get `dropped` in the final result only.
- **Throughput counts HTTP requests**, so a 2-step sequence at 200 it/s reports 400 rps. `targetRps` is iterations per second.
- p99.9 with fewer than 1000 requests is the max; consumers should check `latency.count` (no flag field in the contract).
- Phase attribution edge: if a dial started for request A finishes while request B on the same sender is running, B could pick up A's DNS/connect timestamps. Rare and bounded to one request.
- A request that runs past its window's publication (descheduled for over a second between reading the clock and publishing) is still counted in every cumulative number but not in its window; the engine logs a warning if this ever happens. Never observed.
- `examples/` has no sequence-scenario example yet: the cli workstream owns `examples/` and its parse tests. The config in check 6 above is a ready-made one.
- `go.mod` stays at go 1.22 on this branch; nothing here needs more (cli bumps to 1.24).
