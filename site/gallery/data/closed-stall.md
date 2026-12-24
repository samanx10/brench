### brench: closed-stall

`GET http://127.0.0.1:18162/stall?every=2&for=500` · 10 connections (closed loop) · 8 s measured

| Requests | Throughput | Success | p50 | p90 | p95 | p99 | p99.9 | max |
|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| 25,641 | 3,205.1 req/s | 100.00% | 1.30 ms | 5.30 ms | 7.62 ms | **16.5 ms** | 503 ms | 513 ms |

> [!NOTE]
> Closed-loop run (fixed concurrency): latency is service time and hides queueing. Run with `--rate N` to measure what users would wait at a fixed request rate.

<details><summary>Latency distribution</summary>

```text
 ≤ 0.003 ms  ███                            6.2%  1,596
 ≤ 0.012 ms                                 0.0%  0
 ≤ 0.044 ms                                 0.0%  0
 ≤ 0.163 ms                                 0.0%  0
 ≤ 0.608 ms  ███████                       13.5%  3,462
  ≤ 2.26 ms  ████████████████████████████  50.7%  12,997
  ≤ 8.43 ms  ██████████████                25.5%  6,550
  ≤ 31.4 ms  ██                             3.8%  962
   ≤ 117 ms  █                              0.1%  34
   ≤ 513 ms  █                              0.2%  40
```

</details>

<details><summary>Status codes and errors</summary>

| Status | Count | Share |
|---|---:|---:|
| 200 | 25,641 | 100.00% |

</details>

<details><summary>Where the time went (httptrace phases)</summary>

| Phase | p50 | p99 | Requests |
|---|---:|---:|---:|
| Connect | 5.41 ms | 5.96 ms | 9 |
| Time to first byte | 1.19 ms | 13.9 ms | 25,641 |
| Transfer | 0 ms | 2.04 ms | 25,641 |

9 new connections, 100.0% of requests reused one.

</details>

<sub>status completed · brench v0.0.0-20261223132444-18c5c93b86d2+dirty · go1.27.3 · windows/amd64 · 8 CPUs</sub>
