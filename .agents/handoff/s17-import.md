# Sprint 17 handoff: import (branch s17/import)

Cut from `sprint17` 124883c. Windows 11, Go 1.27.5. Not pushed. Ports used: 20620 (echo target), 20621 (fakemcp), both stopped by PID.

## Commits

| Commit | What |
|---|---|
| 7fc6386 | feat(engine): `{{timestamp ["-1h"]}}`, `{{now "iso8601"|"rfc1123"|"rfc3339"|LAYOUT [offset]}}`, `{{localNow ...}}`; a written-out bad offset is refused at plan time (exit 2) |
| f9f1fd2 | fix(import): `.http` request line dropped every space, so `{{$randomInt 1 10}}` in a URL became `{{$randomInt110}}` and the request was skipped |
| 6559e22 | feat(import): `.http`/Postman `$timestamp` (REST Client offsets), `$isoTimestamp`, `$datetime rfc1123|iso8601|"dayjs fmt"`, `$localDatetime` |
| 9eb731b | feat(import): `.http` multipart bodies with `< file` / `<@ file` parts (CRLF lines, file bytes, 1 MiB per file) |
| e0fac99 | feat(import): Postman chai assertions, `pm.response.to.*`, legacy `tests[]`, JetBrains `client.assert` -> status/header/body/json/maxMs checks named after their `pm.test`; Postman form-data keeps variables and reads file `src` from the collection folder; unsupported lines listed per request (up to 5) |
| f4e2e6d | feat(import): Bruno `folder.bru` headers/auth/`vars:pre-request`, nearest-folder `auth: inherit`, `body:multipart-form` with `@file()`/`@contentType()`, `assert` operators -> checks; **fix**: a request header with the same name as a collection header was joined (`application/json, text/plain`), now replaces it |
| 704f8e2 | feat(run): nested request-item keys (`user[name]=x`, `tags[]=x`, `pts[1]:=2`, `[]=x`, `\[` literal) and `field@file[;type=]` uploads (multipart body) |
| 146c1f9 | feat(init): gitlab/circleci/jenkins install the release via `scripts/install.sh` with `BRENCH_VERSION` (default `latest`); install.sh/install.ps1 accept `latest`; **fix**: Jenkinsfile started the service in its own `sh` step, which Jenkins kills at step end |
| 2bc98bf | fix(import): OpenAPI object parameters were sent as JSON (`deep={"min":5}`); now deepObject/form/simple styles; an object example on a required param no longer skips the operation |
| cfab37c | fix(import): `.http` `Authorization: Basic user:pass` / `Basic user pass` sent as written (clients base64 it: 401); a comment before the next `###` became the previous request's body |
| ee2b6bf | fix(import): Postman raw XML/text/html bodies sent with no Content-Type (engine sniffed text/plain); v2.0 auth objects (`"bearer": {"token": ...}`) skipped the request with a JSON error |
| 991cb72 | fix(import): Bruno `{{process.env.X}}` in environment files became `${env:PROCESS_ENV_X}` |
| 12fb019 | fix(import): a secret-named variable holding an env reference (`apiKey: {{process.env.API_KEY}}`) became `${env:APIKEY}` |
| 9edfef5 | docs(site): sitegen output |
| 52d558c | chore(lint): staticcheck QF1003 |
| (this) | docs: this handoff |

## Behaviour changes (call out in the CHANGELOG)

