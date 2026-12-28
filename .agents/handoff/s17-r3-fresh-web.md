# s17-r3-fresh-web: server API, MCP and share/report outputs (round 3)

Branch `s17/r3-fresh-web`, cut from `sprint17` adfd6f9. Method: every documented endpoint and MCP tool called on 127.0.0.1 (ports 20960-20963) with curl, a Python JSON-RPC client and a WebSocket client; a fuzz pass of 5 methods x ~45 paths x 13 bodies (no 5xx, no panic, no hang); a 2-minute 3,000 req/s run with live controls (RSS 42 to 45 MB, flat); restart, trash, 409s, stop in warmup; XSS names (run, step, check, header, labels, LLM model) through HTML report, poster/OG/badge SVG and PNG, share dir, share server and Markdown; OG/poster/badge PNG sizes; tools/list schemas checked as Draft 2020-12 JSON Schema.

## Findings

| # | Bug (proved) | Fix | Commit |
|---|---|---|---|
| 1 | MCP refusal of a loopback target told the agent to "pass --allow-loopback"; `brench mcp --allow-loopback` exits 2 (unknown flag). | The MCP hint says "start brench mcp with ALLOW_LOOPBACK=true in its environment". `TestLoopbackHintNamesWhatMCPTakes` | b5fc5ba |
| 2 | `ALLOW_LOOPBACK=true brench mcp` + `benchmark_llm` with `allowPrivate: true` to 127.0.0.1 was refused (the LLM backend passed only AllowPrivate); `run_benchmark`, `compare_targets`, `find_rate` allowed it, as mcp.md says. | `internal/cli/mcp_backends.go` uses `llm.ValidateWith` and `Options.AllowLoopback`. `TestMCPLLMAllowsLoopbackOnly` (fails before) | ea502a1 |
| 3 | `POST /api/llm/{id}/stop` and `/api/find/{id}/stop` on a finished run answered `202 {"status":"stopping"}`; `POST /api/tests/{id}/stop` for a run saved before a restart answered `404 test not found` while GET worked. | Finished: `200` with the final status (as compare and in-memory tests already did). Docs updated. `TestStopAfterFinishSaysHowItEnded` (3 failures before) | b31ea1b |
| 4 | `GET /api/trends/compare` without `a`/`b` was a 404. | 400 without both ids; 404 names the unknown run. | 4d666d2 |
| 5 | `POST /api/insights` with an LLM run answered 200 "No requests completed"; MCP `explain_result` did the same for an LLM run or comparison file (both carry schemaVersion). | 400 / tool error saying what the body is. Tests in api_insights_test.go, `TestExplainRefusesOtherKinds` | 1cf3ada |
| 6 | A saved setup named `.` or `..` was saved (201) but `/api/profiles/..` is cleaned to `/`: GET and DELETE answered the UI page with 200, and it could never be deleted. | Refused on save (400). `TestProfileDotNamesRefused` | 37fe8ec |
| 7 | Start bodies dropped unknown keys silently: `{"url":..,"rate":100}` ran closed-loop at full speed; `"duration":"3s"` (a config-file key) ran the default 10 s; `POST /api/compare` with top-level `requestsPerSecond: 100` (as MCP `compare_targets` takes it) ran closed-loop at ~5,400 req/s. Docs say the body is "a config as in Config files", which refuse unknown keys. | `/api/tests`, `/api/find`, `/api/compare` (and its `base`), `/api/llm` refuse unknown top-level keys with 400 naming the key; file-only keys get a specific message; a run key at the compare top level says it goes in `base`. `$schema` and `x-*` ignored as in files. `TestStartBodiesRefuseUnknownKeys`, `TestStartBodiesKeepUIKeys`; UI checked in a browser (collectConfig for HTTP with every advanced option, stages, WebSocket and gRPC all pass the key check). | 8fc2ccd, 438b65b |
| 8 | MCP `notifications/progress` repeated the same value (`1 1`, `1 1`) while a run drained past its planned time; MCP says progress MUST increase. | Non-increasing notifications are not sent. `TestProgressOnlyIncreases` | 87b6fc1 |
| 9 | Markdown summary (`--md`, share dir `summary.md`, Copy Markdown) put run, step and check names in raw: `### brench: <script>alert('n')</script>`, `<svg/onload=...>` step rows. Other escapes (SLO line) were already `&lt;`. | `cell()` escapes `<` `>` (cli/markdown.go). `TestMarkdownEscapesNames` | 36cdd9f |
| 10 | Run badge was neutral blue for a run that missed its SLO (exit 1, "❌ SLO missed" in the Markdown); a failed `assertions` gate was already red. | Red when an SLO or assertion failed or the run aborted, green only when every gate set passed. docs/site/badges.md. `TestRunBadgeColourFollowsTheSLO` | 7110741 |
| 11 | Share server accepted `{"a":{},"b":{},"metrics":[]}` as a comparison (201) and rendered an empty page and card. | `a.target` and `b.target` required. Added to `TestShareServerSchemaCheck` | 127f08b |

