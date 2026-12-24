### brench: login-then-fetch ✅ assertions passed

10 connections (closed loop) · 8 s measured

| Requests | Throughput | Success | p50 | p90 | p95 | p99 | p99.9 | max |
|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| 1,480 | 185.0 req/s | 100.00% | 5.36 ms | 6.57 ms | 6.83 ms | **11.1 ms** | 23.2 ms | 26.3 ms |

> [!NOTE]
> Closed-loop run (fixed concurrency): latency is service time and hides queueing. Run with `--rate N` to measure what users would wait at a fixed request rate.

**Assertions:** ✅ all passed

<details><summary>Latency distribution</summary>

```text
 ≤ 0.324 ms  █                              2.0%  30
 ≤ 0.525 ms  ██████████                    13.4%  199
 ≤ 0.849 ms  ████████████████              20.9%  309
  ≤ 1.38 ms  ████████                      11.1%  165
  ≤ 2.23 ms  █                              1.6%  24
  ≤ 3.60 ms  █                              0.2%  3
  ≤ 5.84 ms  ██████████                    13.1%  194
  ≤ 9.45 ms  ████████████████████████████  35.9%  531
  ≤ 15.3 ms  █                              1.0%  15
  ≤ 26.3 ms  █                              0.7%  10
```

</details>

<details><summary>Status codes and errors</summary>

| Status | Count | Share |
|---|---:|---:|
| 200 | 1,480 | 100.00% |

</details>

<details><summary>Where the time went (httptrace phases)</summary>

| Phase | p50 | p99 | Requests |
|---|---:|---:|---:|
| Connect | 0.818 ms | 0.904 ms | 10 |
| Time to first byte | 2.12 ms | 11.1 ms | 1,480 |
| Transfer | 0.045 ms | 0.280 ms | 1,480 |

10 new connections, 99.3% of requests reused one.

</details>

<details><summary>Steps</summary>

| Step | Requests | Failed | p50 | p99 |
|---|---:|---:|---:|---:|
| login | 740 | 0 | 0.630 ms | 7.11 ms |
| fetch item | 740 | 0 | 6.07 ms | 17.4 ms |

</details>

<sub>status completed · brench 9e25ccf · go1.27.5 · linux/amd64 · 8 CPUs</sub>
