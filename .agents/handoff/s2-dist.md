# Handoff: dist (branch `s2/dist`)

Date: 2026-12-23. Windows, Go 1.27.3. Local commits only, nothing pushed.

## Commits

| Hash | Commit |
|---|---|
| 9a1787b | feat(dist): exact histogram encoding and partial-result merge in loadtest |
| b10d71c | feat(dist): agent protocol, controller with rate split, clock-skew probe and partial results |
| b382b1a | fix(dist): default the executor like the engine when merging, add stdio subprocess test |
| 5152ce0 | feat(dist): brench agent command and run --agents controller |
| 8fcb3ff | fix(dist): agent reads MAX_REQUESTS_PER_SECOND like serve |
| 1462de0 | docs(dist): distributed runs guide |
| (this) | docs(agents): dist handoff and board ticks |

## What exists

- `internal/dist/protocol.go`: line-delimited JSON, `v: 1` on every message, 64 MB line cap. Messages hello/auth/ready/ping/pong/run/progress/result/stop/error.
- `internal/dist/agent.go`: `Serve(ctx, io.ReadWriter, AgentOptions)` (one session), `ListenAndServe` (TCP, token required, `subtle.ConstantTimeCompare`, refuses non-loopback without `Public`), `CheckListenAddr`. Agent validates its share with **its own** limits (`loadtest.ValidateConfig`), refuses a start time > 2 min ahead, streams progress every 1 s, honours `stop` before and during the run, stops the engine if the controller hangs up.
- `internal/dist/controller.go`: `Run(ctx, id, cfg, []Endpoint, Options) (*Result, error)`. Parallel handshake (15 s), 5 NTP-style probes per agent (min-RTT sample), warnings for |offset| > 50 ms and RTT/2 > 50 ms, start = now + max(1 s, 4×max RTT) translated into each agent's clock, `SplitConfig` (rate/workers/maxInFlight, remainder to first agents, errors if fewer than agents), deadline = delay + warmup + duration + timeout + 30 s. Failed agents become `res.Partial` and `test.error = "partial result: K of N agents reported (agent 2: …); totals, throughput and percentiles cover only the agents that reported"`. Endpoint names (may be host names) never go into the report, only "agent N".
- `internal/dist/transport.go`: `DialTCP`, `SpawnCommand` (stdio child; Close closes stdin, waits 5 s, then kills), `ParseAgents` (`ssh://[user@]host[:port]`, `host:port`), `Connect` (ssh: `ssh -o BatchMode=yes -T [-p P] -- target "brench agent --stdio"`), `UnreachableEndpoint` (so a dial failure counts as a failed agent).
- `internal/cli/cmd_agent.go`: `brench agent --stdio | --listen ADDR --token T [--listen-public] [--allow-private]` (token also `BRENCH_AGENT_TOKEN`; env limits MAX_WORKERS, MAX_REQUESTS_PER_SECOND, MAX_DURATION_SECONDS, ALLOW_PRIVATE), and `runOrDist`, which strips `--agents/--agent-token/--agent-cmd` from run args and calls the normal `run` when `--agents` is absent. Distributed runs reuse `parseRunArgs`, `testConfig`, `ValidateConfig`, `WriteJSON/JUnit/Markdown`, `RenderReport`, `redactResult`. Exit 3 on partial result or no agent, 130 on Ctrl-C.
- `docs/distributed.md`: setup (ssh preferred), TCP + token + tunnel, split, skew, exact-merge rules, failure labelling, safety, protocol table, local test recipe.

### New exported API in internal/loadtest (`export.go`, new file only)

- `type EncodedHistogram`, `(*Histogram).Encode()`, `DecodeHistogram(EncodedHistogram) (*Histogram, error)` (validates indexes, negative counts, count mismatch).
- `type Partial`, `type PartialStep`, `(*Engine).Partial() *Partial` (after Wait).
- `MergePartials(models.Test, []*Partial) (models.FinalResult, error)`: exact merge of counts, latency/service/phase/step histograms, omission (reuses `buildOmission`), assertions (`EvaluateAssertions`). Defaults an empty executor like the engine.
- Not exact, documented: per-second interval percentiles are the worst agent's value (upper bound; agents do not ship per-window histograms); samples are a proportional stride subsample per agent.

