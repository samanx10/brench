# Sprint 16 handoff: import (branch s16/import)

Cut from `sprint15` 9cc6310. Windows 11, Go 1.27.5. Not pushed.

## Commits

| Commit | What |
|---|---|
| 0425e30 | feat(import): `.http` files, Postman collections and Bruno folders |
| 5b99a6c | feat(import): HAR steps check the recorded status; summary and suggestions |
| 7792039 | feat(run): httpie-style request items, `:port` shorthand and `--print-curl` |
| 7db4839 | feat(init): templates (`--template`) and CI files (`init ci`) |
| e62e001 | fix(cli): ws and grpc refuse `--print-curl` and `--show-secrets` |
| 6f375c4 | chore(lint): staticcheck findings in the new code |
| (this)  | docs: this handoff |

## What landed

1. **`brench import http FILE`** (`internal/importer/httpfile.go`, shared core `apiset.go`): `###` blocks (title = step name), `# @name`, `@var = value`, `{{var}}`, `http-client.env.json` + `.private.env.json` next to the file (or `--env-file`/`--private-env-file`), REST Client `rest-client.environmentVariables` in `.vscode/settings.json` (JSONC, this dir or 4 parents), `$shared`, `--env NAME` with did-you-mean. Private values are **always** `${env:NAME}` placeholders (also with `--show-secrets`); secret-looking names too unless `--show-secrets`. `> {% client.global.set("x", response.body.a) %}` / `response.headers.valueOf` -> extract + `{{.Vars.x}}`; `client.assert(response.status === 201)` -> status check; REST Client `{{login.response.body.$.a}}` / `.headers.X` -> extract on the named request. Dynamic vars `$guid/$uuid/$random.uuid/$randomInt a b/$random.integer/$random.alphanumeric/$processEnv/$env.X` mapped; others (`$timestamp`) skip that request with the reason. `< file` / `<@ file` bodies (1 MiB), GraphQL. Unsupported handler lines, external handlers, pre-request scripts, WEBSOCKET/GRPC -> "not imported:" / "skipped" lines, never silent. One request -> plain config, several -> sequence (`--weighted`).
2. **`brench import postman COLLECTION [-e ENV] [--folder F]`** (`postman.go`): v2.0/v2.1, folders -> "Folder / Request" steps, collection+environment vars (env `secret` type never written), auth bearer/basic/apikey(header|query)/oauth2 (token as bearer, note), inherited from folder/collection, `noauth`; raw/urlencoded/formdata/graphql bodies (file body skipped), disabled headers/query dropped, `:id` path vars. Test scripts: `pm.environment|collectionVariables|globals|variables.set(n, pm.response.json().a)` (also `var d = pm.response.json()` alias, `pm.response.headers.get`) -> extract; `pm.response.to.have.status(N)` / `pm.expect(pm.response.code).to.eql(N)` -> check; everything else listed.
   **`brench import bruno DIR [--env NAME] [--folder F]`** (`bruno.go`) also done: Bru block parser, `seq` order, `folder.bru`, `collection.bru` headers/auth (`auth: inherit`), `environments/NAME.bru` + `vars:secret`, `{{process.env.X}}` -> `${env:X}` (`.env` never read), json/text/xml/form-urlencoded/graphql bodies, `params:query/path` (`~` disabled), `vars:post-response`, `bru.setVar`, `assert res.status: eq N`.
   Hosts: the scheme/host must resolve to literal text at import; a request whose host stays a variable is skipped with the environments to pick from (`literalHost`). Suggested run line adds `--allow-private` for localhost/private IP literals (no DNS).
