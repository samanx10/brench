### brench: open-stall

`GET http://127.0.0.1:18410/stall?every=2&for=500` · fixed rate 200 req/s (open model) · max 1,000 in flight · 8 s measured

| Requests | Throughput | Success | p50 | p90 | p95 | p99 | p99.9 | max |
|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| 1,600 | 200.0 req/s | 100.00% | 2.43 ms | 303 ms | 403 ms | **483 ms** | 503 ms | 504 ms |

service-time p99 481 ms

> [!NOTE]
> **Coordinated omission:** service time p99 (send to response) = 481 ms. Measured from when each request was due, users waited p99 = 483 ms (2.30 ms of queueing). p99 from the intended send time (483.3 ms) is within 10% of service time (481.0 ms): requests went out on schedule, so the slow responses are in service time itself. Service p99 is 644x its p50 (747 µs): the target stalled, and requests likely queued inside it. A closed-loop tool sends fewer requests while the target is slow, so it samples the slow stretch less often and would typically report a lower p99 than either number.

<details><summary>Latency distribution</summary>

```text
 ≤ 0.819 ms  ███                            3.7%  59
  ≤ 1.66 ms  █████████████████████████     29.2%  468
  ≤ 3.35 ms  ████████████████████████████  32.1%  514
  ≤ 6.77 ms  ███████                        8.9%  143
  ≤ 13.7 ms  █                              1.4%  22
  ≤ 27.6 ms  █                              0.8%  12
  ≤ 55.9 ms  █                              1.5%  24
   ≤ 113 ms  ██                             2.9%  46
   ≤ 228 ms  █████                          5.8%  92
   ≤ 504 ms  ███████████                   13.8%  220
```

</details>

<details><summary>Status codes and errors</summary>

| Status | Count | Share |
|---|---:|---:|
| 200 | 1,600 | 100.00% |

</details>

<details><summary>Where the time went (httptrace phases)</summary>

| Phase | p50 | p99 | Requests |
|---|---:|---:|---:|
| Connect | 0.329 ms | 15.2 ms | 100 |
| Time to first byte | 0.466 ms | 481 ms | 1,600 |
| Transfer | 0.095 ms | 2.41 ms | 1,600 |

100 new connections, 93.8% of requests reused one.

</details>

<sub>status completed · brench 9e25ccf · go1.27.5 · linux/amd64 · 8 CPUs</sub>
