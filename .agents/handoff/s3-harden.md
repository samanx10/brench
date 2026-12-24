# s3-harden handoff

Branch `s3/harden` (worktree `C:\Users\Admin\dev\brench-wt\s3-harden`), base `8f86f80`. 18 local commits, nothing pushed. Windows 11, go1.27.3, no gcc, so **`-race` was not run**. Stopped early on request: the items under "Left" are not finished.

## Landed (oldest first)

| Commit | What |
|---|---|
| 3881683 | chore: remove dead code found by staticcheck (`loadDescription`, `envOr`/`parseEnvInt`/`parseEnvBool`, `FileStore.order`) |
| 99300bc | test(llm): fakellm records when it actually wrote each token, and the test compares brench against that instead of the configured TTFT/ITL. Root cause of the flake: under load the absolute pacing catches up in bursts (ITL p50 0). |
| 0c426a1 | test(engine): warmup leak is detected by a status code (299) instead of a 100 ms latency ceiling. The think-time check uses p50 instead of p99. |
| 5e57337 | fix(engine): validation errors give the value, the flag, the config field, the env cap and the fix. A typed private-target error (unwraps `ErrPrivateAddress`) says how to allow it, so the duplicate CLI hint lines are gone. `ValidateTargetURL` shares `checkTarget`. Tests now assert the message text (before, they only checked err != nil). |
| 4d88fee | fix(cli): config file errors give the line, `did you mean "durationSeconds"?` and the expected kind of value. Go type names no longer appear. |
| 0f439c1 | fix(cli): `serve` binds before it prints "web UI on ...". It explains busy, reserved and invalid ports and unknown hosts (adds `server.Serve(ln)`). `agent --listen` does the same. |
| 03bb416 | fix(engine): `DecodeHistogram` rejects bucket-count overflow and min > max. Both were found by fuzzing; the crashing inputs are kept in `internal/loadtest/testdata/fuzz/FuzzDecodeHistogram/`. Adds fuzz targets for histogram round-trip and merge, extractor, and config to plan. |
| 10d442f | test(llm): fuzz the SSE reader, SSE round-trip and parseChunk |
| d9f7d27 | fix(mcp): the oversized-line marker is now recognised by identity, so a client can no longer forge it with `\x00too-long`. Adds a framing fuzzer and a test. |
| eb79713 | fix(cli): config files with a second JSON object or YAML `---` document are refused (the extra document used to be silently ignored). Adds fuzz targets for report decode/render and config load. |
| 91452e8 | fix(gate): exactly +10% no longer counts as "more than 10%" (float epsilon), also fixed in `stats.Compare` min-change. Adds Mann–Whitney textbook values, tie correction, null FP rate, power and bootstrap CI coverage tests. |
| 73a47d6 | fix(dist): `--max-in-flight` smaller than the number of agents is refused (each agent took at least 1, so the cap was exceeded). The error says what to change. |
| 78606eb | test: histogram accuracy vs exact quantiles, merge laws, corrupt decode; compare store and redaction |
| 874385b | feat(cli): `brench doctor [URL] [--json]` (schema `brench.doctor/v1`), plus `brench help doctor` and a section in docs/guide/cli.md |
| d4606d9 | docs: docs/performance.md and hot-path benchmarks (`internal/loadtest/hotpath_bench_test.go`) |
| bf5873d | fix(cli): `--json/--junit/--md` create missing parent dirs (coordinator item 1) |
| e990c83 | fix(cli): `--no-color` added to `llm` and `doctor` (coordinator item 2; gate not touched) |
| 7f6c959 | chore: `.gitignore` vs-out/, gate-out/, llm-out/ (coordinator item 3) |

Files outside the usual harden scope that I touched (kept minimal): `internal/loadtest/config.go`, `export.go`, `export_llm.go` (engine); `internal/server/server.go` (new `Serve(ln)`, `Start` unchanged for callers); `internal/gate/gate.go` (epsilon only, done before the coordinator said not to touch gate); `internal/stats/stats.go`; `internal/dist/controller.go`; `internal/mcp/protocol.go`; `internal/cli/app.go` (doctor case, help line, help topic). **No changes to `internal/models`.** No changes to `web/` or `site/`.

