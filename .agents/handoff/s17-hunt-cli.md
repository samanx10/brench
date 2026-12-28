# Sprint 17 handoff: hunt-cli

Branch `s17/hunt-cli`, cut from `sprint17` `124883c`. I used brench the way a user would, on Windows 11 (Git Bash), with my own binary in `brench-research\s17-hunt-cli-tmp\` (not the shared scratchpad one) and `APPDATA` pointed at a temp folder, so the real run history was never touched. Targets ran on 127.0.0.1:20700-20716: scripts/target, fakellm, grpctarget, fakemcp and `brench serve`. All of them were stopped by PID.

What I covered: the README quickstart, getting-started, the cli.md commands, dev-loop (history, last, again, diff, ls, named benchmarks, --exec with paths that have spaces, ~ short names and non-ASCII characters), probe, curl, ws, grpc, vs, gate, find, llm, report, init, validate, doctor, completion and version. I also tested every `brench help X`, the serve API with curl (redaction, cross-origin and Host checks, bad input), an MCP stdio JSON-RPC session (tool list, unknown tool or method, bad JSON, the two keys needed for a private target, redaction), and invalid or zero values for every load flag. For terminals I used ConPTY through `scripts/ttycheck` at 40, 60, 79 and 80 columns, with Ctrl-C mid-run (partial report, partial JSON, exit 130), plus TERM=dumb, NO_COLOR, non-ASCII URLs and headers, and a header with a newline in it (it is sent as a space, so no header injection).

## Fixed (one commit each, with tests)

| # | Bug, how it showed | Commit |
|---|---|---|
| 1 | Reports said "1 connections (closed loop)", "with 1 connections", "1 new connections", "closed loop, 1 workers", "Each of the 1 connections" (terminal, Markdown, dry-run, vs, poster, gate and trend load text, closed-loop finding) | 847d010 |
| 2 | `-o r.json -o r.md` wrote only r.md and dropped the first file without a word. `-o` can now be repeated for run, vs, find and llm, and at most one output goes to stdout | 3535fae |
| 3 | `-o csv:steps` (or `-o x.steps.csv`) on a single-request run sent the whole load and then failed with exit 3. It is now exit 2 before anything is sent | 3535fae |
| 4 | `brench again -q -d 1s` repeated piles flags up: `... -q -q -d 1s -q -d 1s -q`. Single-value flags it overrides now replace the saved ones; repeatable ones (`-H`, `--check`, `--slo`) still add up, and curl's own words are left alone | d16c99f |
| 5 | gate with 2 baseline runs and 1 current run, p50 4.7x slower: `PASS: no regression: no gated metric changed by more than 25%`, which is false. When every gated metric has too few runs it now says `no regression found, but none could be: 2 baseline and 1 current runs are too few to test (3 or more a side, 5 or more to reach significance)` | a3764f0 |
| 6 | `brench vs A B --dry-run` (and `--once`, `--debug`) ran the whole interleaved comparison, and gate did the same. Both now refuse these flags with exit 2 | 2481f6e |
| 7 | `--agents` on vs, gate and find: "unknown flag --agents (did you mean --agents?)". It now names where `--agents` works, and flagx never suggests the typed name back | 554bba3 |
| 8 | Below 80 columns the Verdict was written 2 columns too wide and the Distribution bars up to 30 columns too wide, so reflow broke each line again ("service" / "time" / "p99 is 223x ..."). Both now fit the terminal as written (ttycheck at 40, 60 and 79 columns) | 09020df |
| 9 | `brench validate` failed every config that `brench init` writes ("not set in your environment: TOKEN"): it read `${env:TOKEN}` from the commented example. It now reads only YAML/JSON values | f635ce1 |
| 10 | Completions for vs, gate and find still offered `--debug`, an alias of the refused `--once` (the aliases of refused flags are now dropped too) | de8d4be |
| 11 | `brench curl --allow-private URL -H ...` with no `--`: the only advice was "remove it". It now says the word is a brench flag and that brench flags go before `--` | 21b402e |
| 12 | `brench probe` ended with "Drop --once to run the load test" although the user never typed `--once` | 2c4ec27 |
| 13 | `vs --rounds 0`, `--round 0` and `--max-rounds 0` silently ran the defaults (6 rounds of 10 s per side, 2 minutes of load). They are now refused | 8da08c9 |
| 14 | `-d 0` silently ran the default 10 s. `--body-limit` without `--once` was ignored while a full load test ran, and a negative value was accepted. All three are now refused with exit 2 | 5b6066d |
| 15 | `brench llm` exited 0 when every request of the sweep failed (nothing listening), so a script read it as a pass. It now exits 1, as run does, and the cli.md exit-code table says so | 7e7fc18 |
| 16 | `ws` and `grpc` refused `--no-save`, `--exec` and `--wait-for` as "unknown flag", although dev-loop.md says they work. They now go through the run loop (checked: `--exec` starts and stops target/grpctarget; `--no-save` leaves the run out of the history) | 4979b96 |
| 17 | The `-q` line of a ws run said "every request failed ... send one request by hand". It now says "every message failed ... send one message by hand" (protowords) | d0e672d |
| 18 | `brench help help` exited 2 with "no help for help" | 11fd505 |
| 19 | `brench post https://...` gave "unknown command" with no hint. It now suggests `brench POST https://...` | 746c22d |

Behaviour changes (none touches the additive JSON or exit-code contract): `-o` can now be repeated; vs and gate refuse `--dry-run`/`--once`/`--body-limit`; `-d 0`, `vs --rounds 0` and a stray `--body-limit` are now exit 2 instead of running defaults; llm with every request failed is exit 1; the gate headline wording changed in the too-few-runs case; ws and grpc accept the loop flags.

