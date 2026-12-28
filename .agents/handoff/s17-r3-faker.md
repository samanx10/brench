# Sprint 17 round 3 handoff: faker (branch s17/r3-faker)

Cut from `sprint17` adfd6f9. Windows 11, Go 1.27.5. Not pushed. Port 20980 (logging echo target, stopped by PID). Binaries only in `brench-research/s17-r3-faker-bin/` (deleted at the end), scratch `APPDATA`.

## Problem

Postman/Bruno faker variables (`{{$randomEmail}}`, `{{$randomFirstName}}` ...), JetBrains `{{$random.email}}`, `{{$random.hexadecimal(n)}}`, `{{$random.float(a,b)}}`, `{{$random.alphabetic(n)}}`, its Java Faker classes (`{{$random.name.firstName}}`), and REST Client `{{$dotenv NAME}}` all skipped the whole request ("no brench equivalent"). Real collections use them a lot.

## Commits

| Commit | What |
|---|---|
| 00e5d99 | feat(engine): `fake`, `randAlpha`, `randHex`, `randFloat` template functions; unknown kind refused at plan time; docs config.md/cli.md, run help |
| 1dc744f | feat(import): Postman/Bruno (all 118 documented) and JetBrains `$random.*` faker variables, REST Client `$dotenv`; docs import.md; end-to-end CLI test |
| 96a08d4 | docs(site): mangen + sitegen output |
| (this) | docs: this handoff |

## What landed

- **Engine** (`internal/loadtest/fake.go`, FuncMap in `plan.go`, `tmplcheck.go`): `{{fake "KIND"}}` with 100 kinds (people, places, internet, business/money, dates, words/lorem, files/databases), `{{randAlpha N}}`, `{{randHex N}}` (both capped at 4096 like `randString`), `{{randFloat LO HI}}` (`[lo, hi)`, float64, so `printf "%.2f"` works). All bound to the sender's rng in `randFuncs`, so `--seed` repeats them per worker. Built-in made-up word lists, no new dependencies. Emails/URLs/domains under example.com/.org/.net, IPv4 in RFC 5737, IPv6 in 2001:db8::/32, MAC locally administered (02:...), phones `555-555-01xx`; IBAN GB-shaped with valid ISO 13616 check digits; bitcoin address-shaped (no checksum). No value holds `"`, `\` or a control char (lorem paragraphs/lines are one line), so they are safe inside JSON strings (tested over 200 draws of every kind). Dates are RFC 3339 UTC relative to the request time (Postman writes JS `Date.toString()`).
- Plan-time check: a written-out unknown kind is refused (exit 2) with the nearest name; `fake|randAlpha|randHex|randFloat` added to `looksLikeAction`.
- Hot path: `fake` is one map lookup + appends into a stack buffer: 170–370 ns/op, 2 allocs/op (`BenchmarkFake`), same alloc count as `randString`; text/template execution dominates.
- **Import** (`internal/importer/fakevars.go`): `postmanFake` maps all 118 variables in Postman's documented list (Postman and Bruno use `postmanDynamic`); `$randomBoolean` now `{{fake "boolean"}}` (was `randItem "true" "false"`; same values). `.http` (`commonDynamic` -> `jetbrainsDynamic`): `$random.email`, `$random.integer()` / `float()` / `float(a,b)` / `alphabetic(n)` / `hexadecimal(n)`, 65 Java Faker methods over 11 classes, `$dotenv NAME` -> `${env:NAME}` (listed in the "set these environment variables" note; `--env-file .env` fills it). Skipped with a reason: the 12 unmapped Faker classes (`beer`, `business`, `ChuckNorris`, ...), unmapped methods of mapped classes, `$random.locale.*` (English only), `$dotenv %NAME`; everything else keeps the old generic skip text.
- **Docs**: `docs/guide/config.md` templates table + new "Fake data" section (every kind with examples); `docs/guide/import.md` new "Dynamic and fake variables" section (full Postman and JetBrains mapping tables, the skip list) and the .http/Postman/Bruno paragraphs point to it; `docs/guide/cli.md` templates line and `--seed`; `brench run --help` templates lines and `--seed` (<= 80 columns); man page + site regenerated.

