### brench: error-mix ❌ assertions failed

fixed rate 300 req/s (open model) · max 10 in flight · 6 s measured

| Requests | Throughput | Success | p50 | p90 | p95 | p99 | p99.9 | max |
|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| 1,800 | 300.0 req/s | 74.00% | 1.11 ms | 4.48 ms | 6.12 ms | **9.62 ms** | 13.9 ms | 14.7 ms |

468 failed requests · service-time p99 6.96 ms

> [!NOTE]
> **Coordinated omission:** a closed-loop tool would report p99 = 6.96 ms. Measured from when each request was due, users waited p99 = 9.62 ms (2.66 ms of queueing). p99 from the intended send time is 9.62 ms against 6.96 ms of service time, but no request had to wait for a free sender: the gap is the load generator starting requests late (timer and scheduler jitter), not queueing at the target.

**Assertions:** ❌ 1 failed

- errorRate 26.00% > max 1.00%

<details><summary>Latency distribution</summary>

```text
 ≤ 0.020 ms  █                              0.1%  1
 ≤ 0.041 ms  █                              0.1%  2
 ≤ 0.084 ms  █                              0.2%  4
 ≤ 0.173 ms  █                              1.8%  32
 ≤ 0.357 ms  ███                            5.6%  101
 ≤ 0.737 ms  ███████████                   16.9%  305
  ≤ 1.52 ms  ████████████████████████████  40.4%  728
  ≤ 3.14 ms  █████████████                 18.9%  340
  ≤ 6.48 ms  ████████                      11.8%  212
  ≤ 14.7 ms  ██                             4.2%  75
```

</details>

<details><summary>Status codes and errors</summary>

| Status | Count | Share |
|---|---:|---:|
| 200 | 1,332 | 74.00% |
| 404 | 172 | 9.56% |
| 503 | 200 | 11.11% |
| no response | 96 | 5.33% |

| Error | Count |
|---|---:|
| network error: No connection could be made because the target machine actively refused it. | 96 |

</details>

<details><summary>Where the time went (httptrace phases)</summary>

| Phase | p50 | p99 | Requests |
|---|---:|---:|---:|
| Connect | 5.95 ms | 8.74 ms | 2 |
| Time to first byte | 0.520 ms | 6.35 ms | 1,704 |
| Transfer | 0 ms | 1.10 ms | 1,704 |

2 new connections, 99.9% of requests reused one.

</details>

<details><summary>Steps</summary>

| Step | Requests | Failed | p50 | p99 |
|---|---:|---:|---:|---:|
| ok | 1,332 | 0 | 1.08 ms | 9.57 ms |
| not found | 172 | 172 | 1.05 ms | 8.46 ms |
| server error | 200 | 200 | 1.07 ms | 9.63 ms |
| nothing listening | 96 | 96 | 1.84 ms | 13.6 ms |

</details>

<sub>status completed · brench v0.0.0-20261223132444-18c5c93b86d2+dirty · go1.27.3 · windows/amd64 · 8 CPUs</sub>
