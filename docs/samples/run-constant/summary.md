### brench: orders API at 500 req/s

`GET http://127.0.0.1:18110/sleep?ms=2` · fixed rate 500 req/s (open model) · max 1,000 in flight · 10 s measured · 2 s warmup not counted

| Requests | Throughput | Success | p50 | p90 | p95 | p99 | p99.9 | max |
|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| 5,000 | 500.0 req/s | 100.00% | 4.46 ms | 208 ms | 500 ms | **694 ms** | 889 ms | 906 ms |

service-time p99 616 ms

> [!NOTE]
> **Coordinated omission:** service time p99 (send to response) = 616 ms. Measured from when each request was due, users waited p99 = 694 ms (77.8 ms of queueing). p99 from the intended send time is 694.3 ms against 616.4 ms of service time, but no request had to wait for a free sender: the gap is the load generator starting requests late (timer and scheduler jitter), not queueing at the target.

<details><summary>Latency distribution</summary>

```text
  ≤ 3.68 ms  ███████████████████████████   35.2%  1,762
  ≤ 6.72 ms  ████████████████████████████  35.6%  1,780
  ≤ 12.3 ms  █████████                     12.4%  620
  ≤ 22.5 ms  ██                             2.8%  142
  ≤ 41.1 ms  █                              1.0%  52
  ≤ 75.1 ms  █                              0.8%  39
   ≤ 137 ms  █                              0.9%  44
   ≤ 251 ms  █                              2.3%  115
   ≤ 459 ms  ██                             3.1%  153
   ≤ 906 ms  ████                           5.9%  293
```

</details>

<details><summary>Status codes and errors</summary>

| Status | Count | Share |
|---|---:|---:|
| 200 | 5,000 | 100.00% |

</details>

<details><summary>Where the time went (httptrace phases)</summary>

| Phase | p50 | p99 | Requests |
|---|---:|---:|---:|
| Connect | 2.17 ms | 41.9 ms | 115 |
| Time to first byte | 3.49 ms | 128 ms | 5,000 |
| Transfer | 0 ms | 574 ms | 5,000 |

115 new connections, 97.7% of requests reused one.

</details>

<sub>status completed · brench v0.2.0 · go1.27.3 · windows/amd64 · 8 CPUs</sub>
