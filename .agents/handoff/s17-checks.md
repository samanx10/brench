# Sprint 17 — checks (MCP sessions, SSE json, notMatches, check bugs)

Branch `s17/checks`, cut from `sprint17` `124883c`. Windows 11, Go 1.27.5. Ports used: 20601 (fakemcp), 20602 (a gzip test server); both stopped.

## Commits

| Commit | What |
|---|---|
| `9dc417f` | **fix (found):** `notContains: "{{.Data.word}}"` was compared as written (never rendered), so it passed on a body holding the word; config `vars` were not filled into `notContains` either. Check templates (`contains`, `notContains`, `equals`) are now part of the plan-time template check: a typo (`{{.Data.emial}}`, a `.Vars.x` no step extracts) exits 2 before the run like one in the URL. Tests `TestNotContainsTemplateRenders` (failed before: 3 passed, want 0), `TestCheckTemplateTypoRefusedAtPlanTime`, `TestBaseURLAndVars` (vars in checks). |
| `5863147` | **fix (found):** with `Accept-Encoding: gzip` set by the user (what `brench curl --compressed` tells people to add) every body/json check and every extract read the compressed bytes: 0 of 200 passed. A UTF-8 BOM before JSON also made every json check fail. A kept body is now decoded (gzip, x-gzip, deflate zlib or raw) for checks and extract only, bounded by `MAX_RESPONSE_BODY_BYTES` (a gzip bomb stops at the limit); `br`/unknown read as they came; the wire bytes and `--once` `ResponseBody`/`ResponseSize` are unchanged. Engine and `--once` (`Engine.Probe`) paths. Tests `TestChecksOnEdgeBodies` (h1 and nethttp), `TestExtractFromCompressedAndSSEBodies`, `TestDecodeContentBounds`, `TestProbeChecksReadCompressedBody`. |
| `c3fef7e` | **feature:** `json` checks and JSON `extract` read `text/event-stream` bodies: when the body is not JSON and starts like SSE, the JSON of the last JSON-RPC response event (has `id` and `result`/`error`), else of the last event whose data is JSON; multi-line `data:` joined, comments, `[DONE]`, CR/LF/CRLF handled. `TestDecodeJSONEventStreams` + SSE cases in the edge test. Code: `internal/loadtest/respbody.go` (`decodeJSON` moved there from plan.go). |
| `b292ba2` | **feature:** `notMatches` check (body, header value, JSON value): `models.Check.NotMatches` (additive), `--check not-matches=REGEX` (alias `notmatches`), web check lines (`datachecks.js` parse and line form, hint in index.html), MCP `run_benchmark` description, schema, help (`brench help checks`, run help), man pages, docs (config.md, cli.md, report-schema.md), site. |
| `5f5ca86` | **feature:** MCP session renewal. A non-once step that sends `Mcp-Session-Id` (plain or templated, step or top-level headers) and gets **404**, in a scenario with once steps, sets that virtual user's set-up to run again before its next request (`sender.onceDone = false`), once per expiry; in sequence mode the rest of that iteration is left out. Nothing is retried, the 404 stays a failed request. New additive `StepStats.sessionRenewals` (recorder, distributed `PartialStep.sessionRenewals` merge); terminal and Markdown step sections, HTML report step note and web report step hint say `MCP session renewed N times: ...`. `scripts/fakemcp -expire-after N` (Config.ExpireAfter, Stats.Expired). Tests `TestMCPSessionRenewedOn404` (weighted + sequence; before: 0 renewals, 108 of 120 requests 404), `TestMCPSessionNotRenewedWithoutOnceSteps`, `TestMergePartialsSumsSkippedSteps` (renewals summed), `TestReportsSayMCPSessionRenewals`, `TestRenderReportSkippedStepsColumn`, `TestWebStepsSkippedColumn` (node), fakemcp `TestExpiredSessionsRenewed` (import + run, JSON and SSE). |
| `a152ae4` | **fix (found):** `json: items[*].id` (or `--check json=items.*.id`) was accepted, but a check reads one value: it always failed, and with `exists: false` always passed. Now an error naming a position (`items.0.id`). `TestCompileCheckErrorsAndNames`. |

## Behaviour changes (call out in the CHANGELOG)

- A check template typo now exits 2 before the run (it used to render `<no value>` and fail or pass silently).
- `json` check paths with `*` are refused (exit 2).
- With a user-set `Accept-Encoding`, body checks/extract see decoded text (they saw compressed bytes).
- MCP scenarios re-initialize on 404 to `Mcp-Session-Id`; per-step request counts change accordingly (more `initialize`, far fewer 404s).

