# s17 hunt-engine: bugs in the engine and the numbers brench reports

Branch `s17/hunt-engine`, cut from `sprint17` `124883c`. Windows 11, Go 1.27.5, a machine shared with other builders (load 85-90% at times). Own binary in the scratchpad (`s17-hunt-engine-bin`), own target (`scripts/target`) on 127.0.0.1:20720, agents on 20722-20723, fakellm on 20721; all stopped by PID.

## Fixed (one commit each, test first, test kept)

| Commit | Bug | Proof (before) | After |
|---|---|---|---|
| `32b0abe` fix(engine) | `-n` with burst arrivals sent fewer than N and reported none dropped: the window ended at slot N's instant, which the rest of slot N-1's burst shares. | `-n 7 --rate 50 --arrival burst:5`: 5 sent, 0 dropped, 0.1 s; `CountDuration(7)` 100 ms | 7 sent, 0.2 s (next group); target rate of a counted run is its slots over the window (35/s, not a false "fell behind 50/s"). Same for `--agents` (2 agents: 7 total). `TestMaxRequestsWithBurstArrivals` |
| `2b2c77c` fix(insights) | `littles-law` divided requests in flight by all `-c` workers while `--ramp` was still starting them. | `-c 10 --ramp 4s -d 4s` on `/sleep?ms=10`: "! Workers waited on the target only 55% of the time: brench set the pace", trust medium, brench CPU <1% | finding gone; detail says "N workers ran on average (--ramp)" when it does fire; skipped when live controls changed the workers. `TestLittlesLawClosed` |
| `31d0ee1` fix(engine) | `--abort-on-fail` logged "SLO failed, stopping the run" with `slog.Info`, not `Engine.SetLogger`'s logger (bench.Options.Logger users got it on stderr). | `TestAbortOnFailStopsTheRun` with a logger buffer: line missing | logged to the engine's logger |
| `8ef14dc` fix(insights) | `--rate` counts iterations in a sequence scenario, but findings read requests/s as the rate. | 3-step sequence `--rate 100`, max 4 in flight: 64 iterations/s (192 req/s), 144 slots dropped: no `rate-missed` (192 > 100) and "try --rate 130" | "! Reached 64.0 of the 100 iterations/s target (64%)", "try --rate 44". New exported `insights.RateThroughput(r)`. `TestRateSuggestionsCountIterations` |
| `9a1a0f8` fix(engine) | Live target rate (dashboard "target", `brench_target_rate`) ignored `--ramp` (it followed stages). | 1 s into `--ramp 4s --rate 100`: 100/s | 25/s. `TestLiveTargetFollowsRamp` |
| `91859d7` fix(engine) | A later sequence/once step whose request cannot be built ("invalid request", e.g. `{{raw .Vars.v}}` with a newline in a URL) was recorded against a zero due time. | p99 and max 9.2e12 ms (292 years) for the run and the step; the requests missing from every per-second window | latency 0 at build time, counted in its window. `TestInvalidLaterStepLatency` |
| `6a735b6` docs | reading-results.md: littles-law with `--ramp`, iteration rates; site regenerated. | | |

## Checked and found right (numbers)

