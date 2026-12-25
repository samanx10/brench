# s13-engine handoff

Branch `s13/engine` from sprint12 `8caf183`. Windows 11 (8 CPUs, Go 1.27.5, no cgo, so no `-race` here). Not pushed.

## Landed

| Commit | What |
|---|---|
| `a627500` | feat(engine): `-n` with `--stages`, `--max-rate` with worker stages |
| `1af20c0` | feat(engine): client CPU (`environment.clientCpuPct`, agents' own) and the client-bottleneck finding |
| `d59f2eb` | fix(insights): the measured-CPU finding wins over the timing-based `client-bottleneck` findings and takes their rank; `<1%` display; agent lines keep `... N requests  completed` and append `  cpu X%`. Also has the `brench run --help` text for `--max-rate`/`--stages` (`internal/cli/app.go`) |
| `235bfb3` | docs: cli.md (`-n`, `--max-rate`, `--stages` rows), distributed.md (stages + `-n`/cap, `stagecap1`, agent CPU), reading-results.md (client-bottleneck row), report-schema.md (`clientCpuPct` on Environment and AgentEnv); site and man pages regenerated |

### 1. `-n` with `--stages`, `--max-rate` with worker stages
- Rate stages with `-n`: the schedule ends after N slots (the engine already supported this through `sched.limit`; the CLI refused it). The duration stays the sum of the stages. If N equals every slot, the run is the whole stages (`CountDuration` edge). If N is larger, it is refused with the total (`loadtest.StagedSlots`): `-n 61: the stages schedule only 60 requests in all`. The note reads `-n 30 with --stages: the schedule ends after 30 requests, 1.25s into the stages' 2s`.
- Worker stages with `-n`: the run ends at N or when the stages end, whichever comes first.
- Worker stages with `--max-rate`, or `requestsPerSecond` next to worker stages in a config: one shared limiter caps the running workers (`stagedLoop` already took a limiter; `validateStages` refused it). `--max-rate` with rate stages is refused: "rate stages already set the rate". `workerStaged()` no longer looks at requestsPerSecond.
- Distributed:
  - `SplitConfig` splits the cap on worker stages like a rate. Rate stages still send the whole schedule.
  - New capability `stagecap1`: an agent without it is refused for a capped worker-staged run (older agents would fail validation). `proto1`, `stages1`, `conn1`, `seedcount1` and `data1` are unchanged.
  - Agent lines: `capped at 50 of 100 req/s`, `; the schedule ends after 300 requests in all`, `; ends after 16 of the run's 31 requests`.
- Rules for the impossible combinations:
  - `--max-rate` with rate stages is refused.
  - A count larger than the stages' total is refused.
  - `-d` that differs from the stages' sum is refused (already true before).
  - `--rate`, `--ramp` and `--warmup` are still refused with stages.

### 2. Client CPU
- How it is measured:
  - `internal/loadtest/cpu*.go` reads the process's CPU time: Windows `syscall.GetProcessTimes`, unix (linux, darwin, *bsd) `syscall.Getrusage`, other platforms not measured. No cgo.
  - The collector samples when the measured window starts and when it ends. `finish` samples if the run ended early (`-n`, data ran out, Stop). The result is written under `e.mu`, so live readers do not race.
  - pct = CPU delta / (wall time x min(GOMAXPROCS, NumCPU)) x 100, capped at 100, 1 decimal. It is omitted when the window is under 0.5 s or the value rounds to 0.
  - **Deviation from the brief:** the denominator is GOMAXPROCS, not NumCPU. Go sets GOMAXPROCS from a container's CPU limit, so a capped container that is saturated reads as saturated.
- Contract (orchestrator-owned, additive, omitempty): `Environment.ClientCPUPct`, `AgentEnv.ClientCPUPct` (`models.go`); report-schema.md is updated. Agents send it inside their existing `Partial.Environment`, so nothing changes in the protocol; older agents leave it out. `dist.AgentReport.CPUPct` carries it. The merged top-level env has no CPU, because the controller sends no load.
- Insights:
  - `ruleClientCPU` reads Extra, else the environment, else the busiest agent ("agent 2 was busy: 96% CPU").
  - The threshold is `> 85` (`ClientCPUWarnPct`; it was 90 and nothing ever fed it).
  - Next suggests `-c N/2` for a closed loop or "a lower --rate" for a fixed rate, then compare; close busy programs; `--agents`.
  - New `Finding.direct`, with `preferDirect` in `AnalyzeWith`: a direct (measured) finding replaces same-ID findings that were inferred from timing and takes their highest score.
- Shown in:
  - the terminal footer: `brench CPU 28%`;
  - the lines after `--agents` runs: `cpu <1%`;
  - the HTML report environment table: `internal/server/report.go` (ui-owned, one small block);
  - JSON, automatically.

### 3. `-n` with `--rate` not a multiple of the rate
Already fixed in Sprint 11 (`schedule.limit`); `TestRequestsFlag` covers `-n 25 --rate 20` = 1.25 s. Nothing to do.

### 4. h1 wantConn hand-off: not implemented (not provable as an improvement)
- In net/http, a request waiting on its own dial takes a connection another request just freed, and its dial goes to the idle pool. With 50 workers, net/http reports 19-45 new connections and h1 reports 50.
- Copying that in h1Pool would hand a sender a connection while its own dial is still running. That dial's httptrace callbacks (DNS, connect, TLS) would then fire on the sender's one reused tracer during a later request, and that request's phases would be wrong. A correct version needs a per-dial trace recorder with explicit timestamps (a tracer API change on the hot path) and a goroutine per missed dial.
- What it would buy is a smaller "new connections" count. It does not change latency or throughput; the server accepts about the same TCP connections. h1's one connection per worker also matches what `-c N` promises.
- I found no test that could show a measured number improving, so per the brief I left it as written up here and in `s10-audit.md` (c). If it is ever wanted: build the per-dial recorder first, then the hand-off, and gate it on `TestH1EngineHTTPSMatchesNetHTTP`-style connection counts plus `BenchmarkSendLateness`.

## Tests (all on Windows)

- Package runs after all the code, fresh: loadtest, dist, insights, server, render and mcp passed. cli had one failure, `TestDistGRPCWithProtoSendsDescriptorsInline`: the new cpu column broke `" calls  completed"`. I moved the column to the end of the line (`d59f2eb`), and the test and the new cli tests passed again.
- New tests:
  - `internal/cli/stages_count_test.go`: `TestRequestsWithStages`, `TestMaxRateWithWorkerStages`
  - `internal/loadtest/s13_engine_test.go`: `TestProcessCPUAdvances`, `TestCPUPercent`, `TestEngineRecordsClientCPU`, `TestMaxRequestsWithRateStages`, `TestWorkerStagesWithRateCap`
  - `internal/dist/s13_stages_dist_test.go`: `TestDistRequestsWithRateStages`, `TestDistWorkerStagesRateCap` (including a Sprint 12 agent without `stagecap1`), `TestDistRequestsWithWorkerStages`, `TestDistAgentsReportCPU`
  - Extended: `TestClientCPU` (env, agents, CPU beats the late-start finding, one finding)
  - Updated: `TestValidateWorkerStages`
- `-race` was not run here (no cgo); the integrator should run it on Linux or Mac for loadtest and dist.
- Earlier: `GOOS=linux`/`darwin` vet, and freebsd and js/wasm builds of internal/loadtest, were clean.
- Full `go test ./... -count=1` on `235bfb3` (Windows): **29 packages ok, 0 failures**; `gofmt -l` clean, `go vet ./...` clean.

## Real binaries (127.0.0.1:19600-19603, scripts/target and two `--insecure` TCP agents, all stopped by PID)

- `--stages 1s:40,1s:40 -n 30`: 30 sent in 1.25 s, windows 20/10.
- `--stages 2s:8w,2s:8w --max-rate 100 --csv -`: 100/100/100/100 per second, workers 2.5/6.5/8/8.
- `--stages 1s:4w,2s:4w -n 500`: 500 requests, completed in 0.172 s, with the "whichever comes first" note.
- Refusals: `--stages 1s:10 --max-rate 5` and `-n 61` both exit 2 with the messages above.
- Two agents:
  - `--stages 2s:8w,2s:8w --max-rate 100`: 388 requests in 4 s, windows 88/100/100/100 (agent 2's first worker starts at 0.25 s), lines `capped at 50 of 100 req/s ... cpu <1%`, `agents[].clientCpuPct` 0.3/0.4.
  - `--stages 2s:500,1s:0 -n 300`: 300 sent, windows 125/175, 150 each.
- `-c 256 -d 5s` on loopback: brench CPU 28% (the target shares the machine), no finding. With `GOMAXPROCS=1`, `-c 64 -d 4s`: "! brench itself was busy: 96% CPU", "Next: Rerun with fewer workers (-c 32) and compare ...", footer `GOMAXPROCS 1 · brench CPU 96%`.

## Benchmarks (A/B interleaved, same loaded machine; base = `8caf183` in a temporary worktree, since removed)

| | base r1/r2/r3 | s13 r1/r2/r3 |
|---|---|---|
| RecorderRecord ns/op | 137.7 / 127.9 / 121.4 | 136.1 / 134.8 / 120.7 (0 allocs both) |
| ScheduleAt ns/op | 19.84 / 18.28 / 16.51 | 18.91 / 18.95 / 17.58 |
| EngineLoopback req/s | 25.4k / 39.4k / 57.3k | 28.6k / 25.0k / 25.4k |
| EngineLoopback allocs per request | 35.1 / 35.1 / 35.1 | 35.1 / 35.1 / 35.1 |

- The machine was shared with other agents, so EngineLoopback swings 2x within the base itself. Allocations per request are identical, and the change adds no per-request code: two system calls per run, in the collector.
- The pause-time "before" numbers (89/62/82k req/s, RecorderRecord 90 ns) were taken on a quieter machine. Do not compare them with the table above.

## Left / for the integrator

- Run `-race` on loadtest, dist and cli (Linux or Mac).
- Contract: `clientCpuPct` was added to models and report-schema.md under the explicit brief; please confirm.
- Files outside the engine area: `internal/models/models.go`, `internal/server/report.go` (one environment row), `internal/cli/*` (runflags, report footer, agent line, help), `docs/report-schema.md`.
- `brench serve` runs that share the process add to each other's CPU. This is documented, not fixed (per-run CPU is not possible with process times).
- The web UI does not show `clientCpuPct` (ui-owned); the findings it renders come from insights, so the warning appears there.
- Disk: about 2.0 GB free on C: at the end.
