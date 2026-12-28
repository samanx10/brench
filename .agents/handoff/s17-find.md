# Sprint 17 — find (branch `s17/find`, from `sprint17` 124883c)

Windows 11, Go 1.27.5, machine shared with other builders (timing noise). Ports 20640-20659 (target 20640, agents 20641-20642, serve 20643); all stopped by PID.

## Commits

| Commit | What |
|---|---|
| 6b82b5c | feat(find): `--agents` (+ `--agent-token/-fingerprint/-insecure/-cmd`). Each step re-dials the agents and shares the rate; `Options.MinRate` = number of agents (search stops there, `--start` below it is a usage error); step CPU = busiest agent; a partial step (agent lost) stops the search, exit 3; `Result.agents`, "· from N agents", caveat "N agents ... with the same --agents". Refactor: `find.StepConfig`, `find.EngineProbe`, `find.Defaults` (internal/find/engine.go); `distConnect`/`distConfig` pulled out of `runDist` (cmd_agent.go, no behaviour change). |
| 99a8050 | feat(mcp): `run_benchmark` takes `slo`, `abortOnFail`, `abortAfterSeconds` (CLI rules: canonical slo, abortAfter implies abortOnFail, 0 -> 1 s, abortOnFail without slo refused). Summary gains `slo {spec, pass, checks[]}` and `aborted`; text header says "stopped early by abortOnFail" instead of the engine's "cancelled". |
| a62b3c8 | feat(mcp): `find_rate` tool (same JSON as `brench find -o json`, one progress notification per step, URL query/login kept out). MCP now has 8 tools (README, examples/README, docs, `brench mcp` help, `TestMCPBinaryOverPipes` updated). |
| 18fe1f6 | fix(find): a brench-limited step is repeated once (`repeated: true`, judges nothing, left out of capacity) instead of ending the search. Found in the web pass: step 1 at 100 req/s read client-bottleneck (service p99 198 ms, TTFB p99 60 ms, brench CPU 1%) and the whole search ended "No verdict"; six reruns of the same rate measured p99 12-34 ms. |
| 13950de | feat(web): `POST/GET /api/find`, `GET /api/find/{id}` (steps so far while running, `rate` in progress), `POST /api/find/{id}/stop`; `find-runs.json` next to the store (last 100). Shares the one-run slot (`Server.findRunning`; `busyLocked` and compare start refuse with `activeFindId`). `sanitizeConfig` factored out of `handleCreateTest` (no behaviour change). `find` in `/api/capabilities` features. Web: `web/js/find.js`, Find tab (5th, so keys 1-4 unchanged; `G F`), form + CLI line, follow view, verdict/readouts, SVG p99-by-rate chart (log y, SLO line), steps table, caveats, Search again, Copy CLI. Docs web-ui.md (view + API table). |
| 985df11 | test(insights): littles-law fires on a real closed-loop run (board item). |
| 84f2b45 | fix(insights): capacity model on a closed-loop `-c N --ramp` run. Intervals carry `workers` only for worker stages, so every point had N = 0 and the USL fit never ran on a ramp, though the rule and docs say a ramp is read. Now uses `inFlight` there. |
| b9cc135 | fix(mcp): one load tool at a time. Tool calls run concurrently, so two parallel `run_benchmark` (or `find_rate` beside it) loaded the machine together and each measured the other. Load tools (`run_benchmark`, `find_rate`, `compare_targets`, `benchmark_llm`) share one slot; the second gets a tool error naming the running tool. Proven by `TestOneLoadAtATime` failing before (both ran, 109 s). |

## Board items
- find `--agents`, web UI view + API, MCP tool: done (above).
- littles-law closed-loop warning in a real run: **it fires; the rule is right.** `brench run http://127.0.0.1:20640/big?kb=256 -c 8 -d 5s --check 'matches=(x+y|z+w|.)+$'`: 115.8 req/s x 9.973 ms = 1.155 in flight of 8 workers = 14.4%; report: `! Workers waited on the target only 15% of the time: brench set the pace` (trust medium). Checks run after the response is timed, so a heavy check is time inside brench. Open-loop branch also fires for real: `--rate 170 --max-in-flight 10` on `/sleep?ms=50`: 170 x 50.95 ms = 8.66 -> `· Close to the in-flight cap: about 9 of 10 requests in flight`, `--max-in-flight 18`. Regression test `internal/insights/littles_real_test.go` (7% busy on this box).
- MCP `run_benchmark` slo/abort: done.

