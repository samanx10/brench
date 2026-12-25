# Handoff: s12-data (Sprint 12, workstream data)

Branch `s12/data` from `sprint11` 423649e. Commits: see `git log sprint11..s12/data`.

## What landed

- **Test data** (`TestConfig.data`, `Step.data`, `models.DataSource` in the new `internal/models/data.go`): CSV (header row), TSV, JSON array of objects (or of values, column `value`), text (column `line`), or inline `rows`. Modes `sequential` (shared atomic cursor, `onEnd: wrap|stop`), `random` (worker rng, repeats with `--seed`), `unique` (each row once, then the run ends), `per-worker` (row = worker index, `workerOffset` in distributed runs). Templates read `{{.Data.col}}`; a step's own data joins the run's row (its columns win). CLI `--data FILE`, `--data-mode M`; config paths are relative to the config file. Loader `internal/loadtest/data.go`: streamed into one `[][]string` table (CSV records share one string), loaded once in `engineSetup` (outside the clock) and handed over with `Engine.SetDataSets`; an engine never reads a data file by itself. `TestDataRowFillDoesNotAllocate` proves 0 allocs per row.
- **Exhaustion**: `Engine.dataExhausted` sets `dataOut`; closed/open/staged loops stop taking iterations, in-flight requests finish, `finish` ends the measured window at `dataOutAt`, status `completed`. `FinalResult.data[]` (`DataReport`: source, mode, rows, columns, used, exhausted, note). Quiet mode prints the note on stderr.
- **Remote safety**: `CheckRemoteConfig` refuses `data.file` (top and steps), caps inline rows at 10,000 / 1 MiB. New `CheckAgentConfig` (agents, 12 MiB, no row cap). Distributed: the CLI loads the file, `InlineDataFiles` turns it into rows (`name` keeps the file name), `PartitionData` deals sequential/unique rows `i % agents` (unique refused when rows < agents) and sets per-worker offsets; capability `dist.CapData = "data1"` (older agents refused). `Partial.Checks`/`Partial.Data` merged by `mergeChecks`/`mergeDataReports`.
- **Redaction**: `RedactData` (called from `RedactProtocol` and `RedactCredentials`, so `--json`, share, serve history, MCP): file base name, `rowCount`, `columns`; inline rows dropped except `public` columns. File values are never stored.
- **Checks** (`TestConfig.check`, `Step.check`, `models.Check`; there were no per-response checks before, only run-level `assertions`, which are unchanged): status (`200`, `2xx`, lists, ranges), header, json path (equals/exists/lt/lte/gt/gte/contains/matches), body contains/notContains/matches, `maxMs`. `contains`/`equals` may be templates. A failed check is not a failed request; no response fails every check. Counted per shard (`checkAcc`), `FinalResult.checks[]` `{step, name, passes, fails}`. CLI `--check KEY=VALUE`. SLO metric `checks` (% passed; not measured without checks). Terminal, Markdown, HTML (`internal/server/report.go`, ui-owned: one table + data notes) and JUnit (one testcase per check) show them. MCP: `data` and `check` arguments, summary carries `checks`/`data`.
- **Extract lists**: `items[*].id` gives a `[]string`; `{{index .Vars.ids 0}}`, `{{len .Vars.ids}}`, `randItem` picks from a single list argument. Extract and checks share one JSON decode (`jsonCache`).
- **Example**: `examples/data-login.yaml` + `examples/data/users.csv` against `scripts/sessionapp` (login form CSRF, sign in as the CSV user, create, list, open a random item). `scripts/sessionapp` gained `App.Logins()`; `TestCSVUsersLogIn` runs the example with `--data-mode unique` and proves each of the 8 users signed in exactly once, all checks pass, `--slo checks>=100%` met, no user name/password/path in the JSON.
- Docs: config.md "Test data" and "Checks" (+ field tables, templates, extract lists), cli.md "Test data and checks" + `checks` SLO metric, recipes.md "Log in as many users from a CSV file", report-schema.md (`data`, `check`, result `checks`, `data`, step fields, SLO `checks`), examples/README.md; site regenerated.

## Contract (models) changes, all additive

`TestConfig.Data`, `TestConfig.Check`, `Step.Data`, `Step.Check`, `FinalResult.Checks`, `FinalResult.Data`; new types `DataSource`, `Check`, `Text` (string that JSON may write as a number/list), `CheckStat`, `DataReport` and the `Data*` constants. Documented in docs/report-schema.md. For **metrics**: per-check counters are `FinalResult.Checks` (and `Partial.Checks`), ready for a Prometheus/OTLP `checks` metric. For **ci**: the step summary can render `checks` like the Markdown table.

## Files outside the usual ownership

`internal/models/*` (contract), `docs/report-schema.md`, `internal/server/report.go` (ui: Checks table), `internal/mcp/*`, `internal/dist/*`, `internal/slo/slo.go`, `scripts/sessionapp/main.go`.

## Evidence

- Real run: sessionapp on 127.0.0.1:19440, `brench run -f data-login.yaml -d 5s --slo 'checks>99%'`: 37,080 requests (5 steps x 7,416), 0 failed, 11 checks all 100%, users.csv 8 rows 7,416 used, exit 0; no user name or password in the JSON. `--data-mode unique`: 40 requests, ends in 0.02 s, completed.
- Tests: `internal/loadtest/data_test.go` (order and wrap, stop, unique under constant-rate, seeded random, per-worker, URL/header/body + step data, 0 allocs, file formats and errors, engine refuses unloaded files, validation, remote refusals and caps, redaction, partitioning, extract lists, check counts and SLO, network errors); `internal/dist/data_dist_test.go` (unique across two in-process agents: 41 rows each once, merged checks/data; per-worker offsets; refusals); `internal/cli/data_test.go` (flags, outputs incl. JUnit/Markdown, config-relative path, usage errors, distributed run over two TLS agents sends rows not the file).
- Not run: `-race` (Windows box without a C toolchain); run `go test -race ./internal/loadtest ./internal/dist -run 'Data|Check'` in the Linux container.

## Left / notes

- `public` only affects inline rows; a file's values are never stored (documented).
- Warmup iterations take rows (documented). `-n` in sequence mode counts iterations (unchanged behaviour).
- Distributed sequential data with fewer rows than agents gives each agent one (shared) row; per-worker offsets with worker *stages* use the stage peak per agent (edge case, not tested).
- Web UI has no fields for data/checks yet (API takes them).
