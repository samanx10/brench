# Show HN draft

## Title options

1. Show HN: brench – HTTP load testing that counts the requests your load tester never sent
2. Show HN: brench – one Go binary for open-model load tests, A/B verdicts and CI perf gates
3. Show HN: brench – a load tester that measures latency from when each request was due

Pick one. Option 1 leads with the problem, option 2 with the feature set, option 3 with the method.

## Post body

I built brench, a load tester for HTTP services in one Go binary (CLI, local web UI, JSON reports). It is MIT licensed and runs entirely on your machine.

The reason it exists: most quick load tools run N connections, and each connection waits for its response before sending the next request. When the server stalls, the tool stops sending, so the requests that would have queued up are never measured. This is coordinated omission, and it makes tail latency look far better than what users see.

A real run on my laptop, against a local test server that holds every request for 500 ms once every 2 seconds:

- Closed loop, 10 connections, 20 s: p99 = 22.5 ms (63,941 requests).
- Open model, 1,000 requests per second, 20 s: p99 = 511 ms, p90 = 345 ms (20,000 requests).

Same server, same stall. The closed-loop p99 hides it. The stall only shows up at p99.9 (503 ms) there.

What brench does:

- `--rate N` schedules requests at fixed times and measures latency from when each request was due, with service time reported beside it. Requests it could not send because `--max-in-flight` was full are counted as dropped, not skipped.
- Percentiles come from an HDR histogram of every request. Per-second windows are independent, not running averages. Warmup is excluded.
- `brench vs A B` runs interleaved rounds and gives a verdict with a Mann–Whitney U test and a bootstrap 95% CI of the median ratio, or says there is no significant difference.
- `brench gate` and a GitHub Action fail a PR only on a significant regression above a threshold.
- `brench report` turns a result into SVG posters, badges, HTML and Markdown.
- `brench llm` measures TTFT, inter-token latency and tokens/s across a concurrency sweep for OpenAI-compatible streaming endpoints.
- `brench mcp` exposes it to coding agents over MCP. `brench agent` spreads load over machines via ssh.

It is new. k6, wrk2, vegeta and oha are mature and good; wrk2 and vegeta already do open-model load. brench tries to put the honest default, a statistical A/B verdict and CI output in one tool that a beginner can read.

Case studies with exact commands and raw JSON: docs/case-studies/. Known limitations are listed in docs/launch/reviewer-brief.md. I would like to hear where the numbers look wrong.

```
go install github.com/samanx10/brench@latest
brench https://your-service.example --rate 200 -d 30s
```

## Likely questions and honest answers

**How is this different from wrk2 or vegeta?** Both already do constant-rate load with corrected latency. brench adds service time next to corrected latency, a dropped count, the `vs` statistics, the CI gate, share images, LLM streaming metrics and MCP in the same binary. If you only need open-model HTTP load, wrk2 or vegeta may be all you need. I checked this side by side (docs/case-studies/reference-tools.md): at 2,000 req/s through a 500 ms stall, brench, vegeta, wrk2, k6's arrival-rate executor and oha with `--latency-correction` all reported p90 of about 305 ms; oha's default reported 0.4 ms.

**Is it fast?** Fast enough, not the fastest. In the same container, closed loop with 50 connections, brench did 176k req/s, oha 173k, k6 140k and vegeta 112k, but oha needed less than half of brench's CPU per request, so oha has more headroom. `brench grpc` did 1.8x ghz's calls per second.

**Are your numbers from a quiet lab machine?** No. They are from a Windows 11 laptop (i5-1135G7, 4 cores / 8 threads, 16 GB) over loopback, with other work running. The case studies say so and show the noise. The benchmarks of brench itself and the comparison with other tools were rerun on a quieter Apple M5 laptop (docs/performance.md, docs/case-studies/reference-tools.md); that is quieter, not a lab.

**Can `brench vs` detect a 10% change?** In my runs, 10 ms vs 11 ms was not detected with 4 rounds, detected at p50 in one of two 6-round runs (p = 0.045; the other, at a busier moment, was not), and detected more firmly with 12 rounds (p = 0.002). p99 was never significant at that size on that machine. Two identical servers gave "no significant difference" with 6 and 12 rounds.

**Does the CI gate interleave runs?** Not yet. It runs baseline and current at different times, so drift on a busy machine can produce a false result; I caught one locally. Interleaving is the first roadmap item.

**Protocols?** HTTP/1.1, HTTP/2, WebSocket (echo round trips, handshakes, subscribe feeds) and unary gRPC. No streaming RPCs and no HTTP/3.

**Does anything leave my machine?** No. Reports hold no host names, user names, IPs, auth headers or bodies.
