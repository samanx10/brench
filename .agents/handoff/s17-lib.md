# Sprint 17: lib (Go library, validate, config loading and dev-loop bugs)

Branch `s17/lib`, cut from `sprint17` (124883c). Worktree `~\dev\brench-wt\s17-lib`. Ports used: 20681-20685 (python test servers, all stopped).

## Commits

| SHA | What |
|---|---|
| 9815d98 | feat(bench): `Options.Steps/Sequence/Cookies` + `bench.Step`, `Result.Steps`; template typos refused before the run (`loadtest.CheckTemplates`, as brench run); `bench.LoadFile(path, FileOptions{Env, EnvFile, Benchmark, Getenv, NoWarmup})`; `brenchtest.Steps`, `Sequence`, `RunFile`. New `internal/cli/libfile.go` (`cli.LoadFileRun`), two small `runOptions` fields in flags.go. Docs: go-library.md |
| c47c8ef | test(bench): `TestAPI` + `bench/testdata/api.txt` (API snapshot of bench and bench/brenchtest) |
| 0fd9b11 | fix(engine): a `{{.Vars.x}}` no *earlier* step extracts is refused (exit 2, run and validate) |
| 2b6ab8d | test(cli): every config in examples/ and the docs' yaml/json blocks loads and fits the schema; fixed the recipe it caught |
| 303e4c4 | fix(cli): a var in a url that baseUrl completes is escaped |
| bf1e438 | fix(cli): `--watch` watches --env-file, step data files, TLS files |
| 4902834 | fix(cli): dry run "1 worker" |
| 10c5c57 | fix(cli): `validate -e NAME` needs only that environment's `${env:}` values |
| 00df5a1 | fix(cli): `brench ls` last run is per project file; `ls -f F` says `brench run -f F NAME` |
| caf6653 | fix(cli): YAML aliases and `<<:` merge keys work in environments and benchmarks |
| a88adf4 | fix(cli): YAML fraction in an integer field is an error (was truncated) |
| f51d37d | fix(cli): a number of seconds may have a fraction (`-d 1.5`, `duration: 1.5`) |
| 404f6ab | test(cli): schema and loader agree on fractions |
| 3265976 | fix(schema): `propertyNames` for vars and benchmark names |
| 6248f9d | fix(cli): `--exec` default log is `brench-exec/server-PID.log` |

## Library design (read before reviewing)

- `bench` imports `internal/cli` for `LoadFileRun`: the file goes through exactly `runOptions.testConfig` + `engineSetup`, so environments, vars, baseUrl, env file, named benchmarks, durations, relative paths, data/TLS files and CLI defaults match `brench run -f`. Binary cost for a library user measured at about +2 MB (24.4 MB -> 26.4 MB for a trivial program); `internal/cli`'s only `init` registers MCP backends (no side effects).
- `LoadFile` returns `Options` with every exported field zero plus a hidden file reference; a field the caller sets acts as the matching flag (`Rate` = `--rate`, `Duration` = `-d`, `Headers` = `-H`, `Checks` added, `SLO` replaces, `Steps` replace the scenario, `TLSConfig` replaces tls, `Requests` = `-n`). `LoadFile` checks the file (private targets judged at `Run`, so `AllowPrivate` can be set after). The file is read again at `Run`.
- Limits for file runs are the library defaults: `ALLOW_PRIVATE`/`MAX_*` in the environment are not read (new `runOptions.limitsEnv`); `allowPrivate: true` in the file is honoured.
- `Compare` refuses a loaded file or `Steps` (one request shape for A and B).
- `brenchtest.RunFile`: a loopback target needs `AllowPrivate()` or `allowPrivate: true` (as `run -f`); `-short` caps at 1s and drops the file's warmup (`FileOptions.NoWarmup` = `--warmup 0`).
- API check: `go test ./bench` runs `TestAPI` (AST listing, offline, deterministic, no ci.yml change). Removed/changed lines fail as a semver break; additions fail until `go test ./bench -run TestAPI -update`. `RaceEnabled` appears twice (both build-tag files), by design.

