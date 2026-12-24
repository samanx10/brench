### brench: GET http://127.0.0.1:18110/

`GET http://127.0.0.1:18110/` · 32 connections (closed loop) · 8 s measured

| Requests | Throughput | Success | p50 | p90 | p95 | p99 | p99.9 | max |
|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| 90,920 | 11,365.0 req/s | 100.00% | 1.71 ms | 5.36 ms | 8.22 ms | **22.3 ms** | 58.1 ms | 170 ms |

> [!NOTE]
> Closed-loop run (fixed concurrency): latency is service time and hides queueing. Run with `--rate N` to measure what users would wait at a fixed request rate.

<details><summary>Latency distribution</summary>

```text
 ≤ 0.003 ms  ████                           8.5%  7,728
 ≤ 0.010 ms                                 0.0%  0
 ≤ 0.032 ms                                 0.0%  0
 ≤ 0.106 ms                                 0.0%  0
 ≤ 0.354 ms  █                              0.2%  196
  ≤ 1.18 ms  █████████████                 24.8%  22,512
  ≤ 3.94 ms  ████████████████████████████  49.6%  45,126
  ≤ 13.1 ms  ████████                      14.6%  13,308
  ≤ 43.8 ms  █                              2.0%  1,799
   ≤ 170 ms  █                              0.3%  251
```

</details>

<details><summary>Status codes and errors</summary>

| Status | Count | Share |
|---|---:|---:|
| 200 | 90,920 | 100.00% |

</details>

<details><summary>Where the time went (httptrace phases)</summary>

| Phase | p50 | p99 | Requests |
|---|---:|---:|---:|
| Connect | 2.33 ms | 19.1 ms | 18 |
| Time to first byte | 1.63 ms | 16.6 ms | 90,920 |
| Transfer | 0 ms | 4.51 ms | 90,920 |

18 new connections, 100.0% of requests reused one.

</details>

<sub>status completed · brench v0.2.0 · go1.27.3 · windows/amd64 · 8 CPUs</sub>
