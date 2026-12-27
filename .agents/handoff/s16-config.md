# Sprint 16 — config workstream (s16/config)

Branch `s16/config`, cut from `sprint15` @ 9cc6310. Worktree `~\dev\brench-wt\s16-config`.

## Commits

| SHA | What |
|---|---|
| 918ec8b | `brench run` (and `gate`, `run --agents`) with no URL and no `-f` uses `./brench.yaml` (then `brench.yml`, `brench.json`) and says so on stderr; `-f -` reads the config from stdin (JSON if it starts with `{`) |
| ad0a366 | `${env:NAME:-default}` and `${env:NAME:?message}` (internal/envexpand; a default never overrides a serve/MCP allowlist refusal) |
| 5a5180e | Config-file-only keys: `environments:` + `-e/--env NAME`, `--env-file FILE` (dotenv, opt-in, env wins, values never printed), `baseUrl`, `vars`, `duration`/`warmup`/`rampUp`/`timeout` as Go durations, `allowPrivate: true`, `$schema`; `BRENCH_ALLOW_PRIVATE=1`; `brench run --dry-run` (text and `-o json`) |
| f90afd1 | `brench validate [FILE...]` (`-e`, `--env-file`, `--allow-missing-env`, `-o json`): checks the top level and every environment; line-numbered errors with did-you-mean; exit 0/2 |
| 437ab80 | JSON Schema from the config types: `internal/cli/schema.go` (`ConfigSchema`), `scripts/schemagen` (+ `-check`, + test), committed `schema/brench.schema.json`, `brench schema`, the `# yaml-language-server: $schema=...` first line in `init`, `import` and `curl --print-config` output, CI step in `.github/workflows/ci.yml` (site job), `make schema`, `.goreleaser.yaml` man pages for validate/schema |
| f56ea11 | `brench run --once` (alias `--debug`, `--body-limit N`) and `brench probe URL` (= `run --once`): one request or one pass through the scenario steps, curl -v style output with redacted headers, bodies, timings (DNS/connect/TLS/TTFB/total), extracted values, missing extracts, checks, 401/403 hint; `-o json`; exit 1 on a failed check or no response. Engine side: new `internal/loadtest/probe.go` (`Engine.Probe`) |

## Design notes (read before integrating)