- Invariants over 25 engine configs (closed, rate, `-n` both, warmup, ramp, poisson, burst, stages incl. a 0-rate stage, worker stages, `--max-rate`, slow target with drops, sequence/weighted/once scenarios): windows sum = total, window drops sum = dropped, latency count = total, status codes sum = total, sent + dropped = N for `-n` at a rate, throughput = total/duration.
- Warmup exclusion: server saw 800, brench reported 600 (`--rate 200 -d 3s --warmup 1s`), windows 200/200/200.
- Stages `2s:100,2s:100,1s:300,1s:0`: windows 25/75/100/100/200/150 exactly; same with 2 agents.
- Known distribution (3% at 40 ms, rest 2 ms, closed loop): p50 2.67, p99 41.0, max 48.6 ms.
- Timeouts (hang and stalled body, closed and `--rate 10`, h1 and net/http): 6/6 and 30/30 timeouts, p50 1001-1002 ms, 0 dropped.
- h1 vs net/http against raw servers (HTTP/1.0 close-delimited, close without header, chunked + trailer, 103+100 before 200, 304 with Content-Length, 204, every 3rd close, bytes past Content-Length, `Connection: close`, 64 KB header, duplicate Content-Length) x GET/POST/HEAD: no errors on either path.
- Histogram: quantiles vs exact sorted values over 3000 random sets (incl. 0, > 2.4 h): within the bucket; `ceil(q*n)` float-exact for the report quantiles up to n = 2e6.
- Stall honesty test (`/stall?every=2&for=500`, `--rate 1000 -d 6s`): p99 490 ms, windows show the stalls, 0 dropped.
- LLM against fakellm (ttft 100 ms, itl 10 ms, 20 tokens, 10% errors): TTFT p50 104/103 ms, ITL p50 10.0 ms, e2e 295 ms (100 + 19x10), 20 tokens/request, per-stream 99.8 tok/s, 8%/12% failed.
- Distributed (2 TCP agents): `-n` at a rate (incl. burst), closed `-n 101`, stages, poisson, ramp: totals and windows match single-engine runs (see below).
- Mann-Whitney / Wilcoxon against scipy on 600 random tied samples: equal U/W; p differs only by the two-sided convention with ties (brench: "at least as far from the mean"; scipy permutation: 2 x min tail). Not a bug.
- `-race` (Linux via WSL, zig cc) on loadtest, insights, dist, bench: no data race. One run failed `TestH1EngineHTTPSMatchesNetHTTP` (timing); it passed 5x alone under -race and in a full `-race` rerun of loadtest.

## Found, not fixed (other owners or by design)

1. CLI (hunt-cli/cli own it): the same iteration-vs-request mix-up in the terminal report. `internal/cli/report_verdict.go:76` and `internal/cli/report.go:710` suggest `--rate` from `r.Throughput`; `report_verdict.go:67` "fell behind the schedule" compares requests/s with the iteration target. Fix: use `insights.RateThroughput(r)` (added here). Repro: `seq.yaml` (3 GET steps to `/sleep?ms=20`, `mode: sequence`, `requestsPerSecond: 100`, `maxInFlight: 4`) and a closed-loop version of it.
2. CLI verdict for `-n 1`: "p99 is 1.20 ms at 569.1 req/s with 10 connections; ... --rate 390 shows it" from one request (throughput over 1.8 ms, 10 connections configured, one used). `brench run http://127.0.0.1:PORT/ -n 1`.
3. Live distributed dashboard (`internal/cli/live_dist.go:114,156`) uses the config rate as the target, so it does not follow a ramp either.
4. By design, worth a docs line: h1 (like net/http) silently resends a GET/HEAD whose reused connection was reset before any response byte. A server that resets 4% of requests on kept-alive connections showed 0.18% "connection reset" (1003 of 1048 resets retried, server saw 26,210 requests, brench 25,207).
5. By design, worth a docs line: `-n` with once steps counts set-ups toward N in a closed loop (40 = 3 logins + 37) but not at a rate (40 slots + 12 set-ups = 52 requests).
6. `ruleRateMissed`-style messages say "scheduled requests" for dropped slots; in a sequence scenario they are iterations (engine/CLI wording).
7. Distributed ramp without shares: each agent starts its own ramp at slot 0, so the merged schedule is off by one slot per agent at the start (`--rate 100 --ramp 2s -d 3s`: windows 26/74/100 vs 25/75/100 single). Targets are reported consistently.

## Checks (tip `91859d7`)

`gofmt -l .` empty; `go vet ./...` ok; `golangci-lint run` 0 issues; `sitegen -check` (179 up to date), `mangen -check`, `schemagen -check` ok; `go test ./... -count=1` 37 packages ok (run at `6a735b6`; loadtest rerun at `91859d7`).
