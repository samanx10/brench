### brench vs: nginx 1.27 vs nginx 1.29

**No significant difference at p99** (ratio 1.02× (95% CI 0.97×–1.07×) · p = 0.41)

In short: No clear winner at p99: nginx 1.27 and nginx 1.29 are 1.03 ms (4.4%) apart, within the noise of 6 rounds.

nginx 1.29 had the lower p99 in 1 of 6 paired rounds.

| Metric | nginx 1.27 | nginx 1.29 | Ratio B/A | 95% CI | p | Result |
|---|--:|--:|--:|--:|--:|---|
| p50 | 15.3 ms | 15.6 ms | 1.02× | 0.97×–1.07× | 0.41 | no significant difference |
| p95 | 20.3 ms | 20.7 ms | 1.02× | 0.97×–1.07× | 0.41 | no significant difference |
| p99 | 23.4 ms | 23.8 ms | 1.02× | 0.97×–1.07× | 0.41 | no significant difference |
| p99.9 | 37.4 ms | 38.1 ms | 1.02× | 0.97×–1.07× | 0.41 | no significant difference |
| throughput | 3,217 req/s | 3,281 req/s | 1.02× | 0.97×–1.07× | 0.41 | no significant difference |
| error rate | 0.00% | 0.00% | 1.02× | 0.97×–1.07× | 0.41 | no significant difference |

<sub>6 interleaved rounds × 20 s · constant rate 2,000 req/s · 5 s warmup · Mann–Whitney U, bootstrap 95% CI · brench v0.2.0 · linux/amd64 · 2 CPU · go1.27.3 · 2026-12-22</sub>
