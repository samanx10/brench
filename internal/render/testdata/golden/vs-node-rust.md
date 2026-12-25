### brench vs: Dreamer reverse proxy on EC2 t3.micro

**Rust is 2.6× faster at p99** (95% CI 2.5×–2.8× · p = 0.0022)

In short: Rust is 14.5 ms faster at p99 (62% lower), very confident.

Rust had the lower p99 in 6 of 6 paired rounds.

| Metric | Node.js | Rust | Ratio B/A | 95% CI | p | Result |
|---|--:|--:|--:|--:|--:|---|
| p50 | 15.3 ms | 5.20 ms | 0.34× | 0.32×–0.36× | 0.0022 | Rust 2.9× faster |
| p95 | 20.3 ms | 7.60 ms | 0.37× | 0.35×–0.40× | 0.0022 | Rust 2.7× faster |
| p99 | 23.4 ms | 8.85 ms | 0.38× | 0.35×–0.41× | 0.0022 | Rust 2.6× faster |
| p99.9 | 37.4 ms | 14.2 ms | 0.38× | 0.34×–0.42× | 0.0022 | Rust 2.6× faster |
| throughput | 3,217 req/s | 9,487 req/s | 2.9× | 2.8×–3.1× | 0.0022 | Rust 2.9× the throughput |
| error rate | 0.00% | 0.00% | 1.00× | 1.00×–1.00× | 1.0 | no significant difference |

<sub>6 interleaved rounds × 20 s · closed loop, 50 conns · 5 s warmup · Mann–Whitney U, bootstrap 95% CI · brench v0.2.0 · linux/amd64 · 2 CPU · go1.27.3 · 2026-12-22</sub>