## Evidence

- `go test ./internal/dist -count=1` → ok (52 s incl. building the binary). Tests: `TestTwoPipeAgentsMergeToTheSum` (2 agents over net.Pipe, merged total == latency count == 200s == sum of agents, workers 4 → 2+2), `TestConstantRateSplitsTheRate` (200/s → 100+100, ~400 requests, corrected omission), `TestFailedAgentGivesLabelledPartialResult` (wrong token + agent refusing private target → "partial result: 1 of 3 agents", no endpoint names in the report), `TestUnreachableAgentMakesResultPartial`, `TestCancelStopsAgentsAndStillMerges` (cancelled, merged), `TestClockSkewWarning` (+300 ms fake clock measured 250–350 ms, warning), `TestTCPAgentNeedsTokenAndLoopback` (127.0.0.1:18150; no token / 0.0.0.0 refused; wrong token refused; listener serves a second session), `TestStdioAgentSubprocess` (builds the binary, two `brench agent --stdio` children, counts match, children exited), `TestSplitConfig`, `TestParseAgents`.
- `go test ./internal/loadtest -run 'Encode|MergePartials'` → ok (round trip identical `Stats()`, merge of two halves equals the histogram of all values).
- `go test ./internal/cli` → ok (incl. `TestSplitDistFlags`, `TestAgentCommandUsage`, `TestAgentHelp`).
- Real binary, two TCP agents on 127.0.0.1:18153/18154, `scripts/target` on 18155: `--rate 1000 -d 5s /sleep?ms=2` → each agent 500 req/s, 2,500 requests; merged 5,000 requests, 1,000.0 req/s, latency.count 5000, targetRps 1000, omission corrected, 5 intervals, 5000 samples, exit 0. With a dead second agent (18159): run continues on agent 1, warning + `partial result: 1 of 2 agents reported (agent 2: did not connect)`, exit 3. Wrong token: "authentication failed", exit 3. (Latency numbers on this box are inflated: 8 other agents were building/testing at the same time.)
- Everything I started was stopped; `netstat` shows nothing listening on 18150–18159.
- No `-race` (no gcc on this Windows machine).

## Files outside ownership

- `internal/loadtest/export.go`, `export_test.go` (new files only, engine package).
- `internal/cli/app.go`: `case "run"` now calls `a.runOrDist`, plus `case "agent"`, `help agent`, `help run` appends `distRunHelp`, one line in main help. The file was CRLF in this worktree; I normalised it to LF (matching HEAD) before editing so the diff is only those lines.
- `.agents/board.md`: dist boxes ticked, one contract request. Also normalised to LF.

## Open issues

1. **Contract request**: no place for per-agent environment or a partial flag (see board). Today: controller environment only; partial label in `test.error`; per-agent offsets/RTT/shares only in the terminal and `dist.Result`.
2. Pre-existing loadtest failures on this Windows box, unrelated to dist: `TestEngineConnectionRefused` (expects the Unix "connection refused" text; Windows says "actively refused it") and `TestConstantRateCountsQueueing` / `TestReportV2Sections` (drops/short counts when the CPU is shared with the other workstreams). Engine owner should look at the first one.
3. The TCP protocol is not encrypted (documented; `--listen-public` warns). A TLS or ssh-tunnel-only mode would be the next step.
4. Per-second interval percentiles across agents are an upper bound. Exact windows need agents to ship per-window encoded histograms (the encoding exists; the recorder discards window histograms after publishing).
5. The worktree had CRLF line endings on every tracked file at the start (git status showed ~170 modified files with whitespace-only diffs). I did not touch them; I only committed my files, all LF. Note: during cleanup I once ran `taskkill /IM target.exe` and `/IM brench.exe` by image name, which ended one `brench.exe` process (PID 10316). It was probably one of my agents, but if another workstream lost a `brench.exe` at about 19:10, that was the cause. Every later cleanup killed by PID.
6. The live progress line counts warmup and measure the same; it is a progress view only, the report is merged from final totals.
