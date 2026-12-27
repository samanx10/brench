# Sprint 16: lib (Go library + brenchtest)

Branch `s16/lib`, cut from `sprint15` (9cc6310).

## What landed

| Commit | What |
|---|---|
| 031b556 | `feat(engine)`: `Engine.SetLogger(*slog.Logger)`; the 4 `slog.*` calls in `internal/loadtest` go through `e.log()` (nil = `slog.Default()`, so the CLI and serve behave exactly as before). Needed so the library does not spam `go test` output with `INFO test started` lines and never touches the global slog. |
| 7f05c8b | `feat(bench)`: public package `github.com/samanx10/brench/bench`. |
| 02ad8e8 | `feat(bench)`: `bench/brenchtest` for `go test`. |
| b44d920 | `docs(examples)`: `examples/go-test/` (package in the main module, so `go test ./...` keeps it honest) + examples/README row and section. |
| 3009725 | `docs`: `docs/guide/go-library.md`, linked from docs/guide/README.md, cli.md (intro line), ci.md ("Pick an approach" table row), README (Contents + new section), llms.txt; sitegen page entry; regenerated `site/docs`. |

### bench (facade over loadtest.Engine)
- `bench.Run(ctx, bench.Options) (*bench.Result, error)`. Options: URL, Method, Headers, Body, Name, Duration, Requests, Warmup, Rate (open loop), Concurrency (closed loop / in-flight cap), Timeout, Checks (`--check` syntax via `loadtest.ParseCheckFlag`), SLO, AllowPrivate, TLSConfig, Seed, Logger.
- Durations are whole seconds (rounded up, as the CLI). Defaults: 10s; with Requests + Rate the schedule's own length (`loadtest.CountDuration`, like `-n`); Requests closed loop caps at 60s.
- Engine validation errors keep their text but the CLI flag notes (` (--timeout, ...)`) are stripped; errors still unwrap (`errors.Is(err, loadtest.ErrPrivateAddress)` holds). Private target errors add "set Options.AllowPrivate ...".
- `Result`: Status, Executor, Duration, Requests/Succeeded/Failed, ErrorRate (percent), Dropped, RPS, TargetRPS, Latency{Min,Mean,P50,P90,P95,P99,P999,Max} as time.Duration, ServiceTime (open loop), CorrectedForCO, StatusCodes, Errors, Checks, SLO (with per-check `Text` from `slo.Describe`), ClientCPU. Methods: `JSON()/WriteJSON()` (the `-o json` report, redacted like `redactResult` in the CLI: `loadtest.RedactCredentials` + body + `RedactProtocol`), `EvaluateSLO(spec)`, `ChecksPassRate()`, `TopErrors(n)`, `String()`. Plus `bench.ParseSLO`, `bench.FormatLatency`.
- Ctx cancel: returns the partial result (status cancelled) and `ctx.Err()`; done ctx before start: nil + error.
- `bench.Compare(ctx, CompareOptions{A, B, LabelA, LabelB, Load, Rounds, Round, Alpha, MinChange})` wraps `internal/compare.Runner` (interleaved rounds, Mann-Whitney + bootstrap). `Comparison{Status, Winner, Verdict, Metrics, A, B}` + `Metric(name)`, `Regressions()`, `JSON()` (redacted via `compare.Redact`).
- `Environment.BrenchVersion` is filled from `debug.ReadBuildInfo` deps when brench is a dependency.
- Stability promise in `bench/doc.go` and the guide: semver for `bench/` and `bench/brenchtest`; report JSON follows report-schema.md's rule.

### brenchtest
- `Run(t, target, opts...)`: target is a URL string, `http.Handler` (httptest server, closed by t.Cleanup) or `*httptest.Server` (TLS cert trusted automatically). Fatal on a setup error, otherwise returns the result.
- Options: Rate, Concurrency, Duration, Requests, Warmup, Timeout, Method, Header, Body, Path, Check, SLO, TLS, AllowPrivate, SkipInShort, FullInShort, Rounds, Round, Labels, With(func(*bench.Options)).
- AllowPrivate is automatic for servers it starts and literal loopback URLs (127.0.0.1, ::1, localhost); any other private address needs `AllowPrivate()`.
- Default run 2s closed loop, 10 workers. `-short`: at most 1s, no warmup, open-loop Requests capped at one second of the rate; logs a one-line note.
- The run's context ends a little before the `go test -timeout` deadline (via `t.(interface{Deadline()})`).
- Assertions (Errorf + bool): AssertP99Below, AssertLatencyBelow(stat), AssertErrorRateBelow(pct), AssertNoErrors, AssertRPSAtLeast, AssertChecksPass, AssertSLO, AssertNoRegression(c, metrics...); RequireSLO (Fatalf).
- Failure message = headline + run line + latency line + top errors + hints (race build via `RaceEnabled` build-tag const, busy test process >= 85% ClientCPU, < 1000 requests, closed loop, dropped arrivals, timeouts, cancelled run, `BRENCH_REPORT_DIR` hint).
- `BRENCH_REPORT_DIR`: a failing test writes `TestName-*.json` there (t.Cleanup checks t.Failed()).
- `Compare(t, a, b, opts...)`: defaults 6 rounds x 1s, -short 4 rounds.

