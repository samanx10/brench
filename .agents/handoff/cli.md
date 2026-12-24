# Handoff: cli workstream (`chore/cli-and-repo-truth`)

Written 2026-12-22. Branch cut from `chore/foundation` (469a534). Local commits only, nothing pushed.

## Commits

| Hash | Commit |
|---|---|
| b7163d8 | feat(cli): brench run/serve/version/help command surface |
| e4ea2a5 | feat(cli): live progress line and schema v2 terminal report |
| 327ecd6 | feat(cli): --md writes a Markdown summary for PR comments |
| cb5cd7e | build: go 1.24, version via ldflags, Makefile for brench |
| 98fdc59 | docs(examples): constant-rate and sequence examples, validated by a test |
| ce11ada | fix(cli): neutral wording when p99.9 is missing |
| 7fb2c9a | chore(ci): gofmt, vet, race tests, build, smoke run and golangci-lint |
| a6d215c | build: goreleaser, Dockerfile and systemd unit for brench |
| 08c304e | docs: MIT license and docs/ROADMAP.md replacing FUTURE.md |
| cf42d19 | fix(cli): normalize configs the same way as the web API |
| 428a88e | docs: rewrite README from what brench does |
| 8fdf50f | fix(cli): claim corrected latency only when the engine reports it |
| (this) | docs(agents): cli handoff and board ticks |

Every commit builds and passes `go test ./internal/cli ./internal/config`.

## Layout of `internal/cli`

`app.go` (dispatch, help text, exit codes), `flags.go` (run flags, aliases, merge file + flags + defaults, `normalize`), `configfile.go` (strict YAML/JSON), `run.go` (engine lifecycle, Ctrl-C, outputs, exit code), `progress.go` (live line), `report.go` + `format.go` (terminal report), `markdown.go`, `outputs.go` (JSON, JUnit, redaction), `serve.go`, `version.go`. Tests use hand-built `models.FinalResult` fixtures in `fixtures_test.go` (full constant-rate v2, closed scenario, schema-1 shape, failed/empty). `BRENCH_PRINT=1 go test -run 'TestPrint' -v ./internal/cli` prints them.

`internal/config`: `ApplyFlags(c, args) (Config, error)` now parses the serve subcommand's args (was `os.Args`), and `LoadFromEnvFunc(getenv)` makes env reading testable. `cmd/server` is deleted.

## Acceptance checklist