- Request items: `a[b]=x` used to be the literal key `"a[b]"`; it now nests (httpie). `\[` keeps the old meaning. A word with `@` after the URL (`f@file`) is now an upload item (before: "expected one URL"). Duplicate-field error text: `field "n" is given twice` (was `given 2 times`; exit code unchanged, 2).
- `.http`: every multipart body (text-only ones too) is now sent with CRLF line endings, as both clients send it (was LF). `Basic user:pass` is now base64-encoded. Requests with `{{$timestamp}}` etc. are imported instead of skipped (goldens updated).
- Postman/Bruno/JetBrains: assertions that used to be listed as "not imported" now become checks (goldens updated); the "not imported" text lists up to 5 lines (was 2) and pre-request script lines are quoted.
- Bruno: request headers replace collection/folder headers of the same name (were joined with ", ").
- `init ci` gitlab/circleci/jenkins files: no Go toolchain needed; image `buildpack-deps:bookworm-curl` (GitLab) / `cimg/base:current` (CircleCI); Jenkins has 2 stages (install, load test) instead of 3. GitHub template unchanged (the action already installs a release; still `@main`, pin noted in the file).
- Engine: three new template functions (`timestamp`, `now`, `localNow`) in `internal/loadtest/plan.go` FuncMap + `tmplcheck.go` (looksLikeAction regex, `checkTimeArgs`). Small change in an engine-owned file.

## Real output (binary built from this branch into my own scratchpad folder)

```
$ brench run "http://127.0.0.1:20620/t?ts={{timestamp}}" -H 'X-At: {{now "iso8601" "-1h"}}' -n 2 -c 1 --allow-private -q
brench: GET http://127.0.0.1:20620/t?ts={{timestamp}} completed, 2 requests in 0.01 s, 339.8 req/s, ...
(server saw) GET /t?ts=1798409000
$ brench run "http://127.0.0.1:20620/t?ts={{timestamp \"soon\"}}" -n 1
brench: the URL: {{timestamp "soon"}}: offset "soon": want a duration such as "-1h", "30m" or "-3d"     (exit 2)
$ brench POST :20620/users 'user[name]=ada' 'user[langs][]=go' 'user[langs][]=c' 'pts[1]:=2' --print-curl
curl http://localhost:20620/users -H 'Accept: application/json, */*;q=0.5' -H 'Content-Type: application/json' --data-raw '{"user":{"name":"ada","langs":["go","c"]},"pts":[null,2]}'
$ brench POST :20620/upload doc@note.txt owner=ada -n 1 --allow-private -q
brench: POST http://localhost:20620/upload completed, 1 request ... 100.00% ok
(server saw) POST /upload multipart/form-data; boundary=------------------------brench8714... name="doc"; filename="note.txt" Content-Type: text/plain...
$ brench POST :20620/u u=1 'u[n]=2'
brench: field "u[n]": u is a value, not an object or a list          (exit 2)
$ brench import http real.http --show-secrets -o real.yaml && USERNAME=ada brench run -f real.yaml -n 1 -c 1 --allow-private -q
(server saw, before cfab37c)  GET /basic-auth/user/passwd  Authorization=Basic user:passwd ; GET .../passwd2 body="// a comment before the request"
(server saw, after)           GET /basic-auth/user/passwd  Authorization=Basic dXNlcjpwYXNzd2Q= ; GET .../passwd2 Authorization=Basic dXNlcjpwYXNzd2Qy, no body
$ brench import openapi api.yaml --methods GET        # deepObject param
before: url: .../v2/orders?status=open&since=...&deep=%7B%22min%22%3A5%2C%22max%22%3A9%7D
after:  url: .../v2/orders?status=open&since=...&deep%5Bmin%5D=5&deep%5Bmax%5D=9
$ brench init ci gitlab -o - https://staging.example.com/api   (excerpt)
  image: buildpack-deps:bookworm-curl
  variables:
    BRENCH_VERSION: latest   # pin a release (v0.2.0) so every run uses the same brench
  script:
    - curl -fsSL https://raw.githubusercontent.com/samanx10/brench/main/scripts/install.sh | sh -s -- --version "$BRENCH_VERSION" --dir "$HOME/.local/bin"
    ...
    - $HOME/.local/bin/brench run https://staging.example.com/api -c 10 -d 30s --warmup 5s --slo 'p99<500ms,error-rate<1%' --junit results/brench.xml ...
$ brench import mcp http://127.0.0.1:20621/mcp --allow-private   (fakemcp -sse -page-size 2) -> 4 steps; run: all initialize/tools checks pass
```

