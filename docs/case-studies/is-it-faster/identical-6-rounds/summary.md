### brench vs: v1 (10 ms) vs v1 copy (10 ms)

**No significant difference at p99** (ratio 1.2× (95% CI 0.34×–4.3×) · p = 0.82)

v1 copy (10 ms) had the lower p99 in 3 of 6 paired rounds.

| Metric | v1 (10 ms) | v1 copy (10 ms) | Ratio B/A | 95% CI | p | Result |
|---|--:|--:|--:|--:|--:|---|
| p50 | 20.6 ms | 20.8 ms | 1.05× | 0.63×–1.3× | 0.59 | no significant difference |
| p95 | 113 ms | 80.8 ms | 1.3× | 0.27×–3.4× | 0.59 | no significant difference |
| p99 | 411 ms | 275 ms | 1.2× | 0.34×–4.3× | 0.82 | no significant difference |
| p99.9 | 604 ms | 420 ms | 1.2× | 0.34×–4.1× | 0.82 | no significant difference |
| throughput | 200 req/s | 200 req/s | 1.00× | 1.00×–1.00× | 1.00 | no significant difference |
| error rate | 0.00% | 0.00% | 1.00× | 1.00×–1.00× | 1.00 | no significant difference |

<sub>6 interleaved rounds × 5 s · constant rate 200 req/s · 2 s warmup · Mann–Whitney U, bootstrap 95% CI · brench v0.0.0-20261223141854-8f… · windows/amd64 · 8 CPU · go1.27.3 · 2026-12-23</sub>
