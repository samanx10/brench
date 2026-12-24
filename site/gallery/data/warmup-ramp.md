### brench: warmup-ramp

`GET http://127.0.0.1:18162/sleep?ms=5` · fixed rate 400 req/s (open model) · max 1,000 in flight · 8 s measured · 3 s warmup not counted

| Requests | Throughput | Success | p50 | p90 | p95 | p99 | p99.9 | max |
|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| 3,200 | 400.0 req/s | 100.00% | 9.08 ms | 14.0 ms | 15.9 ms | **22.1 ms** | 35.3 ms | 38.3 ms |

service-time p99 19.5 ms

> [!NOTE]
> **Coordinated omission:** a closed-loop tool would report p99 = 19.5 ms. Measured from when each request was due, users waited p99 = 22.1 ms (2.58 ms of queueing). p99 from the intended send time is 22.1 ms against 19.5 ms of service time, but no request had to wait for a free sender: the gap is the load generator starting requests late (timer and scheduler jitter), not queueing at the target.

<details><summary>Latency distribution</summary>

```text
  ≤ 6.42 ms  ████████                       7.9%  252
  ≤ 7.83 ms  ████████████████████████      22.9%  733
  ≤ 9.55 ms  ████████████████████████████  26.0%  831
  ≤ 11.6 ms  ███████████████████████       21.5%  687
  ≤ 14.2 ms  █████████████                 12.7%  406
  ≤ 17.3 ms  ██████                         5.9%  190
  ≤ 21.1 ms  █                              1.8%  59
  ≤ 25.8 ms  █                              0.9%  30
  ≤ 31.4 ms  █                              0.1%  4
  ≤ 38.3 ms  █                              0.2%  8
```

</details>

<details><summary>Status codes and errors</summary>

| Status | Count | Share |
|---|---:|---:|
| 200 | 3,200 | 100.00% |

</details>

<details><summary>Where the time went (httptrace phases)</summary>

| Phase | p50 | p99 | Requests |
|---|---:|---:|---:|
| Time to first byte | 7.58 ms | 17.1 ms | 3,200 |
| Transfer | 0 ms | 1.67 ms | 3,200 |

0 new connections, 100.0% of requests reused one.

</details>

<sub>status completed · brench v0.0.0-20261223132444-18c5c93b86d2+dirty · go1.27.3 · windows/amd64 · 8 CPUs</sub>
