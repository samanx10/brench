# Sprint 17 round 2 handoff: r2-cli

Branch `s17/r2-cli`, cut from `sprint17` `c6feee3`, with `sprint17` `e537c60` (s17/web, `--allow-loopback`) merged in early (clean merge). Windows 11, Git Bash. Own binary in `brench-research\s17-r2-cli-bin\`, run through a wrapper that points `APPDATA`, `LOCALAPPDATA`, `HOME`, `USERPROFILE` and `XDG_*` at folders there, so the real run history was never touched. Targets: `scripts/target` on 127.0.0.1:20800 and `scripts/grpctarget` on 127.0.0.1:20801, both stopped by PID.

## Fixed (one commit each, test kept; every test fails without its fix)

| Commit | Bug, as it showed | Now |
|---|---|---|
| ff27671 fix(cli) | A 3-step sequence run in a closed loop was told `--rate 120` after reaching 53 iterations/s. One at `--rate 100` (iterations) that reached 54 iterations/s (162 req/s) was not flagged as behind, and its dropped slots were called "scheduled requests". `-n 1` read one request as "552 req/s with 10 connections ... --rate 380 shows it". | The verdict and the omission section use `insights.RateThroughput`, say iterations/s and name dropped iterations. Under 100 requests: "p99 is 1.57 ms from 1 request; too few to read a rate from", with no `--rate` number. `insights.RateUnit` and `insights.SlotNoun` added; the rate-missed detail and the littles-law text name iterations too. |
| 2f0e8cf fix(cli) | The `--agents` dashboard showed the configured rate as its target while the agents ramped from 0. | It shows the agents' merged live target (it follows ramp and stages). Before they report one: none during a ramp, otherwise the configured rate. |
| 6f71d0f fix(llm) | A level where every request failed printed `0.0 ms` TTFT/ITL/E2E and `0.0` tok/s, in the text and Markdown tables. | It prints `-`. |
| 5758a6c fix(cli) | `--agent` suggested `--agent-cmd or --agent-fingerprint`. | It suggests `--agents`: on a tie, the smaller plain edit distance wins, and a much worse tie is not listed. |
| ffa435c fix(doctor) | On Windows the loopback-target advice named Linux `taskset`. | `start /affinity 0F server.exe, then start /affinity F0 brench ...` on Windows, taskset on Linux, no pinning advice on macOS. |
| d259076 fix(report) | `brench report r.json --badge b.svg --og o.svg` printed nothing. | It prints `wrote o.svg, b.svg` (not for `-`). |
| 9cda48f fix(cli) | `brench help run/vs/gate/serve/llm/import/...` had 359 lines of 81-117 columns, so piped output, man pages and docs ran past 80. | Help prints at most 80 wide, even when piped. The source text fits 80 (the main Usage table was shortened, long examples continue with ` \`). `TestHelpFitsEightyColumns` covers `brench`, `brench help`, every help topic and command, and `X --help` for 14 commands (the `--allow-loopback` flags included). Reflow keeps backslash continuations and the schema modeline whole, and no longer reads a line starting with a flag (`-f - reads stdin`) as a list bullet. The only line over 80 is the schema URL modeline (one 118-column word). |
| 0faafd8 fix(vs) | `vs --rounds 1` or `2` ran every round, then said "at least 3 are needed". | Exit 2 before any load is sent: `--rounds 2 is too few to compare: use 3 or more (4 can reach significance, 6 is the default)`. Still allowed with `--until-confident`, where `--rounds` is the rounds per look. `compare.MinCompareRounds` = 3. The CLI only: the API and MCP still return the "not enough rounds" verdict. |
| 6d7a7c9 fix(cli) | Report prose on a narrow terminal split "(0.886" from "ms)". | `wrapText` keeps a unit, with any closing punctuation, on its number's line. iterations/s, tok/s, us, KiB and MiB were added to the units. |
| 623f1ef fix(config) | `duration: 0s` (and `timeout: 0`) in a file ran the 10 s default; `-d 0` was already refused. | Config error: `duration: "0s" is zero, which would run the 10s default: give a length such as 30s, or leave duration out`. A zero warmup or rampUp still means none. |
| 224d19d fix(ls) | With `baseUrl: ${env:API_BASE}` unset, `brench ls` listed `GET /items`. | It lists `GET ${env:API_BASE}/items`. |
| 6dc6a48 feat(config) | Compose-style `x-common: &common` keys were refused as unknown fields. The YAML loader read `allowPrivate: yes` (or `Y`, `on`) as true, while the schema, JSON and YAML 1.2 tools read it as text. | Top-level `x-*` keys are ignored in YAML, JSON (blanked with their lines kept, so error line numbers stay right) and project files. The schema allows `^x-` at the top level. A nested `x-` key is still unknown, with a hint. YAML 1.1 booleans are refused: `line 2: "yes" should be true or false`. Numeric header and var values (`X-Id: 5`) are still accepted as written. The schema stays the strict form, so anything it accepts loads (documented in config.md). |
| 59a7191 fix(slo) | The canonical spec wrote `rps>10` back as `rps>10rps`, and results read `rps 50rps (want > 40rps)`, in the terminal, Markdown and the distributed abort check. | `rps>10`, and `rps 50 req/s (want > 40 req/s)`. `slo.CheckText` and `slo.ShowUnit` added. The stored `unit` field is still `rps`. Old specs with `rps>10rps` still parse. |
| d68e2b3 fix(mcp) | `run_benchmark` results and their findings said "Stopped early by --abort-on-fail" when the caller had set `abortOnFail`. | The reason and the findings say `abortOnFail` (the explain and get tools too). |
| 15f5327 fix(grpc) | An unknown `--method`, an unknown service, or `--data` that does not fit the request message gave "run failed to start", exit 3. | Exit 2 with a pointer: `grpc: service brench.target.Target has no method Nope (brench grpc HOST:PORT --list shows the methods)`. A server that cannot be reached is still exit 3. cli.md's exit-code table says so. |
| 66bfda9 fix(config) | `duration: 2h` was refused as "(--duration/-d, durationSeconds in a config file)", a key the file never wrote. | run and validate name `duration`, `timeout` or `rampUp` when the file used that form. |
| e922864 fix(find) | A missed rps check read `rps was 50rps (want > 40rps)`. | `50 req/s`. |
| a93f41f fix(cli) | In a sequence scenario the dry-run plan, the report and live headers and the poster said "fixed rate 100 req/s" for a run that sends 300 requests a second (the closed-loop cap counts iterations too). | `100 iterations/s`. |
| 0f8637b fix(find) | `brench find -f seq.yaml` (3 steps) passed its "reached the rate" check on 3x the requests while iterations fell behind, and said "Sustains 60 req/s". | Reached, the check and every message use iterations/s there. The JSON gains `rateUnit` (`achievedRps` and `sustainsRps` are in it). |
| 8e42ca8 fix(cli) | `brench find --no-save` said "did you mean --no-live?", then refused `--no-live` (vs and gate did the same). | Refused flags and their aliases are left out of the suggestions; the command's own flags are still suggested. |

Checked and already fixed on `sprint17` (nothing to do): "validate with `benchmarks:` reports a missing ${env:X} for every benchmark" (only the benchmark that uses it errors now), and "duration errors name the flag form" for a bad value (`duration: "10x" is not a duration`). The limit-message form was still wrong: see 66bfda9.

## Behaviour changes

All additive to the JSON contract (`find` gains `rateUnit`).
- vs `--rounds 1|2` is exit 2 without `--until-confident`. Seven tests that used 1 or 2 rounds now use 3.
- `duration: 0s` and `timeout: 0` in a config are exit 2.
- YAML `yes/no/on/off/y/n` for a boolean is exit 2.
- A gRPC unknown method or bad `--data` is exit 2, not 3.
- Help is printed at 80 columns when piped.
- The SLO canonical spec drops the `rps` suffix (`rps>1000`): stored `slo` strings change form, and old ones still parse.
- The find JSON `achievedRps` is in iterations/s for sequence scenarios.

## Real output (this branch's binary)

```text
$ brench run -f seq.yaml   # 3 GET steps, mode: sequence, requestsPerSecond: 100, maxInFlight: 4
  fixed rate 100 iterations/s (open model) · max 4 in flight · measuring 3 s
  Dropped   138  scheduled iterations not sent: max in flight was full
  Verdict   p99 is 1.39 s because requests queued; service time p99 is 43.3 ms;
            it fell behind the schedule (54.0 of 100 iterations/s);
            138 scheduled iterations never went out (raise --max-in-flight)