## Real output samples
- `brench find .../cap?ms=10&slots=4 --slo 'p99<100ms' --start 50 --step-duration 3s --warmup 1s --agents 127.0.0.1:20641,127.0.0.1:20642 --agent-token tok1 --agent-insecure`: 8 steps, `SLO p99<100ms · 3 s per step after 1 s warmup` (header now also says `· from 2 agents`), `Verdict: Sustains 375 req/s at p99 56.4 ms; at 387 req/s p99 was 440 ms (want < 100 ms)`, exit 0 (scripts/target capacity is 400 req/s).
- Dead agent: `warning: agent 1 (127.0.0.1:20649) did not connect: dial tcp ... refused.` / `The search stopped: distributed step at 10 req/s failed: no agent could be reached.` exit 3.
- MCP stdio, real binary: `run_benchmark` `/sleep?ms=30` 100 req/s 30 s, `slo p99<20ms`, `abortAfterSeconds 2` -> `(constant-rate, 11s measured): stopped early by abortOnFail` / `Stopped early at 0:11 by --abort-on-fail: p99<20ms missed (49.28ms after 1,098 requests)` / `slo missed: p99<20ms` / `miss: p99 49.28ms (want < 20ms)` (11 s: a p99 needs 1,000 requests in scope, as documented).
- MCP `find_rate` cap target, step 2 s: 7 steps, 7 progress notifications, `status found, sustainsRps 375`.
- Web: search from the form, followed live, finished `Sustains 287 req/s at p99 11.9 ms; at 300 req/s p99 was 119 ms` (shared machine; CLI found 375 earlier).
- Screenshots: `C:\Users\Admin\dev\brench-research\s17-shots\find\` (form-1440, running-1440, detail-1440, detail-375, list-375). 375 px: no element past the viewport (chart scrolls inside its panel, min 520 px), 0 console errors from the page.

## Tests / checks
gofmt clean, `go vet ./...` clean, `golangci-lint run` 0 issues, sitegen/mangen/schemagen `-check` clean. `go test ./... -count=1`: 37 packages ok (run at 84f2b45); after b9cc135 reran `internal/mcp`, `internal/insights`, `internal/find`, `internal/cli -run MCP`: ok. New tests: find `TestSearchWithAgents`, `TestStepCPUFromAgents`, `TestRepeatedStep`, "client limited once" case; cli `TestFindWithAgents` (two in-process TLS agents), `TestFindWithDeadAgent`, usage cases; mcp `TestRunBenchmarkSLO`, `TestFindRateArgs`, `TestFindRateAgainstServer`, `TestOneLoadAtATime`; server `TestFindAPIRefuses`, `TestFindAPILifecycle`, `TestFindAPIStop`, `TestWebFind` (node); insights `TestLittlesLawFiresOnARealClosedRun`, `TestCapacityClosedRamp`.

## Behaviour changes
- `brench find`: a client-limited step is run again once before `client-limited` stops the search (JSON step `repeated`).
- MCP: a load tool during another load returns a tool error (was: both ran).
- Web: new 5th tab; `POST /api/tests` and `/api/compare` answer 409 `a find search is running` while a search runs.

## Found, not fixed (for the integrator / next sprint)
- `slo.Check.String()` renders `rps>10` as `rps>10rps` (canonical spec and error messages: `--slo rps>10rps: find sets the rate...`). It round-trips, but reads oddly. internal/slo, not mine.
- find's capacity model on an open-loop sweep can predict a peak from one noisy step: MCP find over a trivial target, every step passed up to 10,000, step 9 had a queue hiccup (in flight 83.7) and the model said "throughput peaks near 35 in flight at about 14,076 req/s ... Past the peak, more concurrent load makes the whole system slower". N there is a consequence of the forced rate, not a load level; worth requiring the peak to sit inside the measured throughput, or not calling it a fall-off for open sweeps.
- `stall` finding names server-side overload queueing "The target stalled" (`/app` every 50th request +200 ms; `/cap` step past its limit): wording question, not a wrong number.
- Engine `AbortReason` says "by --abort-on-fail" in MCP results too.
- The shared machine made low rates look slower at times (p99 20-35 ms at 50 req/s vs 12 ms at 300): timer/scheduling noise from other builders; not reproduced alone.
- Banger roles (design-critic, qa-auditor) were not run in separate sessions; one self-check browser pass at 1440/375 only.

## Integrator notes
Likely conflicts: `internal/cli/cmd_agent.go` (runDist refactor), `internal/server/handlers.go` (`sanitizeConfig`, `busyLocked`), `server.go`, `api_compare.go`, `web/index.html`, `web/js/main.js`, `web/js/keys.js` (`G_TARGETS`), `web/views.css` (appended block), `docs/guide/web-ui.md`, `docs/guide/cli.md`, `docs/guide/mcp.md`, `docs/agents.md`, README MCP line. Regenerate `site/`, `packaging/` (mangen) rather than hand-merge. MCP tool order (`order` in internal/mcp/server.go) now has `find_rate` after `compare_targets`.
