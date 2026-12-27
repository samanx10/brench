# The p99 your load tester is hiding

**Same server, same stall, two load models. The closed-loop run reports p99 = 22.5 ms. The open-model run reports p99 = 511 ms.** Both numbers are measured correctly. Only one of them describes what users wait.

| Closed loop, 10 connections | Open model, 1,000 req/s |
|---|---|
| ![closed loop card](https://samanx10.github.io/brench/docs/case-studies/p99-hiding/closed/og.svg) | ![open model card](https://samanx10.github.io/brench/docs/case-studies/p99-hiding/open/og.svg) |

## The setup

The target is `scripts/target` from this repository. Its `/stall?every=2&for=500` route answers instantly, except that for 500 ms out of every 2 seconds it holds every request until the stall ends. That is a stand-in for a GC pause, a lock, or a slow dependency: the server is unavailable for 25% of the wall-clock time.

```bash
go build -o target ./scripts/target && ./target -addr 127.0.0.1:18230 &
go build -o brench .

# Closed loop: 10 connections, each sends its next request when the last returns
./brench run "http://127.0.0.1:18230/stall?every=2&for=500" --allow-private \
  -c 10 -d 20s --warmup 2s --name "closed loop, 10 connections" \
  --share-dir docs/case-studies/p99-hiding/closed

# Open model: 1,000 requests per second on a fixed schedule
./brench run "http://127.0.0.1:18230/stall?every=2&for=500" --allow-private \
  --rate 1000 -d 20s --warmup 2s --name "open model, 1000 req/s" \
  --share-dir docs/case-studies/p99-hiding/open
```

Machine: Windows 11 laptop, Intel Core i5-1135G7 (4 cores, 8 threads), 16 GB RAM, Go 1.27.3, brench at commit `8f86f80`. Load generator and target on the same machine over loopback. Other builds and tests were running at the time; see [caveats](#caveats).

## The numbers

| | Closed loop, `-c 10` | Open model, `--rate 1000` |
|---|---:|---:|
| Requests measured | 63,941 | 20,000 |
| Throughput | 3,197 req/s | 1,000 req/s |
| p50 | 1.06 ms | 10.9 ms |
| p90 | 5.28 ms | 345 ms |
| p95 | 8.76 ms | 439 ms |
| **p99** | **22.5 ms** | **511 ms** |
| p99.9 | 503 ms | 599 ms |
| max | 526 ms | 628 ms |
| mean | 3.12 ms | 83.9 ms |
| Errors | 0 | 0 |
| Latency measured from | actual send (service time) | scheduled send time |

Full outputs: `p99-hiding/closed/` and `p99-hiding/open/` (`result.json`, `report.html`, `summary.md`, posters, badge).

## Why the closed loop misses it

In a closed loop each connection waits for its response before sending the next request. When the server stalls, all 10 connections are stuck inside the stall, so **only 10 requests per stall** see the slow server. Then the stall ends and the same 10 connections fire off thousands of fast requests.

Count it: 10 stalls in 20 seconds × 10 connections ≈ 100 slow requests out of 63,941, or about 0.16%. That is fewer than 1 in 100, so p99 does not see them. p99.9 does (503 ms), which is the only hint in the closed-loop report. brench's histogram for the run shows it: 103 requests between 120 and 526 ms, everything else faster.

The load tool slowed down exactly when the server slowed down, and the requests that real users would have sent during the stall were never sent, so they were never measured. That is coordinated omission.

```text
time ──────────────────────────────────────────────────────────▶
server:   fast ............ [ stall 500 ms ] ...... fast .......
closed:   ||||||||||||||||| 10 requests wait ||||||||||||||||||||   ← 10 slow samples
open:     | | | | | | | | | | | | | | | | | | | | | | | | | | |   ← every arrival during
                            ^^^^^^^^^^^^^^^^^                        the stall is slow
                            ~500 arrivals wait 0–500 ms
```

## Why the open model sees it

With `--rate 1000`, brench schedules request *k* at `start + k/1000 s`, whether or not earlier requests came back (up to `--max-in-flight`, 1,000 here; none were dropped). A user who arrives 100 ms into a stall waits about 400 ms, and that is what gets recorded, because latency is measured from the **scheduled** send time.

About 25% of arrivals land inside a stall and wait anywhere from 0 to 500 ms. That predicts p90 and above in the hundreds of milliseconds, which is what the run shows: p90 345 ms, p95 439 ms, p99 511 ms. The per-second p99 stayed between 471 and 618 ms for all 20 seconds.

## What brench's own "coordinated omission" section says here, and why

The open run's report contains this:

```text
  Coordinated omission                            queueing the server caused
    A closed-loop tool would report p99 = 507 ms (service time). Measured
    from when each request was due, people waited p99 = 511 ms.
    4.35 ms of that p99 was waiting in line behind slow requests.
    56.8% of requests started late · longest wait to start 169 ms
    No hidden queueing: p99 measured from the intended send time (511.5 ms)
    is within 10% of service time (507.1 ms).
```

That is accurate about what it measures and misleading about what it claims. In an open run, requests that arrive during a stall are already sent; the server holds them. Their **service time** (actual send to response) therefore includes the stall, so service-time p99 is 507 ms too. The in-run estimate only catches queueing on the client side (requests that started late because the sender was behind). It cannot tell you what a closed-loop tool would have reported, because a closed-loop tool would have sent far fewer requests during the stall. The separate closed-loop run above is the real answer: 22.5 ms.

This output is from the build the study was run with. Current builds word the section differently: they no longer say what a closed-loop tool "would report", they call service time "send to response", and for this run they say the target stalled (service p99 far above its p50, carried by time to first byte) instead of "No hidden queueing". The numbers are unchanged.

## What to take away

- If you want to know **what users wait at a given traffic level**, set a rate. A fixed number of connections answers a different question: how fast a fixed number of clients can go.
- In a closed-loop report, look at p99.9 and max. If they are far above p99, the tail is probably hiding something.
- Compare tools at the same question. The closed run pushed 3,197 req/s and the open run 1,000 req/s; the closed run "looks" faster at more than three times the load. That is the trap.

## Caveats

- **Loopback on Windows, one machine.** The load generator and the target share 8 hardware threads with each other and with unrelated work (other builds and test suites were running; CPU sat near 100% during parts of the session). The stall dominates these numbers, so the conclusion is robust, but the fast-path figures (p50 1.06 ms vs 10.9 ms) carry machine noise. The open run's p50 of 10.9 ms includes scheduler delay on a busy box, not just server time.
- **One run each.** The headline gap (22.5 ms vs 511 ms) is 20x; run-to-run variation on this machine is in the tens of percent. For smaller differences, use `brench vs` (see [Is it actually faster?](https://samanx10.github.io/brench/docs/case-studies/is-it-faster.md)).
- **The stall is synthetic and periodic.** Real pauses are irregular; the mechanism is the same.
- **A one-off cold run.** The very first constant-rate run after starting the target (1,000 req/s, 3 s) measured 62.7 req/s, 10% errors and p50 3.9 s. It did not reproduce in two retries, including against a freshly started target. It is recorded here because we saw it, not because we understand it.