$ brench run -f seqc.yaml  # same steps, closed loop, 4 workers
  Verdict   p99 is 48.1 ms at 168.0 req/s with 4 connections;
            a closed loop hides queueing, --rate 39 shows it
    To see what users would wait, rerun at a fixed rate: --rate 39 (about
    70% of the 56 iterations/s reached)
$ brench http://127.0.0.1:20800/ --allow-private -n 1
  Verdict   p99 is 1.57 ms from 1 request; too few to read a rate from;
            under 100 requests, so p99 is the max
$ brench vs http://127.0.0.1:20800/a http://127.0.0.1:20800/b --allow-private --rounds 2
brench: --rounds 2 is too few to compare: use 3 or more (4 can reach significance, 6 is the default)   [exit 2]
$ brench grpc 127.0.0.1:20801 --method brench.target.Target/Nope --plaintext --allow-private -n 2
brench: grpc: service brench.target.Target has no method Nope (brench grpc HOST:PORT --list shows the methods)   [exit 2]
$ brench http://127.0.0.1:20800/ --agent x
brench: unknown flag --agent (did you mean --agents?)
$ brench report r.json --badge b.svg --og o.svg
wrote o.svg, b.svg
$ brench doctor http://127.0.0.1:20800/ --allow-private --json   (Windows, target check advice)
"run the server on another machine, or pin them apart (cmd: start /affinity 0F server.exe, then start /affinity F0 brench ...); needs --allow-private"
$ brench llm --base-url http://127.0.0.1:1/v1 --model m --allow-private -c 1,2 -n 2
 conc   reqs   fail   TTFT p50  TTFT p99   ITL p50  ITL p99    E2E p50   tok/s all  tok/s 1x
    1      2      2          -         -         -        -          -          -         -
