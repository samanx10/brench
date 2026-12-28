# Sprint 17 round 2 handoff: import (branch s17/r2-import)

Cut from `sprint17` c6feee3, merged `sprint17` fe83900 (includes e537c60) in acbb824. Windows 11, Go 1.27.5. Not pushed. Ports: 20840 (logging echo target, stopped by PID). Binaries only in `brench-research/s17-r2-import-bin/`.

## Commits

| Commit | What |
|---|---|
| 28747eb | fix(import): HAR leaves out status-0 (blocked/aborted), memory/disk-cache, service-worker and WebSocket entries, each listed with its reason; Chrome's `preflight` resource type counts as a preflight; new `--keep-preflight`, `--keep-failed`, `--keep-cached` |
| 207e1c9 | fix(curl): `-F 'f=@"a;b.txt"'` (quoted name), `;type=text/plain;charset=utf-8` (was "unknown option"), quoted `;filename=`; an uploaded file's `{{` is sent as written (was run as a template) |
| f307af9 | fix(run): `--print-curl` prints uploads as `-F name=@path;type=T` + `--form-string` fields (was the whole multipart body, NUL bytes included, in `--data-raw`) and `-b @file`/`--body-file` as `--data-binary @file`; the template note no longer fires on an upload's escaped `{{` |
| 81257b4 | fix(import): camelCase keeps its word break in env names (`adminToken` -> `ADMIN_TOKEN`, `APIKey` -> `API_KEY`), in every importer and in `--print-curl`'s shell variables (one function, `importer.EnvName`) |
| 066b1b2 | docs(import): mcp.go comment and import.md: the result check is a pattern for cost and for results cut at the body limit, not because json checks cannot read SSE |
| c645ccb | fix(server): `GET /api/tests?limit=500` answered 50; now 200 (the documented maximum); same for `/api/compare` and `/api/llm` |
| 57ce1b4 | fix(run): `--body-file logo.png` / `-b @blob.bin` was sent as `text/plain; charset=utf-8`; now the extension's type (`image/png`) or `application/octet-stream` for non-UTF-8 |
| 45dabcc | fix(import): Postman/Bruno urlencoded value with `&`/`=` split into two fields; a URL with a space or non-ASCII (`?q=ada lovelace`) went out as a broken request line (failed request), now %-encoded outside `{{ }}`/`${env:}`; Postman OAuth 2.0 `headerPrefix` and `addTokenTo: queryParams` |
| c51110b | fix(import): OpenAPI non-exploded arrays `tags=small%2Cfriendly` -> `tags=small,friendly`; pipe/space delimiters; path arrays `3,4`; Swagger `collectionFormat: multi` sent one comma value (now `x=a&x=b`), `ssv`/`pipes` mapped |
| d9ed734 | fix(import): `.http` `?sort=name asc` was sent `sort=nameasc` (round 1 dropped every space outside `{{ }}`); now `%20`, as REST Client |
| 4472180 | fix(import): `.http` form body over several lines (`&b=c`) sent with newlines; now trimmed and joined (REST Client) |
| 68933b9 | fix(import): HAR steps that extract a value asked for `gzip, deflate, br, zstd`; a `br` answer left the extract empty and the next step sent `"<no value>"`. Those steps now ask for `gzip, deflate`, with a note |
| f36385f | fix(import): generated OpenAPI bodies set the discriminator (`petType: "Cat"` / mapping key) instead of a random word, and leave out readOnly fields even when required |
| acbb824 | merge sprint17 (conflict: the run-options field list in `internal/cli/flags.go`, both sides kept) |
| b8c8829 | docs(site): mangen + sitegen output |
| (this) | docs: this handoff |

## Queue items

- HAR preflight / status 0: preflights were already skipped when the header was there (now also by `_resourceType: preflight`); status-0 entries were replayed. Done, with flags in the existing `--keep-*` style.
- `--print-curl` uploads: done; proved by round trip (below) and a test that runs the printed command through `brench curl` and compares every part with the direct run.
- camelCase env names: done; goldens updated (`ADMIN_TOKEN`, `ACCESS_TOKEN`, `USER_ID`, `TRACE_ID`, `PARTNER_KEY`).
- mcp.go comment: fixed (no generated advice text said it; `cmd_import_mcp.go` header text was already right).
- `/api/tests?limit`: docs were right ("at most 200"); code fell back to 50. Code fixed.

## Behaviour changes (CHANGELOG)

