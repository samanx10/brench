# Handoff: s3-gate (branch `s3/gate`)

Status: done

Date: 2026-12-24. Windows, go1.27.3, no gcc (no `-race`). Cut from `8f86f80`. Local commits only, nothing pushed. The machine was shared with other agents and often at high CPU, which matters for task 3.

## Commits

| Hash | Commit |
|---|---|
| 07fc421 | docs(agents): s3-gate handoff with design and findings, work stopped early (previous agent) |
| a36cf0e | feat(gate): interleaved gate with paired Wilcoxon test and noise guard |
| 8a9cccf | fix(report): honest coordinated-omission text about closed-loop tools |
| 3c245c2 | fix(engine): blame the load generator, not the target, for a slow tail with fast TTFB |
| (this) | docs(agents): s3-gate handoff |

## 1. Interleaved gate (a36cf0e)

- `stats.WilcoxonSignedRank(d)`: exact two-sided p by enumerating sign patterns over doubled mid-ranks, so it is exact with ties too. Zeros are dropped. Min p with n pairs = 2/2^n (n=6: 0.031; n=5: 0.0625).
- `gate.EvaluatePaired(base, cur, o)` (`internal/gate/paired.go`): pairs by round index. Per metric it computes the median of the per-round ratios, a bootstrap CI of that median, and Wilcoxon on log ratios. errorRate uses paired pp differences. `MinPairsForSignificance` = 6 at 0.05.
- `Options.MaxNoise` (default 0.20). Noise is the CV of the paired p50 ratios (interleaved) or the larger of the two sides' p50 CV (sequential). With no regression and noise above the limit, the status is `noisy` and the verdict starts "Too noisy to judge". `Report` gains `mode`, `baselineTarget`, `noise`, `noisy` and `status` (pass/fail/noisy). These are gate-package types, not `internal/models`.
- Sequential `Evaluate` always adds `SequentialDriftWarning`. `Evaluate` keeps its 10% default. The CLI picks the threshold: 10% interleaved, 25% sequential, unless `--max-regression` is given.
- CLI: `--baseline-target URL`, `--current-target URL` (or the positional URL), `--rounds N` (6–100, default 6), `--max-noise F`, `--fail-on-noise` (noisy → exit 1). `--runs` and `--rounds` are each rejected in the wrong mode. Interleaved mode reuses `compare.New/Start/Wait` with labels baseline/current, round length = `--duration`, and collects rounds via `OnRunEnd`. Scenarios are rejected by `compare.Validate` with its own message.
- Action: new inputs `baseline-target` (auto mode → `interleaved`, no cache), `rounds`, `max-noise`, `fail-on-noise`. New outputs `noisy` and `status`. `max-regression` now defaults to empty, so brench's per-mode default applies (it was hard-coded to 10%). The PR comment now posts in interleaved mode too. `scripts/gate/run.sh` gained an `interleaved` mode and reads `noisy`/`status` from the JSON with grep/sed (no jq needed).
- Example workflow: checks out the PR and `base.sha` side by side, builds and starts `scripts/target` from each on 18090/18091, and uses `baseline-target`. `docs/ci.md` and the README recommend interleaved mode, with a copy-paste workflow and a sequential fallback.

Evidence:
- Unit tests (`internal/gate/paired_test.go`): same → pass. 20% slower → p50/p95/p99/throughput regression, ratio ~1.2, p 0.031. Drift case (both sides 1.5x slower in the first half of the rounds): sequential `Evaluate` false-fails even at 25%, `EvaluatePaired` passes and is not noisy, and the same rounds unpaired have noise ≥ 0.15. ±40% swings → `noisy`, rendered "TOO NOISY TO JUDGE". 5 pairs → no regression plus a warning. Error rate +5 pp → regression.
- CLI tests: 12 interleaved usage errors → exit 2. Defaults: 6 rounds / 10% vs 25%. Sequential +20% passes by default with the drift warning. `TestGateInterleavedRealRuns` (httptest, 6×1 s rounds): same route → exit 0 (pass or noisy), 5 ms vs 20 ms → exit 1.
- Real binary with two `scripts/target` on 127.0.0.1:18240/18241, `-c 4 -d 2s`. Same route via `run.sh MODE=interleaved` → PASS, noise 2.3%, outputs `exit-code=0 regressed=false noisy=false status=pass`. 5 ms vs **7 ms** → **FAIL** (p50 1.37x, CI 1.33–1.40x, p=0.031; throughput 0.73x). That is the case the sequential gate passed in the s3/launch evidence (p99 1.64x, p=0.151).

## 2. Coordinated-omission wording (8a9cccf)

