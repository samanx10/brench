### brench vs: v1 (10 ms) vs v2 (11 ms)

**No significant difference at p99** (ratio 1.9× (95% CI 0.62×–3.4×) · p = 0.05)

v2 (11 ms) had the lower p99 in 2 of 12 paired rounds.

| Metric | v1 (10 ms) | v2 (11 ms) | Ratio B/A | 95% CI | p | Result |
|---|--:|--:|--:|--:|--:|---|
| p50 | 10.9 ms | 12.2 ms | 1.1× | 1.06×–1.3× | 0.002 | v1 (10 ms) 1.1× faster |
| p95 | 18.3 ms | 30.0 ms | 1.3× | 0.70×–2.7× | 0.06 | no significant difference |
| p99 | 32.2 ms | 53.2 ms | 1.9× | 0.62×–3.4× | 0.05 | no significant difference |
| p99.9 | 51.4 ms | 84.6 ms | 2.6× | 0.68×–4.7× | 0.05 | no significant difference |
| throughput | 200 req/s | 200 req/s | 1.00× | 1.00×–1.00× | 1.00 | no significant difference |
| error rate | 0.00% | 0.00% | 1.00× | 1.00×–1.00× | 1.00 | no significant difference |

<sub>12 interleaved rounds × 5 s · constant rate 200 req/s · 2 s warmup · Mann–Whitney U, bootstrap 95% CI · brench v0.0.0-20261223141854-8f… · windows/amd64 · 8 CPU · go1.27.3 · 2026-12-23</sub>
