# Reviewer brief

For engineers who run performance tests for a living and want to check brench before trusting it. It lists what brench claims, how to check each claim in a few minutes, where to push, and what we already know is weak.

Everything here runs locally against two test servers in the repo: `scripts/target` (HTTP routes with known delays and stalls) and `scripts/fakellm` (an OpenAI-compatible streaming server with configurable TTFT, inter-token latency and slot count).

```bash
git clone https://github.com/samanx10/brench && cd brench
go build -o brench .
go run ./scripts/target &            # 127.0.0.1:18090
go run ./scripts/fakellm &           # 127.0.0.1:18130
```

Loopback targets need `--allow-private`.

## Claims and how to check them

| Claim | Check |
|---|---|
| With `--rate`, latency is measured from each request's intended send time (`start + k/rate`), and service time is reported beside it. | `./brench "http://127.0.0.1:18090/stall?every=2&for=500" --allow-private --rate 1000 -d 20s --warmup 2s`. Expect p90 in the hundreds of ms and p99 near 500 ms. Then run `-c 10` without a rate: p99 should be tens of ms and the stall should appear only near p99.9. Code: `internal/loadtest/constant_rate.go`, `recorder.go`. |
| Percentiles come from an HDR histogram of every measured request, never from samples or averaged windows. | `--json out.json`, compare `latency` with `histogram`; read `internal/loadtest/recorder.go`. Compare with `oha` or `wrk2 -R` on the same route. |
| Requests that could not be sent because `--max-in-flight` was full are counted as dropped. | `./brench "http://127.0.0.1:18090/sleep?ms=200" --allow-private --rate 500 --max-in-flight 10 -d 5s`. The report shows a dropped count; sent + dropped should equal rate x duration. |
| Per-second windows are independent, assigned by intended start. | The "Per second" row and `intervals` in the JSON. A 500 ms stall every 2 s should show alternating spikes. |
| Warmup is excluded. | `--warmup 5s -d 5s`: the request count matches 5 s, not 10 s. |
| `brench vs` gives a correct verdict: no false difference on identical targets, detects real differences with enough rounds. | Run two targets on different ports (`go run ./scripts/target -addr 127.0.0.1:18091`). `./brench vs "http://127.0.0.1:18090/sleep?ms=10" "http://127.0.0.1:18091/sleep?ms=10" --allow-private --rate 200 --round 5s --rounds 6`, then the same with `ms=11` on B. Statistics: `internal/stats`. |
| `brench gate` fails only on a significant change bigger than the threshold. | `bash examples/ci/gate-local.sh` (saves a baseline, gates a no-change run and a 4x slower route). |
| `brench llm` recovers TTFT and ITL. | `./brench llm --base-url http://127.0.0.1:18130/v1 --model fake --allow-private -c 1,4 -d 10s`. Defaults are 200 ms TTFT and 20 ms ITL. With `--slots 4` on fakellm, throughput should flatten after concurrency 4. |
| Reports hold no secrets or personal data. | Pass `-H "Authorization: Bearer x"` and a body; grep the `--json` output. Header values show `[redacted]`; environment holds versions, OS, arch and CPU count only. |
| Private targets are blocked by default. | Run against `http://127.0.0.1:18090/` without `--allow-private`: exit code 2. |

## What to poke at

- **The open-model scheduler under client overload.** Push `--rate` beyond what one machine can send and see whether late starts, dropped counts and the "started late" figure stay honest.
- **Service time vs latency on a server-side stall.** See the first known limitation below. We think the latency numbers are right and one sentence in the report is wrong; tell us if you see otherwise.
- **`vs` statistics.** Mann–Whitney U on per-round values, bootstrap 95% CI of the median ratio, and a metric counts as different only when p < alpha, the CI excludes 1, and the change is above `--min-change` (5%). Try heavy-tailed or bimodal targets and tiny effects.
- **Histogram merge across rounds and agents.** Merges are of exact HDR histograms, not averaged percentiles. Check that `vs` per-side totals and distributed totals equal the sum of their parts.
- **Phase breakdown** (DNS, connect, TLS, TTFB, transfer) against your own tracing.
- **Safety limits.** `MAX_WORKERS`, `MAX_REQUESTS_PER_SECOND`, `MAX_DURATION_SECONDS`, the private-address check after DNS resolution, and the two-key rule in `brench mcp`.

## Known limitations

1. **The in-run "Coordinated omission" estimate can be wrong for server-side stalls.** In an open run against `/stall?every=2&for=500` at 1,000 req/s, the report said "A closed-loop tool would report p99 = 507 ms (service time)" and "No hidden queueing". A real closed-loop run of the same target reported p99 = 22.5 ms. The stalled requests were already in flight, so their service time includes the stall; the in-run comparison only catches client-side lateness. The latency numbers are correct; the "would report" sentence was not a reliable estimate. **Reworded since:** the section no longer predicts a closed-loop tool's p99, and "No hidden queueing" requires no waiting, no drops and no stall; this run is now reported as a target stall. A separate closed-loop run is still the real evidence of a hidden tail.
2. **Sequential `brench gate` runs baseline and current at different times.** Use the interleaved mode (`--baseline-target`), which pairs rounds; the sequential mode now warns about drift and defaults to a 25% threshold. On a busy machine, drift between the two phases can produce a false result. Locally, a no-change run was flagged as a regression (p50 1.54x, p = 0.008; throughput 0.61x) and in the same session a 5 ms to 7 ms slowdown passed. Evidence: [docs/case-studies/is-it-faster/gate/sequential-run-1.txt](../case-studies/is-it-faster/gate/sequential-run-1.txt). That evidence is what the interleaved mode fixes: in the same setup it passed the no-change case and failed a 5 ms to 7 ms slowdown (p50 1.37x, p = 0.031).
3. **`brench vs` needs at least 4 rounds** to ever reach p < 0.05 (the default is 6). Small effects at p99 need many more rounds; in our runs a 10% difference was detected at p50 but not at p99 even with 12 rounds.
4. **Windows loopback is noisy.** On the development laptop, a 5 ms sleep route measured p50 of about 8 to 12 ms and p99 moved a lot from run to run. Treat the case-study numbers as examples of method, not of absolute speed.
5. **Distributed runs** (`run --agents`) do not write `--share-dir`; use `--json` and `brench report`. TCP agents are not encrypted (prefer `ssh://` agents). In one local two-agent TCP rehearsal (200 req/s, `/sleep?ms=5`) the phase breakdown (TTFB p99 40 ms) did not account for the service-time p99 of 318 ms. Investigated: the time was spent in the load generator (CPU starvation on a busy machine), not at the target; the report now says so when TTFB does not carry the tail.
6. **Windows timing.** Go's clock on Windows advances in steps of about 0.3 to 1 ms, so brench times latency with `QueryPerformanceCounter` there ([timing.md](../timing.md)); timer wake-ups still run 0.3 to 0.6 ms late, which shows as a little generator lateness in fixed-rate runs. The case-study numbers were measured before this change.
7. **Protocols:** HTTP/1.1, HTTP/2, WebSocket and unary gRPC. No streaming gRPC, no `.proto` parsing (reflection or `--protoset`), no HTTP/3.
8. **One unexplained run.** The first run after starting the test server, 1,000 req/s against `/stall`, measured 62.7 req/s with 10% errors and p50 of 3.9 s. It did not reproduce in two retries. If you see something like it, please send the `--json` report.

## Reporting

A bug report with the `--json` report attached, the exact command and the OS is the most useful kind. If you think a number is wrong, say which one and what you measured it against.