## Real output (binary from this branch)

```text
$ brench http://127.0.0.1:20700/ --allow-private -c 1 -n 5 -o r.json -o r.md -q
brench: GET http://127.0.0.1:20700/ completed, 5 requests in under 0.01 s, 1,289 req/s, ...
wrote r.json, r.md
$ brench http://127.0.0.1:20700/ --allow-private -c 1 -n 5 -o csv:steps
brench: -o csv:steps: the per-step table is for scenario runs (steps in a config, or brench import har); this run has one request: use -o csv for its per-second windows   [exit 2]
$ brench again -q -d 2s
again: brench http://127.0.0.1:20700/ --allow-private -c 2 -q -d 2s  (compared with run 08466600)
$ brench gate --baseline base.json --current out.json
brench gate  PASS: no regression found, but none could be: 2 baseline and 1 current runs are too few to test (3 or more a side, 5 or more to reach significance)
$ brench vs A B --allow-private --dry-run
brench: --dry-run is a brench run flag; vs compares two targets (...)   [exit 2]
$ brench vs http://127.0.0.1:20700/ http://127.0.0.1:20700/x --allow-private --agents 127.0.0.1:1
brench: --agents is for brench run, ws, grpc and curl (distributed load); this command runs on this machine only
$ brench init http://127.0.0.1:20700/ -y -o local.yaml && brench validate local.yaml
ok    local.yaml
$ brench ws ws://127.0.0.1:20715/ws/echo --message hi -n 3 -q --no-save --exec "...\target.exe -addr 127.0.0.1:20715"
exec: started ... (pid 3892) ... exec: ready after 109ms
brench: WebSocket echo ws://127.0.0.1:20715/ws/echo completed, 3 messages ...
exec: stopped pid 3892
ttycheck run -cols 40,60,79 (rate 300, Ctrl-C at 3 s): 60 and 79 PASS, exit 130, partial JSON "cancelled 891 requests";
  40 fails only on the long URL in the live header (documented: a URL wider than the terminal wraps); a short URL at 40 columns PASSES.
  Verdict at 40 columns: "Verdict   p99 is 190 ms because the / target stalled: service / time p99 is 245x its p50 / (0.769 ms);"
```

## Checks

Full `go test ./... -count=1 -timeout 60m` on 746c22d: all packages ok (exit 0, no FAIL). `gofmt -l .` empty; `go vet ./...` ok; `golangci-lint run` 0 issues; `sitegen -check` (179 pages, links ok), `mangen -check` and `schemagen -check` ok. Every new test fails without its fix (checked by stashing for #1, #3, #4 and #8).

## Found, not fixed (repros for the owners)

- **trend/gate load shape of `-n` runs** (needs a model field, orchestrator): a `-n 5` run is stored with `durationSeconds: 3600` (the cap), so `brench history trend` shows "closed loop, 1 worker, 3600s", and `-n 5` and `-n 100000` runs are grouped as the same shape. Repro: `brench URL -n 5 --allow-private -c 1` twice with a different `-n`, then `brench history trend URL`. TestConfig has no request count.
- **serve** (`internal/server`): `GET /api/tests?limit=500` returns `limit: 50` (the default), but web-ui.md says "at most 200": an out-of-range value should be clamped to 200 or refused with 400.
- **llm** (`internal/llm`): a level where every request failed prints `0.0 ms` for TTFT, ITL, E2E and tok/s instead of `-` (not measured). Repro: `brench llm --base-url http://127.0.0.1:1/v1 --model m --allow-private -c 1 -n 2`.
- **grpc**: an unknown `--method` or a `--data` that does not match the message is exit 3 ("run failed to start"), although it is a config error (exit 2 by the table). Only reflection can tell, so this is debatable.
- **validate with `benchmarks:`**: a `${env:X}` used by one benchmark is reported missing for every benchmark (the scan covers the whole file).
- **Help pages are wider than 80 columns** at the default layout: many lines are 81-117 columns (`brench help run|vs|gate|serve|llm|import`); on a terminal they are rewrapped, but piped or in docs they are not.
- `--agent` (typo) suggests `--agent-cmd or --agent-fingerprint`, not `--agents`: a prefix match ties with edit distance 1.
- doctor on Windows advises Linux `taskset` to pin the server and brench apart.
- `brench report FILE --badge b.svg --og o.svg ...` prints nothing on success, while `--share-dir` prints "wrote ...".
- Narrow-terminal prose can split a number from its unit ("(0.886 / ms)").
- vs accepts `--rounds 1` or `2` (range 1-100), runs them, then says "at least 3 are needed".

## Integrator notes

- Likely conflicts: `internal/cli/flags.go` (`outputFlag`, the `-d 0` check, `slices` import), `run.go`, `run_outputs.go`, `cmd_vs.go`, `cmd_gate.go` (refused lists), `cmd_completion.go`, `app.go` (help, unknown-command hint), `docs/guide/cli.md`, and the generated `packaging/completions/*`, `packaging/man/brench-run.1` and `site/*`. Regenerate them (`go run ./scripts/mangen`, `go run ./scripts/sitegen`) rather than hand-merging.
- `docTargets` now wraps `docTargetsAll(fixed, outputs []string, ...)`. A branch that adds a docTargets caller can keep the old signature.
- Small edits outside `internal/cli`: `internal/gate` (load text and headline), `internal/compare/render.go`, `internal/render/run.go`, `internal/insights/rules.go` (the singular "1 connection" wording) and `internal/flagx` (no suggesting the typed name back).
