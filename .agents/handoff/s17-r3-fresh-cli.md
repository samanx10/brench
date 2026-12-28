# Sprint 17 round 3: fresh-eyes CLI hunt (`s17/r3-fresh-cli`)

Branch `s17/r3-fresh-cli`, cut from `sprint17` `adfd6f9`. Windows 11, Go 1.27.5, machine shared with four other round-3 builders. Ports 20940-20951 (scripts/target x2, fakellm x2, two `brench agent`s, serve, grpctarget, fakemcp), all stopped by PID. Every binary ran with scratch `APPDATA`/`HOME`/`XDG_CONFIG_HOME` under `brench-research\s17-r3-fresh-cli-bin\home` (deleted at the end).

What I did: README top to bottom, getting-started, recipes, troubleshooting, the four migration guides and the first-benchmark tutorial, pasting the commands against local targets; every troubleshooting message reproduced and compared; quickstart (`--both`); request items (nested keys, uploads, spaces and `~` in paths); `find` alone and with two local TLS agents; MCP over stdio by hand (initialize, tools/list, run_benchmark, get_run, explain_result, check_regression, compare_targets, find_rate, benchmark_llm); `-o` repeated; `again`/`last`/`diff`/`history`; `--exec` and `--watch` (CRLF config in a folder with a space and `~`); named benchmarks with environments, `validate`, `ls`; imports (http with BOM+CRLF, postman, bruno, har, openapi, curl incl. Chrome's "Copy as cURL (cmd)", mcp against fakemcp); `init` and `init ci` (ran the generated brench line); ws, grpc, llm, vs, gate, doctor; serve API; PowerShell 5.1 quoting and completion; ConPTY at 40-80 columns with Ctrl-C (`scripts/ttycheck`). Round 1-2 handoffs checked afterwards: no duplicates.

## Findings

| # | Bug (proved) | Fix | Commit | Test |
|---|---|---|---|---|
| 1 | MCP `get_run`/`explain_result`/`check_regression` refused the 8-char id `brench history list` prints: `no run with id "87529000"` | short id resolves (ambiguous one refused) | `8fb8d29` | `TestGetRunTakesTheShortID` |
| 2 | Docs false at this commit: from-vegeta "no Go library"; from-locust-artillery "no baseUrl/environments/--env-file", "exits 1 only when an SLO fails"; troubleshooting `unknown field "duration"` (it is a key now), old localhost and env-var messages | rewritten from real output | `90c2ad2` | sitegen |
| 3 | `quickstart --both` Run 1 "Same as" printed the URL with `&` unquoted (breaks when pasted); both runs printed `wrote ...\Temp\brench-quickstart-*\closed.json` for files deleted at exit | quoted; temp files not announced | `a95cddc` | `TestQuickstartEndToEnd` |
| 4 | Fixed-rate "Slow tail: p99 is 7.4x p50 (15.8 ms vs 2.14 ms)" under a report whose p99/p50 were 22.2/3.48 ms (it is service time) | "Slow tail: service time p99 is ..." on open runs | `3812dc1` | insights test |
| 5 | README exit-code table: 1 = "an assertion failed" only; `help`/README/cli.md listed only `import har|openapi` | table and lists complete | `c45e104` | help 80-col test |
| 6 | `--watch`: an edit that changed the load (2 -> 10 workers) showed `p50 +2473%` with no word; `diff`/`--baseline` print the "different load" note | note printed under the table | `37fd51b` | `TestWatchRerunsOnChange` |
| 7 | `brench run bench.yaml` (k6 habit) -> `URL "bench.yaml" has no scheme; try https://bench.yaml` | `bench.yaml looks like a config file: brench run -f bench.yaml` (also bare `brench bench.yaml`) | `44d0ef4` | `TestConfigFileWithoutDashF` |
| 8 | Windows: files with a byte order mark refused. PowerShell 5.1 `brench ... --json - > r.json` writes UTF-16; `-Encoding utf8`/Notepad a UTF-8 BOM. `-f`, `report`, `--baseline`, `gate`, `import har/postman` failed with `invalid character '\ufeff'`; a text `--data` file kept the BOM in its first value | new `internal/textenc` (UTF-8 BOM, UTF-16 LE/BE); UTF-16 data file gets a clear error | `d115bad` | `TestReadsFilesWithAByteOrderMark`, `TestLoadDataFileFormats`, textenc |
| 9 | `brench init ci` help: "gitlab, circleci and jenkins install brench with go install" (they use install.sh) | help fixed, man regenerated | `161837b` | mangen |
| 10 | Windows PowerShell 5.1 strips `"` inside args: `-b '{"name":"x"}'` arrives as `{name:x}` and was sent as `application/json`, silently invalid | note: "looks like JSON but is not valid JSON; Windows PowerShell 5.1 drops the double quotes ... write -b '{\"name\":1}' or use --body-file"; FAQ Windows notes | `a196342` | `TestBodyContentType` |
| 11 | `-o r.json --json r.json` wrote twice (`wrote r.json, r.json`); `--json out --md out` left only Markdown, silently | same file once; two formats into one file refused (exit 2) | `601cdb3` | `TestRepeatedOutputWritesEveryFile` |
| 12 | `curl --print-config`, `import har/openapi/mcp` printed `Run it: brench run -f FILE` for a loopback target (exits 2); http/postman/bruno already added `--allow-private` | same rule everywhere | `2d94388` | curl print-config test |
| 13 | `POST /api/tests` / `/api/compare` with a rate and no workers: server filled 10 workers -> engine capped in flight at 10 (drops), CLI/MCP/docs say 1000. README config table said default `workers` | server applies the CLI rule; README fixed | `a7447f8` | `TestCreateTestRateOnlyMaxInFlight` |
| 14 | `brench report vs.json` (Markdown/HTML/posters) headlined "No significant difference at p99" when the verdict was "No winner: B failed 100% of requests" (terminal and `vs --md` said the latter) | failure verdict used, no latency stat line | `480499d` | `TestVsHeadline` |
| 15 | A folder where a file belongs: `-f DIR`, `validate DIR`, `import har/postman/http DIR`, `-b @DIR`, `--body-file`, `--header-file`, `--cacert`, `--data DIR` -> Windows' `read examples: Incorrect function.` | "... is a directory" | `eb03b34` | `TestDirectoryWhereAFileBelongs` |
| 16 | `find` with no passing rate ended "Confirm the verdict with a longer run: brench run URL --rate 1"; a step brench limited twice read "FAIL p99 was 59.7 ms" under "brench itself was the limit" (seen via MCP find_rate on a loaded machine) | no confirm command without a pass; row "FAIL, brench-limited: ..." (text and Markdown) | `379a1f4` | `TestCaveatsWithoutAPassingRate`, `TestRepeatedStep` |
| 17 | Documented `~N` run refs break in default shells: bash/zsh expand `~0` to the cwd (`no such run "C:/Users/..."`), zsh refuses `~1` without a dir stack | `last~N` accepted and documented (help, cli.md, dev-loop.md); an expanded path gets a hint | `359400b` | `TestFindRun` |
| 18 | Windows `--exec 'X=1 ./server'`: sent to `cmd /c`, which has no such form: `'X' is not recognized`, exit 3 | leading NAME=value set by brench on Windows; docs | `8df1ae4`, `a788888` | `TestSplitEnvPrefix`, `TestExecEnvPrefix` |
| 19 | `--header-file` with a BOM: first header sent as `\ufeffAuthorization` (server never saw the token) | decoded | `ddbfe99` | `TestHeaderFileWithAByteOrderMark` |
| 20 | Bruno `.bru` with a BOM: `want a block such as meta {, got "\ufeffheaders {"`; Postman/.http environment files the same | decoded | `e39069b`, `e75c7a3`, `4968b28` | `TestParseBru`, postman golden |

`b647a53` is the lint follow-up (De Morgan).

### Real output after the fixes (brench2.exe, this branch)

```text
$ brench run c.yaml
brench: c.yaml looks like a config file: brench run -f c.yaml
$ brench report u16.json --md -        # written by PowerShell 5.1 Out-File (UTF-16 LE)
### brench: GET http://127.0.0.1:20940/
$ brench "http://127.0.0.1:20940/json?i={{.Data.id}}" --data db.json -n 2 -q --allow-private   # db.json with BOM
brench: GET http://127.0.0.1:20940/json?i={{.Data.id}} completed, 2 requests in 0.01 s, 270.7 req/s, ... 100.00% ok
$ brench import postman shop.postman_collection.json     # BOM + CRLF
# Imported by brench import postman from shop.postman_collection.json: 2 steps, sequence mode.
```

Before: `brench: runb.json: not a brench JSON report: invalid character '\ufeff' looking for beginning of value`, `brench: URL "c.yaml" has no scheme; try https://c.yaml`, `'X' is not recognized as an internal or external command`.

## Behaviour changes (all additive or error-path)

- `-o`/`--json`/... naming one file with two formats is now exit 2 (it silently overwrote before).
- `POST /api/tests` and `/api/compare` without `workers` at a fixed rate get `maxInFlight` 1000 (or MAX_WORKERS) like the CLI; the create response's `config` shows it.
- New run reference `last~N` (and `latest~N`); `~N` still works.
- New note for a JSON-shaped invalid `-b` body (stderr only).
- `find` caveat drops the confirm command when nothing passed; a final brench-limited step row reads `FAIL, brench-limited: ...`.

## Checks

- `gofmt -l .` clean, `go vet ./...` clean, `schemagen -check`, `mangen -check`, `sitegen -check` (179 pages, links ok).
- `golangci-lint run`: 1 issue, **pre-existing at `adfd6f9`**: `internal/insights/insights.go:408 (*ctx).slotWord is unused`. Not mine; delete it or use it when merging (another round-3 branch may add the caller).
- Full `go test ./... -count=1 -timeout 60m` on `b647a53`: all 38 packages ok, exit 0 (no timing flakes this time).

## Not fixed (for the integrator / other owners)

- **web/** none found that needs a web change; the API default (13) is fixed in `internal/server`.
- `brench ls` shows the default environment's target/load next to a "last run" that may have been `-e staging` (different host and rate), without saying which environment ran.
- `find` live table in a terminal narrower than ~80 columns collapses the column padding (`step rate reached p50 ...` single-spaced, rows not aligned); after Ctrl-C the final report omits the steps table.
- `run` header wraps a URL longer than a 40-column terminal (ttycheck 40 cols: 1 wrap); 60+ pass.
- Config `workers: 0`, `durationSeconds: 0`, `timeoutSeconds: 0` silently mean "default" while `duration: 0s` and `-c 0` are refused.
- `brench last -o FILE.html` refused (`-o must be text, json, md or html`) while `run -o` takes file names.
- `-n 1` quiet line prints a throughput (`1 request in under 0.01 s, 572.8 req/s`) that means nothing for one request.
- `brench agent` prints `--agent-token "$BRENCH_AGENT_TOKEN"` (bash syntax) on Windows too.
- `init` writes `minRps: 95              #` (comment column off by one for 2-digit values); `maxInFlight` = rate.
- Baseline/watch tables format rps as `24171.0 req/s` where the report uses `24,171`.

## Integrator notes

- Likely conflicts: `internal/cli/app.go` (help list line), `docs/guide/cli.md`, `docs/guide/troubleshooting.md`, `docs/guide/faq.md`, `README.md`, `internal/cli/cliux_test.go`, `internal/cli/runflags.go` (header-file), `internal/cli/flags.go` (body note, configLike), `internal/server/handlers.go`. Regenerate `site/`, `packaging/man/`, `schema/` rather than hand-merge.
- New package `internal/textenc` (stdlib only) used by cli, gate, importer, loadtest, render.
- I touched non-cli files with small fixes: `internal/server/handlers.go` + `api_compare.go` (13), `internal/render/vs.go` (14), `internal/find/*` (16), `internal/insights/rules.go` (4), `internal/loadtest/data.go` (8, 15), `internal/gate/gate.go`, `internal/importer/{har,postman,bruno,httpfile}.go` (8, 20), `internal/mcp/tools.go` (1).
- `docs/guide/troubleshooting.md` keeps `brench: read -b @missing.json: open missing.json: ...` (unchanged wording for a missing file).
