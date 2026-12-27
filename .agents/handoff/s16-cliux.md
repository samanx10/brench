# Sprint 16 handoff: cliux

Branch `s16/cliux` from `sprint15` `9cc6310`. Worktree `~\dev\brench-wt\s16-cliux`. Input: `brench-research/s16-ux-audit.md` (audit items in brackets below). All servers were on 127.0.0.1:20380-20382 and were stopped by PID.

## What landed

| Audit | Commit | What |
|---|---|---|
| #2 E1 | `cfca1c2` (+ wording in the last commit) | Template checks at plan time (`internal/loadtest/tmplcheck.go`, wired in `newPlanData` and, for exit 2, in `runOptions.engineSetup` through `loadtest.CheckTemplates`): `{{.Data.x}}` with no column x (lists the columns, `did you mean {{.Data.name}}?` via `flagx.Suggest`), `.Data` with no data at all, `{{.Vars.x}}` that no step extracts (guarded uses `or/and/not/if/with` may stay unset), and a `{{` that starts like an action but does not parse. JSON bodies with literal braces (`{{"a": 1}}`) still go out as written. This is the "missingkey=error" behaviour, done statically: a runtime `missingkey=error` would break `{{or .Vars.x "d"}}`. Applies to serve/MCP/agents too (they build the same plan). |
| #7 E2 | `1b8a324` | Body Content-Type: `loadtest.SniffContentType` (JSON if it parses as JSON with template actions as values, or is `{...}`/`[...]`; form for `a=b&c=d`; else `text/plain; charset=utf-8`). CLI `-b @file` / `--body-file` go by extension first (`ContentTypeForFile`: .csv, .xml, .txt, .json, .ndjson, .html, .yaml, .graphql) and print a note when the type is not JSON. An explicit header always wins. |
| #3 O1, #9 O3 | `bea27ba` | Every request failed, or a check failed on every response: Result line `completed · result failed (exit code 1)`, Verdict `every request failed (HTTP 401): check the auth header (...)` (hints for 401/403/404/405/429/5xx/4xx, refused `is the server running on host:port?`, https-to-http `use http://...`, TLS, timeout, DNS, blocked, reset), `-q` says `FAILED`, adds `checks N/M passed` and the reason, Success line counts failing checks, **exit 1**. High-error-rate verdict carries the same hint. insights Next for "HTTP response to HTTPS client". `internal/cli/verdict_fail.go`. |
| #4 O2 | `fe81a23` | Preflight (`internal/cli/preflight.go`): one TCP connect per target host:port before the load (no request sent; skipped with a proxy, `--resolve`, `--connect-to`, unknown schemes; private addresses left to the engine's own check). Failure: exit 3 in ~1 s with the reason and a hint. Early stop: when the first 3 s of measuring are all connection errors (refused, reset, DNS, TLS, blocked, https-to-http) brench stops, prints the partial report (`Result  stopped early: the first 3 s were all connection errors`) and exits 3. `--no-preflight` skips both (run only; vs/gate refuse it via `runOnlyFlags`). `App.preflightDial` is injectable. |
| #16 O4 | `d6abc7f` | `-n` header: `50 requests (at most 3600 s)`; plain progress counts `7/50`; short-run finding `0.01 s measured`, never `0 s`. |
| #17 D5 | `8a9873e` | `brench localhost:20200` suggests `http://` (loopback, private, `.local`, ports other than 443/8443). |
| #8 O5 | `92a3152` | `insights.Queued`: queueing needs drops, or the engine saw a backlog (`loadtest.NoBacklogPhrase` in the omission verdict, shared constant) and the longest wait is >= half the gap, > 2 ms (`QueueDelayMinMs`) and > a tenth of the interval at the target rate. A gap under 5 ms (`JitterGapMs`) with no backlog is a new **info** finding `timer-jitter`; the terminal verdict uses the same test. |
| #19 | `a96fa05` | Rates >= 1,000 req/s print without a tenth (`46,658 req/s`). |
| #15 O7 | `f24546b` | gate: header `brench gate  FAIL: current is 20x slower than baseline at p50` (`gate.Headline`), progress `brench gate: round 1/8  baseline  17,273 req/s  p50 0.432 ms  p99 2.57 ms  0 errors` (`gateProgress`), table aligned from its contents, thousands separators, three-digit latencies, `RatioText` (`20x`, `6.5x`, `0.06x`), regression text `p50 20x (95% CI 11x-23x, ...)` instead of `+2152.3%`. |
| #19 | `670dcdc` | "Check the target's logs around 0.1 s" only when failures are clustered (run >= 3 windows and failures missing from a third of them); stall warning needs p99 >= 20 ms (`StallMinMs`), below it the info `tail` finding and a calmer verdict. |
| #19 O8 | `dfd8b99` | vs: ratio column named by the labels when they fit (`pr/main`), `In short:` aligned with `Verdict`, footer `id cmp-...`. Goldens `internal/compare/testdata/vs-text-*.txt` regenerated with `-update`. |
| #19 O6 | `8e1f6a6` | Closed-loop omission paragraph uses the Latency section's p99; `--rate N` literal replaced by a number (or "fix the failures first"); `1 request in under 0.01 s`; `wrote r.json, r.html` on stderr after a run that wrote files (`-q` too). |
| #12/#13 F1/F2 | `52ea386` | Aliases, nothing renamed: `vs -d D` sets the round (note printed; `--round` wins if both), `serve --history` and `mcp --history` = `--store-path`, `grpc -k` = `--insecure` (also with `--list`), `grpc --message/--message-file` = `--data/--data-file` (`protoAliases` in `cmd_proto.go`; ws keeps its own `--message`). Canonical-names table in `docs/guide/cli.md` ("Flag names across commands"). |
| #19 | `323bddf` | Engine omission sentence rounds >= 100 ms to whole ms (`489 ms`, not `488.7 ms`), matching the report. |
| #20 | `1362c1b` | `brench help nope` lists topics from `topicOrder` (trends included; a test keeps it in step) and `quickstart (or demo)`. |
| #20 E4 | `6888ebc` | `brench curl 'curl URL -s -L' -n 5 -q`: a quoted curl command first, flags after (`quotedCurl`; not when curl is given as words). |
| #20 | `2dca148` | getting-started.md report sample regenerated from a real run (scripts/target `/stall`, 1,000 req/s, 20 s); new paragraph on preflight, all-failed exit 1 and template typos. |
| | last commit | vs round progress uses the same formatting as gate; template parse-error wording; this note. |

