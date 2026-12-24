---
name: benchmark-methodology
description: Rules for producing benchmark numbers brench can defend. Use before changing the engine, metrics, reports, terminal output or any copy that states a measured number.
---

# Benchmark methodology

A benchmark tool is only worth its least honest number. These rules are what separates brench from `hey`.

## 1. Two load models, never confuse them

- **Closed (concurrency) model**: N workers, each waits for its response before sending again. It answers "how fast can N clients go?". When the target slows down, the workers slow down too, so they *stop sending* exactly when it hurts. Its latency is **service time** and it hides queueing. That is coordinated omission.
- **Open (constant-rate) model**: requests are due on a schedule (`rate` per second), whether or not earlier ones came back. Real users behave like this. Latency must be measured from the **intended send time** (the slot on the schedule), not from when a goroutine finally got to send it.

Rules:
- When the user sets a rate, use constant-rate and report corrected latency. Also report service time next to it; the gap is the queueing the target caused.
- In closed mode, say plainly in the report that queueing is not visible.
- If a request cannot be sent because `maxInFlight` is full, count it as a **dropped iteration**. Never skip it silently, and never let the schedule drift (compute slot `k` as `start + k/rate`, not "now + 1/rate").

## 2. Percentiles

- Record every request into an HDR-style histogram (log-linear buckets, 3 significant digits, 1 µs to 60 s). Do not sort samples; do not downsample before computing percentiles.
- Report p50, p90, p95, p99, p99.9 and max. Max is the true max of all requests.
- Percentiles of percentiles are meaningless. To combine windows, threads or machines, **merge histograms**, then read percentiles.
- With fewer than 1/(1−p) requests a percentile is just the max; flag p99.9 as "not enough requests" below 1,000 requests.

## 3. Time series

- Each point is a closed **1 s window**: requests, RPS, p50/p95/p99/max for that second only. Cumulative averages flatten collapses and lie about recovery.
- Window by the request's intended start time for constant-rate runs.

## 4. Warmup, duration, noise

- Warmup (connection pools, JIT, caches) is run but excluded from every reported number.
- Report the measured duration, not wall time including warmup and drain.
- In-flight requests cut off at the end are not errors. Do not count them.
- Record the environment (brench version, Go, OS/arch, CPUs, GOMAXPROCS). Never hostnames or IPs.
- If the load generator itself is saturated (CPU near 100% on the generator), the target's numbers are a floor. Say so; do not hide it.

## 5. Phases (httptrace)

DNS, connect, TLS, time to first byte, transfer. Only count a phase for requests that paid for it (reused connections skip DNS/connect/TLS) and report the connection reuse %. TTFB is "request fully written" to "first response byte".

## 6. Comparisons

- Same machine, same build, same duration, same warmup. Interleave A and B when comparing two targets so drift hits both.
- Report a ratio only with the raw numbers next to it.
- A difference is real only if it is bigger than run-to-run noise. Run at least 3 times and use the median; for CI gates use a statistical test (Mann–Whitney U on per-run p99s) rather than one run vs one threshold.

## 7. Words

- Every number in the UI and terminal gets a plain-English hint (one line) for beginners: "p99: 99 of 100 requests were faster than this".
- Never round away a bad number. Never colour a result green unless an assertion said it passed.

## Reference numbers (sanity checks)

On an M-series Mac, `oha -c 50 -z 10s` against a trivial Go `net/http` server on loopback does about 180k req/s with p99 ≈ 1.9 ms. brench closed mode with 50 workers did 141k req/s before the honest-engine work. A change that drops brench far below that on the same box is a regression in the generator, not in the target.
