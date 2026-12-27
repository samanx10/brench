# Sprint 16 handoff: insight (branch `s16/insight`, from `sprint15` 9cc6310)

Windows 11, Go 1.27.5. Ports used: 20440 (scripts/target), 20441 (scripts/fakellm), 20442 (serve); every process stopped by PID.

## What landed

| Commit | What |
|---|---|
| 59bbe3a | **Engine, tail attribution.** `internal/loadtest/tailcause.go`: every request that got a connection (HTTP only) adds its corrected latency, queue wait (intended -> actual send) and DNS/connect/TLS/TTFB/transfer to a latency bucket (8 per power of two, at most 12.5% wide; 488 buckets, lazily allocated per shard, under the shard lock the recorder already holds). `phaseAcc.stats()` fills `phases.tail`: the slowest ~1% (whole buckets from the top) vs typical requests (buckets holding p40-p60), means per part adding up to the latency, `otherMs` the rest. Needs 1,000 requests; nil when the groups share a bucket. Distributed: `Partial.Tail` (sparse `TailWire`, optional), merged exactly; absent if any agent sent none. **Models (additive):** `PhaseStats.Tail *TailCause`, `TailCause`, `PhaseShare`; schema doc updated. |
| 10f70ff | `scripts/target` `/cap?ms=N&slots=K`: a server with K workers that queues past them (sustains ~K*1000/N req/s). |
| 7545a78 | **Insights.** `internal/stats/usl.go` (`FitUSL`: closed-form λ for each σ, κ; grid + pattern search; levels averaged; refuses < 6 levels, < 2x span, bad input). `internal/insights/capacity.go`: rules `tail-cause` (info), `littles-law` (closed loop: throughput x mean latency < 75% of workers -> warning, trust medium; fixed rate: in flight >= 80% of the cap with no drops -> info), `capacity` (USL over per-second points of `--stages`/`--ramp` runs; shown only at R² >= 0.95 and when it predicts a peak within 4x the tested range or contention σ >= 0.01). Exported `TailCause`, `TailBreakdown`, `TailLine`, `CapacityFinding`. Terminal "Where the time went" gets a **Slowest 1%** line; the HTML report and web UI (`web/js/report.js` `tailMarkup`, `web/style.css` `.tail-cmp`/`.tailrow`) draw typical vs slowest-1% bars on one scale. Findings reach MCP `explain_result`, `/api/insights`, Markdown automatically. Docs: reading-results.md rows + section text. |
| d4c0d17 | **`brench find`** (`internal/find`, `internal/cli/cmd_find.go`): fixed-rate steps double from `--start` (50) until the SLO breaks, halve down when the first step fails, then binary search to `--precision` (5%); step passes = every SLO check + 95% of its rate reached. Stops on >= 50% errors, on a failing step whose findings say `client-bottleneck` (status `client-limited`), on `--max-steps` (20). Failing step reason = the missed check ("p99 was 410 ms (want < 200 ms)") + top warning finding, else tail-cause, else first byte / send queue. USL fit over steps (N = reached x mean service time). Text (steps live on stderr; not repeated when both streams are one screen), `-o json|md|text`, `--json`, `--md`, `-q`. Exit 0 a rate passed / 1 none / 2 usage / 3 a step could not run / 130. Default `--max` = rate limit, `--warmup` 2s, `--max-in-flight` 1000 unless `-c` given. Help, completions (refused flags dropped), man page `brench-find.1`, guide `docs/guide/find.md` (+ sitegen page, README index), cli.md section. Also tightens `CapacityMinR2` to 0.95 (a 0.92 fit over-predicted the real limit by 15%). |
| 82790ca | `brench-find.1` in `.goreleaser.yaml` cask manpages (mangen test); steadier find CLI test server. |
| a371ed6 | **LLM goodput.** `brench llm --slo 'ttft<500ms,itl<50ms' [--slo-attainment 99%]` (`internal/llm/goodput.go`): per request, ttft / itl (the request's mean gap; one-chunk answers meet any itl check) / e2e, `<`/`<=`. Per level `good`, `goodPct`, `goodPerSec`, `goodTokensPerSec`, `meetsSlo`; run `goodput` summary (highest concurrency meeting it, peak good/s); verdict sentence. Text table, Markdown table, 5 extra CSV columns (only with an SLO), HTML Good column, MCP `benchmark_llm` `slo`/`sloAttainment`, API via `LLMConfig.slo`. **Models (additive):** `LLMConfig.SLO/SLOAttainment`, `LLMLevel.Good/GoodPct/GoodPerSec/GoodTokensPerSec/MeetsSLO`, `LLMRun.Goodput`, `LLMGoodput`. |
| d3c73bf | A fitted USL peak that the run measured past with flat throughput is worded as a ceiling ("throughput stops growing near N in flight"), not a fall-off; tail-cause adds "brench used X% CPU, part may be brench reading late" from 70% CPU when the top part is server wait or the body. |

## Behaviour changes (all additive)

- New findings may appear in every surface: `tail-cause`, `littles-law`, `capacity`. `littles-law` (closed-loop warning) lowers trust to medium. Terminal shows the top 3, so `tail-cause` (info) is often below the fold; the Slowest 1% line always shows when there is a reading.
- `brench llm` help no longer says `--slo` does not apply.
- New command `find` (commandNames, help, completion, man).

## Real-binary output (trimmed)

`brench find "http://127.0.0.1:20440/cap?ms=20&slots=4" --allow-private --slo 'p99<100ms,error-rate<1%' --start 25 --step-duration 5s --warmup 2s` (exit 0; true limit ~190 req/s):

```text
  step     rate   reached       p50       p99  errors in flight    cpu  result
     1       25      25.0   22.7 ms   64.1 ms      0%       0.6     0%  pass
     2       50      50.0   28.2 ms   72.1 ms      0%       1.4     0%  pass
     3      100       100   24.8 ms   48.5 ms      0%       2.4     0%  pass
     4      200       200    623 ms    798 ms      0%     119.9     1%  FAIL p99 was 798 ms (want < 100 ms)
     5      150       150   23.1 ms   64.0 ms      0%       3.6     1%  pass
     6      175       175   21.8 ms   32.3 ms      0%       3.8     1%  pass
     7      187       187    232 ms    263 ms      0%      43.0     0%  FAIL p99 was 263 ms (want < 100 ms)
     8      181       181   22.4 ms   51.4 ms      0%       4.5     1%  pass

Verdict: Sustains 181 req/s at p99 51.4 ms; at 187 req/s p99 was 263 ms (want
  < 100 ms); the target answered slowly: first byte p99 261 ms.
```

An earlier run of the same search (before the R² change) printed "Capacity model: throughput peaks near 22 in flight at about 229 req/s ... (R² 0.92)": the reason the bar is now 0.95.

`brench run ".../stall?every=2&for=60" --rate 500 -d 8s --warmup 3s`: `phases.tail` = slowest 41 requests 71.4 ms (ttfb 55.5, queue 15.8) vs typical 894 at 6.07 ms. Without `--warmup` on this Windows box the tail-cause said "new connections, 95% of the slowest 1%'s extra 188 ms" (loopback connect p50 137 ms here, a machine quirk the attribution correctly surfaced).

Worker stages 1->32 against `/cap?ms=5&slots=8`:

```text
    Slowest 1%  40.3 ms vs 11.2 ms typical: server wait +28.7 ms
    · Capacity model: throughput stops growing near 23 in flight, at about
      1,316 req/s
```

`brench llm --base-url http://127.0.0.1:20441/v1 -c 1,2,4,8 -n 24 --slo 'ttft<300ms,itl<30ms'` (fakellm `--ttft 100ms --itl 10ms --tokens 32 --slots 4`):

```text
Goodput  SLO ttft<300ms,itl<30ms, met by a level when 99% of its requests are good
 conc     good  good %    good/s  good tok/s  meets SLO
    1       24    100%      2.37        75.8  yes
    2       24    100%      4.86       155.6  yes
    4       24    100%      9.62       307.7  yes
    8        4  16.67%      1.61        51.5  no
... Goodput (ttft<300ms,itl<30ms for 99% of requests): the highest concurrency meeting it is 4 (9.62 good req/s). At 8 only 16.67% were good.
```

Web UI (serve on 20442, fixed-rate run of `/stall`): the run report's "Where the time went" shows the two bars and "Slowest 28 requests (41.94 ms and up) against typical ones (p40-p60): server wait +47.76 ms, queued before sending +2.994 ms." Checked at 1440 and 375 px (no horizontal overflow: scrollWidth 360 = clientWidth), console 0 errors/warnings. Screenshots: scratchpad `s16i\tail-1440.png`, `s16i\tail-375.png`. The stored-run HTML report has the same bars; MCP `explain_result` on that result lists the tail-cause finding.

## Tests and checks

- New tests: `loadtest/tailcause_test.go` (bucket bounds, attribution, thresholds, exact wire merge, `BenchmarkTailRecord` 42 ns/op, 0 allocs; `BenchmarkRecorderRecord` ~270-310 ns/op with it, a busy shared machine, no clean before number), `stats/usl_test.go`, `insights/capacity_test.go` (incl. measured knee data), `find/find_test.go` (search paths, stop rules, outputs), `cli/cmd_find_test.go` (usage errors, an end-to-end search against an httptest server, skipped with -short), `cli/report_tail_test.go`, `server/report_tail_test.go`, `llm/goodput_test.go`, `render/llm_goodput_csv_test.go`, `server/llm_goodput_report_test.go`.
- `gofmt -l .` clean, `go vet ./...` clean, `sitegen -check` 55 pages ok, `mangen -check` clean. Full `go test ./... -count=1` on d3c73bf: 31 packages ok, 1 FAIL (`internal/cli` `TestFindAgainstServer`: under full-suite load brench's own send jitter pushed a 40 req/s step to p99 31.5 ms against its 30 ms SLO). The test now uses a 150 ms SLO against a 300 ms slow path; `go test ./internal/cli -run TestFindAgainstServer -count=3` ok, then `go test ./internal/cli -count=1` ok (165 s). golangci-lint and `-race` were not run (machine shared with ~10 builders; vet only).

## Left / for the integrator

- **Conflicts likely:** `internal/cli/app.go` (command switch, commandNames, mainHelp), `internal/cli/cmd_completion.go`, `docs/guide/cli.md`, `scripts/sitegen/main.go` page list, `scripts/mangen/main.go`, `.goreleaser.yaml`, generated `packaging/` and `site/docs/` (regenerate after merging), `web/js/report.js` + `web/style.css` (webux), `internal/loadtest/recorder.go` + `export.go` (trace builder adds per-sample fields; my change is one call in `record` and one `Partial` field).
- `littles-law` closed-loop warning did not fire in any real run I could make (the gap it detects is client time *between* requests; a starved brench delays reads inside the request instead, so Little's law still holds). Unit-tested only.
- `find` does not run with `--agents` and does not write probes to `--history` (refused); no web UI or MCP tool for find yet.
- USL fits on open-loop steps use Little's-law in-flight, which explodes past saturation; the 0.95 R² bar and the ceiling wording keep it honest, but the model stays a model.
- Tail groups are bucket-based: the "slowest 1%" can hold a little more than 1% (the count is shown).
