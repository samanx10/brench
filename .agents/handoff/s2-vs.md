# Handoff: s2-vs (`brench vs A B`), branch `s2/vs`

Date: 2026-12-23. Windows, go1.27.3, 8 CPUs, **machine at 100% CPU from the other workstreams** during every run below (this is why a 1 ms sleep shows a 5–15 ms p50). No `-race` (no gcc on this machine).

## Commits

| Hash | Commit |
|---|---|
| e610108 | feat(vs): interleaved comparison runner with merged rounds and per-metric tests |
| a0490c5 | fix(vs): count a difference only when its CI excludes no change |
| 5690682 | feat(vs): brench vs command with terminal report, --json and --md |
| 4c4681c | feat(vs): compare API with progress WebSocket and its own persisted history |
| (this) | docs(vs): handoff and board ticks |

## What exists

- `internal/compare/`: `New/Start/Stop/Wait/Done/Progress/Result` runner; `Analyze` + `Verdict` (pure); `RenderText`, `WriteMarkdown`, `QuietLine`, `Method`; `Store` (own file `compares.json` next to `runs.json`, atomic writes, damaged entries skipped); `Redact`.
- Round order A,B then B,A alternating (`abbaabba…`, asserted in tests). Warmup (`--warmup`) runs once per side, in that side's first round. A round interrupted by Stop is discarded; finished rounds are kept and reported (`cancelled`).
- Merging: each round's **exact HDR histograms** (latency and service time) are merged per side via a new `Engine.Histograms()`; counts, status codes and errors add up; throughput = total requests / total measured seconds. Samples, intervals, phases and the omission verdict are **left out** of the merged side result rather than approximated.
- Metrics: p50/p95/p99/p999/throughput/errorRate, per-round values in `roundsA/B`, ratio = median(B rounds)/median(A rounds), bootstrap 95% CI, two-sided Mann–Whitney p. Significant = `stats.Compare` says so **and** the CI excludes 1 (a0490c5: otherwise the verdict could print "1.5x faster (95% CI 0.9x–3.8x)"). Throughput is higher-is-better. errorRate with A's median 0: ratio/CI reported as 0 ("n/a"), significance on p alone.
- Verdict: headline p99; if not significant, throughput then p50 decide; disagreeing significant metrics → "Mixed result: …", winner "". Adds "X failed more requests (a% vs b%)" when errorRate differs significantly. With <3 rounds: "Not enough rounds"; when `MinP(n) >= alpha` (3 rounds: min p = 0.1) the no-difference verdict says more rounds are needed.
- CLI: `brench vs URL_A URL_B` + every run flag + `--rounds --round --label-a --label-b --alpha --min-change` (`5%` or `0.05`), `--json`, `--md` (`-` = stdout, report moves to stderr), `-q`. `--junit`/`--url` rejected. Exit 0 whatever the verdict; 2 usage, 3 failed round/output, 130 Ctrl-C (partial report). Written JSON redacts secret headers/body. Plain lines ≤ 80 columns (tested).
- Server: `POST /api/compare` (body = `models.VsConfig`; same rate limit, header sanitising, defaults, `ValidateConfig` per target, total-duration limit), `GET /api/compare` (`{comparisons,total,limit,offset}`, histograms stripped), `GET /api/compare/{id}` (live partial or stored), `POST /api/compare/{id}/stop`, `DELETE /api/compare/{id}`, `WS /ws/compare/{id}`: frames `{"type":"progress","progress":{id,status,round,rounds,side,label,step,steps,snapshot}}` every 500 ms, then one `{"type":"result","comparison":{…}}`, then close. One active run shared with tests: 409 both ways (`activeCompareId` / `activeTestId`). Stored and served comparisons are redacted.

## Evidence (real runs, `scripts/target` on 127.0.0.1:18100/18101)

1. CLI, `/sleep?ms=1` vs `/sleep?ms=40`, `-c 4 --round 2s --rounds 6`: verdict at that point "fast is 1.52x faster than slow at p99 (95% CI 0.92x–3.8x, p = 0.041)": this is what prompted a0490c5. p50 5.86 vs 51.6 ms (9.6x, CI 5.0x–14x, p 0.002), throughput 401.3 vs 69.3 req/s (p 0.002).
2. CLI, identical pair `/sleep?ms=5` both: "No significant difference between one and two at p99 (two/one 2.3x, 95% CI 0.76x–5.6x, p = 0.132)". All 6 metrics not significant despite heavy noise.
3. Server, `/sleep?ms=1` vs `/sleep?ms=30`, closed `workers 4`, 6×1 s: "fast is 2.9x faster than slow at p99 (95% CI 1.32x–7.1x, p = 0.015)"; p50 2.16 vs 33.0 ms (p 0.0022), throughput 1107 vs 115 req/s. `POST /api/tests` during it → 409 `{"activeCompareId":…}`. `compares.json` written next to `runs.json`; list total 2.
4. Same server run while the targets had died: both sides 100% connection refused → no significant difference, errorRate 100/100. Correct, but see open issue 3.
5. Tests: `internal/compare` (verdict/analysis units, real slower-B detection with 6 rounds 0 ms vs 50 ms, real identical pair, stop keeps finished rounds, validation), `internal/cli` (arg splitting, usage errors, help, real 3-round run with JSON/MD + redaction + 80-column check), `internal/server` (full API + WS + 409 + persistence + history untouched). All pass. Real-run tests skip with `-short`.

All processes I started (2 targets, 1 server) are stopped; nothing listens on 18100–18102.

## Files outside my ownership

- `internal/loadtest/export_hist.go` (new, engine): `func (e *Engine) Histograms() (latency, service *Histogram)`, copies of the merged totals. Needed for exact merging.
- `internal/server/server.go`: one struct field `cmp compareState`, one line `s.registerCompareRoutes()`.
- `internal/server/handlers.go`: 5 lines in `handleCreateTest` returning 409 while a comparison runs.
- `internal/cli/app.go`: `case "vs"` in dispatch and help topic, one line in main help.

## Open issues

1. `go test ./internal/loadtest` fails on this Windows box (pre-existing, not touched): `TestEngineConnectionRefused` expects "connection refused" but Windows says "No connection could be made…"; `TestPhasesOverTLS` (reuse 93.8%), `TestEngineWarmupExcluded`, `TestIntervalsShowAStall` flake under 100% CPU.
2. Under heavy load p99 of 1 s rounds is noisy; the 2-target real test asserts on p50 (and on "faster at p…") rather than p99 for that reason. Default 6×10 s is far more stable.
3. A side failing every request still yields a verdict on latency of failures. Consider refusing a winner when either side's merged error rate is high (e.g. > 50%) and saying so.
4. The working tree came with CRLF line endings in every tracked file (blobs are LF); I converted only the files I committed. Other worktrees may have the same issue: watch for whole-file diffs.
5. `docs/report-schema.md` does not yet document `Comparison`, the WS frame or that merged sides omit samples/intervals/phases/omission (orchestrator-owned). README/docs for `brench vs` belong to the cli/site workstreams.
