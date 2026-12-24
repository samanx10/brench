### brench llm: fakellm, no slot limit

`fake-unlimited  ·  127.0.0.1:18234/v1`

**At concurrency 1: TTFT p50 210ms, 50.9 tokens/s per stream. Throughput still scales at concurrency 16 (695 tok/s); try higher levels to find the knee. Peak: 695 output tokens/s at concurrency 16.**

| Concurrency | Requests | Failed | TTFT p50 | TTFT p99 | ITL p50 | ITL p99 | Output tok/s |
|--:|--:|--:|--:|--:|--:|--:|--:|
| 1 | 7 | 0 | 210 ms | 217 ms | 20.1 ms | 37.9 ms | 43.5 |
| 4 | 28 | 0 | 204 ms | 212 ms | 20.0 ms | 44.8 ms | 175 |
| 16 | 112 | 0 | 212 ms | 284 ms | 19.8 ms | 63.5 ms | 695 |

<sub>concurrency 1, 4, 16 · 10 s per level · max_tokens 256 · medium prompts · tokens from server usage · brench v0.0.0-20261223141854-8f… · windows/amd64 · 8 CPU · go1.27.3 · 2026-12-23</sub>