- Engine verdict (`internal/loadtest/omission.go`): the "significant" case now names service time "send to response" and adds: "A closed-loop tool sends fewer requests while the target is slow, so it samples the slow stretch less often and would typically report a lower p99 than either number." "No hidden queueing" now appears only when the gap is within 10%, nothing was backlogged or dropped, and service p99 < 5× service p50. A backlog or drops give "within 10%, though some requests had to wait". A stall (p99 ≥ 5× p50, with TTFB carrying it, see 3c245c2) gives "the target stalled, and requests likely queued inside it".
- Text changed at every listed location: terminal `report.go`, `markdown.go`, `mcp/explain.go`, HTML `server/report.go` (quote and the "Hidden at p99" hint), `models.go:240` comment (orchestrator-owned: comment only), `web/js/report.js`, `web/js/hints.js` (ui-owned: text only), README, getting-started, `docs/agents.md`, `llms.txt`, `site/docs/index.html`, `site/index.html`, `site/gallery/gallery.js`, and `docs/samples/run-constant/summary.md`. Tests were updated: `result_test.go` (clean, backlog, stall and closed-loop wording cases), `cli/report_test.go`, `server/report_test.go`.
- The gallery `.md` files were **regenerated** with `brench report X.json --md` (the old binary reproduced them byte for byte first). Only `open-stall.json`'s stored verdict was hand-edited: service p50 0.57 ms against p99 481 ms is a stall, so "No hidden queueing" was wrong there. It was not rerun.
- Kept on purpose: `site/og.svg` and its alt text say "closed loop reports p99 1.00 ms" for a 1 ms server that freezes 1 s every 10 s. That is a correct statement about a closed-loop tool.

## 3. Distributed loopback anomaly (3c245c2): real, not a merge bug

Reproduced on 127.0.0.1:18240 (target) and 18243/18244 (TCP agents), `--rate 200 /sleep?ms=5 -d 10s`:

| run | service p50/p99 | TTFB p99 | transfer p99 (max) | connect p99 (new conns) | late starts |
|---|---|---|---|---|---|
| dist, 2 agents, busy machine | 11.4 / 1099 ms | 124 ms | 308 ms (1211) | 68 ms (87) | 61% |
| single process, same moment | 8.4 / 239 ms | 47 ms | 54 ms (202) | 16 ms (31) | 56% |
| dist, repeated when quieter | 5.9 / 31 ms | 29 ms | 1 ms | – | 13% |

- Service time = `client.Do` start to end of body read, measured in the agent. It includes pool/dial wait, the write, TTFB, the transfer and any time the process was not scheduled. TTFB only covers write to first byte. The target writes headers and body in one write after the sleep, so the transfer of a 12-byte body taking up to 1.2 s is client scheduling. Two run-wide stalls (seconds 1 and 5, ~100 in flight against 1–4 otherwise) also point at CPU starvation. The single-process run shows the same shape, smaller, and the gap is gone when the machine is quiet.
- Merge leads checked: `MergePartials` merges latency and service separately (their maxima differ, 1296 vs 1264 ms, so the wrong histogram is not being merged), and counts add up to 2000. Per-second interval percentiles are the worst agent's value, as documented, which fits the per-second spikes.
- Fix: the omission verdict reports a target stall only when TTFB p99 ≥ half of service p99. Otherwise it says the time went to the load generator (connection setup or no CPU) and asks you to check its CPU. Labels "server's own time" became "send to response" (HTML report, web report.js, MCP explain, web fixtures). Documented in `docs/distributed.md` ("Service time is measured in the agent, not in the server").

## Checks

```text
gofmt -l . (minus .agents)              -> clean
go vet ./...                            -> clean
go build .                              -> ok
go test ./internal/gate ./internal/stats ./internal/compare ./internal/mcp ./internal/server ./internal/dist ./internal/loadtest -count=1 -> ok
go test ./internal/cli -count=1         -> ok except one run where TestGateRealRuns failed (see below)
```

## Leftovers and notes

- `TestGateRealRuns` (the pre-existing **sequential** real-run test) failed once in a full `internal/cli` run: same route, p99 3.10x, p=0.029, on a loaded machine. It passed 3 of 3 times on its own. That is the sequential drift problem itself, not a regression from this branch. Consider making that test assert on p50 only, or move it to interleaved mode.
- `TestGateInterleavedRealRuns` accepts pass **or** noisy for the same route, because under 100% CPU the per-round p50 ratios once scattered 61%. The guard did its job there.
- The action has not run on GitHub (not possible here): the two-checkout example, `base.sha` checkout and comment in interleaved mode are untested end to end. `run.sh` interleaved mode was run locally with a fake `GITHUB_OUTPUT`. No actionlint/shellcheck this time.
- Files outside cli ownership, all minimal: `internal/models/models.go` (one comment), `internal/loadtest/omission.go` + `result_test.go` (engine), `internal/server/report.go` + test (ui), `web/js/report.js`, `web/js/hints.js`, `web/fixtures/*` (ui, text only), `internal/mcp/explain.go`, `site/*`, `llms.txt`.
- `docs/report-schema.md` (orchestrator) does not describe the new omission wording rules. The gate report JSON is not part of the report schema.
- All processes I started (2 targets, 2 agents) were stopped by PID. Nothing listens on 18240–18259.
