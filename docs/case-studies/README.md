# Case studies

Real experiments, run with brench against the test servers in this repository, with the exact commands, the machine, and what went wrong. Every number comes from the `result.json` next to it; every poster was written by `--share-dir`.

| Study | Question | Headline |
|---|---|---|
| [The p99 your load tester is hiding](p99-your-load-tester-is-hiding.md) | Closed vs open load against a server that stalls 500 ms every 2 s | Closed loop: p99 22.5 ms. Open model at 1,000 req/s: p99 511 ms. |
| [Is it actually faster?](is-it-actually-faster.md) | `brench vs` on identical servers and on a 10% slower one, with 4, 6 and 12 rounds | No false positive on identical servers; the 10% change found at p50 with 6 rounds (p = 0.045) and 12 rounds (p = 0.002), missed with 4. |
| [Finding the knee of an LLM server](llm-streaming-knee.md) | `brench llm` concurrency sweep against a fake server with 4 slots | Throughput flat at about 175 tok/s after concurrency 4; TTFT p50 214 ms → 1.67 s → 4.59 s. |

All three ran on one Windows 11 laptop (Intel Core i5-1135G7, 4 cores / 8 threads, 16 GB, Go 1.27.3) over loopback, while other work was running on it, at brench commit `8f86f80`. The qualitative results are large enough to survive that; the absolute fast-path latencies are mostly the laptop. Each study lists its caveats.

To rerun one, start the servers the study names (`go run ./scripts/target -addr ...`, `go run ./scripts/fakellm ...`) and copy its commands. Regenerate the posters from the saved JSON with `brench report <dir>/result.json --share-dir <dir>`.