$ brench validate x.yaml   # x-common: &common {workers: 2, durationSeconds: 1} ... <<: *common
ok    x.yaml
$ brench validate y.yaml   # allowPrivate: yes
error y.yaml:2: "yes" should be true or false
$ brench run -f e.yaml     # duration: 2h
brench: duration is 7200s but must be between 1 and 3600 seconds (--duration/-d, duration in a config file); MAX_DURATION_SECONDS raises the cap
$ brench ls                # baseUrl: ${env:API_BASE} unset
  home   GET ${env:API_BASE}/           10 workers, 10s  never run
$ brench help run | awk 'length > 80' | wc -l
0
```

## Checks (tip, after the sprint17 merge)

`gofmt -l .` is empty and `go vet ./...` passes. `golangci-lint run` reports 0 issues. `sitegen -check` (179 pages, links ok), `mangen -check` and `schemagen -check` all pass. `go test ./... -count=1 -timeout 60m` at 8e42ca8: all 37 packages ok, no FAIL.

## Found, not fixed (other owners)

- **internal/loadtest** (engine owner):
  - `abort.go:54` builds the abort `Check` text by hand as `rps>10rps`. Use `slo.CheckText(c.Metric, c.Step, c.Status, c.Op, c.Threshold)`.
  - `fmtAbortValue` appends the raw unit (`50rps`). Use `slo.ShowUnit`.
  - `omission.go:107` says "scheduled requests were never sent" for a sequence scenario's iterations. The CLI rewrites it for display (`slotText`), but the JSON verdict keeps it.
- **internal/server/report.go** (UI owner): the HTML report's "Rate N req/s" (line ~1026) is iterations/s in a sequence scenario. `insights.RateUnit(r)` gives the word.
- **Contract (orchestrator)**: `-n` runs are stored with `durationSeconds: 3600`. diff, trend and gate show "3600s", and group `-n 5` with `-n 100000`. A request-count field is needed (known from round 1).
- Web UI find view: if it shows `achievedRps` as req/s, it should read `rateUnit`.

## Integrator notes

- Likely conflicts:
  - help text in almost every `internal/cli/cmd_*.go`, `app.go`, `help_topics.go` and `once.go` (80-column rewrap), and `cmd_completion.go` (untouched).
  - `internal/cli/flags.go`, which gained `dropRefused` at the end.
  - `run.go` (`grpcUsageError`, `fileWords`), `report.go`, `report_verdict.go`, `configdoc.go`, `configfile.go`, `cmd_vs.go` and `cmd_find.go`.
  - `docs/guide/cli.md` and `config.md`.
  - The generated `packaging/man/*` and `site/*` files, and `schema/brench.schema.json`.

  Regenerate the generated files with `go run ./scripts/mangen`, `go run ./scripts/sitegen` and `go run ./scripts/schemagen` rather than hand-merging. A branch that adds help text must keep each line at 80 columns or less, or `TestHelpFitsEightyColumns` fails. A long example continues with ` \` on the next line, indented 6.
- `helpFlagRE` (completions) still reads continuation lines that start with a flag as aliases (`--message JSON is the same`). The rewrapped help adds no new flag, checked by an unchanged completions diff. Keep a wrapped continuation line from starting with a flag the command does not take.
- Small edits outside `internal/cli`:
  - `internal/insights` (`RateUnit`, `SlotNoun`, iteration wording)
  - `internal/llm/format.go`
  - `internal/flagx` (tie-break)
  - `internal/compare` (`MinCompareRounds`)
  - `internal/slo` (`CheckText`, `ShowUnit`)
  - `internal/mcp/run.go` and `tools.go` (`toolWords`)
  - `internal/find`
  - `internal/render/run.go`
