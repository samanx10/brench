# S16 trace: --trace exemplars, Server-Timing, --arrival, MCP load testing

Branch `s16/trace`, cut from `sprint15` (9cc6310). Ports used: 20460-20462 (target, serve, static file server), 20475 (fake MCP, sub-agent). Every process was stopped by PID.

## What landed

1. **Contract (one commit up front, additive):** `TestConfig.trace`, `traceUrl`, `arrival`, `arrivalSeed`; `Step.once`; `FinalResult.exemplars[]` (Exemplar), `FinalResult.serverTiming` (ServerTimingReport/Metric). Documented in `docs/report-schema.md`.
2. **Once steps** (`once: true`): set-up that runs once per virtual user before the others (login, MCP initialize); excluded from weighted picks; re-run on the next iteration if it failed; sequence mode keeps the set-up's vars and cookie jar. Needed by item 4.
3. **`--arrival uniform|poisson|burst[:N]`** (`internal/loadtest/arrival.go`): slot k sits at a position in slot space (k, the burst group start, or the k-th arrival of a seeded unit-rate Poisson process) mapped through the inverse cumulative rate, so ramps, stages, `-n`, shares and dropped/backlog counting all work unchanged and latency still counts from each due time. Poisson positions are rebuilt from per-1024 block marks into a lock-free 64-block cache (no per-slot storage). Seed: `arrivalSeed`, else derived from `--seed`, else random; always recorded in `test.config.arrivalSeed`. Closed loop refuses `--arrival`.
4. **`--trace` / `--trace-url`** (`trace.go`): fresh random W3C `traceparent` (sampled) per HTTP request (direct h1 path: id written over the prepared wire bytes in place; net/http and templated paths: one string), gRPC unary/server/client streams as metadata (not bidi, not WebSocket). Recorder keeps 10 slowest + up to 10 failed per run (min-heap per shard, O(1) reject). Terminal "Traces" section with OSC 8 links (tui width/reflow now skip OSC escapes; `BRENCH_HYPERLINKS=0/1`), HTML report and web UI tables with links, `traces` finding.
5. **Server-Timing harvest** (`servertiming.go`): parsed only when the header is present (one map lookup otherwise), bounded 2 KiB / 16 entries per response, 16 names per run, desc values that are not short tokens (or contain `.:/@`) count as `other`. HDR per metric, total from `total` metric or the sum; share of summed server time, p99 share. Terminal "Server says" section + "The server says db is 83% of its time" line, `server-timing` finding, HTML and web UI panels, JSON.
6. **Distributed:** caps `trace1`, `arrival1`, `once1` (older agents refused for those configs). Partial carries exemplars and encoded Server-Timing histograms (exact merge). Poisson: agents sharing one schedule (stages, -n) get the same seed, rate-split agents get distinct ones. Controller holds agent exemplars to hex ids, known kinds/steps, clean text.
7. **MCP load testing** (sub-agent, merged from `s16/trace-mcp`, see `.agents/handoff/s16-trace-mcp.md`): `brench import mcp URL` writes a weighted scenario (once `initialize` + `notifications/initialized`, one `tools/call NAME` step per tool, checks for JSON-RPC errors and `isError`), JSON and SSE, stateful/stateless; `scripts/fakemcp`.
8. **MCP tool** `run_benchmark` takes `arrival`, `arrivalSeed`, `trace`, `traceUrl`. `scripts/target` gets `/app` (Server-Timing, logs slow traceparents).
9. **Docs:** new `docs/guide/tracing.md` (in sitegen and the guide index), cli.md flag rows, config.md (once steps, arrival example), concepts.md (arrivals), `brench help tracing` (aliases `trace`, `arrival`), run help "Tracing" block, completions (`--arrival` values), man pages and site regenerated.

## Commits

```
604c0d3 feat(models): trace exemplars, Server-Timing, arrival processes and once steps (additive)
8b332ba feat(engine): once steps set up each virtual user before its other steps
92e88b6 feat(engine): poisson and burst arrival processes for fixed-rate runs
d18573a feat(engine): trace context with exemplars, and the Server-Timing harvest
b24901c feat(dist): agents send trace context, run arrival processes and once steps (trace1, arrival1, once1)
8449835 feat(cli): --trace, --trace-url and --arrival; Server says and Traces sections
389a35a feat(report): Server-Timing and trace exemplars in the HTML report and web UI
59e5b02 feat(target): /app route answers with Server-Timing and logs slow traceparents
db82407 fix(dist): hold agent exemplars to well-formed ids and clean text; Server-Timing desc values must be tokens
17d88d6 docs: traces, Server-Timing and arrival patterns guide; ...
3d687ba / 6086f91 / 64036ec / dda3398  (s16/trace-mcp: import mcp, fakemcp, docs, its handoff)
6eb87ca Merge branch 's16/trace-mcp': brench import mcp
(+ report column units fix and this handoff)
```

## Behaviour changes

