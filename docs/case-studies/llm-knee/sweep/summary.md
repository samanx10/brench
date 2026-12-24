### brench llm: fakellm, 4 slots

`fake-4-slots  ·  127.0.0.1:18233/v1`

**At concurrency 1: TTFT p50 207ms, 50.9 tokens/s per stream. Throughput stops scaling after concurrency 4 (173 tok/s; 175 tok/s at 8) while TTFT p50 goes to 1670ms. Peak: 175 output tokens/s at concurrency 16.**

| Concurrency | Requests | Failed | TTFT p50 | TTFT p99 | ITL p50 | ITL p99 | Output tok/s |
|--:|--:|--:|--:|--:|--:|--:|--:|
| 1 | 11 | 0 | 207 ms | 238 ms | 20.0 ms | 47.1 ms | 43.6 |
| 2 | 22 | 0 | 205 ms | 222 ms | 20.0 ms | 48.1 ms | 87.0 |
| 4 | 44 | 0 | 214 ms | 308 ms | 19.8 ms | 59.4 ms | 173 |
| 8 | 48 | 0 | 1.67 s | 1.74 s | 19.9 ms | 50.9 ms | 175 |
| 16 | 56 | 0 | 4.59 s | 4.60 s | 20.0 ms | 34.6 ms | 175 |

<sub>concurrency 1, 2, 4, 8, 16 · 15 s per level · max_tokens 256 · medium prompts · tokens from server usage · brench v0.0.0-20261223141854-8f… · windows/amd64 · 8 CPU · go1.27.3 · 2026-12-23</sub>
