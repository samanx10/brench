### brench: closed-stall

`GET http://127.0.0.1:18410/stall?every=2&for=500` · 10 connections (closed loop) · 8 s measured

| Requests | Throughput | Success | p50 | p90 | p95 | p99 | p99.9 | max |
|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| 108,482 | 13,560.3 req/s | 100.00% | 0.376 ms | 0.817 ms | 1.11 ms | **3.60 ms** | 26.1 ms | 511 ms |

> [!NOTE]
> Closed-loop run (fixed concurrency): latency is service time and hides queueing. Run with `--rate N` to measure what users would wait at a fixed request rate.

<details><summary>Latency distribution</summary>

```text
 ≤ 0.107 ms  ██                             4.6%  4,969
 ≤ 0.272 ms  ██████████████                27.3%  29,662
 ≤ 0.688 ms  ████████████████████████████  52.5%  56,911
  ≤ 1.74 ms  ███████                       13.3%  14,399
  ≤ 4.40 ms  █                              1.5%  1,648
  ≤ 11.1 ms  █                              0.5%  567
  ≤ 28.1 ms  █                              0.2%  239
  ≤ 71.1 ms  █                              0.0%  37
   ≤ 180 ms  █                              0.0%  10
   ≤ 511 ms  █                              0.0%  40
```

</details>

<details><summary>Status codes and errors</summary>

| Status | Count | Share |
|---|---:|---:|
| 200 | 108,482 | 100.00% |

</details>

<details><summary>Where the time went (httptrace phases)</summary>

| Phase | p50 | p99 | Requests |
|---|---:|---:|---:|
| Connect | 1.20 ms | 1.42 ms | 10 |
| Time to first byte | 0.313 ms | 2.68 ms | 108,482 |
| Transfer | 0.021 ms | 0.513 ms | 108,482 |

10 new connections, 100.0% of requests reused one.

</details>

<sub>status completed · brench 9e25ccf · go1.27.5 · linux/amd64 · 8 CPUs</sub>
