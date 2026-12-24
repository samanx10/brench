### brench: warmup-ramp

`GET http://127.0.0.1:18410/sleep?ms=5` · fixed rate 400 req/s (open model) · max 1,000 in flight · 8 s measured · 3 s warmup not counted

| Requests | Throughput | Success | p50 | p90 | p95 | p99 | p99.9 | max |
|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| 3,200 | 400.0 req/s | 100.00% | 6.79 ms | 9.85 ms | 14.3 ms | **17.8 ms** | 30.4 ms | 54.1 ms |

service-time p99 13.1 ms

> [!NOTE]
> **Coordinated omission:** service time p99 (send to response) = 13.1 ms. Measured from when each request was due, users waited p99 = 17.8 ms (4.71 ms of queueing). p99 from the intended send time is 17.8 ms against 13.1 ms of service time, but no request had to wait for a free sender: the gap is the load generator starting requests late (timer and scheduler jitter), not queueing at the target.

<details><summary>Latency distribution</summary>

```text
  ≤ 6.53 ms  █████████████████████         37.1%  1,187
  ≤ 8.23 ms  ████████████████████████████  48.9%  1,565
  ≤ 10.4 ms  ██                             5.0%  159
  ≤ 13.1 ms  █                              2.8%  91
  ≤ 16.5 ms  ██                             3.8%  120
  ≤ 20.8 ms  █                              1.8%  59
  ≤ 26.2 ms  █                              0.4%  12
  ≤ 33.1 ms  █                              0.2%  5
  ≤ 41.7 ms  █                              0.0%  1
  ≤ 54.1 ms  █                              0.0%  1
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
| Connect | 0.220 ms | 0.470 ms | 6 |
| Time to first byte | 5.72 ms | 12.5 ms | 3,200 |
| Transfer | 0.100 ms | 0.319 ms | 3,200 |

6 new connections, 99.8% of requests reused one.

</details>

<sub>status completed · brench 9e25ccf · go1.27.5 · linux/amd64 · 8 CPUs</sub>
