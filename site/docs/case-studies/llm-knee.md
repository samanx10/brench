# Finding the knee of an LLM server

**A server that can generate 4 streams at once tops out at about 175 output tokens per second. Past concurrency 4, extra users buy no throughput; they buy waiting. Time to first token goes from 214 ms at concurrency 4 to 1.67 s at 8 and 4.59 s at 16. `brench llm` names the knee in one sentence: "Throughput stops scaling after concurrency 4".**

![LLM sweep card](https://samanx10.github.io/brench/docs/case-studies/llm-knee/sweep/og.svg)

## The setup

`scripts/fakellm` is a fake OpenAI-compatible streaming server with known behaviour, so we can check that brench measures what is really there. Here it streams 64 tokens per response, 200 ms to the first token, 20 ms between tokens, and serves at most **4 streams at once**; requests beyond that wait in a queue, like a GPU server with a fixed batch size.

```bash
go build -o fakellm ./scripts/fakellm
./fakellm --addr 127.0.0.1:18233 --ttft 200ms --itl 20ms --tokens 64 --slots 4 &

NO_COLOR=1 brench llm --base-url http://127.0.0.1:18233/v1 --model fake-4-slots \
  --allow-private -c 1,2,4,8,16 -d 15s --name "fakellm, 4 slots" \
  --share-dir docs/case-studies/llm-knee/sweep
```

For contrast, the same server with no slot limit (`fakellm --addr 127.0.0.1:18234 --ttft 200ms --itl 20ms --tokens 64`, swept at `-c 1,4,16 -d 10s`, written to `llm-knee/no-limit/`).

Machine: Windows 11 laptop, Intel Core i5-1135G7 (4 cores, 8 threads), 16 GB RAM, Go 1.27.3, brench at commit `8f86f80`, loopback, other work running on the machine.

## Results: 4 slots

| Concurrency | Requests | TTFT p50 | TTFT p99 | ITL p50 | ITL p99 | E2E p50 | Output tok/s (all) | tok/s per stream |
|--:|--:|--:|--:|--:|--:|--:|--:|--:|
| 1 | 11 | 207 ms | 238 ms | 20.0 ms | 47.1 ms | 1.47 s | 43.6 | 50.9 |
| 2 | 22 | 205 ms | 222 ms | 20.0 ms | 48.1 ms | 1.47 s | 87.0 | 50.7 |
| 4 | 44 | 214 ms | 308 ms | 19.8 ms | 59.4 ms | 1.48 s | 173.1 | 50.8 |
| 8 | 48 | 1,670 ms | 1,737 ms | 19.9 ms | 50.9 ms | 2.93 s | 174.9 | 50.8 |
| 16 | 56 | 4,588 ms | 4,605 ms | 20.0 ms | 34.6 ms | 5.85 s | 175.1 | 50.8 |

brench's verdict line: *"At concurrency 1: TTFT p50 207ms, 50.9 tokens/s per stream. Throughput stops scaling after concurrency 4 (173 tok/s; 175 tok/s at 8) while TTFT p50 goes to 1670ms. Peak: 175 output tokens/s at concurrency 16."*

## Results: no slot limit

| Concurrency | Requests | TTFT p50 | TTFT p99 | ITL p99 | Output tok/s (all) |
|--:|--:|--:|--:|--:|--:|
| 1 | 7 | 210 ms | 217 ms | 37.9 ms | 43.5 |
| 4 | 28 | 204 ms | 212 ms | 44.8 ms | 174.7 |
| 16 | 112 | 212 ms | 284 ms | 63.5 ms | 695.4 |

Verdict: *"Throughput still scales at concurrency 16 (695 tok/s); try higher levels to find the knee."* brench does not invent a knee when there is none.

## Do the numbers check out?

The server's behaviour is known, so every number can be checked by hand.

- **TTFT at low load** ≈ 200 ms configured; measured 205–214 ms p50.
- **ITL** = 20 ms configured; measured p50 19.8–20.0 ms at every level.
- **Per-stream speed** = 63 gaps of 20 ms after the first token ≈ 1.26 s. The table was measured when brench divided all 64 tokens by that time (64 / 1.26 ≈ 50.8 tok/s; measured 50.7–50.9); since Sprint 10 it divides the 63 tokens that came after the first one, 63 / 1.26 = 50 tok/s, which is 1 / ITL.
- **Aggregate at concurrency 1** = 64 tokens per 1.47 s stream ≈ 43.6 tok/s; measured 43.6. It is lower than per-stream speed because the 200 ms before the first token produces nothing.
- **Ceiling** = 4 slots × 43.6 ≈ 174 tok/s; measured 173–175 from concurrency 4 upward.
- **Queueing** at concurrency 8: 8 clients share 4 slots, so each request waits for one full stream ahead of it (≈ 1.47 s) before a slot frees up, so TTFT ≈ 0.2 + 1.47 ≈ 1.67 s; measured 1,670 ms. At 16, each request waits for 3 batches ahead of it: 0.2 + 3 × 1.46 ≈ 4.58 s; measured 4,588 ms.

The fake server is the reason these line up so well; a real server adds variable prefill time, batching effects and memory pressure. The method is the same.

## Reading it for a real server

- **Throughput flat, TTFT climbing** is the knee. Past it, more concurrency only moves waiting from the server queue into the user's face.
- **ITL stays flat** here because the fake queues whole requests. On a real batched server, ITL usually rises with concurrency too; watch both.
- **Pick an operating point below the knee** that meets your TTFT target, then run a longer test at that level.

To try it against your own model: `OLLAMA_MODEL=llama3.2 bash examples/llm/sweep.sh` (see [examples](https://github.com/samanx10/brench/blob/main/examples/README.md#llm-sweep-fakellm-or-ollama)), or point `--base-url` at any OpenAI-compatible endpoint.

## Caveats

- **Small samples.** At concurrency 1 a 15 s level holds only 11 requests, so TTFT p99 there is close to the max. Unlike the run report, the LLM report does not yet flag low-sample percentiles; treat p99 at low concurrency as a rough number.
- **Closed loop per level.** Each of the N concurrent clients sends its next request as soon as its stream ends. That answers "what happens with N users always waiting on a response", not "what happens at X requests per second".
- **Token counts come from the server's usage chunk** (fakellm sends one when asked). Servers that do not send usage get an estimate, and the report says so.
- **ITL p99 of 35–63 ms** against a configured 20 ms is the Windows laptop's scheduling noise on the fake server and the client, not the method.
- **Loopback, one machine.** No network in the path.