## Behaviour changes (call out in the CHANGELOG)

1. **Exit 1** when every request failed, or a `--check` failed on every response (was 0). Checks that fail on only some responses do not change the exit code. Documented in cli.md Exit codes and `brench help run`.
2. **Exit 3** before any load when the target's port refuses / the name does not resolve / connect times out, and exit 3 with a partial report when the first 3 s are all connection errors. `--no-preflight` restores the old behaviour.
3. **Exit 2** for template typos (were sent as `<no value>` or literally).
4. Body Content-Type is sniffed: form and text bodies are no longer sent as `application/json` (engine-wide: CLI, config files, serve API, MCP).
5. New finding id `timer-jitter` (info); `stall` needs p99 >= 20 ms. `docs/report-schema.md` (orchestrator's) may want the new id listed.
6. gate text report and its `verdict` regression text (`p50 20x (...)` for ratios >= 2) changed; JSON fields unchanged. vs text: `In short:`, `id` footer, label-named ratio column.
7. `vs -d` now sets the round instead of being ignored.

## Evidence

Real binary, before (`sprint15` build) vs after, target from `brench-research/target` on :20380 (`/echo` logs what arrived):

```text
before: brench "$T/echo?case=typo&u={{.Data.nmae}}" --data users.csv -n 1 -q   -> exit 0, server saw u=%3Cno+value%3E
after:  brench: {{.Data.nmae}} in the URL: users.csv has no column "nmae" (columns: name, qty); did you mean {{.Data.name}}?   exit=2
after:  brench: {{.Data.name}} in the URL: this run has no test data, so it would send "<no value>": add --data FILE (data: in a config file) with a "name" column   exit=2
after:  brench: the URL has a template that does not parse (unclosed action): close every {{ with }}, or write {{"{{"}} for literal braces   exit=2

before: brench: GET .../auth completed, 50 requests in 0.34 s, 146.8 req/s, ..., 0.00% ok   exit=0
after:  brench: GET http://127.0.0.1:20380/auth FAILED, 50 requests in 0.01 s, 5,943 req/s, p50 1.04 ms, p99 3.41 ms, p99.9 3.41 ms, 0.00% ok, every request failed (HTTP 401): check the auth header (-H "Authorization: Bearer $TOKEN")   exit=1
after:  brench: GET https://127.0.0.1:20380/fast FAILED, ..., every request failed (plain HTTP answered an https:// URL): the server speaks plain HTTP: use http://127.0.0.1:20380/fast   exit=1

before: brench http://127.0.0.1:20399/ -d 2s -> 207 refused attempts for the full 2 s, exit 0
after:  brench: cannot connect to 127.0.0.1:20399: connection refused (nothing is listening on that port)
        Is the server running, and on port 20399? Nothing was sent. (--no-preflight skips this check)   exit=3 (1.0 s)
after (https URL to the plain-HTTP port, -d 20s): Result  stopped early: the first 3 s were all connection errors ... exit=3 after 4.5 s

before: ECHO POST /echo ct="application/json" body="name,qty\n..."  and  ct="application/json" body="a=b&c=d"
after:  note: sending Content-Type: text/csv; charset=utf-8 (by the file's extension); set it with -H 'Content-Type: ...'
        ECHO POST /echo ct="text/csv; charset=utf-8" ... / ct="application/x-www-form-urlencoded" body="a=b&c=d" / ct="application/json" body="{\"a\":1}"

after:  brench: GET .../fast FAILED, 20 requests ..., 100.00% ok, checks 1/2 passed, 1 of 2 checks failed on every response: json ok is "false"   exit=1
after:  To benchmark a URL, include the scheme: brench http://localhost:20200
after:  Topics: stages, slo, checks, data, metrics, baseline, trends, glossary
after:  brench curl 'curl http://127.0.0.1:20380/fast -s -L' -n 5 -q -> completed, 5 requests   (before: "the curl command has 2 URLs")
after:  10 connections (closed loop) · 50 requests (at most 3600 s)   (before: measuring 3600 s)

gate before: brench gate: round 1/8 baseline brench: baseline completed, 45,799 requests in 1 s, 45,799.0 req/s, ...
             throughput 41638.0 req/s 1794.5 req/s    0.04x ...   Regression: p50 +2410.0% (25.10x, ...)
gate after:  brench gate: round 1/8  baseline  17,273 req/s  p50 0.432 ms  p99 2.57 ms  0 errors
             brench gate  FAIL: current is 20x slower than baseline at p50
               metric        baseline     current     ratio      95% CI      p*  result
               p50           0.281 ms     5.57 ms       20x     11x-23x   0.023  REGRESSION
               throughput  31,556 req/s 1,795 req/s   0.06x 0.04x-0.13x   0.023  REGRESSION
             Regression: p50 20x (95% CI 11x-23x, adjusted p=0.023); throughput -94.3% (...)
vs after:    note: -d sets each round in vs: 1s per side per round (same as --round 1s)
               metric  main  pr  pr/main  95% CI ...      ...      id vs-1798379544155094500
```

(The gate table above is from the run before the column-spacing tweak in `f24546b`; the committed layout puts two spaces between numeric columns.) Full before/after captures are in the session scratchpad `cliux\` (after-samples.txt, gate-before.txt, gate-after.txt, vs-after.txt, early.txt).

Tests: table tests in `internal/cli/cliux_test.go`, `internal/loadtest/tmplcheck_test.go`, `ctype_test.go`, `internal/insights/s16_cliux_test.go`, `internal/gate/gate_boundary_test.go` (`TestHeadlineAndCells`), `internal/compare/render_width_test.go` (`TestRatioColumnNamesShortLabels`), `internal/config/history_alias_test.go`. Existing tests changed on purpose: `TestRunWritesChecksPassRate`, `TestGRPCCommand`, `TestRunDataFlagChecksAndOutputs` now expect exit 1 (they fail a check on every response / every call on purpose); `TestRunVerdict` strings; `TestPlanNeeds` and the urlescape render helpers use `newPlanSteps` (they test needs/escaping, not data); fmtRate expectation.

Checks on the final tree: `gofmt -l` clean, `go vet ./...` clean, `sitegen -check` 54 pages up to date, `mangen -check` clean, full `go test ./... -count=1` on `2dca148`: 31 packages ok, exit 0 (cli 176 s, loadtest 189 s: the machine ran ~10 other builders); after the last code commit's edits, `internal/cli` and `internal/loadtest` reran ok. golangci-lint not run.

## Notes for the integrator

- Likely conflicts: `internal/cli/app.go` (run help Safety/Exit codes, serve help `--store-path`, `schemeFor`, `preflightDial` field), `internal/cli/flags.go` (`noPreflight`, `bodyContentType`), `internal/cli/runflags.go` (`CheckTemplates` in `engineSetup`, `runOnlyFlags` + `no-preflight`), `internal/cli/run.go` (preflight, early-stop watch, `wrote` line), `internal/config/config.go` (one `--history` alias line; loop owns history defaults), `docs/guide/cli.md`, generated completions/man pages/site (regenerate after merging).
- Load-sensitive: `TestRunWritesChecksPassRate` failed once under heavy load with `checks_pass_rate 49.853` (one request failed at the end of a 1 s run while the machine was saturated); pre-existing flakiness, passes normally.
- #8 could not be shown live: the machine was saturated by other builders (service p99 ~50 ms at 20 req/s, a real backlog the engine reported), so the evidence is the unit tests (`TestJitterIsNotQueueing` reproduces the audit's 3.21 vs 1.88 ms case).

## Left

- `vs`/`gate` have no preflight (they refuse `--no-preflight`); a dead side still runs its rounds.
- The short-run finding still says `-d 30s` for a `-n` run (insights does not know -n).
- web Compare view still says B/A (web is webux's).
- `report-schema.md`: list the `timer-jitter` finding id (orchestrator).
