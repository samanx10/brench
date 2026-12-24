### brench: closed-fast

`GET http://127.0.0.1:18410/` · 20 connections (closed loop) · 6 s measured

| Requests | Throughput | Success | p50 | p90 | p95 | p99 | p99.9 | max |
|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| 174,308 | 29,051.3 req/s | 100.00% | 0.389 ms | 1.26 ms | 1.88 ms | **5.28 ms** | 18.1 ms | 62.9 ms |

> [!NOTE]
> Closed-loop run (fixed concurrency): latency is service time and hides queueing. Run with `--rate N` to measure what users would wait at a fixed request rate.

<details><summary>Latency distribution</summary>

```text
 ≤ 0.081 ms  █                              1.8%  3,058
 ≤ 0.168 ms  ███████████████               15.5%  26,958
 ≤ 0.348 ms  ████████████████████████████  28.6%  49,787
 ≤ 0.722 ms  ██████████████████████████    27.5%  47,987
  ≤ 1.50 ms  ██████████████████            19.3%  33,637
  ≤ 3.10 ms  █████                          5.2%  9,022
  ≤ 6.44 ms  █                              1.5%  2,535
  ≤ 13.3 ms  █                              0.5%  938
  ≤ 27.7 ms  █                              0.2%  335
  ≤ 62.9 ms  █                              0.0%  51
```

</details>

<details><summary>Status codes and errors</summary>

| Status | Count | Share |
|---|---:|---:|
| 200 | 174,308 | 100.00% |

</details>

<details><summary>Where the time went (httptrace phases)</summary>

| Phase | p50 | p99 | Requests |
|---|---:|---:|---:|
| Connect | 0.214 ms | 0.647 ms | 20 |
| Time to first byte | 0.313 ms | 3.98 ms | 174,308 |
| Transfer | 0.016 ms | 1.27 ms | 174,308 |

20 new connections, 100.0% of requests reused one.

</details>

<sub>status completed · brench 9e25ccf · go1.27.5 · linux/amd64 · 8 CPUs</sub>
