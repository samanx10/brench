### brench: open-stall

`GET http://127.0.0.1:18162/stall?every=2&for=500` · fixed rate 200 req/s (open model) · max 1,000 in flight · 8 s measured

| Requests | Throughput | Success | p50 | p90 | p95 | p99 | p99.9 | max |
|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| 1,600 | 200.0 req/s | 100.00% | 2.10 ms | 307 ms | 410 ms | **488 ms** | 515 ms | 520 ms |

service-time p99 481 ms

> [!NOTE]
> **Coordinated omission:** service time p99 (send to response) = 481 ms. Measured from when each request was due, users waited p99 = 488 ms (7.68 ms of queueing). p99 from the intended send time (488.4 ms) is within 10% of service time (480.8 ms): requests went out on schedule, so the slow responses are in service time itself. Service p99 is 844x its p50 (570 µs): the target stalled, and requests likely queued inside it. A closed-loop tool sends fewer requests while the target is slow, so it samples the slow stretch less often and would typically report a lower p99 than either number.

<details><summary>Latency distribution</summary>

```text
 ≤ 0.125 ms  █                              0.2%  3
 ≤ 0.312 ms  █                              1.9%  30
 ≤ 0.778 ms  ███████████                   13.4%  215
  ≤ 1.94 ms  ████████████████████████████  33.4%  534
  ≤ 4.83 ms  █████████                     11.0%  176
  ≤ 12.0 ms  ██                             3.4%  54
  ≤ 30.0 ms  ██████████                    12.9%  206
  ≤ 74.7 ms  █                              2.1%  33
   ≤ 186 ms  ████                           5.5%  88
   ≤ 520 ms  █████████████                 16.3%  261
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
| Connect | 1.14 ms | 38.4 ms | 98 |
| Time to first byte | 0.551 ms | 481 ms | 1,600 |
| Transfer | 0 ms | 11.4 ms | 1,600 |

98 new connections, 93.9% of requests reused one.

</details>

<sub>status completed · brench v0.0.0-20261223132444-18c5c93b86d2+dirty · go1.27.3 · windows/amd64 · 8 CPUs</sub>
