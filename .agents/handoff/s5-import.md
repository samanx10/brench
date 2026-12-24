# Handoff: s5-import (Sprint 5, import)

Status: done

Branch `s5/import` in `../brench-wt/s5-import`, cut from `dbc9a15`. Local commits only, nothing pushed.

## Landed

| Commit | What |
|---|---|
| `3a45745` | `feat(cli)`: `${env:NAME}` placeholders in config files (`url`, `headers`, `body`, top level and every step), `$${env:` escape, unset or empty = exit 2. `LoadConfigFileEnv(path, getenv)`; `LoadConfigFile` wraps it with `os.Getenv`. run, vs, gate and `run --agents` all load files through it. |
| `39265b8` | `feat(cli)`: `brench curl` and `brench import har|openapi`. New package `internal/importer` (shell splitter for POSIX and cmd/MS-CRT quoting, curl parser, HAR and OpenAPI importers, secret placeholders, YAML writer). `internal/cli/cmd_import.go`. E2E test in `scripts/target/import_e2e_test.go`. |
| `2fc7291` | `docs`: `docs/guide/import.md`, CLI reference sections, config.md secrets section, getting-started and README quickstart lines, guide index, CHANGELOG Unreleased, sitegen page entry, regenerated `site/docs/`. |

## Design notes

- `brench curl`: run flags before `--` (or before the word `curl`); after it, curl args with or without `curl`/`curl.exe`. A single argument containing whitespace is split as a pasted command; `-` reads stdin. The request becomes `App.baseConfig`, which `run` and `runDist` copy into `runOptions.base`; `testConfig` uses it in place of a config file, so every run flag (including `--agents`, `--share-dir`) works and flags still override. A URL or `-f` among the run flags is a usage error.
- Unknown curl options are an error with "did you mean", because a value-taking unknown would be read as the URL. Output/transport options are ignored (notes for `-k`, `--compressed`, `-L`, `--http2/3`, auth types). `-F`, `-T`, `-K`, `--next`, `--variable` are refused.
- Secrets: header names as in `cli.sensitiveHeader` plus csrf/xsrf; query/form/JSON field names with a stricter list (`token`, `password`, `api_key`, `key`, `signature`, ...). Same value = same variable; different values get `_2`. Authorization keeps its scheme (`Bearer ${env:TOKEN}`, `Basic ${env:BASIC_AUTH}`).
- HAR: sequence by default, sorted by `startedDateTime`; think time = next start - (this start + time), clamped to 0..60000. Static by `_resourceType`, MIME or extension. CORS preflights, `data:`/`blob:` and bodies over 1 MiB skipped and listed. Dedupe by method+URL+body (weighted mode: count becomes the weight). Browser-only headers dropped (`--keep-browser-headers`). More than 20 steps: first 20 kept, the rest listed.
- OpenAPI: parsed with yaml.v3 into an order-preserving tree (JSON works, tab-indented JSON fixture included). Local `$ref` only. Values never invented: ops that cannot be filled are skipped with the `--param` to add. Security schemes become placeholders; spec examples are escaped, not redacted.
- Generated configs set `workers: 10`, `durationSeconds: 30`.

## Evidence

- `gofmt -l .` clean, `go vet ./...` clean.
- `go test ./... -count=1`: all packages ok on Windows (cli 154 s, gate 178 s), then `go test ./internal/importer ./internal/cli ./scripts/sitegen ./scripts/target -count=1` ok after the site regen.
- Tests: `internal/importer/curl_test.go` (31 real-world commands incl. Chrome bash/cmd, Firefox POSIX/Windows, `$'...'`, `'\''`, `^&`, `%^`, `^` newlines, CRLF continuations; 11 error cases), golden tests for HAR (3 variants) and OpenAPI (petstore 3.0 YAML, inventory 3.1 JSON) in `internal/importer/testdata/` (`go test ./internal/importer -update` rewrites them), CLI tests in `internal/cli/cmd_import_test.go` and `configfile_env_test.go`, and `TestImportedConfigsRunAgainstTarget` (HAR and OpenAPI imports plus `brench curl` run against the `scripts/target` handler; every step answered, no secret in reports).
- `go run ./scripts/sitegen -check`: 33 pages up to date, links ok.
- Manual, real binaries, target on 127.0.0.1:18420 (stopped by PID afterwards): `brench curl -c 20 -d 3s --allow-private -- 'curl ^"http://127.0.0.1:18420/json^" ... --compressed'` gave 100,851 requests, 100% success, note about `--compressed`. `brench import har manual.har -o manual.yaml` then `brench run -f manual.yaml` without TOKEN: exit 2 naming `scenario.steps[1].headers.Authorization`; with `TOKEN` set: 3 steps x 105 requests, 0 failed, secret absent from `--json` output.

## Files outside the usual cli area

- `scripts/sitegen/main.go`: one page entry for `docs/guide/import.md`.
- `scripts/target/import_e2e_test.go`: new test (imports `internal/cli` from the target package so it can use the real handler).
- `site/docs/*`: regenerated (every page's nav gained the Import link).

## Left / ideas

- Not on the Mac yet and not run with `-race` (no engine changes).
- HAR: no automatic `extract` chaining (detect a token in a response and reuse it in later steps); users add `extract` by hand.
- OpenAPI: no external `$ref`s, no schema-based value generation, no multipart bodies; Swagger 2.0 refused.
- curl: `-F` multipart, globbing (`[1-3]`, `{a,b}`), `--variable` and `-K` not supported. cmd-mode splitting removes every caret, including inside real double quotes (browsers never emit that).
- `${env:...}` is filled by the CLI only; `brench serve` / `brench mcp` take configs verbatim (documented).
