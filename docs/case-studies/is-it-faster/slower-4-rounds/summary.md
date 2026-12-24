### brench vs: v1 (10 ms) vs v2 (11 ms)

**No significant difference at p99** (ratio 1.2× (95% CI 0.54×–4.8×) · p = 0.69)

v2 (11 ms) had the lower p99 in 2 of 4 paired rounds.

| Metric | v1 (10 ms) | v2 (11 ms) | Ratio B/A | 95% CI | p | Result |
|---|--:|--:|--:|--:|--:|---|
| p50 | 17.4 ms | 24.8 ms | 1.4× | 0.43×–2.2× | 0.49 | no significant difference |
| p95 | 79.8 ms | 59.8 ms | 1.4× | 0.51×–2.9× | 0.49 | no significant difference |
| p99 | 114 ms | 126 ms | 1.2× | 0.54×–4.8× | 0.69 | no significant difference |
| p99.9 | 142 ms | 313 ms | 1.2× | 0.60×–4.1× | 0.49 | no significant difference |
| throughput | 200 req/s | 200 req/s | 1.00× | 1.00×–1.00× | 1.00 | no significant difference |
| error rate | 0.00% | 0.00% | 1.00× | 1.00×–1.00× | 1.00 | no significant difference |

<sub>4 interleaved rounds × 5 s · constant rate 200 req/s · 2 s warmup · Mann–Whitney U, bootstrap 95% CI · brench v0.0.0-20261223141854-8f… · windows/amd64 · 8 CPU · go1.27.3 · 2026-12-23</sub>
