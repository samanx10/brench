### brench: error-mix ❌ assertions failed

fixed rate 300 req/s (open model) · max 10 in flight · 6 s measured

| Requests | Throughput | Success | p50 | p90 | p95 | p99 | p99.9 | max |
|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| 1,800 | 300.0 req/s | 73.33% | 1.21 ms | 1.71 ms | 1.82 ms | **3.04 ms** | 36.3 ms | 39.7 ms |

480 failed requests · service-time p99 1.48 ms

> [!WARNING]
> **Coordinated omission:** service time p99 (send to response) = 1.48 ms. Measured from when each request was due, users waited p99 = 3.04 ms (1.56 ms of queueing). Users waited 3.04 ms at p99 from the intended send time, 2.1x the service-time p99 (send to response) of 1.48 ms: requests queued before they could be sent while the target was slow. A closed-loop tool sends fewer requests while the target is slow, so it samples the slow stretch less often and would typically report a lower p99 than either number.

**Assertions:** ❌ 1 failed

- errorRate 26.67% > max 1.00%

<details><summary>Latency distribution</summary>

```text
 ≤ 0.426 ms  █                              3.1%  55
 ≤ 0.700 ms  ███                            7.2%  130
  ≤ 1.15 ms  ██████████████████            34.8%  626
  ≤ 1.89 ms  ████████████████████████████  51.9%  934
  ≤ 3.11 ms  █                              2.1%  38
  ≤ 5.11 ms  █                              0.2%  3
  ≤ 8.39 ms  █                              0.2%  4
  ≤ 13.8 ms  █                              0.1%  2
  ≤ 22.7 ms  █                              0.1%  2
  ≤ 39.7 ms  █                              0.3%  6
```

</details>

<details><summary>Status codes and errors</summary>

| Status | Count | Share |
|---|---:|---:|
| 200 | 1,320 | 73.33% |
| 404 | 191 | 10.61% |
| 503 | 191 | 10.61% |
| no response | 98 | 5.44% |

| Error | Count |
|---|---:|
| connection refused | 98 |

</details>

<details><summary>Where the time went (httptrace phases)</summary>

| Phase | p50 | p99 | Requests |
|---|---:|---:|---:|
| Connect | 0.655 ms | 2.53 ms | 10 |
| Time to first byte | 0.374 ms | 0.841 ms | 1,702 |
| Transfer | 0.085 ms | 0.245 ms | 1,702 |

10 new connections, 99.4% of requests reused one.

</details>

<details><summary>Steps</summary>

| Step | Requests | Failed | p50 | p99 |
|---|---:|---:|---:|---:|
| ok | 1,320 | 0 | 1.21 ms | 2.55 ms |
| not found | 191 | 191 | 1.26 ms | 2.02 ms |
| server error | 191 | 191 | 1.18 ms | 26.1 ms |
| nothing listening | 98 | 98 | 1.06 ms | 32.1 ms |

</details>

<sub>status completed · brench 9e25ccf · go1.27.5 · linux/amd64 · 8 CPUs</sub>