## Bugs found and fixed (each proved first)

1. **Sequence scenario sent `<no value>` on every request** of a step whose `{{.Vars.x}}` only a later step extracts; validate said ok. Base binary, 1 s run: `"GET /a?t=%3Cno+value%3E": 1937` of 1937 step-0 requests, exit 0. Now exit 2 for run and validate:
   `error seq.yaml: scenario step 0 (GET /a): {{.Vars.token}} in the URL: no earlier step extracts "token" (step 1 (GET /login) does, after this one; sequence mode starts each iteration with no values), so it would send "<no value>": move that step before this one, or mark it once: true`. Also refused: weighted step using a value only it extracts; once steps out of order. (Board item "validate does not warn about {{.Vars.x}}": validate already errored when *no* step extracts it, via engineSetup; this was the remaining case. It is an error, not a warning, because the run fails too.)
2. **Var not escaped in a relative url**: `baseUrl: .../v1`, `url: items/{{.Vars.q}}?q={{.Vars.q}}`, q=`a&b c/d`. Base: `GET .../v1/items/a&b%20c/d?q=a&b c/d`; now `.../v1/items/a&b%20c%2Fd?q=a%26b+c%2Fd` (vars were filled before baseUrl was joined).
3. **`validate -e staging` failed on prod's secret**: base `not set in your environment: PROD_TOKEN, STAGING_TOKEN` while `run -e staging` worked; now `ok    envs.yaml (-e staging)` with STAGING_TOKEN set. Each unit reports only the variables its resolved config uses (comments no longer count).
4. **`brench ls` showed another project's last run** for a same-named benchmark (history is shared). Run log gains `project` (absolute project file); older entries fall back to name + target.
5. **YAML aliases**: `headers: *h` in an environment/benchmark failed `unknown anchor 'h' referenced`; an environment written as an alias (`e3: *e2`) was ignored silently (base: `10 workers`, now `6 workers`).
6. **YAML fractions truncated**: `workers: 1.5` ran 1 worker (`requestsPerSecond: 2.9` -> 2, `durationSeconds: 3.7` -> 3); JSON refused. Now `line 2: "1.5" should be a whole number`.
7. **`duration: 1.5` / `-d 1.5` refused** though schema and docs say "a number of seconds". Now 2s (rounded up, with the usual note for -d).
8. **`--watch` missed inputs**: --env-file, step `data:` files and TLS files did not trigger a rerun.
9. **Concurrent `--exec` runs shared `brench-exec/server.log`**: two runs at once, the file held 37 lines of server A among 761 of B (A's log truncated). Default is now `server-PID.log` (`server-a-PID.log`/`server-b-PID.log` for vs).
10. **Docs recipe not valid YAML** (`headers: {Authorization: Bearer {{.Vars.token}}}` in recipes.md, found by the new docs test).
11. Schema took var names and benchmark names brench refuses (now `propertyNames`); `ls -f F` hint lacked `-f F`; dry run "1 workers".

## Behaviour changes to call out
- Runs that used to send `<no value>` in sequence scenarios now exit 2 (bug 1).
- YAML configs with a fraction in an integer field now fail to load (were truncated).
- `-d 1.5`, `--timeout 0.5` etc. are accepted (were usage errors).
- Default `--exec` log file name has the brench PID in it (docs, help, man page updated).
- Run log entries carry `project` for named runs (local file, `runs.commands.json`).

## Real output samples
```
$ brench validate envs.yaml -e staging          (STAGING_TOKEN set, PROD_TOKEN not)
ok    envs.yaml (-e staging)
$ brench run -f w.yaml --dry-run                 (workers: 1.5)
brench: config file w.yaml: line 2: "1.5" should be a whole number
$ brench run -f anc4.yaml -e e3 --dry-run | grep load    (e3: *e2, e2 has workers: 6)
  load         closed loop, 6 workers for 10s; timeout 10s per request
$ brench run -f sc.yaml --once      (once login + item with {{.Vars.token}}, vars tenant)
== step 1 of 2: login ... extract  token = t-1
== step 2 of 2: item  > GET http://127.0.0.1:20681/t/acme/items  > Authorization: [redacted] ...
```

## Tests and checks
- New tests: bench `TestRunSteps`, `TestStepsErrors`, `TestStepThinkTimeRoundsUp`, `TestLoadFileProject`, `TestLoadFileOverridesAndDataPaths`, `TestLoadFileErrors`, `TestLoadFileCompareRefused`, `TestLoadFileIgnoresLimitsEnv`, `TestAPI`, `ExampleOptions_steps`, `ExampleLoadFile`; brenchtest `TestRunSteps`, `TestRunFile`, `TestShortenFile`; loadtest `TestCheckTemplates` cases; cli `TestDocsConfigsLoadAndMatchSchema` (50 configs), `TestAnchorsInEnvironmentsAndBenchmarks`, `TestValidateEnvironmentNeedsOnlyItsSecrets`, validate cases, `TestWatchTargetsCoverWhatTheRunReads`, `TestSchemaAndLoaderAgreeOnNumbers`, `TestExecLogPathPerProcess`, `TestDryRunOneWorker`, ls cross-project case, BaseURL/parseSeconds cases.
- `gofmt -l .` empty, `go vet ./...` ok, `golangci-lint run ./bench/... ./internal/cli/... ./internal/loadtest/...` 0 issues, `sitegen -check`, `mangen -check`, `schemagen -check` ok.
- Full `go test ./... -count=1` (first pass, before the last six commits): 36 ok, 1 FAIL `bench/brenchtest TestCompareHandlers` (known timing flake on a loaded box; ok alone, 16 s). Final pass on 6248f9d (all fixes): 37 packages ok, 0 FAIL.
- Not run: `-race` (no gcc on Windows). The library changes add no shared state.

## Found, not fixed (owners / decisions)
- `-d 0` / `duration: 0s` / `timeout: 0s` silently mean the default (10s); arguably should be refused.
- Error text for config durations names the flag form (`(--duration/-d, durationSeconds in a config file)`) even when the file used `duration:`.
- No place for YAML anchors that are not config keys (compose-style `x-` keys are refused as unknown fields).
- Schema stricter than the YAML loader: `allowPrivate: yes` and numeric header/var values (`X-Version: 2`) load in YAML but the schema flags them (they are refused in JSON configs, so the schema is right for JSON).
- `vars` are not filled into `websocket.message` or `grpc.data` (docs do not claim it).
- `again` echoes a flag given twice when the saved command and the override both have it (`... -q ... -q`): cosmetic.
- `lenientConfig` (ls) shows a relative url without its baseUrl when baseUrl uses an unset `${env:}`.

## Integrator notes
- Likely conflicts: `internal/cli/flags.go` (two fields + 6 lines in testConfig and parseSeconds), `internal/cli/app.go` (one App field, the --exec-log help line), `internal/cli/configdoc.go`, `cmd_validate.go`, `cmd_ls.go`, `watch.go`, `exec.go`, `internal/loadtest/tmplcheck.go` (engine-owned: new `checkVarOrder`). Regenerate `packaging/` (mangen), `site/` (sitegen), `schema/` (schemagen) rather than hand-merging.
- If another branch adds an exported name to `bench` or `bench/brenchtest`, rerun `go test ./bench -run TestAPI -update` after merging.
- CHANGELOG lines worth adding: Added (bench Steps, LoadFile, brenchtest RunFile/Steps, API snapshot test), Fixed (bugs 1-11), Behaviour changes (above).
