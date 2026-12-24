# The requests your load tester never sent

*Coordinated omission, and how brench measures around it.*

A load test answers one of two questions:

1. How fast can N clients go?
2. When users arrive at R per second, how long do they wait?

Most quick load tools answer the first one and report it as if it were the second. The difference is invisible when the server is healthy. It is large when the server stalls, which is exactly when you care.

## Closed loop and open model

A **closed-loop** tool runs N connections. Each connection sends a request, waits for the response, then sends the next. The server sets the pace.

An **open-model** tool decides arrival times up front: request k is due at `start + k / rate`. It sends on schedule whether or not earlier requests came back. Users behave like this. They do not wait for each other.

Now add a stall. The server holds every request for 500 ms.

```text
time ──────────────────────────────────────────────────────────►
                         ┌──── server stall: 500 ms ────┐

closed loop (1 connection)
  sends:   │ │ │ │ │ │ │ │█████████████████████████████ │ │ │ │ │ │
                         ▲ one request waits 500 ms
                           nothing else is sent, so nothing else is measured

open model (1,000 req/s)
  sends:   │ │ │ │ │ │ │ │ │ │ │ │ │ │ │ │ │ │ │ │ │ │ │ │ │ │ │ │ │ │
                         ▲ ~500 requests are due during the stall;
                           the first waits ~500 ms, the last ~1 ms,
                           and every one of them is measured
```

The closed-loop tool records one slow request. The users who would have arrived during the stall are never sent, so they are never measured. Gil Tene named this **coordinated omission**: the tool coordinates with the server and omits exactly the bad samples.

## A real run

Target: brench's test server (`scripts/target`) on 127.0.0.1, route `/stall?every=2&for=500`. It answers instantly, except that for 500 ms out of every 2 s it holds every request until the stall ends. Machine: Windows 11 laptop, Intel i5-1135G7 (4 cores, 8 threads), 16 GB, go1.27.3, with other work running. Both runs: 20 s measured after a 2 s warmup.

```bash
brench run "http://127.0.0.1:18230/stall?every=2&for=500" --allow-private -c 10 -d 20s --warmup 2s
brench run "http://127.0.0.1:18230/stall?every=2&for=500" --allow-private --rate 1000 -d 20s --warmup 2s
```

| | Closed loop, 10 connections | Open model, 1,000 req/s |
|---|---:|---:|
| Requests | 63,941 | 20,000 |
| Throughput | 3,197 req/s | 1,000 req/s |
| p50 | 1.06 ms | 10.9 ms |
| p90 | 5.28 ms | 345 ms |
| p99 | **22.5 ms** | **511 ms** |
| p99.9 | 503 ms | 599 ms |
| max | 526 ms | 628 ms |

The stall covers a quarter of the wall clock. In the closed-loop run it covers a fraction of a percent of the requests, because during each stall only 10 requests are in flight while the other 1.5 seconds produce thousands of fast ones. The stall appears only at p99.9. In the open run, about a quarter of all arrivals land inside a stall, so the stall reaches down to p90.

The closed-loop run pushed three times as many requests and reported a p99 that is 23 times lower. Neither number is wrong. They answer different questions. Only the second one is what users at 1,000 req/s would wait.

Full write-up with posters and raw JSON: [the case study](../case-studies/p99-your-load-tester-is-hiding.md).

## How brench measures it

**Schedule, then measure from the schedule.** With `--rate N`, brench computes each request's intended send time as `runStart + k/N` and sleeps until it. Latency is recorded as `end - intended`. If a sender is late (because the machine or the server is backed up), the wait counts.

```text
              intended          actual send                 response
                 │                   │                          │
  ───────────────●───────────────────●──────────────────────────●──────►
                 │◄── queue wait ───►│◄────── service time ────►│
                 │◄──────────────── latency (what users wait) ─►│
```

**Service time beside it.** brench also records `end - actualSend` in a second HDR histogram and prints its p99 next to the latency p99. The gap is time spent waiting to be sent.

**Dropped, not skipped.** At most `--max-in-flight` requests are open at once (default: `-c` if given, else 1,000). When a request is due and that many are already open, it is counted as **dropped** and shown in the report. A tool that quietly skips those slots is doing coordinated omission by another name.

**Every request in an HDR histogram.** Percentiles come from an HDR histogram (3 significant digits) of every measured request, not a sample. They are never averaged across windows.

**Per-second windows.** Each request belongs to the 1-second window of its intended start. Each window has its own count and percentiles, so a stall shows as a spike in one column instead of being smoothed into a running average.

**Warmup is excluded.** `--warmup D` runs load first and leaves it out of every number.

**Closed-loop runs say what they cannot see.** A `-c N` run without a rate reports service time only, and the report says that queueing is not visible in it.

## A limitation of the in-run estimate

The open-model report has a "Coordinated omission" section. In the run above it printed:

```text
A closed-loop tool would report p99 = 507 ms (service time). Measured
from when each request was due, people waited p99 = 511 ms.
...
No hidden queueing: p99 measured from the intended send time (511.5 ms)
is within 10% of service time (507.1 ms).
```

That reads as if a closed-loop tool would also have seen about 500 ms. It would not: the real closed-loop run reported 22.5 ms.

The reason is where the waiting happens. This test server holds requests that have already arrived. brench sent them on time, so their service time includes the stall. The in-run comparison of latency against service time only catches waiting on the client side (requests sent late because every sender was busy). It does not model how many fewer requests a closed-loop tool would have sent during the stall.

So: the latency numbers of the open run are correct. The sentence about what a closed-loop tool "would report" is an estimate that can be far off when the server, not the client, is where requests queue. The reliable evidence of a hidden tail is a separate closed-loop run of the same target, as above. Current builds have reworded this section: it reports service time as "send to response", no longer predicts what a closed-loop tool would report, and says "No hidden queueing" only when nothing waited or was dropped and the target did not stall. For this run it now says the target stalled.

## What to take away

- If you want to know what users wait, give a rate. `brench URL --rate 200 -d 30s`.
- Look at p99 and p99.9, not the mean. In the open run above, the mean was 83.9 ms while p99 was 511 ms.
- Check the dropped count. If it is not zero, the load generator could not keep up and you are not testing the rate you asked for.
- Do not compare a closed-loop p99 with an open-model p99. They measure different things.

Further reading: Gil Tene, "How NOT to Measure Latency"; the wrk2 README; [brench's concepts guide](../guide/concepts.md).