## Evidence

- `gofmt -l .` prints nothing. `go vet ./...` is OK. `GOOS=linux` and `GOOS=darwin go vet ./internal/cli` are OK.
- `staticcheck ./...`: clean. Before this work it reported 5 U1000 findings.
- `govulncheck ./...`: 7 stdlib vulnerabilities in go1.27.3 (net/http, http2, mime/multipart, encoding/json), all fixed in **go1.27.5**. No module vulnerabilities. Fixing them means a toolchain upgrade (CI uses `go-version-file: go.mod`, which says `go 1.24`); not done.
- Coverage before → after: stats 93.3 → 98.0, loadtest 84.3 → 89.8, compare 70.5 → 90.4, gate 89.2 → 97.0, dist 80.6 → 83.9.
- Fuzzing: 11 targets, 30 s each with `-parallel=4`, for example FuzzSSEReader 451k execs, FuzzDecodeHistogram 222k (after the fix), FuzzServeFraming 103k, FuzzReportDecode 171k. The cli targets need `-fuzzminimizetime=0`.
- Last `go test ./... -count=3` (heavily loaded machine, other agents running): everything passes except two pre-existing load-sensitive tests, listed below.
- Error messages after the changes, real binary:
  - `brench http://127.0.0.1:18200/` gives `127.0.0.1 is a private or loopback address: brench blocks ... if you own this server, pass --allow-private (or set ALLOW_PRIVATE=true for brench serve)`
  - `-f bad.yaml` gives `line 3: unknown field "duration" (did you mean "durationSeconds"?)`
  - `serve --port <busy>` gives `cannot listen on 127.0.0.1:18201: port 18201 is already in use by another program (maybe another brench); stop it or pick a free port with --port N`

## Surprises / must know

- **The Windows clock is coarse.** Go's `time.Now` on Windows advances in steps of about 0.3–1 ms (sometimes 16 ms). I measured it independently: min step 303 µs, median 591 µs. Every latency brench measures on Windows is rounded to that step, so sub-ms numbers from Windows are not trustworthy. `doctor` warns about it and docs/performance.md says so. A real fix (QueryPerformanceCounter timing in the engine) is engine work and is not done.
- The scratchpad is shared with other sessions: use your own binary name.

## Left / next steps

1. **Flaky under heavy load, root cause not fixed:** `internal/cli TestGateRealRuns` (a real gate run, "same route" flagged p95/throughput regression; gate is owned by another agent) and `internal/loadtest TestIntervalsShowAStall` (asserts `calm window p99` below a ceiling and got 1024 ms). Both have the same shape as the latency-ceiling tests I fixed: replace absolute latency ceilings with signals a loaded machine cannot fake. `TestConstantRateCountsQueueing` failed once for the coverage fork but did not reproduce in 8 runs under load.
2. **Coordinator item 4 (cold 1000 req/s run collapse), partly reproduced, not investigated.** A cold first `--rate 1000 -d 5s` against `scripts/target` on 127.0.0.1:18204 gave 1000 req/s but 82 `connection refused`, with p50 0.98 ms and p99 634 ms. That looks like the target's listen backlog overflowing during the initial connection storm on Windows (up to 1000 max-in-flight connections opening at once). Next: check whether errors occur only in second 0 (per-second intervals), try `--max-in-flight 50`, and consider warming up connections or a dial ramp in the engine.
3. Toolchain upgrade to go1.27.5 for the govulncheck findings.
4. Re-run the benchmarks in docs/performance.md on a quiet machine, ideally Linux, with `-count=10`.
5. Error-message review is not exhaustive: the run/serve/agent/config paths are done. `vs`, `report` and `llm` flag errors were only spot-checked; the `--bogus` flag gives no "did you mean".
6. Consider adding `staticcheck`, `govulncheck` and short fuzz runs to `.github/workflows/ci.yml` (cli-owned).
