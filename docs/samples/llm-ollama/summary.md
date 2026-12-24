### brench llm: llama3.1:8b-instruct-q4_K_M

`127.0.0.1:11434/v1`

**Throughput stops scaling after concurrency 8: 16 streams add 6% tokens/s while TTFT p50 triples (420 ms to 1.21 s).**

| Concurrency | Requests | Failed | TTFT p50 | TTFT p99 | ITL p50 | ITL p99 | Output tok/s |
|--:|--:|--:|--:|--:|--:|--:|--:|
| 1 | 9 | 0 | 182 ms | 240 ms | 21.4 ms | 55.6 ms | 46.2 |
| 2 | 17 | 0 | 205 ms | 300 ms | 22.1 ms | 57.5 ms | 89.0 |
| 4 | 31 | 0 | 260 ms | 410 ms | 24.0 ms | 62.4 ms | 164 |
| 8 | 48 | 0 | 420 ms | 780 ms | 31.2 ms | 81.1 ms | 253 |
| 16 | 51 | 0 | 1.21 s | 2.38 s | 58.7 ms | 153 ms | 268 |

<sub>concurrency 1, 2, 4, 8, 16 · 30 s per level · max_tokens 256 · medium prompts · tokens from server usage · brench v0.2.0 · darwin/arm64 · 10 CPU · go1.27.3 · 2026-12-22</sub>
