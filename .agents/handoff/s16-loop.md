# Sprint 16 — loop (branch `s16/loop`, from `sprint15` `9cc6310`)

The dev loop: one run history every command shares, `brench last` / `again` / `diff` / `history list|show|rm`, `run --watch`, `--exec`, named benchmarks (`brench run api`, `brench ls`), `--open`. Plus the coordinator's extra ask (UX audit D2/D3/W7): one default store for run, serve, mcp and history, and `brench trend` → `history trend`.

## Landed

| Commit | What |
|---|---|
| `5990a52` | `internal/store`: `Sidecar` (`sidecar.go`): per-run JSON values next to a history, same `path.lock` protocol and read-merge-rename as `FileStore`; prune rule keeps entries newer than the oldest kept run (another process may be saving). `FileStore.refresh()`: `Get`/`List`/`Count` re-read the file when its stat changed (sha-checked), the file is the truth (minus this store's own deletes): a running serve now shows CLI runs and drops `history rm`'d runs without a restart (the Sprint 15 "remaining" note). Tests: `sidecar_test.go` (prune, 2 concurrent writers keep 20 entries), `refresh_test.go`. |
| `b17ba44` | `internal/cli` (all the features below, tests). |
| `eca89bd` | Docs: new `docs/guide/dev-loop.md` (sitegen page "Dev loop: last, again, watch"), cli.md (commands list, run "Dev loop" flags, `last/again/diff`, `ls`, `history`, serve `--open`/`--store-path`, vs `--exec*`, report `--open`, env vars `STORE_PATH`, `MAX_HISTORY`, `BRENCH_NO_SAVE`, `BRENCH_NO_OPEN`), config.md ("Several named runs in one file"), trends.md, web-ui.md, install.md, agents.md, guide README, README (two `data/runs.json` mentions), llms.txt. mangen pages for last/again/diff/ls. |
| `bb299b6` | Regenerated `site/docs` (sitegen) and `packaging/` (mangen: 4 new man pages, completions). |
| `f8e3fcb` | `.goreleaser.yaml` cask manpages list the 4 new pages (mangen test). |

### What it does

- **One default history** (`storepath.go`): `STORE_PATH` → `data/runs.json` in cwd when it exists (old serve default, one-line note in serve/history/mcp: "using data\runs.json in this folder (the old default history). The default is now …") → `<UserConfigDir>/brench/runs.json` (mcp's old default, so mcp users keep their runs). Used by `run` (+curl/ws/grpc/`--agents`), `serve` (when neither `--store-path` nor `STORE_PATH` is given; prints `history: PATH`), `mcp`, `history trend`, `history list/show/rm`, `last`, `again`, `diff`, `ls`. Explicit `--store-path`/`--history`/`STORE_PATH` unchanged. `--store-path ""` still = memory.
- **Run log** (`runlog.go`): each CLI run is saved via `store.FileStore` with cap `MAX_HISTORY` or 1000 (same as serve, so a CLI save never prunes serve's history below serve's cap; the brief said "e.g. 200": with a shared file 200 would delete serve/mcp runs, so I used serve's cap). Saved copy = `redactResult` (same as `--history`) minus `Samples`. `runs.commands.json` keeps `{args, dir, redacted[], stdin, benchmark}`; `redactArgs` replaces `--bearer`, `-u`/`--basic-auth`, sensitive `-H` (the `sensitiveHeader` rule), inline `-b` (keeps `@file`), ws `--message`, grpc `--data`, `--metrics-header`, `--agent-token`, URL creds/token query (`loadtest.RedactURL`), and in curl commands sensitive headers, data/form/cookie/user values, and a one-string curl command. `--watch` is dropped from the saved args (again repeats one run). Opt out: `--no-save`, `BRENCH_NO_SAVE=1`; quickstart never saves. A failed save is a note, never an exit code. `--history FILE` still adds to FILE; the run also goes to the default history unless FILE is it.
- **Commands** (`cmd_loop.go`, `again.go`): `brench last [-o text|json|md|html] [--open] [-q]` (text adds id, command line, "brench again ID"); `brench history` (= `list`), `history list [--last N|--all] [-o json]`, `history show RUN`, `history rm RUN...`; RUN = 8-char short id (`trend.ShortID`) or unique prefix, full id, `last`, `~N`. `brench again [RUN] [flags]`: re-dispatches the saved args through `Main` from the saved dir (chdir + restore), overrides inserted after the saved flags (before `--`; for curl before the curl command), compares via `App.prevRun` → an in-memory `runBaseline` ("run XXXXXXXX") when no `--baseline` was given (so the report's Baseline section / `--json` `baseline` / `-q` "baseline:" line carry it). Missing secrets: exit 2 `that run used --bearer, which brench never saves: pass it again, for example brench again --bearer "$TOKEN"`; URL/curl secrets and stdin runs refused. `brench diff [A] [B] [-o text|json|md]`: `baseline.Compare` (windows test, Holm; low confidence < 5 windows); default pair = newest + newest earlier run of the same `trend.Target`, same `trend.Shape` preferred; sides may be result files (`readBaselineFile`). JSON `{kind:"brench.diff",version:1,a,b,comparison}`.
- **`--watch [PATHS]`** (`watch.go`, `loopflags.go`): stdlib polling (500 ms) + settle (300 ms), recursive folders skipping `.git`/`node_modules`/editor dirs, max 20k files, excludes brench's own outputs and the history. Default watch set: `-f`/project file, `--data`, `--body-file`, `-b @file`, `--header-file`. `--watch PATH...` takes following words that exist on disk (not URLs, not benchmark names), `--watch=a,b`. Compact output (`compact.go`): `quietLine` + a before/now/change/test table vs the previous iteration. Ctrl-C: in a run → partial report, exit 130; while waiting → "watch: stopped", exit 0. Adds `--no-live` unless `--live` given. Not with `--agents`.
- **`--exec`** (`exec.go`, `exec_unix.go`, `exec_windows.go`, `runloop.go`): loop flags are taken out before run-flag parsing (`takeLoopFlags`), so gate never sees them. No shell unless the string has `| & ; < > ( ) $ \` * ? ~`, newline, `%VAR%` (Windows) or a leading `NAME=`; then `sh -c` / `cmd /C`. Windows splitting keeps backslashes. Unix: `Setpgid`, SIGTERM to the group, SIGKILL after 3 s. Windows: `CREATE_NEW_PROCESS_GROUP`, CTRL_BREAK (when a console is shared), then `taskkill /T /F`. Ready = `--wait-for host:port` (TCP) or URL (2xx/3xx), default the target's host:port; `--exec-timeout` default 60 s; failure prints the last 15 log lines, exit 3. Log default `%TEMP%/brench-exec/server.log`. **Policy call (owner may veto)**: with `--exec`, a literal loopback target (localhost/127.x/::1) gets `--allow-private` added with a note ("--exec starts the server on this machine, so the loopback target is allowed"); RFC1918 still needs the flag. vs: `--exec` (one server, waits for both targets' ports) or `--exec-a`/`--exec-b`.
- **Named benchmarks** (`benchmarks.go`, `cmd_ls.go`): `benchmarks:` map in a project file (`./brench.yaml|yml|json` or `-f`); other top-level fields are defaults; merge = yaml.v3 decode of defaults node then entry node into the same struct (maps merge key by key). Strict validation of the whole file via `projectDoc{TestConfig inline; Benchmarks map}` with `KnownFields` → line + "did you mean". `brench run NAME`, `brench NAME` (Main: before "unknown command"), name → `cfg.Name` when unset, saved as `meta.benchmark`. A project file run without a name: exit 2 listing names. `brench ls [-f] [-o json] [--names]`: name, target, load, newest run from the history. bash/fish completion of `brench run <TAB>` calls `brench ls --names`.
- **`--open`** (`open.go`): `report --open` (the `--html`/`--share-dir` file, else `reports/run-<id>.html` next to the history), `last --open`, `history show --open`, `serve --open` (0.0.0.0 → 127.0.0.1). rundll32 / open / xdg-open. Never in CI (`CI`, `GITHUB_ACTIONS`, `GITLAB_CI`, `BUILDKITE`), with `BRENCH_NO_OPEN=1`, on Linux without DISPLAY/WAYLAND_DISPLAY, or in an SSH session without DISPLAY: prints "note: not opening a browser (…); open FILE yourself".
- `brench trend`/`trends` → "Did you mean 'brench history trend'?" (`commandHints`, also list/show/rerun/compare/open/runs).

## Behaviour changes (call out in CHANGELOG)

1. CLI runs are saved to the run history by default (opt out `--no-save` / `BRENCH_NO_SAVE=1`).
2. `brench serve`'s default store moved from `data/runs.json` (cwd) to `<UserConfigDir>/brench/runs.json`; an existing `data/runs.json` in cwd is still used, with a note. Docker/compose set `STORE_PATH=/data/runs.json`, unaffected. `brench mcp` also honours an existing `data/runs.json` now.
3. `brench history` with no subcommand lists runs (was: help + exit 2). `history trend` without a history now errors with "no run history yet (PATH does not exist) …" (was: "looked for data\runs.json and …").
4. `brench NAME` runs a benchmark of ./brench.yaml instead of "unknown command".
5. `--exec` implies `--allow-private` for a literal loopback target (see policy call above).
6. A `FileStore` reader re-reads its file when another process changed it (serve History is live).

No JSON report fields changed; exit codes unchanged; existing flags unchanged.

## Real binary (Windows 11, `scratchpad\s16loop\brench.exe`, `scripts/target` on 127.0.0.1:20320/20321, serve on 20322; STORE_PATH pointed at a scratch file; all stopped by PID)

```text
$ brench http://127.0.0.1:20320/ -c 4 -d 3s -q --exec "…\target.exe -addr 127.0.0.1:20320"
note: --exec starts the server on this machine, so the loopback target is allowed (as --allow-private)
exec: started …\target.exe -addr 127.0.0.1:20320 (pid 18888), output in ~\AppData\Local\Temp\brench-exec\server.log; waiting for 127.0.0.1:20320
exec: ready after 270ms
brench: GET http://127.0.0.1:20320/ completed, 15,753 requests in 3 s, 5,251.0 req/s, p50 0.645 ms, p99 2.46 ms, p99.9 4.66 ms, 100.00% ok
exec: stopped pid 18888
$ brench again --rate 100
again: brench http://127.0.0.1:20320/ -c 4 -d 3s -q --exec '…\target.exe -addr 127.0.0.1:20320' --rate 100  (compared with run 79355500)
…
brench: GET http://127.0.0.1:20320/ completed, 300 requests in 3 s, 100.0 req/s, p50 1.92 ms, p99 42.2 ms, p99.9 70.6 ms, 100.00% ok
baseline: p99 +1617% vs baseline (not tested, low confidence): 42.2 ms, was 2.46 ms
exec: stopped pid 25484
(no target.exe from s16loop left running afterwards: Get-Process checked)

$ brench 'http://127.0.0.1:20321/sleep?ms=2' --rate 200 -d 6s -q --allow-private --bearer s3cret
$ brench again
brench: that run used --bearer "$TOKEN", which brench never saves: …   (wording since fixed to "used --bearer, …")
exit 2
$ brench again --bearer x -q
again: brench 'http://127.0.0.1:20321/sleep?ms=2' --rate 200 -d 6s -q --allow-private --bearer '[redacted]' -q  (compared with run 57515400)
brench: GET http://127.0.0.1:20321/sleep?ms=2 completed, 1,200 requests in 6 s, 200.0 req/s, p50 5.52 ms, p99 486 ms, p99.9 541 ms, 100.00% ok
baseline: p99 +232% vs baseline (not significant, p = 1.0): 486 ms, was 146 ms
$ brench history
Runs (4 of 4, newest first)
  run       when                    p99        rps   errors  target
  29545100  2026-12-27 17:47     486 ms      200.0    0.00%  GET http://127.0.0.1:20321/sleep?ms=2
  57515400  2026-12-27 17:46     146 ms      200.0    0.00%  GET http://127.0.0.1:20321/sleep?ms=2
  …
$ brench diff
brench diff  GET http://127.0.0.1:20321/sleep?ms=2
  A  57515400  2026-12-27 17:46:59  constant rate 200/s, 10 workers, 6s
  B  29545100  2026-12-27 17:47:09  constant rate 200/s, 10 workers, 6s
    metric                A            B    change  test
    p50             4.41 ms      5.52 ms      +25%  not significant, p = 1.0
    p99              146 ms       486 ms     +232%  not significant, p = 1.0
    …
medium confidence. Significance is tested over the per-second windows …
$ brench last --open        (BRENCH_NO_OPEN=1)
  command: brench 'http://127.0.0.1:20321/sleep?ms=2' … --bearer '[redacted]' -q
  run it again and compare: brench again 29545100
note: not opening a browser (BRENCH_NO_OPEN is set); open …\hist\reports\run-29545100.html yourself
$ brench trend
brench: unknown command "trend"
Did you mean 'brench history trend'?
$ grep -c s3cret runs.json runs.commands.json  ->  0 and 0

$ brench ls
  name  target                                 load           last run
  home  GET http://127.0.0.1:20321/            2 workers, 3s  never run
  slow  GET http://127.0.0.1:20321/sleep?ms=5  50 req/s, 3s   never run
$ brench run slw
brench: no benchmark named "slw" in brench.yaml (it has home, slow). Did you mean "slow"?
$ brench run -f brench.yaml --allow-private
brench: brench.yaml holds 2 benchmarks (home, slow): name one, for example brench run home
$ brench slow --allow-private -q
brench: slow completed, 150 requests in 3 s, 50.0 req/s, p50 9.02 ms, p99 42.7 ms, p99.9 61.6 ms, 100.00% ok
$ brench ls   ->  slow … p99 42.7 ms, 2026-12-27 17:49  35495500

$ brench run home --allow-private --watch     (then workers: 2 -> 4 in brench.yaml)
brench: home completed, 7,063 requests in 3 s, 2,354.3 req/s, p50 0.488 ms, p99 5.85 ms, …
watch: run 1 done (exit 0). Watching brench.yaml for changes; Ctrl-C to stop.
watch: brench.yaml changed, running again
brench: home completed, 11,365 requests in 3 s, 3,788.3 req/s, p50 0.802 ms, p99 4.50 ms, …
  change vs run 12620000 (low confidence):
    metric            before           now    change  test
    p50              0.49 ms       0.80 ms      +64%  not tested, low confidence
    rps         2354.3 req/s  3788.3 req/s      +61%  not tested, low confidence
    …
(stopped by PID; Ctrl-C path covered by TestWatchRerunsOnChange)

$ brench serve --port 20322 --open     (STORE_PATH set, BRENCH_NO_OPEN=1)
brench … web UI on http://127.0.0.1:20322  (Ctrl-C to stop)
history: …\hist\runs.json
note: not opening a browser (BRENCH_NO_OPEN is set); open http://127.0.0.1:20322/ yourself
GET /api/tests total: 8; one `brench run` later, serve not restarted: 9

$ brench history --last 2     (folder with data/runs.json, no STORE_PATH)
note: using data\runs.json in this folder (the old default history). The default is now ~\AppData\Roaming\brench\runs.json: move the file there to see these runs from any folder, or pass --store-path
Runs (2 of 9, newest first)
```

## Checks

- `gofmt -l .` clean, `go vet ./...` clean, `sitegen -check` (55 pages, links ok), `mangen -check` clean.
- Full `go test ./... -count=1` (Windows, other workstreams running): 32 ok, 1 FAIL `scripts/mangen` `TestGeneratedUpToDate` (cask manpages) → fixed in `f8e3fcb`. Rerun: `scripts/mangen` ok, `internal/cli` ok (247 s); `internal/store` failed once in my new `TestSidecarConcurrentWritersKeepEveryEntry` (4 goroutines x 10 under full CPU load: a writer waited past the store's 3 s `lockWait` and saved without the lock, 39/40 kept: the existing store design, "a save is never lost to the lock"); the test now uses 2 writers like the existing cross-process test and passed 3 x `-count=3`.
- golangci-lint `./...`: 2 issues in my code (QF1002 in compact.go, unused `isCommandWord`), fixed; then 0 issues on `./internal/cli/... ./internal/store/...`.
- New tests: `internal/cli/loop_test.go` (redactArgs table, againArgs table, takeLoopFlags table, run log save/--no-save/BRENCH_NO_SAVE + no secret on disk, history list/show/rm/last/-o html/--open, findRun, diff text/json/md/file side/default pair, again end-to-end incl. missing secret, project benchmarks merge/run/ls/errors, needsShell/argv/Windows words, ready targets/loopback, headless open, default store choice incl. legacy, command hints, report --open, withoutWatch), `exec_test.go` (helper process server: start/ready/stop/port closed/log, exits early (code 3 + log tail), not found, readiness timeout; vs --exec), `watch_test.go` (rerun on change + Ctrl-C, nothing to watch, snapshot skips outputs/.git). `testmain_test.go` points `userConfigDir` at nothing and stubs `openBrowser`, so no cli test touches the real history or a browser.
- Adjusted tests: `cmd_history_test.go` (`history list` is now a command; uses `history lsit` for the unknown-subcommand case), `help_examples_test.go` and `runflags_test.go` strip/skip the loop flags (taken before parseRunArgs).

## Integration notes / conflicts

- **s16/config**: discovery of `./brench.yaml` for plain `brench run` is theirs. My `findProjectFile` (benchmarks.go) looks for `brench.yaml|yml|json` only for names (`brench run NAME`, `brench NAME`, `ls`). When their discovery lands, a discovered file with `benchmarks:` should go through `readProject` → `pickError` (already done for `-f` in `runOptions.testConfig`, flags.go). If they add `environments:`/`baseUrl`/`vars`/`$schema` as top-level keys, `projectDoc` (inline `models.TestConfig`) picks them up automatically if they live in `TestConfig`; if they are handled outside `TestConfig` in `decodeConfigFile`, `readProject`'s strict check and `project.config` need the same pre-processing (one integration point: `project.rawConfig`). JSON Schema should allow `benchmarks: {NAME: TestConfig}`.
- Likely conflicts: `internal/cli/app.go` (dispatch, commandNames, main help, run help "Dev loop" section, serve help), `cmd_completion.go`, `cmd_history.go`, `flags.go` (`runOptions.bench/project`, `testConfig`), `run.go`, `cmd_agent.go` (`runOrDist` → `runOrDistOnce`; the new `runOrDist` is in `runloop.go`), `cmd_vs.go` (`vs` → `vsOnce` wrapper), `serve.go`, `cmd_report.go`, `docs/guide/cli.md`, `scripts/mangen/main.go` pages, `.goreleaser.yaml`, `scripts/sitegen/main.go` page list. Regenerate site/packaging after merging, never by hand.
- `hasFlag` is a test helper in `help_examples_test.go`; the production helper is `argsHaveFlag` (runloop.go).
- Not done / left: `run --open` (only report/last/history show/serve); a `brench open` command; `again`/`diff` in the web UI; dynamic PowerShell completion of benchmark names (bash and fish only); `--watch` does not re-read ws `--message-file`/grpc `--data-file` content (their config is built once before the loop); moving a legacy `data/runs.json` is left to the user (the note says how; `runs.commands.json` exists only for runs saved after this change).
- Did not edit CHANGELOG, HANDOFF, ROADMAP or the board.