## Behaviour changes

- Requests with the variables above are imported instead of skipped (additive). `{{$randomBoolean}}` imports as `{{fake "boolean"}}` instead of `{{randItem "true" "false"}}` (same output). `{{$random.email}}` was listed in import.md as a skip example; now `{{$random.beer.name}}` is.
- New template function names `fake`, `randAlpha`, `randHex`, `randFloat`: a template that called a function of that name would previously have failed to parse; nothing else changes.

## Real output (binary from this branch, echo target 127.0.0.1:20980)

```
$ brench import http api.http -o http.yaml        (signup with $random.*, $dotenv; a beer request; a locale request)
skipped request 2 (beer): {{$random.beer.name}}: brench has no fake beer values; use a fixed value, {{randItem "a" "b"}} or a --data column
skipped request 3 (fr): {{$random.locale.name.fullName("fr")}}: brench's fake values are in English only; use a fixed value or a --data column
wrote http.yaml (1 step); run it with: brench run -f http.yaml --allow-private
note: secrets and variables without a value became ${env:NAME} placeholders; set API_KEY before running the config ...
      url: http://127.0.0.1:20980/users?ref={{randHex 8}}&tag={{randAlpha 5}}
        X-Key: ${env:API_KEY}
      body: '{"email": "{{fake "email"}}", "name": "{{fake "fullName"}}", "city": "{{fake "city"}}", "score": {{randFloat 1 5}}, "id": "{{uuid}}"}'
(before this branch: the signup request was skipped: {{$random.hexadecimal(8)}} has no brench equivalent ...)

$ brench run -f http.yaml --env-file keys.env -c 1 -n 3 --seed 42 --allow-private -q
brench: api completed, 3 requests in under 0.01 s, 1,034 req/s, p50 0.365 ms, p99 1.78 ms, p99.9 1.78 ms, 100.00% ok
(server saw)
POST /users?ref=471154a1&tag=XBFlm X-Key="k-demo" {"email": "priya.patel50@example.com", "name": "Lena Patel", "city": "Oakmouth", "score": 1.4647140287098122, "id": "ad79ac54-..."}
POST /users?ref=324b99f6&tag=JBmqd X-Key="k-demo" {"email": "priya.vargas49@example.net", "name": "Quinn Dalton", "city": "Springport", "score": 2.869730897867924, ...}

$ brench import postman signup.postman_collection.json -o pm.yaml
wrote pm.yaml (1 step); run it with: brench run -f pm.yaml --allow-private
url: http://127.0.0.1:20980/signup?u={{fake "userName"}}
  X-Ip: '{{fake "ipv4"}}'
body: '{"first":"{{fake "firstName"}}","last":"{{fake "lastName"}}","email":"{{fake "email"}}","phone":"{{fake "phone"}}","street":"{{fake "streetAddress"}}","country":"{{fake "country"}}","company":"{{fake "company"}}","born":"{{fake "datePast"}}","price":{{fake "price"}},"active":{{fake "boolean"}},"bio":"{{fake "loremSentence"}}"}'

$ brench run -f pm.yaml -c 1 -n 3 --seed 42 --allow-private -q     (run twice: the server saw the same 3 requests both times)
POST /signup?u=Yara.Dalton8 X-Ip="198.51.100.85" {"first":"Dana","last":"Zimmer","email":"wes.jensen64@example.net","phone":"555-555-0156","street":"2259 Fern Boulevard","country":"Mexico","company":"Nakamura and Moreno","born":"2026-05-21T21:15:29Z","price":601.17,"active":true,"bio":"Dolore officia reprehenderit reprehenderit."}
POST /signup?u=Lena.Walsh64 X-Ip="203.0.113.141" {"first":"Jamal","last":"Reyes","email":"leo.garcia31@example.com","phone":"555-555-0168","street":"4956 West Boulevard","country":"Brazil","company":"Vargas Co","born":"2026-03-01T19:06:41Z","price":366.97,"active":false,...}

$ brench run 'http://127.0.0.1:20980/x?e={{fake "emial"}}' -n 1 --allow-private
brench: the URL: {{fake "emial"}}: fake has no kind "emial" (did you mean "email"?); see the templates in docs/guide/config.md     (exit 2)

$ brench run 'http://127.0.0.1:20980/p?v={{printf "%.2f" (randFloat 1 100)}}&d={{fake "dateFuture"}}' -n 2 -c 1 --allow-private -q
GET /p?v=75.61&d=2027-11-29T21%3A00%3A50Z
GET /p?v=11.02&d=2027-03-04T17%3A43%3A38Z
```

