### brench: login-then-fetch ✅ assertions passed

10 connections (closed loop) · 8 s measured

| Requests | Throughput | Success | p50 | p90 | p95 | p99 | p99.9 | max |
|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| 1,442 | 180.3 req/s | 100.00% | 5.74 ms | 9.18 ms | 10.8 ms | **17.2 ms** | 39.7 ms | 43.9 ms |

> [!NOTE]
> Closed-loop run (fixed concurrency): latency is service time and hides queueing. Run with `--rate N` to measure what users would wait at a fixed request rate.

**Assertions:** ✅ all passed

<details><summary>Latency distribution</summary>

```text
 ≤ 0.003 ms  █                              3.6%  52
 ≤ 0.007 ms                                 0.0%  0
 ≤ 0.022 ms                                 0.0%  0
 ≤ 0.063 ms                                 0.0%  0
 ≤ 0.183 ms                                 0.0%  0
 ≤ 0.534 ms  ██                             4.0%  58
  ≤ 1.56 ms  █████████                     19.4%  280
  ≤ 4.53 ms  ███████                       15.3%  220
  ≤ 13.2 ms  ████████████████████████████  54.7%  789
  ≤ 43.9 ms  █                              3.0%  43
```

</details>

<details><summary>Status codes and errors</summary>

| Status | Count | Share |
|---|---:|---:|
| 200 | 1,442 | 100.00% |

</details>

<details><summary>Where the time went (httptrace phases)</summary>

| Phase | p50 | p99 | Requests |
|---|---:|---:|---:|
| Connect | 5.87 ms | 7.22 ms | 7 |
| Time to first byte | 5.59 ms | 16.4 ms | 1,442 |
| Transfer | 0 ms | 1.30 ms | 1,442 |

7 new connections, 99.5% of requests reused one.

</details>

<details><summary>Steps</summary>

| Step | Requests | Failed | p50 | p99 |
|---|---:|---:|---:|---:|
| login | 721 | 0 | 1.42 ms | 12.0 ms |
| fetch item | 721 | 0 | 7.00 ms | 18.0 ms |

</details>

<sub>status completed · brench v0.0.0-20261223132444-18c5c93b86d2+dirty · go1.27.3 · windows/amd64 · 8 CPUs</sub>