- **No contract change.** `internal/models` is untouched. The file-only keys live in `internal/cli/configdoc.go`: `configDoc{ $schema, configLayer (inline), environments map[string]configLayer }`, `configLayer{ baseUrl, vars, duration, warmup, rampUp, timeout, allowPrivate, models.TestConfig (inline) }`. They are resolved at load time (`resolveDoc`), so the engine, API, reports and stored history never see them.
- **Environments** merge at the yaml.Node level (`withEnvironment`): mappings merge key by key, scalars and lists are replaced; a `duration` in an env removes the top level's `durationSeconds` and vice versa. Strict decoding runs on the original file first, so errors inside an environment keep their line numbers.
- **vars** are filled at load time by rewriting the parsed template tree (`substituteVars`): `{{.Vars.x}}` becomes a string literal; an action that is only the literal becomes text (URL-escaped by part exactly like the engine's urlescape.go). A var may not share a name with an extract. Vars never touch scheme/host/port: `baseUrl` refuses `{{`, and a template before the path is still refused by the engine.
- **baseUrl** may use `${env:}` (load-time literal), must be absolute http/https/ws/wss with no query. A path-only url without baseUrl gets "add baseUrl" advice.
- **allowPrivate in a config** is CLI-only (serve/MCP/agents never read configDoc), printed as a note at run time and in `--dry-run`. `BRENCH_ALLOW_PRIVATE` was added in `internal/config` next to `ALLOW_PRIVATE` (either one turns it on; also affects `brench serve`, like ALLOW_PRIVATE).
- **Discovery** is one function: `(*runOptions).discoverConfig()` in `internal/cli/flags.go`, called from `run`, `runDist` and `gateRuns`. Not used by `vs` (it always names two URLs; a found file would silently change the comparison). The config loading entry is `(runOptions).loadConfig` (flags.go), which handles `-` (stdin), `-e` and `--env-file`.
- **`--once` engine code**: `internal/loadtest/probe.go` is a new file in the engine package (engine-owned). It reuses the plan, request builder, templates, data rows, extract and checks, and the same guarded client (private-address dialer guard, transport options, TLS). It never touches the hot path. Please have the engine owner glance at it.
- **validate** treats private targets as allowed (nothing is sent) and lists every missing `${env:NAME}` in one error; `--allow-missing-env` checks with a stand-in value.

## Behaviour changes to call out

- `brench run` with no URL now runs `./brench.yaml` if present (before: "missing URL"). Same for `brench gate` and `run --agents`.
- `duration`, `warmup`, `timeout`, `rampUp`, `baseUrl`, `vars`, `environments`, `allowPrivate`, `$schema` are now valid top-level keys (were "unknown field"). `configfile_errors_test.go` case a.yaml changed from `duration:` to `concurrency:` accordingly.
- `init`, `import` and `curl --print-config` output now starts with the `# yaml-language-server` line (cmd_init_test updated).
- The unset-variable error now ends with "(or give a default: ${env:NAME:-value})".

## For the integrator (likely conflicts)

- `internal/cli/app.go` (dispatch, commandNames, helpTopic, mainHelp, runHelp lines for -f/-e/--env-file/--dry-run/--once/--body-limit/--allow-private), `internal/cli/cmd_completion.go` (commandHelp: validate, schema, probe), `scripts/mangen/main.go` (pages: probe, validate, schema), `.goreleaser.yaml` (man pages), `docs/guide/cli.md`, `docs/guide/config.md`, `internal/cli/flags.go` (runOptions fields + flags), `internal/cli/run.go` (discovery, dry-run and once hooks), `cmd_import.go` (one line: modeline prepend), `cmd_init.go` (one line). Regenerate `packaging/` (mangen), `site/docs` (sitegen) and `schema/` (schemagen) after merging.
- **s16/loop named benchmarks**: (1) the schema must gain `benchmarks` (map name -> TestConfig/configLayer). I did not add it here because the key is decoded on the loop branch; after merging, add a `Benchmarks map[string]configLayer` (or loop's type) field to `configDoc` and rerun schemagen. (2) Discovery is only `discoverConfig()`; route a found file with `benchmarks:` through loop's `readProject`/`pickError` the same way `-f` is. (3) Top-level keys handled outside `models.TestConfig` that loop's `project.rawConfig` must also handle: `$schema`, `baseUrl`, `vars`, `environments`, `duration`, `warmup`, `rampUp`, `timeout`, `allowPrivate`. Simplest: have loop decode each benchmark through `decodeDoc`/`resolveDoc` (configdoc.go).
- Schema/YAML asymmetry: `models.Text` (check `status`, `equals`) takes a list only in JSON; YAML `status: [200, 201]` fails to decode. The schema allows arrays (valid for JSON). A `UnmarshalYAML` on `models.Text` (contract owner) would remove the asymmetry.
- SchemaStore PR (fileMatch `brench.yaml`, `*.brench.yaml`) not sent: it needs the schema on `main` first.

## Coordinator follow-ups handled

- UX audit #5: `brench probe URL [request flags]` (thin alias of `run --once`, same code).
- #13: `duration: 30s` (and `warmup`, `rampUp`, `timeout`) accepted alongside the `*Seconds` keys; both forms of one key is an error.
- #10: `allowPrivate: true` in a config (explicit, noted at run time, shown by `--dry-run`); `BRENCH_ALLOW_PRIVATE=1|true` accepted alongside `ALLOW_PRIVATE`.

## Real binary output (Windows, target = scripts/target on 127.0.0.1:20300)

```text
$ brench run -e local -q
note: using brench.yaml from this folder (-f FILE picks another config)
note: allowPrivate: true in brench.yaml: loopback and private targets are allowed (only ones you own)
brench: scenario (2 steps) completed, 6,398 requests in 2 s, 3,199.0 req/s, p50 0.254 ms, p99 3.77 ms, p99.9 15.8 ms, 100.00% ok
exit 0

$ printf "url: http://127.0.0.1:20300/json\nduration: 1s\nworkers: 1\n" | brench run -f - --allow-private -q
brench: GET http://127.0.0.1:20300/json completed, 477 requests in 1 s, 477.0 req/s, p50 0.207 ms, p99 27.2 ms, p99.9 56.7 ms, 100.00% ok
exit 0

$ brench run -f b2.yaml --env-file staging.env --dry-run
brench dry run: the plan, nothing sent
  config       b2.yaml
  env file     staging.env
  load         constant rate, 50 req/s for 60s, at most 1000 in flight (latency counts from each intended send), after 5s of warmup (not counted); timeout 10s per request
  request      POST https://api.example.com/orders?api_key=redacted
                 Accept: application/json
                 X-Api-Token: [redacted]
                 body {"token":"${env:TOKEN}","n":1}
  checks       status is 2xx
  slo          p99<200ms
  safety       public targets only (--allow-private to reach your own machine)
Nothing was sent. Drop --dry-run to run it, or use --once to send one request and see the response.
exit 0

$ brench validate bad.yaml brench.yaml
error bad.yaml:2: unknown field "worker" (did you mean "workers"?)
ok    brench.yaml
ok    brench.yaml (-e local)
exit 2

$ brench validate b2.yaml --allow-missing-env
ok    b2.yaml
warn  b2.yaml: not set, checked with a stand-in value: TOKEN
exit 0

$ brench probe http://127.0.0.1:20300/json --allow-private --check status=200 --check contains=nope
> GET http://127.0.0.1:20300/json
> User-Agent: brench/v0.0.0-20261227133100-437ab80b1c81+dirty
< HTTP/1.1 200 OK
< Content-Length: 31
< Content-Type: application/json
< Date: Sun, 27 Dec 2026 13:36:04 GMT
<
< {"id": 6279, "token": "t-6279"}
  timing   connect 6.35 ms  ttfb 17.5 ms  total 17.5 ms  (new connection)
  check    pass  status is 200
  check    FAIL  body contains "nope"
Nothing was recorded. Drop --once to run the load test.
exit 1

$ brench init https://api.example.com/health -y -o - | head -3
# yaml-language-server: $schema=https://raw.githubusercontent.com/samanx10/brench/main/schema/brench.schema.json
# Made by `brench init`. Every field is explained in docs/guide/config.md.
# Run it:
$ brench schema | head -4
{
  "$id": "https://raw.githubusercontent.com/samanx10/brench/main/schema/brench.schema.json",
  "$schema": "http://json-schema.org/draft-07/schema#",
  "additionalProperties": false,
```

## Tests

New: `configdiscover_test.go`, `configdoc_test.go`, `plan_test.go`, `cmd_validate_test.go`, `schema_test.go` (includes a small JSON Schema evaluator: every `examples/*.yaml|json` and an imported config validate; typos/enums/bad durations are refused), `once_test.go`, `scripts/schemagen/main_test.go`, envexpand and config tests. Results: see "Checks" below.

## Checks

- `gofmt -l .`: empty
- `go vet ./...`: ok
- `go test ./... -count=1`: all packages ok (Windows, Go 1.27.5)
- `golangci-lint run` on internal/cli, internal/loadtest, internal/envexpand, internal/config, scripts/schemagen: 0 issues
- `go run ./scripts/sitegen -check`, `go run ./scripts/mangen -check`, `go run ./scripts/schemagen -check`: ok

## Left / ideas

- `brench validate` does not yet warn about `{{.Vars.x}}` that no step extracts and no var defines.
- Web UI "Send once" button and an MCP `probe_request` tool could reuse `Engine.Probe`.
- `envFile:` key inside the config (relative to the file) was not added: only the explicit `--env-file` flag, per the brief.