## Real output

fakemcp `-sse -expire-after 20` on 127.0.0.1:20601, `brench import mcp ... --tools echo,add`, plus a `json: result.content.0.text contains hello` and a `notMatches: '"error"\s*:'` check on echo, `run -c 4 -d 4s`:

```
  Steps                                                    per scenario step
    step                        requests   failed        p50        p99
    initialize                     1,120        0   0.362 ms    4.13 ms
    notifications/initialized      1,120        0   0.328 ms    4.05 ms
    tools/call echo               11,586      542   0.365 ms    3.80 ms
    tools/call add                11,899      575   0.369 ms    3.88 ms
    MCP session renewed 1,117 times: a step got 404 for its Mcp-Session-Id (session expired), so that user ran its once steps again; the 404s count as failed
...
  ✗ tools/call echo: json result.content.0.text…     11,044      542    95.32%
  ✗ tools/call echo: body does not match /"erro…     11,044      542    95.32%
```
(the json check passes on every 200 SSE answer; it fails only on the 542 404s). Same server and import with the `sprint17` binary (`124883c`):
```
    initialize                         4        0    2.35 ms    2.98 ms
    tools/call echo               14,459   14,421   0.288 ms    4.10 ms
    tools/call add                14,469   14,427   0.286 ms    4.04 ms
```

gzip server on 20602, `brench http://127.0.0.1:20602/ -H 'Accept-Encoding: gzip' --check json=data.id=7 --check contains=welcome --check 'not-matches=(?i)error' -n 200 -c 2`:
```
  ✓ json data.id is "7"                    200        0   100.00%
  ✓ body contains "welcome"                200        0   100.00%
  ✓ body does not match /(?i)error/        200        0   100.00%
```
`124883c` on the same: `✗ json data.id is "7"  0  200  0.00%`, `✗ body contains "welcome"  0  200  0.00%`.

## Checks run

`gofmt -l .` clean, `go vet ./...` clean, `golangci-lint run ./...` 0 issues, `sitegen -check`, `mangen -check`, `schemagen -check` ok, full `go test ./... -count=1 -timeout 60m` on `a152ae4`: 37 packages ok, 0 FAIL (no timing flake this time). Browser (Playwright, serve on 127.0.0.1:20603, stopped): the run form's check hint lists `not-matches`, `parseCheck('not-matches=(?i)error')` gives `{notMatches: '(?i)error'}` and `checkLine` writes it back; no horizontal overflow at 1440 or 375 px. Screenshots `~/dev/brench-research/s17-shots/checks/checks-hint-{1440,375}.png`. The web report's renewal hint is covered by `TestWebStepsSkippedColumn` (node), not by a browser run.

## Found, not fixed

- A body longer than `MAX_RESPONSE_BODY_BYTES` (1 MiB) is cut silently for checks and extract: a json check on a 2 MiB answer fails every time with nothing saying why. Needs a counted note in the result (contract change: e.g. `CheckStat.cut` or a run note). Documented limit only.
- `--check json=PATH=` (empty value) becomes an `exists` check: `models.Check.Equals` cannot hold an empty string (omitempty Text).
- A check template that fails at execution (e.g. `{{index .Vars.ids 5}}` out of range) falls back to the raw text, so a `notContains` with it passes.
- `internal/importer/mcp.go`: its comment says `resultCheck` is a pattern because json checks cannot read SSE; that is no longer true. The import workstream may switch to `json: result` (exists) and `json: result.isError` checks; I left the importer alone (owned by import).

## Integrator notes

- Touched outside the engine: `internal/models/data.go` (`Check.NotMatches`), `internal/models/models.go` (`StepStats.SessionRenewals`), `internal/cli/{configdoc,report,markdown,app,help_topics}.go`, `internal/server/report.go` (one note), `internal/mcp/tools.go` (description), `web/js/{datachecks,report}.js`, `web/index.html` (hint), `scripts/fakemcp`, `docs/guide/{config,import,cli}.md`, `docs/report-schema.md`.
- Likely conflicts: `internal/cli/app.go` run help, `docs/guide/cli.md`, `docs/guide/import.md` (MCP section), man pages, schema, site: regenerate (`go run ./scripts/mangen`, `schemagen`, `sitegen`) rather than hand-merge.