## Tests

- `internal/loadtest/fake_test.go`: every kind x 200 draws (non-empty, JSON-safe, shape regexps for 27 kinds), documentation IP ranges / MAC bit / IBAN mod-97 / date side of now (500 draws), same seed same values and different seeds differ, `randHex`/`randAlpha`/`randFloat` bounds and errors, unknown kind refused by `CheckTemplates` with suggestion, on-the-wire engine run (URL, header, body; seeded twice identical; values vary per request), `BenchmarkFake`.
- `internal/importer/fakevars_test.go`: `TestPostmanDynamicListCovered` (all 118 documented names map and pass `CheckTemplates`; no undocumented names in the table), `TestJetBrainsDynamicListCovered` (documented core variables map; every documented Faker class is either mapped or in the skip list, never both; every mapped method passes `CheckTemplates`), argument/skip-reason table, `.http` and Postman imports.
- `internal/cli/import_fake_test.go`: real `brench import postman` and `brench import http` (with `$dotenv` + `--env-file`) then `brench run --seed 42 -c 1 -n 15` twice against httptest: nothing skipped, every field matches its shape, both runs identical request for request, values differ across requests.

## Checks (on 96a08d4's tree)

`gofmt -l .` empty, `go vet ./...` clean, `golangci-lint run ./...` 1 issue, pre-existing at adfd6f9 (below), `sitegen -check` (179 pages, links ok), `mangen -check`, `schemagen -check` clean. `go test ./... -count=1`: all 37 packages ok (cli 246 s, loadtest 259 s, server 83 s, importer 1.3 s). Not run: `-race` (no gcc on Windows), oha comparison (the change adds functions only templates that call them use; no executor change).

## Found, not fixed

- `golangci-lint run ./...` reports `internal/insights/insights.go:408 func (*ctx).slotWord is unused` at adfd6f9 already (not this branch's file).
- `internal/models/models.go` `Environment.Seed` comment lists the seeded functions without the new ones (orchestrator-owned; comment only).
- Postman's image-topic variables (`$randomCatsImage` ...) import as a fixed URL per topic (Postman's own value is fixed per topic too, only its host varies).
- Insomnia's `{% faker 'randomEmail' %}` tags are not handled (no Insomnia importer).

## Integrator notes

- Likely conflicts: `internal/loadtest/plan.go` FuncMap (two blocks, 4 lines each), `internal/loadtest/tmplcheck.go` (`looksLikeAction` regex and one block in `checkTimeArgs`), `internal/cli/app.go` run help (templates lines, `--seed`), `docs/guide/{cli,config,import}.md`, `packaging/man/brench-run.1`, `site/`: regenerate with mangen/sitegen rather than hand-merge.
- `internal/importer/apiset.go`: `commonDynamic` now ends with `return jetbrainsDynamic(expr)`; `postman.go` `postmanDynamic` uses the `postmanFake` table; `dynvars.go` `dynamicReason` also asks `fakerReason`.
- CHANGELOG: "import: Postman/Bruno faker variables (all 118 documented), JetBrains `$random.*` (incl. Java Faker classes) and REST Client `$dotenv` now import; new templates `fake`, `randAlpha`, `randHex`, `randFloat`."
