### brench: closed loop, 10 connections

`GET http://127.0.0.1:18230/stall?every=2&for=500` · 10 connections (closed loop) · 20 s measured · 2 s warmup not counted

| Requests | Throughput | Success | p50 | p90 | p95 | p99 | p99.9 | max |
|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| 63,941 | 3,197.1 req/s | 100.00% | 1.06 ms | 5.28 ms | 8.76 ms | **22.5 ms** | 503 ms | 526 ms |

> [!NOTE]
> Closed-loop run (fixed concurrency): latency is service time and hides queueing. Run with `--rate N` to measure what users would wait at a fixed request rate.

<details><summary>Latency distribution</summary>

```text
 ≤ 0.003 ms  ████████                      13.1%  8,369
 ≤ 0.012 ms                                 0.0%  0
 ≤ 0.044 ms                                 0.0%  0
 ≤ 0.165 ms                                 0.0%  0
 ≤ 0.615 ms  ████████████                  18.9%  12,057
  ≤ 2.30 ms  ████████████████████████████  43.8%  27,990
  ≤ 8.58 ms  ████████████                  19.1%  12,238
  ≤ 32.0 ms  ██                             4.7%  2,981
   ≤ 120 ms  █                              0.3%  203
   ≤ 526 ms  █                              0.2%  103
```

</details>

<details><summary>Status codes and errors</summary>

| Status | Count | Share |
|---|---:|---:|
| 200 | 63,941 | 100.00% |

</details>

<details><summary>Where the time went (httptrace phases)</summary>

| Phase | p50 | p99 | Requests |
|---|---:|---:|---:|
| Time to first byte | 1.02 ms | 20.0 ms | 63,941 |
| Transfer | 0 ms | 1.02 ms | 63,941 |

0 new connections, 100.0% of requests reused one.

</details>

<sub>status completed · brench v0.0.0-20261223141854-8f86f80c9c2e · go1.27.3 · windows/amd64 · 8 CPUs</sub>