- `brench import har`: status-0, cached, service-worker and `ws(s)://`/101 entries are skipped and listed (were steps). New flags `--keep-preflight`, `--keep-failed`, `--keep-cached`. Steps that extract get `Accept-Encoding: gzip, deflate` when the recording asked for br/zstd.
- Env placeholder names: camelCase now splits (`${env:ADMIN_TOKEN}` instead of `${env:ADMINTOKEN}`). Already-imported configs are unchanged; re-importing changes the names to set.
- `--print-curl`: uploads as `-F`, body files as `--data-binary @file`.
- Body files: Content-Type by extension for more types, `application/octet-stream` for binary.
- `/api/tests`, `/api/compare`, `/api/llm`: limit over the maximum gets the maximum.
- OpenAPI: delimiters unescaped (goldens `gen31`, `swagger2` changed), discriminator values, required readOnly left out. Postman/Bruno/.http: URLs %-encoded, form values with `&` kept whole.

## Real output (binary from this branch, echo target on 127.0.0.1:20840)

```
$ brench import har chrome-shop.har      (realistic Chrome export, testdata/har/chrome-shop.har)
skipped GET https://shop.example.com/api/config: answered from the browser's memory cache, so the server never saw it (--keep-cached keeps it)
skipped GET https://shop.example.com/api/recommendations: answered by the page's service worker; a request the worker sent on is its own entry (--keep-cached keeps it)
skipped OPTIONS https://api.shop.example.com/v2/cart: CORS preflight (the browser sends it, a load generator does not need to; --keep-preflight keeps it)
skipped POST https://www.google-analytics.com/g/collect?v=2&tid=G-XXXX: no response was recorded (status 0: blocked, cancelled or failed in the browser: net::ERR_BLOCKED_BY_CLIENT; --keep-failed keeps it)
skipped GET https://shop.example.com/api/search?q=sho: no response was recorded (status 0: blocked, cancelled or failed in the browser: net::ERR_ABORTED; --keep-failed keeps it)
skipped GET wss://shop.example.com/live: a WebSocket (load test it with brench ws)
note: Accept-Encoding narrowed to gzip and deflate on 1 step(s) that extract a value (brench cannot read br or zstd bodies): GET /api/products

(target answers br when offered) server saw, recorded header:  POST /v2/cart ... "{\"productId\":\"<no value>\",\"quantity\":1}"
                                 server saw, after the fix:    POST /v2/cart ... "{\"productId\":\"prd_81c2\",\"quantity\":1}"

$ brench POST :20840/upload doc@note.txt pic@img.png 'other@my;notes.txt;type=text/markdown' owner=ada 'tricky=<x;type=y' --print-curl
curl http://127.0.0.1:20840/upload -F 'doc=@note.txt;type=text/plain;charset=utf-8' -F 'pic=@img.png;type=image/png' -F 'other=@"my;notes.txt";type=text/markdown' --form-string owner=ada --form-string 'tricky=<x;type=y'
(before: --data-raw '------...brench...\r\n...\x89PNG\x00\x01...' with the NUL bytes in the shell argument)
server saw, identical for real curl 8.16 running that line, brench direct, and brench curl of that line:
[name="doc" file="note.txt" type="text/plain;charset=utf-8" 11 bytes] [name="pic" file="img.png" type="image/png" 16 bytes "\x89PNG\x00\x01\x02x{{uuid}}"] [name="other" file="my;notes.txt" type="text/markdown"] [name="owner" "ada"] [name="tricky" "<x;type=y"]
(only difference: brench writes "text/plain; charset=utf-8", curl "text/plain;charset=utf-8")

$ brench PUT :20840/raw --body-file img.png --print-curl
curl -X PUT http://127.0.0.1:20840/raw -H 'Content-Type: image/png' --data-binary @img.png   (was Content-Type: text/plain; charset=utf-8, body in --data-raw)

$ brench import postman shop.postman_collection.json -e local.postman_environment.json  (folders, folder apikey auth, noauth, inherit, path vars, disabled params, env secrets)
before: PUT .../profile body "displayName=Ada+L+&+co=&bio=100%25+math"; GET /users?q=ada lovelace never reached the server (85.71% ok)
after:  PUT .../profile body "displayName=Ada+L+%26+co&bio=100%25+math"; GET /api/v2/users?q=ada%20lovelace&tag=a&tag=b&empty; 100.00% ok
        placeholders: set LEGACY_TOKEN, PARTNER_KEY, USER_PASSWORD (were LEGACYTOKEN, PARTNERKEY, USERPASSWORD)

$ brench import bruno coll --env local      (form with "&", query with a space)  -> 100.00% ok, checks 1/1 passed
PUT /users/u_1001/profile "displayName=Ada+L+%26+co&bio=100%25+math+%3D+fun" ; GET /users?q=ada%20lovelace&page=1

$ brench import http api.http   (REST Client: multi-line query, form body over lines, GraphQL, $processEnv)
before: GET /users?q=ada%20lovelace&page=2&sort=nameasc ; POST .../profile "displayName=Ada+L+%26+co\n&bio=math"
after:  GET /users?q=ada%20lovelace&page=2&sort=name%20asc ; POST .../profile "displayName=Ada+L+%26+co&bio=math"

$ brench import openapi pets31.yaml --methods GET,POST,PATCH   (3.1: server variables, type lists, oneOf+discriminator+mapping, allOf, security schemes)
GET /api/v1/pets?species=dog&limit=92&tags=small,friendly   (was tags=small%2Cfriendly)
$ brench import openapi disc.yaml --methods POST   (spec-docs Pet/Cat/Dog)
before: {"petType":"delta","id":41,"name":"echo","huntingSkill":"lazy"}      after: {"petType":"Cat","name":"alpha","huntingSkill":"clueless"}
mapping kitty -> Cat:                                                         after: {"petType":"kitty",...}

$ curl http://127.0.0.1:.../api/tests?limit=500   -> "limit": 200 (was 50)   (TestListLimitClamp)
```