3. **HAR**: every step gets `check: [{status: <recorded final status>}]` (`--no-checks` opts out); `ImportHARWith` returns `Checked` and `Suggestions` (UUID / long hex / long token values in URL path or query that no recorded response held, max 5). CLI prints `summary: ...` and `suggestion: ...` lines after the existing `correlated` lines.
4. **Request items** (`internal/cli/requestitems.go`): `brench run [METHOD] URL Header:value field=value field:=json field=@file field:=@file param==value`, `:8080/x` -> `http://localhost:8080/x`, bare `brench :8080/x` and `brench POST URL ...` (upper-case method + URL). Items only when every word after the URL parses as one (else the old "expected one URL" error, now with a hint); header names with dots or values starting `//` are never items. Fields -> JSON body (+ Content-Type/Accept unless set, POST unless a method is given); `-b` with fields refused; `-X` vs method word conflict refused. `--print-curl` prints the resolved request (one per scenario step) and sends nothing; secret headers print as `"Authorization: Bearer $TOKEN"` unless `--show-secrets`. Both flags refused by gate, vs, ws, grpc.
5. **`brench init --template api|scenario|llm|ws|grpc [URL]`** (`cmd_init_template.go`, `--template list`) and **`brench init ci github|gitlab|circleci|jenkins`** (`cmd_init_ci.go`): start (TODO or `--start`), poll until it answers, run with `--slo` (default `p99<500ms,error-rate<1%`), JUnit/JSON/MD/HTML into `results/`; github uses the action (`config:`/`args:`, `slo`, `allow-private`, `comment-on-pr`) and `--gate` writes the interleaved PR gate; gitlab uses `golang:1.27` + `go install` (distroless image has no shell, said in the file). Target: `-f`, else `brench.yaml|yml|json` in cwd, else URL (default `http://127.0.0.1:8080/health`). Never overwrites without `--force`; `-o -` prints.

## Behaviour changes (call out)

- `brench import har` output now has a `check:` per step (all HAR goldens updated) and two extra stderr lines (`summary:`, `suggestion:`). `--no-checks` restores the old file.
- `brench run` with more than one positional: previously always "expected one URL"; now request items when they parse. The error text gained a hint suffix.
- `brench :8080/x` and `brench POST https://...` now run (were "unknown command").
- New run flags `--print-curl`, `--show-secrets` (in `runOnlyFlags`, so gate refuses them and its completions drop them; also in `vsRefusedFlags`).
- importer `redactor` skips values that already hold an unescaped `${env:NAME}` (no effect on curl/HAR/OpenAPI, which escape first; goldens unchanged). `fileConfig` YAML gained top-level `check` (written only when set).

## Real output (binary built from this branch)

```
$ brench import http api.http --env local -o api.yaml        # target scripts/target on 127.0.0.1:20360
chained login_id = id of step 1 -> step 2 URL
chained token = token of step 1 -> step 2 header Authorization
wrote api.yaml (2 steps); run it with: brench run -f api.yaml --allow-private
$ brench run -f api.yaml -c 2 -d 3s --allow-private
    login                890        0   0.583 ms    12.3 ms
    use the token        890        0    3.58 ms    14.4 ms
  ✓ login: status is 200        890        0   100.00%
$ brench import http api.http          # testdata/httpfile, no --env
skipped request 1 (Health): the scheme and host must be written out (brench checks the target before a run), but here they come from {{baseUrl}}, which has no value: pick an environment with --env (environments: dev, staging)
...
brench import http: api.http: no requests left to import (8 in the file, each skipped for the reason listed); pick an environment with --env (environments: dev, staging)
$ brench import har sessionapp.har
summary: 4 values chained from 3 responses, 2 cookies in the cookie jar, 6 of 6 steps check the recorded status (--no-checks leaves them out); try it once with brench run -f FILE -n 1 -c 1 and read the checks
$ brench POST :20360/ name=ada age:=36 X-Trace:abc q==1 --print-curl
curl 'http://localhost:20360/?q=1' -H 'Accept: application/json, */*;q=0.5' -H 'Content-Type: application/json' -H 'X-Trace: abc' --data-raw '{"name":"ada","age":36}'
$ brench POST :20360/ name=ada age:=36 X-Trace:abc q==1 -n 20 -c 2 --allow-private -q
brench: POST http://localhost:20360/?q=1 completed, 20 requests in 0.27 s, 73.2 req/s, p50 0.543 ms, p99 268 ms, p99.9 268 ms, 100.00% ok
$ brench POST :20360/ name=ada
brench: localhost is a private or loopback address: ... pass --allow-private ...
  brench run POST :20360/ name=ada --allow-private
$ brench run https://api.example.com/me --bearer s3cr3t --print-curl
curl https://api.example.com/me -H "Authorization: Bearer $TOKEN"
$ brench init ci travis
brench init ci: unknown CI "travis": want one of github, gitlab, circleci, jenkins; other CI systems run the same commands: see docs/guide/ci.md
```
The target was stopped by PID (12063); port 20360 closed afterwards.

