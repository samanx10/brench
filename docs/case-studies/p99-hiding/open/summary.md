### brench: open model, 1000 req/s

`GET http://127.0.0.1:18230/stall?every=2&for=500` · fixed rate 1,000 req/s (open model) · max 1,000 in flight · 20 s measured · 2 s warmup not counted

| Requests | Throughput | Success | p50 | p90 | p95 | p99 | p99.9 | max |
|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| 20,000 | 1,000.0 req/s | 100.00% | 10.9 ms | 345 ms | 439 ms | **511 ms** | 599 ms | 628 ms |

service-time p99 507 ms

> [!NOTE]
> **Coordinated omission:** a closed-loop tool would report p99 = 507 ms. Measured from when each request was due, users waited p99 = 511 ms (4.35 ms of queueing). No hidden queueing: p99 measured from the intended send time (511.5 ms) is within 10% of service time (507.1 ms).

<details><summary>Latency distribution</summary>

```text
 ≤ 0.003 ms  █                              0.0%  3
 ≤ 0.012 ms  █                              0.1%  11
 ≤ 0.046 ms  █                              0.1%  29
 ≤ 0.176 ms  █                              0.8%  164
 ≤ 0.670 ms  ████                           4.4%  880
  ≤ 2.55 ms  ███████████████               15.2%  3,048
  ≤ 9.68 ms  ████████████████████████████  26.7%  5,339
  ≤ 36.8 ms  ███████████████████████       22.8%  4,564
   ≤ 140 ms  █████████                      8.6%  1,719
   ≤ 628 ms  ██████████████████████        21.2%  4,243
```

</details>

<details><summary>Status codes and errors</summary>

| Status | Count | Share |
|---|---:|---:|
| 200 | 20,000 | 100.00% |

</details>

<details><summary>Where the time went (httptrace phases)</summary>

| Phase | p50 | p99 | Requests |
|---|---:|---:|---:|
| Connect | 1.92 ms | 22.4 ms | 102 |
| Time to first byte | 6.12 ms | 504 ms | 20,000 |
| Transfer | 0 ms | 74.0 ms | 20,000 |

102 new connections, 99.5% of requests reused one.

</details>

<sub>status completed · brench v0.0.0-20261223141854-8f86f80c9c2e · go1.27.3 · windows/amd64 · 8 CPUs</sub>
