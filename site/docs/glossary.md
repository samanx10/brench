# Glossary

The words in a brench report, from zero. Each entry says what the word means, why it matters, and where brench shows it. `brench help glossary` prints a short version in the terminal; [Concepts](https://samanx10.github.io/brench/docs/concepts.md) explains the ideas at length.

## Latency

How long one request took: from when it was sent (or, with `--rate`, from when it was due) to the last byte of the answer. Measured in milliseconds (ms); 1,000 ms is one second. Every request has its own latency, so a run has thousands of them, and the report summarises them with percentiles.

## Percentile, p50, p90, p99, p99.9

Sort every request by latency, fastest first.

- **p50** (the median) is the one in the middle: half the requests were faster. It is the typical request.
- **p90**: 9 in 10 were faster.
- **p99**: 99 in 100 were faster, so 1 in 100 took longer. This is the slow end users notice.
- **p99.9**: 999 in 1,000 were faster.

Why p99 matters more than it sounds: a page that makes 50 requests hits at least one 1-in-100 slow request about 40% of the time (1 − 0.99⁵⁰ ≈ 0.39). brench computes percentiles from every request in an HDR histogram (3 significant digits), never from a sample, and flags a percentile that has too few requests behind it to differ from the max (fewer than 100 for p99, fewer than 1,000 for p99.9). For a p99 that holds still between runs, aim for 1,000 requests or more; for p99.9, 10,000.

## Mean (average)

The sum of all latencies divided by the count. One very slow request moves it a lot, and a service with a fast path and a slow path has no "typical" mean at all. Read p50 and p99 first; brench prints the mean with its standard deviation and the note "averages hide the slow tail".

## Max

The single slowest request in the measured window, exact (not rounded to a histogram bucket).

## Throughput, req/s

Requests completed per second during the measured window (warmup is left out). brench also shows it per second, one column each, so a slowdown shows when it happens instead of being averaged away. For WebSocket the unit is messages per second, for gRPC calls per second.

**req/s versus throughput.** Some tools say "RPS" for the rate they *sent* and some for the rate that *completed*. In brench, `--rate` is what you asked to send, and throughput (req/s in the report) is what completed. When throughput is below the rate, the target could not keep up; the report says so and counts the rest as dropped or still open.

## Closed model (`-c N`)

N connections; each sends its next request only after the previous answer arrives. It answers "how fast can N clients go?" and is the right way to find maximum throughput. When the server slows down, the load slows down with it, so the latency it reports is service time only (see coordinated omission).

## Open model (`--rate N`)

N requests every second on a fixed schedule, whether or not earlier ones came back. It answers "what do users wait at N requests per second?". Real users behave like this: they do not wait for each other. brench calls it the constant-rate executor.

## Coordinated omission (CO)

The closed model's blind spot. When the server stalls, a closed-loop tool stops sending, so the requests users would have sent during the stall are never made and never measured, and p99 looks far better than what users get. Run `brench quickstart --both` to see it: on the same demo server, the closed-loop run reported p99 4.60 ms and the fixed-rate run 189 ms. With `--rate`, brench times each request from when it was *due*, so waiting counts. The [case study](https://samanx10.github.io/brench/docs/case-studies/p99-hiding.md) measures it on a real stall.

## Service time

Latency measured from when a request was actually sent. A `--rate` run reports it next to the latency from the schedule; the gap between the two is time requests spent waiting to be sent because too many were already open. A closed-loop run reports only service time and says so.

## Dropped

With `--rate`, requests that were due while `--max-in-flight` requests were already open. brench counts them and prints them, never skips them silently. Any dropped requests mean the target (or brench's limit) could not keep up with the rate.

## Warmup (`--warmup D`)

Load sent first and left out of every number, so cold caches, JIT compilers and new connections do not skew the result. 5 to 10 seconds is usual.

## Ramp-up (`--ramp D`)

Closed model: connections start gradually over D. Open model: the rate climbs from 0 to `--rate` over D. Unlike warmup, the ramp is part of the measured window.

## Success rate, errors

The share of responses with a 2xx or 3xx status. Network errors (refused, timeout, reset) and 4xx/5xx statuses are listed by kind. Fast failures can make latency look good, so fix errors before reading latency.

## Assertions

Pass/fail rules in a config file (`maxP99Ms`, `maxErrorRate`, `minRps`, ...). When one fails, brench exits with code 1, so a CI job fails. See [CI and load gates](https://samanx10.github.io/brench/docs/ci.md).

## Significant (`brench vs`, `brench gate`)

The difference between A and B is unlikely to be noise. brench runs both sides in interleaved rounds and tests them (`vs`: Mann–Whitney U and a bootstrap 95% confidence interval; `gate`: a Wilcoxon signed-rank test on interleaved rounds or Mann–Whitney U against a baseline, Holm-corrected across the gated metrics), at p < 0.05 by default. "No significant difference" is an answer, not a failure: it means the change is smaller than this run can detect.

## Confidence interval (CI)

A range that probably contains the true ratio between B and A. "B/A p99 1.08x (95% CI 1.02x–1.15x)" means B is slower by somewhere between 2% and 15%.

## Phases: DNS, connect, TLS, TTFB, transfer

Where the time of a request went: looking up the name, opening the TCP connection, the TLS handshake, waiting for the first byte of the answer (server work plus network), and reading the body. Most requests reuse a connection and skip the first three.

## Private target, `--allow-private`

Loopback (127.0.0.1, localhost), private (10.x, 192.168.x, ...) and link-local addresses. brench refuses them unless you pass `--allow-private`, so a typo or a copied command cannot send load into a network you did not mean to hit.
