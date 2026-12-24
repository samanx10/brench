# Social drafts

All numbers are from real runs in [docs/case-studies/](../case-studies/README.md), on a Windows laptop over loopback.

## X thread

**1/**
Your load tester's p99 can be off by 20x when the server stalls.

Same local server, same 500 ms stall every 2 s:
closed loop, 10 connections: p99 22.5 ms
open model, 1,000 req/s: p99 511 ms

Here is why, and a tool that measures it.

**2/**
Closed-loop tools send the next request only after the last one returns. When the server freezes, they stop sending. The users who would have arrived during the freeze are never measured.

That is coordinated omission.

**3/**
brench is a load tester in one Go binary. With --rate it schedules each request at start + k/rate and measures latency from when it was due. Service time is shown next to it. Requests it could not send are counted as dropped, never skipped.

**4/**
"Is v2 faster?" `brench vs A B` runs interleaved rounds and gives a Mann–Whitney p-value and a bootstrap CI.

10 ms vs 11 ms on a busy laptop: 4 rounds, not detected. 6 rounds, p50 1.11x, p = 0.045. 12 rounds, p = 0.002. Identical servers: no difference.

**5/**
For LLM servers, `brench llm` sweeps concurrency and reports TTFT, inter-token latency and tokens/s.

Fake server with 4 slots: 173 tok/s at c=4, 175 at c=16, while TTFT p50 goes 214 ms to 4.6 s. It names the knee: concurrency 4.

**6/**
Also: a CI gate and GitHub Action, SVG posters and badges, an MCP server for coding agents, load from several machines over ssh, a local web UI.

MIT. Nothing leaves your machine.

github.com/samanx10/brench

## LinkedIn

I built brench, an open-source HTTP load tester in one Go binary, because the most common way to load test hides the slow tail.

Most quick tools run a fixed number of connections, and each one waits for its response before sending again. When the server stalls, the tool stalls too, and the requests that would have queued up are never measured.

On my laptop, against a local server that freezes for 500 ms every 2 seconds:

- 10 connections, closed loop: p99 = 22.5 ms
- 1,000 requests per second on a fixed schedule: p99 = 511 ms

Same server, same freeze.

brench measures from when each request was due, shows service time beside it, counts requests it could not send, and builds every percentile from a histogram of every request.

It also answers "is version B actually faster?" with interleaved rounds and a significance test. In my runs a 10% slowdown (10 ms vs 11 ms) was not detected with 4 rounds, was detected at the median in one of two 6-round runs, and was detected clearly with 12 rounds. Two identical servers came out as "no significant difference".

There is a CI gate, an LLM mode (time to first token, tokens per second, where throughput stops scaling), and an MCP server so coding agents can run benchmarks.

It is new and it has known limitations, which I have written down. If you run performance tests for a living, I would value your review: github.com/samanx10/brench