Chrome "Copy as cURL (bash)" with `$'...'`, "(cmd)" with `^"`/`^%`/`^\^"`, and a Chrome multipart `--data-raw $'...\r\n...'` all send the same bytes as real curl (cmd case checked by running the .bat through cmd.exe with curl 8.16).

## Tests

New: `internal/importer/har_unsent_test.go` (+ fixture `testdata/har/chrome-shop.har`), `envname_test.go`, `testdata/discriminator.yaml` + `TestGenDiscriminatorAndReadOnly`, `TestArrayParameterDelimiters`, `TestSwaggerCollectionFormats`, `TestPostmanValuesSentAsPostmanSends`, `TestParseCurlFormQuotedAndTyped`, two `.http` cases in `TestImportHTTPFileCases`; `internal/cli/printcurl_form_test.go` (round trip through `brench curl`, body file), two cases in `TestBodyContentType`; `internal/server` `TestListLimitClamp`.

## Found, not fixed

- Postman/`.http` faker variables (`{{$randomEmail}}`, `$randomFirstName`, `$randomBoolean`, `$random.email`) still skip the whole request ("no brench equivalent"). Documented; a common case in real collections, worth a mapping to templates (`randItem`) next sprint.
- `brench curl` of a Firefox "Copy as cURL" keeps `Accept-Encoding: gzip, deflate, br, zstd`: a `--check json ...` against a br-serving server fails (visibly). HAR was fixed because the import adds extracts itself; curl left as is (no extracts).
- Old Firefox Windows copy format (`"{""a"":1}"` with `""` escapes, no `^`) is read as POSIX and loses the quotes. Current Chrome/Firefox use the `^"` format, which works. Unverified which Firefox versions still write the old one.
- A discriminated base schema used directly (`$ref: Pet` where Pet has the discriminator) still gets a random value when the caller passes the schema already dereferenced.
- Engine: a step whose extract finds nothing sends the literal `<no value>` with no warning in the run summary (seen in the br proof). Engine-owned; worth a counter or a check.

## Checks (on b8c8829)

`gofmt -l .` empty, `go vet ./...` clean, `golangci-lint run ./...` 0 issues, `sitegen -check` (179 pages, links ok), `mangen -check`, `schemagen -check` clean. `go test ./... -count=1`: all 37 packages ok (cli 269 s, loadtest 256 s, server 91 s, importer 0.7 s). Not run: `-race` (no gcc on Windows).

## Integrator notes

- Likely conflicts: `internal/cli/flags.go` (run-options field list, `bodyContentType`), `internal/cli/requestitems.go` (`printCurl` signature now takes `runOptions`; `envVarName` calls `importer.EnvName`), `internal/cli/run.go` (one line), `internal/cli/cmd_import.go` (HAR help + 3 flags), `docs/guide/cli.md`, `docs/guide/import.md`, `docs/guide/web-ui.md`, `packaging/` and `site/`: regenerate with mangen/sitegen.
- Small edits outside the import area: `internal/server/{handlers,api_compare,api_llm}.go` (limit clamp), `internal/cli/flags.go` (`bodyContentType`).