None to existing flags, fields or exit codes. New output appears only when used: header line `poisson arrivals (seed N)` / `arrivals in bursts of N`, "Server says" section and `server-timing` finding whenever a target sends Server-Timing (this is automatic: runs against such targets now show a new section), Traces section with `--trace`. `normalizeConfig` canonicalises `arrival` (`uniform` -> "", `burst` -> `burst:10`) and sets `trace` when `traceUrl` is set.

## Real output (binary built from this branch)

`brench run 'http://127.0.0.1:20460/app?db=5&slow=40' --allow-private --rate 200 -d 8s --warmup 2s --trace --trace-url 'https://jaeger.example.com/trace/{trace_id}'`:

```
  Server says                       from its Server-Timing header, p50 / p99
    server        7.10 ms / 207 ms             its own time per response (sum of its metrics)
    db            5.10 ms / 205 ms             ████████░░ 83% of server time
    app           2.00 ms / 2.00 ms            ██░░░░░░░░ 17% of server time
    cache                                       hit 75% · miss 25%
    1,600 of 1,600 responses carried the header
    The server says db is 83% of its time (p99 205 ms).

  Traces                                   trace ids of the slowest requests
       223 ms  41964c84c53f4af968e01b36465110df  200 · at 7.6s
       217 ms  0284168e0652a087283356f5e2a77a3a  200 · at 6.6s
       ...
    open: https://jaeger.example.com/trace/{trace_id}

  What this means                                  trust: medium (short run)
    ! The target stalled: service time p99 is 23x its p50 (210 ms vs 9.29 ms)
    · The server says db is 83% of its time (p99 205 ms)
    · Slowest request took 223 ms: trace 41964c84c53f4af968e01b36465110df
```

All 10 exemplar trace ids were among the requests the target logged as slow (`slow traceparent=...`).

Arrivals at 400 req/s for 5 s, `/sleep?ms=2`, `--seed 42`:

```
uniform   2000 sent, 0 dropped, p50 4.8 ms, p99 199 ms, per second [400,400,400,400,400]
poisson   2076 sent (seed 5721479790610877179), p50 5.8 ms, p99 234 ms, per second [400,392,428,425,431]
burst:20  2000 sent, p50 5.2 ms, p99 40.6 ms
```

Serve API with `{"trace":true,"traceUrl":...,"arrival":"poisson"}`: result has 10 exemplars, `serverTiming.responses` 400, `arrivalSeed` recorded by the engine. Browser pass (Playwright) of the HTML report at 1440 and the web UI at 1440 and 375: panels render, links point at the template, no horizontal overflow at 375 (scrollWidth 360). Screenshots were in the temp dir (not committed).

## Benchmarks

- `BenchmarkStaticRequestTrace` (net/http path): off 1001 ns 1 alloc, on 1494 ns 2 allocs (+1 string). `TestTraceparentNoAllocs` and `TestParseServerTimingNoAllocs`: 0 allocs.
- `BenchmarkTraceOverhead` (loopback engine, 8 workers, 2 s; very noisy shared box): off 11.4k req/s p50 272 µs, on 14.3k req/s p50 268 µs: no measurable cost.
- `BenchmarkScheduleAtPoisson` 240-430 ns per slot (block build amortised), uniform 50 ns.

## Tests

New: `once_test.go`, `arrival_test.go` (consistency of at/countBefore for every process with ramp and stages, exponential gaps mean/cv, per-second Poisson variance, seeding, burst positions, validation, engine run), `trace_test.go` (format, uniqueness, every send path incl. net/http, templated, cookies scenario; exemplars match server-slowed and 500 requests; partial round trip; merge), `servertiming_test.go` (parser table, truncation never cuts an entry, caps, desc privacy, engine run and exact merge, bad partial refused), `internal/cli/trace_flags_test.go` (flags, usage errors, report sections, OSC 8 and reflow), `internal/dist/trace_hold_test.go`. Full `go test ./... -count=1`: see the final message; `gofmt -l` clean, `go vet ./...` clean, `sitegen -check` and `mangen -check` ok.

## Left / for the integrator

- Likely conflicts: `internal/cli/app.go` (run help, help topics line), `help_topics.go`, `cmd_completion.go`, `cmd_import.go` (mcp hook), `report.go` (3 hook lines), `web/js/report.js` (import + 2 panel lines + 2 Setup items), `web/style.css` (appended), `internal/server/report.go` (template hook, CSS, view fields), `internal/insights` (new file registers rules via `init`, no edit to rules.go), `docs/guide/cli.md`, `README.md` index, regenerated `packaging/` and `site/docs/` (regenerate after merging).
- Web UI run form has no arrival/trace inputs yet; "Run again"/"Copy CLI" do not carry `--arrival`/`--trace` (webux area).
- The `Finding.ID` doc list in insights.go does not name `server-timing`/`traces` (left alone: insight workstream owns that file); reading-results.md does not list the two findings yet.
- MCP engine wishes (from the sub-agent): re-run once steps when a session expires (404), `json` checks over SSE bodies, a `notMatches` check.
- Live view does not show exemplars or Server-Timing (final report only).