## Behaviour changes
None for the binary: `SetLogger` is additive and unused by the CLI. No flags, config keys, JSON fields or exit codes changed.

## Real output
Failing assertion (temporary test, 1 in 50 requests sleeps 60ms, removed after):
```
    zz_demo_test.go:19: brench: p99 is 87.2ms, want below 25ms
          run:     900 requests in 3s, 300.0 req/s, open loop at 300 req/s (queueing counted), 0 errors
          latency: p50 5.59ms  p90 33.1ms  p99 87.2ms  p99.9 105.7ms  max 105.7ms
          hint: only 900 requests: the tail rests on a handful of them; run longer (brenchtest.Duration) for a steadier p99
          hint: set BRENCH_REPORT_DIR=DIR to keep the full JSON report of a failing test
```
With `BRENCH_REPORT_DIR`: `brenchtest: report written to C:/.../TestDemoSlow-2996893544.json (summary: brench report ...; HTML: add --html report.html)`, and `brench report` on that file printed the normal terminal report (verdict "p99 is 68.3 ms because the target stalled ...").
`-short`: `brenchtest: -short: the run lasts at most 1s with no warmup (FullInShort keeps the full run, SkipInShort skips it)`.
examples/go-test: `400 requests in 2s, 200.0 req/s, p50 2.25ms, p99 16.1ms, 0 errors (0.00%)`.

## Test evidence (Windows)
- `go vet ./...` clean, `go vet -tags race ./bench/...` clean, `gofmt -l .` empty. golangci-lint: see the last line of this list.
- `go test ./... -count=1`: every package ok (incl. bench 13s, brenchtest 20s, examples/go-test 3s).
- `go run ./scripts/sitegen -check`: 55 pages up to date, links ok. `go run ./scripts/mangen -check`: ok (no CLI change).
- Failing paths tested with a fake `testing.TB` (Errorf/Fatalf with Goexit, Cleanup, Failed): every assertion, hints, RequireSLO stops, Run fatal on nil/unsupported target, private URL, bad check; report dir write on failure and not on pass.
- golangci-lint (`./bench/... ./examples/go-test/...`) timed out after 550s twice on this machine (100% CPU from parallel agents); not verified. Run it on the Mac.
- **Not run: `go test -race`.** This Windows box has no gcc (cgo). The packages are written race-safe (no shared mutable state except the fake TB, which locks), but run `go test -race ./bench/... ./examples/go-test/` on the Mac before merging.

## Notes for the integrator
- Conflicts likely: `site/docs/*.html` (the nav gained "Go library and go test" on every page: just rerun `go run ./scripts/sitegen` after merging), `scripts/sitegen/main.go` pages list, `docs/guide/README.md` table, README Contents, llms.txt, `docs/guide/ci.md`/`cli.md` one-liners. Did not touch CHANGELOG, HANDOFF, ROADMAP or the board.
- `internal/loadtest/engine.go` (engine-owned) got the small `SetLogger` change; listed here per the protocol.
- The machine was at 100% CPU from parallel agents during testing; one open-loop run of a trivial handler showed p50 213ms then. The comparison tests use a 50ms difference and `ExampleCompare` has no `// Output:` so they do not flake on a loaded box; examples/go-test uses a 100ms p99 limit.

## Left / ideas
- `bench.LoadFile(path)` (run a brench.yaml from Go) needs the config loader exported out of `internal/cli`; not done.
- Scenarios (multi-step) are not in `bench.Options` yet; `With` cannot reach them either. A `Steps []Step` field would be additive.
- An `apidiff` check in CI to enforce the semver promise.
- `Result.Markdown()` (the `--md` summary) would need the renderer from `internal/cli`.