## Tests and checks

- New: `internal/importer/{httpfile,postman,har_checks}_test.go` (goldens `httpfile.*`, `postman.*`, `bruno.*` + fixtures under `testdata/{httpfile,postman,bruno}`), `internal/cli/{cmd_import_api,requestitems,cmd_init_ci}_test.go`. Every imported fixture config is loaded with `runOptions.testConfig` + `loadtest.ValidateConfig`; `TestImportHTTPFileRunsTheChain` runs an imported `.http` login->token flow on httptest and checks the server saw the server-issued token; `TestRequestItemsRun` checks items on the wire; init templates are validated, CI YAML parsed with yaml.v3; private-value tests assert no private value reaches output with or without `--show-secrets`.
- On 7db4839: `gofmt -l` clean, `go vet ./...` clean, `sitegen -check` (54 pages, links ok), `mangen -check` clean, `go test ./... -count=1` all 31 packages ok (cli 285 s, root 270 s). After that: cli/importer subsets rerun for e62e001 and 6f375c4; `golangci-lint run ./internal/cli/... ./internal/importer/...` 0 issues (after 6f375c4). `scripts/sessionapp` (replays imported HARs, now with checks) ok.
- Not run: `-race`, Linux/macOS, full golangci-lint on all packages/OSes.

## Likely conflicts for the integrator

- `internal/cli/cmd_init.go` (small hook at the top of `initCmd`, help text), `app.go` (runHelp top, bare-form dispatch), `flags.go` (`parseRunArgs` positional handling, two fields + two flags), `run.go` (`--print-curl` before ValidateConfig), `runflags.go` (`runOnlyFlags`), `cmd_vs.go` (`vsRefusedFlags`), `cmd_completion.go` (import sub-words), `help_examples_test.go` (init examples with `--template`/`ci`), `docs/guide/cli.md`, `docs/guide/ci.md`, `docs/guide/import.md`, generated `packaging/` and `site/docs/`: regenerate with mangen/sitegen after merging.
- If the config workstream adds `$schema`/modeline output to `writeImported`, `writeImportedRun` is the shared writer now.

## Left / follow-ups

- `.http`: multipart bodies with `< file` parts, `{{$timestamp}}`/`$datetime` (no brench template), `$dotenv` (deliberately not read), JetBrains `@no-cookie-jar` etc. are notes only; request-level `@var` inside a block after the request line is not supported.
- Postman: `pm.*` scripts beyond set/status, form-data with variables (skipped: multipart is built once), file bodies, auth types other than bearer/basic/apikey/oauth2.
- Bruno: folder-level `folder.bru` headers/auth are not applied (collection-level are); `body:multipart-form` unsupported; sub-folders always run after a folder's own requests.
- Request items: nested keys (`a[b]=x`), `--form`, `@file` uploads are not supported (documented).
- `init ci`: GitLab/CircleCI/Jenkins templates `go install ...@latest` (no release yet); switch to install.sh / a shell image once the first release and a `-shell` image exist. Generated files were checked as YAML, not run on real runners.
- HAR `--interactive` accept/drop of correlations (competitor item 18) not built.