Real output after the fixes (binary from this branch):

```
POST /api/tests {"url":".../demo","rate":100,"duration":"3s"}
{"error":"\"duration\" is a config-file key: the API takes whole seconds as \"durationSeconds\""} [400]
POST /api/compare {..., "requestsPerSecond":100}
{"error":"\"requestsPerSecond\" goes inside \"base\", with the other settings both sides share; at the top level brench would ignore it"} [400]
POST /api/tests/40a17da30b031a8f/stop   (saved before a restart)
{"id":"40a17da30b031a8f","status":"cancelled"} [200]
POST /api/llm/llm-226db8dc41fd2425/stop (completed)
{"id":"llm-226db8dc41fd2425","status":"completed"} [200]
GET /api/trends/compare?a=x
{"error":"give two saved runs: a=ID&b=ID"} [400]
```

## Behaviour changes (call out in the changelog)

- Start bodies with unknown keys are now 400 (was: ignored). The web UI sends only known keys (checked); scripts with typos or config-file-only keys now get an error instead of a different run.
- Stopping a finished LLM run or search is 200 with its status (was 202 "stopping"); stopping a saved run after a restart is 200 (was 404).
- `GET /api/trends/compare` missing ids is 400 (was 404).
- Run badge colour follows the SLO too.
- Profiles named `.`/`..` and empty-target comparison uploads are refused.

## Files outside internal/server, internal/mcp

`internal/cli/mcp_backends.go` (2 lines), `internal/cli/markdown.go` (`cell`), `internal/cli/cmd_share_server.go` (`checkShareDoc`), `internal/render/badge.go` (`RunBadgeText`), docs/guide/web-ui.md, docs/site/badges.md, regenerated site/.

## Found, not fixed

- Comparison metrics CSV (and JSON) put `a`/`b` (merged-histogram values) beside `ratio_b_over_a` (median of per-round values): in one run p99.9 read `a 9.103, b 16.247, ratio 0.7237`. By design (analyze.go), but a reader divides b by a. Worth a column note or renaming in docs; methodology call for the integrator.
- MCP: after `notifications/cancelled` the server still sends the (partial) result; MCP says the receiver SHOULD NOT respond. Harmless (clients ignore it) and the partial numbers are useful; left.
- MCP: `tools/call` with `params` that is not an object answers a JSON-RPC error whose message dumps Go types (`jsontext.Value "json:\"arguments\""`). Cosmetic.
- MCP `compare_targets` schema says `rounds` minimum 2 while 1 is accepted and runs, then says "not enough rounds" (CLI allows 1-50 too).
- Deleting a running test frees the slot at once (`s.current = nil`) while the engine stops in the background; a new run can start during the old one's drain. Engine.Stop cancels in flight, so the overlap is short.
- Wrong methods on `/api/tests/{id}/...` sub-routes answer 404 (plain text for in-memory runs, "test not found" for saved ones), not 405; `/metrics`, `/readyz`, `/s/x` take any method. Minor.
- `POST /api/csv` for an LLM run ignores `?kind=` (any value gives the levels CSV) while runs and comparisons 400 an unknown kind.
- The per-IP rate-limit map in `Server.allow` never drops keys that still have entries (it only deletes empty slices, which it never stores). Bounded by clients on a loopback server; worth a prune for `--host 0.0.0.0`.

UI bugs for r3-surface: none found in this pass (UI was not in scope; the browser check above was only for the API key change).

## Checks

gofmt clean, go vet ok, sitegen/mangen/schemagen -check ok, `go test ./... -count=1` all ok. golangci-lint: 1 issue, pre-existing on sprint17 adfd6f9 and not in my files: `internal/insights/insights.go:408 (*ctx).slotWord is unused`.