Generated CI files: `actionlint` on the github and `--gate` files (clean), PyYAML + yaml.v3 parse of gitlab/circleci, and a new test runs `sh -n` over every shell command in the gitlab/circleci YAML and checks the Jenkinsfile (balanced, service started in the run's `sh` step). Not run on real runners.

## Tests

- New: `internal/loadtest/timefuncs_test.go` (values, offsets, plan-time refusal, fresh value per request on the wire); `internal/importer/{dynvars,scriptchecks,openapi_style}_test.go`, more in `httpfile_test.go`/`postman_test.go`; goldens `postman.tests.golden.yaml`, `bruno.shop.golden.yaml` with fixtures `testdata/postman/users-tests.postman_collection.json` (+`avatar.bin`), `testdata/bruno-shop/` (folders, multipart file, asserts); `internal/cli/import_s17_test.go`: end-to-end import + run on httptest for `.http` multipart (binary file intact, `<@` vars), the Postman test collection (every translated check passes, time vars fresh, form-data carries chained id + file), Bruno folders (folder token/headers reach the server, overrides win, multipart file, all asserts pass), request-item uploads; `requestitems_test.go` nested/upload cases; `install_test.go` `latest` for install.sh (Linux/macOS only, skipped here) and install.ps1 (ran: ok).
- Full checks: see the end of this file.

## Found, not fixed

- Postman pre-request scripts (`pm.collectionVariables.set("ts", Date.now())`) are listed, not translated (per-request semantics differ from brench's per-request templates).
- HAR: CORS preflight entries (`_resourceType: preflight`) and status-0 (blocked) entries are replayed as steps; arguably they should be dropped or noted. Chrome's `postData.params` values may be already URL-encoded; only matters when `text` is empty.
- `--print-curl` with an upload prints the multipart body with `--data-raw` (works, but `-F` would read better).
- `.http` `{{$random.email}}`, `$random.hexadecimal`, `$dotenv` remain "no brench equivalent" skips.
- Env names derived from camelCase variables drop the word break (`adminToken` -> `ADMINTOKEN`); pre-existing.

## Checks (on 52d558c)

- `gofmt -l .` empty, `go vet ./...` clean, `golangci-lint run ./...` 0 issues (after 52d558c), `sitegen -check` (179 pages and files up to date, links ok), `mangen -check` and `schemagen -check` clean.
- `go test ./... -count=1`: every package ok except `internal/cli` `TestFindAgainstServer` (a 40-160 req/s step measured p99 889 ms on this shared, loaded machine: the known timing flake from Sprint 16); rerun alone: `ok internal/cli 11.1s`. loadtest 247 s, cli 209 s, dist 103 s.
- Not run: `-race` (no gcc on Windows), `TestInstallSh` (skipped on Windows; install.sh only got `sh -n` here), real CI runners.

## Integrator notes

- Likely conflicts: `internal/cli/app.go` (run help: request items and templates lines), `docs/guide/cli.md` (request items, init ci), `docs/guide/config.md` (templates table), `docs/guide/import.md`, `packaging/man/brench-run.1`, `site/` (regenerate with mangen/sitegen, do not hand-merge), `internal/loadtest/plan.go` FuncMap and `tmplcheck.go` (3 lines + one function; engine-owned), `scripts/install.sh`/`install.ps1` (two lines each) and `install_test.go` (one subtest each).
- New files: `internal/loadtest/timefuncs.go`, `internal/importer/{dynvars,scriptchecks,openapi_style}.go`, `internal/cli/requestitems_nested.go`, `internal/cli/import_s17_test.go`, fixtures under `internal/importer/testdata/{bruno-shop,postman}`.
- Release note for v0.2.0: the generated CI files install via `scripts/install.sh` from `main` with `BRENCH_VERSION: latest`; they work once the first release with archives exists.
