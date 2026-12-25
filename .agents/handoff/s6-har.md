# Handoff: s6-har (Sprint 6, HAR replay)

Status: done

Branch `s6/har` in `../brench-wt/s6-har`, cut from `96a3ef6`. Local commits only, nothing pushed.

## Landed

| Commit | What |
|---|---|
| `0b10a2c` | `feat(engine)`: `extract` sources `header:NAME`, `cookie:NAME`, `regex:PATTERN` (one capture group or the whole match) besides JSON paths; JSON paths index arrays (`items.0.id`, `items[0].id`). Rules are compiled once in `newPlan` (`internal/loadtest/extract.go`) and checked by `validateScenarioShape`. `scenario.cookies: true`: a `net/http/cookiejar` per sender (virtual user), replaced at the start of each sequence iteration; weighted mode keeps it per worker. |
| `8380407` | `feat(cli)`: correlation in `brench import har` (`internal/importer/correlate.go`, `ImportHARWith`), `--no-correlate`; correlations on stderr (`correlated ...`) and in the YAML header comment. `Secrets` leaves `{{.Vars.x}}` values alone. |
| `4e543db` | `test`: `scripts/sessionapp` (stateful app + HAR recorder) and `TestRecordedSessionReplays`. |
| docs commit | `docs/guide/import.md` correlation section with example, `config.md` extract table / Cookies / `urlquery` and `slice` templates, `cli.md` flag row, `report-schema.md` (Scenario `cookies?`, extract sources), CHANGELOG Unreleased, `site/docs` regenerated. |
| last commit | staticcheck ST1005 fix in an extract error message. |

## Design notes

- Correlation (sequence mode only): walk steps in order; replace values known from earlier responses in URL, headers, body (JSON raw; form bodies also the URL-encoded form as `{{urlquery .Vars.x}}`); then collect candidates from this step's response. Latest producer wins. Preference in one response: JSON path > header > cookie > regex. Names come from the field (`user.id` -> `user_id`), lower-case header, cookie or input name; unique with `_2`.
- False-link filters: length < 6, booleans/null, epoch-looking 10/13-digit numbers, fractions, RFC3339/RFC1123/date strings, whitespace, words without a digit under 16 chars ("Bearer"), values the client sent before the response (echoes), and whole-token boundaries (`it-42` inside `it-421` is not replaced).
- Host stays fixed: a full URL value is never put into a step URL; a path value starting with `/` becomes `/{{slice .Vars.location 1}}` (checkTarget parses the URL before the run, and a template right after the port would not parse). Step names whose path was templated show `{var}`.
- Cookies: when any kept response has `Set-Cookie`, `cookies: true` is set and cookies set by an earlier step are removed from later recorded `Cookie` headers (others stay and are redacted as before). `--no-correlate` also turns the jar off.
- Hot path: unchanged when no step extracts and cookies are off (`needsBody` is a precomputed bool, `s.jar == nil` check only). With the jar on, headers are cloned per request.

## Evidence

- `gofmt -l` clean, `go vet ./...` clean, staticcheck clean on loadtest/importer/sessionapp (golangci-lint not run: another workstream held its lock).
- Tests: `internal/loadtest/extract_test.go` (parse table, validation, all four sources chained against a server, cookie jar isolated per iteration and absent when off); `internal/importer/correlate_test.go` (golden `testdata/sessionapp.golden.yaml` from `testdata/sessionapp.har`, no-correlate and weighted, common-value filters, arrays/meta/boundaries, client-echo + JSON-over-header preference + no secret for chained token, Location + form body); `scripts/sessionapp/replay_e2e_test.go` (fresh recording -> import -> run: 6 steps, every response 2xx, equal counts per step; same HAR with `--no-correlate --show-secrets` fails).
- `go test ./... -count=1` on Windows: see the end of this file.
- Manual, real binaries, sessionapp on 127.0.0.1:18520 (PID stopped afterwards): `sessionapp -record` -> `brench import har` (6 correlations + 2 cookies listed) -> `PASSWORD=demo-pass brench run -f s.yaml -c 4 -d 3s --allow-private`: 6 steps x 28 requests, 0 failed, codes 200/201/204 only. `--no-correlate --show-secrets` replay: POST /login 403, GET/DELETE item 404 (10 of 10 each).

## Files outside the usual area

- `internal/models/models.go` (orchestrator-owned): additive `Scenario.Cookies` (`cookies,omitempty`) and the `Extract` comment. `docs/report-schema.md` updated to match (two lines).

## Left / ideas

- Not run with `-race` (Windows, no container here) or on the Mac. The jar is per sender, so no shared state, but a Linux `-race` pass on `internal/loadtest` is worth doing at integration.
- Cookies set on redirect responses the client follows are not stored by the jar (documented). HAR redirects (303 + follow-up GET) still replay as two steps plus the client's follow.
- Absolute-URL values (`Location: https://...`) are not correlated into step URLs (host must stay fixed); a header-plus-regex extractor (`header:Location` then strip origin) would cover them.
- No correlation in weighted mode (note printed). Values embedded in larger strings inside JSON bodies are replaced only as whole tokens; values needing JSON escaping are not replaced in JSON bodies.
- Variable naming order follows replacement order (longest value first), so `items_id` vs `items_id_2` may not follow array order.

## Full suite

2026-12-25, Windows, Go 1.27.5: `go test ./... -count=1` exit 0, every package ok (cli 92 s, loadtest 66 s, gate 41 s, dist 41 s, importer, sessionapp, sitegen, target ok). `go run ./scripts/sitegen -check`: 33 pages up to date, links ok.