- [x] **Commands.** `brench run [URL]`, `brench <URL>`, `brench -c 5 <URL>`, `brench serve`, `brench version` (`--version`), `brench help [run|serve|version]`, no args prints help. Unknown `example.com` → exit 2 with "include the scheme: brench https://example.com". `cmd/server` removed. Evidence: `TestMainNoArgsPrintsHelp`, `TestMainHelpTopics`, `TestMainVersion`, `TestMainUnknownCommand`; real binary output below.
- [x] **Run flags** with old names as hidden aliases (`--workers`, `--rps`, `--url`, `--ramp-up`, `-X`, `--markdown`). Durations: Go duration or seconds, rounded up with a note. Flags beat the config file; config files are strict (unknown field = exit 2). `-` as output path writes to stdout and moves the human report to stderr. Evidence: `TestParseRunArgsOrderAndAliases`, `TestTestConfigV2Fields`, `TestConfigFileFlagsOverride`, `TestLoadConfigFileJSONAndStrict`, `TestRunStdoutOutputMovesReportToStderr`.
- [x] **Mapping to v2 config.** `--executor` → `executor`, `--max-in-flight` → `maxInFlight`, `--warmup` → `warmupSeconds`, `--name` → `name`, `--ramp` → `rampUpSeconds`. With `--rate` and neither `-c` nor `--max-in-flight`, the CLI sets `maxInFlight` = 1000 (capped by MAX_WORKERS) so the default 10 workers do not cause drops. `--executor constant-rate` without a rate is a usage error.
- [x] **Ctrl-C.** First SIGINT calls `engine.Stop()`, waits, prints and writes the partial report, exit 130; second SIGINT exits immediately. Real binary: `-d 30s`, `kill -INT` after 2 s → `exit=130 after 2s`, report printed, `--json` written with 152,090 requests. Test: `TestRunInterruptStillReports`.
- [x] **Live progress.** TTY: one line redrawn every 250 ms on stderr (`\r\x1b[2K`, cyan bar, req/s and p99 of the last 1 s window when `snapshot.Interval` exists, errors, in flight, dropped). Not a TTY: one plain line every 5 s. Verified over `ssh -tt` (ANSI redraw) and with output piped to `cat` (plain lines). `--quiet` prints nothing live.
- [x] **Terminal report** from schema v2 (see sample below): load description, result, requests/throughput/success/dropped, latency p50..p99.9/max/mean with a hint per row (flags p99 under 100 and p99.9 under 1,000 requests), service-time p99 when present, compact histogram (≤10 merged log buckets), per-second sparklines for req/s, p99, errors, phases, steps, status codes and errors, coordinated-omission section (corrected numbers + verdict, or the closed-loop warning), assertions, environment footer. Missing sections are skipped; schema-1 shaped results render. No colour when not a TTY, `--no-color`, `NO_COLOR`, `TERM=dumb`; green only for passed assertions (`TestReportColor`). All plain lines ≤ 80 columns (asserted in tests).
- [x] **`--md`**: GitHub-flavoured summary: title with pass/fail badge, one headline table, `> [!WARNING]`/`> [!NOTE]` omission callout, assertions list, `<details>` for histogram, status codes/errors, phases, steps; cells escaped. Sample below.
- [x] **Exit codes** 0/1/2/3, plus 130 for Ctrl-C (documented). `TestRunAssertionFailureExit1`, `TestMainUsageErrors` (11 cases), private target → 2 with an `--allow-private` hint.
- [x] **go 1.24** in go.mod; `-X main.version/commit/date` via Makefile/goreleaser/Dockerfile; without ldflags `brench version` falls back to `debug.ReadBuildInfo` (module version, vcs.revision, vcs.time, dirty).
- [x] **Repo truth.** README rewritten from scratch; `docs/ROADMAP.md` replaces FUTURE.md; MIT LICENSE (Copyright (c) 2026 Saman Pandey); all relative links in README resolve; no fake badges; no httpbin.org or api-benchmark leftovers in examples (tested).
- [x] **CI** `.github/workflows/ci.yml`: gofmt check, vet, `go test -race`, `make build`, smoke run of the binary against `python3 -m http.server` on 127.0.0.1:18091 with `--json/--junit/--md` and a `jq` check, Markdown into the job summary, artifact upload; separate golangci-lint job (v2 config). `release.yml` runs goreleaser on `v*` tags. The smoke steps were run by hand on the Mac (passed). **The workflows themselves have not run on GitHub** (nothing pushed).
- [x] **Goreleaser** v2 config: binary `brench`, owner `samanx10`, linux/darwin/windows × amd64/arm64, tar.gz + zip, checksums. Not validated locally (goreleaser not installed).
- [x] **Dockerfile** `brench serve` as non-root, `HOST=0.0.0.0` inside the container, published on 127.0.0.1 in compose; `.dockerignore`. Not built locally (no docker on the Mac).
- [x] **Makefile** targets: help, fmt, fmt-check, vet, lint, test, test-race, check, build, install, serve, smoke, docker, clean.
- [x] **systemd** `api-benchmark.service` → `packaging/brench.service` (DynamicUser, StateDirectory, hardening, 127.0.0.1).
- [x] **Examples** updated to v2 fields, pointing at the local test server (127.0.0.1:18090, `scripts/target` from the engine workstream): `simple.yaml`, `simple.json`, `constant-rate.yaml`, `scenario.yaml` (weighted), `sequence-scenario.yaml` (extract + `{{.Vars.x}}` + thinkTimeMs), `auth.yaml`; `auth-scenario.yaml` removed. `TestExamples` parses each strictly and runs `loadtest.ValidateConfig`, and checks that closed, constant-rate, weighted and sequence are all covered.

## Verification run (Mac, go1.27.2, this branch with the pre-sprint engine)

```text
gofmt -l .                -> only internal/server/report.go, internal/store/store_test.go (not cli-owned, see issues)
go vet ./...              -> clean
go test ./... -count=1    -> all ok
go test -race ./internal/cli ./internal/config -> ok
golangci-lint             -> not installed on the Mac; not run (brew installs not allowed)
```

Real binary against a throwaway Go server on 127.0.0.1:18091 (in /tmp, now stopped), output piped to `cat`:

```text
brench: GET http://127.0.0.1:18091/
  50 connections (closed loop) · measuring 5 s · Ctrl-C to stop
brench: 5/5s  136,243.8 req/s  p99 1.26 ms  0 errors  681,233 requests

  brench  GET http://127.0.0.1:18091/
          50 connections (closed loop) · 5 s measured

  Result    cancelled
  Requests  681,267 in 5 s  ·  136,244.2 req/s
  Success   100.00%  ·  no failures

  Latency                             service time: request sent to response
    p50       0.269 ms   half of requests were faster than this
    p90       0.648 ms   9 in 10 were faster
    p95       0.840 ms   19 in 20 were faster
    p99        1.26 ms   99 in 100 were faster: the slow end people notice
    p99.9            -   not measured in this report
    max        4.07 ms   the single slowest request
    mean      0.332 ms   averages hide the slow tail: trust the percentiles

  Responses                                          status codes and errors
    200          681,267  100.00%  success

  Coordinated omission                   why these numbers can look too good
    This was a closed-loop run: each connection waited for its response
    before sending the next request. When the server slows down, brench
    slows down with it, so queueing never shows up in the latency above.
    To see what users would wait, rerun at a fixed rate: --rate N

  run cli-1797954150196501000
exit=0
```

