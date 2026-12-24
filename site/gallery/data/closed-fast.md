### brench: closed-fast

`GET http://127.0.0.1:18162/` · 20 connections (closed loop) · 6 s measured

| Requests | Throughput | Success | p50 | p90 | p95 | p99 | p99.9 | max |
|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| 104,983 | 17,497.2 req/s | 100.00% | 0.790 ms | 2.10 ms | 3.10 ms | **6.33 ms** | 19.8 ms | 221 ms |

> [!NOTE]
> Closed-loop run (fixed concurrency): latency is service time and hides queueing. Run with `--rate N` to measure what users would wait at a fixed request rate.

<details><summary>Latency distribution</summary>

```text
 ≤ 0.003 ms  █████                         13.1%  13,791
 ≤ 0.010 ms                                 0.0%  0
 ≤ 0.034 ms                                 0.0%  0
 ≤ 0.118 ms                                 0.0%  0
 ≤ 0.403 ms  █                              1.5%  1,553
  ≤ 1.38 ms  ████████████████████████████  63.3%  66,415
  ≤ 4.72 ms  ████████                      20.0%  21,041
  ≤ 16.2 ms  █                              1.9%  2,031
  ≤ 55.3 ms  █                              0.1%  129
   ≤ 221 ms  █                              0.0%  23
```

</details>

<details><summary>Status codes and errors</summary>

| Status | Count | Share |
|---|---:|---:|
| 200 | 104,983 | 100.00% |

</details>

<details><summary>Where the time went (httptrace phases)</summary>

| Phase | p50 | p99 | Requests |
|---|---:|---:|---:|
| Connect | 1.04 ms | 5.82 ms | 18 |
| Time to first byte | 0.693 ms | 5.59 ms | 104,983 |
| Transfer | 0 ms | 1.13 ms | 104,983 |

18 new connections, 100.0% of requests reused one.

</details>

<sub>status completed · brench v0.0.0-20261223132444-18c5c93b86d2+dirty · go1.27.3 · windows/amd64 · 8 CPUs</sub>
