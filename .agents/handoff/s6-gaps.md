# Handoff: s6-gaps (Sprint 6, import gaps)

Branch `s6/gaps` in `../brench-wt/s6-gaps`, cut from `96a3ef6`. Local commits only, nothing pushed. HAR code (`internal/importer/har*.go`) untouched.

## Landed

| Commit | What |
|---|---|
| `cf4dc8d` | `feat(serve,mcp)`: new package `internal/envexpand` (the CLI's `${env:}` code moved there, same messages). `brench serve --expand-env --env-allow A,B` and `brench mcp --expand-env --env-allow A,B`; a non-allowlisted name is refused without reading the environment; `--expand-env` without `--env-allow` (or the reverse) is a usage error. Default literal. |
| `b4d8464` | `feat(curl)`: `-F`/`--form`/`--form-string` (multipart body, content-derived boundary, `@file`, `<file`, `;type=`, `;filename=`), URL globbing (`[1-10]`, `[01-10]`, `[a-z]`, `[0-10:5]`, `{a,b}`, `-g`, `\[`, IPv6 hosts left alone) into weighted steps (cap 20), `--variable` (`name=`, `name@file`, `%NAME`, `%NAME=default`) and `--expand-<option>` with `trim/json/url/b64/64dec`, `-K`/`--config` (curl config syntax, nested 4 deep). |
| `e9ed157` | `feat(import)`: OpenAPI external `$ref`s (files, JSON pointers, nested, recursive schemas guarded; remote only with `--allow-remote-refs` through `loadtest.NewGuardedClient` + `ValidateTargetURL`, `--allow-private` for private hosts), Swagger 2.0 conversion, schema-based generation (`--seed`, `--no-generate`), urlencoded and multipart bodies. |
| `4ab6521` | `fix(serve,mcp)`: expanded values reach the engine only; API responses, `/results`, list, report.html, websocket final, stored history and MCP results/reports show the placeholders (`envexpand.Save/Restore`, `Server.shownConfigs`). `/api/compare` refuses placeholders while expansion is on. |
| `10c7250` | `fix(mcp)`: `compare_targets` refuses placeholders while expansion is on (its results show targets). |
| `7e175e7` | `docs`: import.md (multipart, globbing, variables, config files, OpenAPI refs/Swagger/generation, serve+mcp section), cli.md, config.md, agents.md, mcp.md, CHANGELOG Unreleased, `site/docs` regenerated. |
| `f2cc202` | `test(import)`: staticcheck SA4000 in the determinism test. |

## Design notes

- The engine has no multipart support (`Body string`), so `-F` and OpenAPI multipart bodies are a raw body with a generated boundary and `multipart/form-data; boundary=...`. The boundary is a hash of the parts, so the same input gives the same config; checked not to occur in any part.
- Generation is on by default (it was "never invent values"): existing goldens `petstore.*`/`inventory` now run with `NoGenerate: true` and are unchanged; `petstore.generated.golden.yaml` shows the new default. Generated values use `math/rand/v2` PCG seeded from `--seed` (default 0); ipv4/ipv6 come from documentation ranges, emails from example.com.
- External refs are inlined at load time; local refs of the root stay lazy (`spec.deref`). Swagger 2.0 is rewritten in place to the OAS3 shape (`components.schemas = definitions`, so `#/definitions/...` still resolves). `produces` becomes `Accept` (JSON preferred).
- `${env:}` in serve: only `POST /api/tests`. Values in URLs can still appear in transport error messages (documented: prefer headers).

## Evidence

- `gofmt -l .` clean; `go vet ./...` clean for windows, linux, darwin; `golangci-lint run ./...` 0 issues (also GOOS=linux for the touched packages).
- `go test ./... -count=1` on Windows: every package ok (cli 91 s, loadtest 63 s, gate 49 s). `go run ./scripts/sitegen -check`: 33 pages up to date, links ok.
- New tests: `internal/envexpand` (allowlist refuses and does not read, field names, ParseAllow), `internal/config` (flag rules), `internal/server/envexpand_test.go` (off by default; non-allowlisted var gives 400 on /api/tests and /api/compare with no value leaked; engine gets the value while create/GET/results/list show the placeholder), `internal/mcp/envexpand_test.go` (refused name, unset name, report file and tool result keep the placeholder), curl (`TestParseCurlForm` parses back with `mime/multipart`, glob, variables, config file, 9 new error cases), OpenAPI goldens `multi.golden.yaml` (3.0 multi-file + recursive schema), `gen31.golden.yaml` (3.1), `swagger2.golden.yaml`, `petstore.generated.golden.yaml`, plus `TestGeneratedValuesAreValid` (50 seeds: uuid v4, date, RFC 3339, email parses, ipv6 parses, bounds, lengths), determinism, remote refs with a fake fetcher, missing file/pointer, `TestRefFetcherRefusesPrivate`, CLI `--seed`/`--no-generate`, `--print-config` with glob and `-F` loads back strictly.
- Manual, real binaries on 127.0.0.1:18560-18562 (target, a small multipart/form-verifying server, serve; all stopped by PID): imported `swagger2.yaml` (`--base-url http://127.0.0.1:18561/v2 --seed 1`, API_KEY/BASIC_AUTH set) ran 6 steps, second run 39,954 requests 100% success (the first run had 259 client-side failures right after the verifier started, the server counted 0 bad bodies); `brench curl -F f=@up.txt -F n=1 'http://127.0.0.1:18561/up/[1-3]'` 20,885 requests, 3 steps, 0 failed; `gen31.yaml` and `multi/openapi.yaml` imports 21,541 and 24,359 requests, 0 failed; `-K k.cfg --variable %TOKEN --expand-header` 6,268 requests, 0 failed. The verifier parsed every multipart/urlencoded body: 151,162 ok, 0 bad. `serve --expand-env` alone: usage error; with `--env-allow TOKEN`: a `${env:SECRET_X}` config got 400 "refused", a `${env:TOKEN}` one ran (that manual check is what found the echo leak fixed in `4ab6521`).

## Files outside the usual area

- `internal/config/config.go` (+ test), `internal/server/{handlers.go,api_compare.go,server.go,websocket.go,envexpand.go}`, `internal/mcp/{server.go,run.go,tools.go}`: the opt-in expansion and placeholder display. `internal/models` untouched.

## Left / ideas

- Not run on the Mac, not run with `-race` (no engine changes; the server change adds a `sync.Map`).
- `brench import openapi` reads only a local spec file; the spec itself as a URL is not supported (refs can be remote).
- Generated arrays of enums may repeat a value (`scopes=read&scopes=read`); `uniqueItems` and `pattern` are not honoured; XML bodies are skipped.
- `-F ;headers=` and `;encoder=` are ignored with a note; binary `-F @file` uploads work for direct runs but make large YAML with `--print-config`.
- The web UI has no switch for `--expand-env` (server flag only).

Status: done