`Result cancelled` and the missing p99.9/histogram/phases are the pre-sprint engine (it marks finished runs cancelled and fills none of the v2 sections); the renderer handles both and will show the full report once `feat/honest-engine` lands. With all v2 fields (fixture), the report looks like the sample in README "Reading the report".

Other real-binary checks: `brench` (help, exit 0), `brench version`, `brench help run`, `-q` one line, private target without `--allow-private` → exit 2 + hint, `brench example.com` → exit 2 + scheme hint, `--rps 50 --workers 2` aliases, `--md -` to stdout with the report on stderr, `brench serve --port 18092` → `/health` 200, `/` 200, SIGINT → clean shutdown exit 0, JUnit written (`<testsuite name="brench" tests="1" failures="0" errors="0">`).

Sample `--md` (constant-rate fixture, abridged):

```markdown
### brench: checkout API ❌ assertions failed

`GET http://127.0.0.1:18090/stall?every=2&for=500` · fixed rate 1,000 req/s (open model) · max 1,000 in flight · 10 s measured · 2 s warmup not counted

| Requests | Throughput | Success | p50 | p90 | p95 | p99 | p99.9 | max |
|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| 10,000 | 999.6 req/s | 99.85% | 1.12 ms | 2.31 ms | 3.90 ms | **471 ms** | 508 ms | 512 ms |

15 failed requests · 4 scheduled requests dropped (max in flight was full) · service-time p99 3.20 ms

> [!WARNING]
> **Coordinated omission:** a closed-loop tool would report p99 = 3.20 ms. Measured from when each request was due, users waited p99 = 471 ms (468 ms of queueing). p99 is 147x worse than service time shows: the server stalls and requests queue.

**Assertions:** ❌ 1 failed

- p99 471.00ms > max 200.00ms

<details><summary>Latency distribution</summary> … </details>
<details><summary>Status codes and errors</summary> … </details>
<details><summary>Where the time went (httptrace phases)</summary> … </details>

<sub>status completed · brench v0.2.0 · go1.27.2 · darwin/arm64 · 10 CPUs</sub>
```

## Depends on the engine workstream

- Everything v2 in the report: `latency.p999/count/stdDev`, `histogram`, `intervals` (and live `snapshot.Interval`, `phase`, `inFlight`, `droppedIterations`), `phases`, `omission`, `serviceTime`, `steps`, `environment`, `warmupSec`, `targetRps`, correct `completed` status. The CLI only reads them and skips what is missing.
- Assertions `maxP999Ms` and `minRps` are in the contract and documented in README, but `loadtest.EvaluateAssertions` on this branch does not check them yet.
- `Environment.BrenchVersion`: the engine cannot know the binary version. The CLI overwrites it when empty or `dev`. The server path (`brench serve`) has no such hook; suggest the engine exposes `loadtest.Version` (set from `cli` at start-up) or the orchestrator adds one.
- Examples target `scripts/target` routes on 127.0.0.1:18090.

## Open issues for the orchestrator

1. **CI gofmt will fail** until `internal/server/report.go` (ui) and `internal/store/store_test.go` (engine) are gofmt'ed. I did not touch them to avoid conflicts.
2. **`go test -race ./...` is flaky in `internal/server`**: `TestListAndReportAndDelete` failed once with "expected 404 after delete got 200" (the run persists after the delete). Pre-existing, server-owned; CI runs `-race`, so it will show up.
3. **SSRF re-check at dial time does not work for host names**: `secureDial` gets `host:port` with the host name (not the resolved IP), so `net.ParseIP` is nil and nothing is checked; redirects (up to 3) are not re-validated either. Only the up-front `checkDNSPrivate` protects (and it allows on lookup failure). README now claims only the up-front check. Engine-owned; worth fixing with a resolving dialer (`net.Dialer.Control` checking the connected IP).
4. `/health` still returns `"service":"api-benchmark"` and `/metrics` names are `api_benchmark_*` (server-owned). README documents `/metrics` without metric names.
5. golangci-lint has not been run anywhere; the first CI run may surface findings in engine/server code (config enables govet, staticcheck, unused, ineffassign, misspell; errcheck left off on purpose).
6. `HANDOFF.md` section 4 still says "the README is the source of truth once the cli workstream lands": it has landed on this branch.
7. Old flag behaviour change: `--rps N` alone now means the constant-rate executor (contract default), not a throttled closed loop. `--executor closed --rate N` keeps the old behaviour. Documented in README.
8. Written reports redact secret-looking header values and request bodies (`[redacted]`, `[redacted: N bytes]`), so a `--json` config cannot be replayed verbatim. The server/store path does not redact; that is an AGENTS.md principle 5 gap outside cli.
