### brench vs: v1 (10 ms) vs v2 (11 ms)

**No significant difference at p99** (ratio 1.5× (95% CI 0.79×–2.1×) · p = 0.18)

v2 (11 ms) had the lower p99 in 1 of 6 paired rounds.

| Metric | v1 (10 ms) | v2 (11 ms) | Ratio B/A | 95% CI | p | Result |
|---|--:|--:|--:|--:|--:|---|
| p50 | 11.0 ms | 12.0 ms | 1.1× | 1.03×–1.1× | 0.04 | v1 (10 ms) 1.1× faster |
| p95 | 14.8 ms | 16.2 ms | 1.4× | 0.88×–1.5× | 0.18 | no significant difference |
| p99 | 19.2 ms | 21.8 ms | 1.5× | 0.79×–2.1× | 0.18 | no significant difference |
| p99.9 | 25.2 ms | 38.0 ms | 1.4× | 0.79×–2.4× | 0.31 | no significant difference |
| throughput | 200 req/s | 200 req/s | 1.00× | 1.00×–1.00× | 1.00 | no significant difference |
| error rate | 0.00% | 0.00% | 1.00× | 1.00×–1.00× | 1.00 | no significant difference |

<sub>6 interleaved rounds × 5 s · constant rate 200 req/s · 2 s warmup · Mann–Whitney U, bootstrap 95% CI · brench v0.0.0-20261223141854-8f… · windows/amd64 · 8 CPU · go1.27.3 · 2026-12-23</sub>
