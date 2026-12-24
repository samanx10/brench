### brench vs: v1 (10 ms) vs v1 copy (10 ms)

**No significant difference at p99** (ratio 1.01× (95% CI 0.51×–2.0×) · p = 0.89)

v1 copy (10 ms) had the lower p99 in 7 of 12 paired rounds.

| Metric | v1 (10 ms) | v1 copy (10 ms) | Ratio B/A | 95% CI | p | Result |
|---|--:|--:|--:|--:|--:|---|
| p50 | 12.9 ms | 12.0 ms | 0.96× | 0.64×–1.4× | 0.77 | no significant difference |
| p95 | 35.8 ms | 38.4 ms | 0.87× | 0.50×–1.8× | 1.00 | no significant difference |
| p99 | 49.4 ms | 68.2 ms | 1.01× | 0.51×–2.0× | 0.89 | no significant difference |
| p99.9 | 82.2 ms | 115 ms | 1.04× | 0.53×–1.8× | 1.00 | no significant difference |
| throughput | 200 req/s | 200 req/s | 1.00× | 1.00×–1.00× | 1.00 | no significant difference |
| error rate | 0.00% | 0.00% | 1.00× | 1.00×–1.00× | 1.00 | no significant difference |

<sub>12 interleaved rounds × 5 s · constant rate 200 req/s · 2 s warmup · Mann–Whitney U, bootstrap 95% CI · brench v0.0.0-20261223141854-8f… · windows/amd64 · 8 CPU · go1.27.3 · 2026-12-23</sub>
