# s17-r3-polish: final-pass queue (server, MCP, comparison CSV)

Branch `s17/r3-polish`, cut from `sprint17` 833dc85, `sprint17` f3de7ed merged in (one conflict, `site/search.json`, resolved by regenerating). Ports 21000-21019. The queue is the "Final-pass queue" in S17-ROUND3.md, plus a hunt over the 405s.

## Fixes

| # | Bug (proved) | Fix | Test | Commit |
|---|---|---|---|---|
| 1 | The comparison metrics CSV put `a`/`b` (merged histograms) next to `ratio_b_over_a` (median of per-round ratios), so b/a did not match the ratio (p99.9: a 9.103, b 16.247, ratio 0.7237). | The column is renamed `median_round_ratio_b_over_a`. A new `merged_ratio_b_over_a` (b / a, 4 decimals, empty when a = 0) sits before it. Docs: cli.md, web-ui.md, and a paragraph in compare.md on why the two ratios differ. The JSON `ratio` keeps its name; its doc now says "median of per-round ratios, not b / a". | `TestVsCSV` | 4c31a49 |
| 2 | MCP `compare_targets` (schema minimum 2) and `POST /api/compare` accepted 1 or 2 fixed rounds, ran them, then said "not enough rounds". `brench vs` refuses them. | `compare.CheckRounds(rounds, untilConfident)` runs in the API (after the env check) and in MCP, before any load. With untilConfident, `rounds` is the batch per look and 1 or more is fine. The MCP schema minimum is now 1 and its description gives the rule; MCP also refuses rounds over 50. Docs: mcp.md, web-ui.md. | `TestCompareAPIRefusesTooFewRounds`, `TestCompareTargetsRoundsRule` | 91fbd81 |
| 3 | MCP `tools/call`, `initialize` or tool arguments with the wrong JSON type returned the decoder's Go struct dump (`jsontext.Value "json:\"arguments\""`). | `jsonProblem()` in protocol.go writes plain messages. | `TestBadParamsArePlain` | ac05dd8 |
| 4 | DELETE on a running test freed the run slot at once, so a new run could start while the old one drained. | `Server.draining` keeps the slot until the deleted run has stopped. A start in that window gets `409 {"error":"a deleted test is still stopping: try again in a moment"}`; tests, find and compare all check it. | `TestDeleteRunningHoldsSlotUntilStopped` (fails on the old code: "a new run started while the deleted one was stopping") | a537d7e |
| 5 | A wrong method on `/api/tests/{id}/...` returned 404. `/metrics`, `/readyz`, `/health` and the page routes (`/s/x`, any `/` path) accepted any method. Most 405s had no `Allow` header. | `methodNotAllowed(w, allow...)` (JSON `{"error":"use GET or POST"}` plus `Allow`), `onlyGet`, and `route()` for sub-routes of tests, compare, find and LLM: a known action with the wrong method gets 405, an unknown action 404 `no such route: PATH`. Every 405 in internal/server now sends `Allow`. web-ui.md has one sentence on this. | `TestWrongMethodIs405WithAllow` | 6ac7de5, 2f3e34f |
| 6 | `POST /api/csv` and `GET /api/llm/{id}/csv` for an LLM run returned the levels table for any `?kind=`. | No kind or `levels` is accepted. Anything else gets `400 unknown CSV kind "x": an LLM run has one table, levels`. | `TestLLMReportAndCSV` | 1dd58d2 |
| 7 | The per-IP rate-limit map never dropped a key: the sweep only deleted empty slices, which are never stored. | Once the map passes 1000 keys, keys whose last hit is over a minute old are dropped. | `TestRateLimitDropsIdleKeys` | 7e1f1d7 |
| 8 | After `notifications/cancelled`, MCP still sent the partial result. MCP 2025-06-18 says the receiver SHOULD NOT respond. | The conn records cancelled ids and sends no response for them. `run_benchmark` still saves what ran to history, marked cancelled (unless `save:false`). mcp.md says so. | `TestCancelStopsRun` (now: no reply arrives for the cancelled id, the load slot frees, ping still answers) | b7cd0b6 |

## Real output (binary from this branch, 127.0.0.1:21000)

```
POST /api/compare {"targetA":..,"targetB":..,"rounds":2}
{"error":"rounds 2 is too few to compare: use 3 or more (4 can reach significance, 6 is the default), or untilConfident"} [400]
POST /metrics       -> 405  Allow: GET, HEAD   {"error":"use GET or HEAD"}
DELETE /readyz      -> 405  Allow: GET, HEAD
POST /s/x           -> 405  Allow: GET, HEAD
PUT /api/tests      -> 405  Allow: GET, POST
GET /api/tests/ID/stop -> 405  Allow: POST   {"error":"use POST"}
POST /api/csv?kind=metrics (comparison body)
metric,unit,lower_is_better,a,b,merged_ratio_b_over_a,median_round_ratio_b_over_a,ci_low,ci_high,p,significant,better
p99.9,ms,true,9.103,16.247,1.7848,0.7237,0.5,1.1,0.3,false,
POST /api/csv?kind=steps {"levels":[]}
{"error":"unknown CSV kind \"steps\": an LLM run has one table, levels"} [400]
brench mcp:
{"id":2,"error":{"code":-32602,"message":"tools/call: params must be a JSON object, not a string, like {\"name\": \"list_runs\", \"arguments\": {}}"}}
{"id":3,"result":{"content":[{"text":"list_runs: invalid arguments: \"limit\" must be a whole number, not a string"}],"isError":true}}
{"id":4,"result":{"content":[{"text":"compare_targets: invalid arguments: rounds 2 is too few to compare: use 3 or more (4 can reach significance, 6 is the default), or untilConfident"}],"isError":true}}
```

## Behaviour changes (for the changelog)

- Comparison metrics CSV: `ratio_b_over_a` is renamed `median_round_ratio_b_over_a`, and `merged_ratio_b_over_a` is added before it (CLI `--csv`/`-o csv`, `GET /api/compare/{id}/csv`, `POST /api/csv`). The web download fetches the server CSV (compare.js uses `csv?kind=metrics` and `POST /api/csv`), so the web needs no change.
- API and MCP comparisons with fewer than 3 fixed rounds are refused (400 / tool error) instead of running with no verdict.
- A cancelled MCP call gets no response.
- 405 with `Allow` where there was 404 (test sub-routes with a wrong method) or 200 (`/metrics`, `/readyz`, `/health`, the page routes with a non-GET method; a POST to an unknown non-API path used to return index.html).
- A start right after deleting a running test can get 409 for a moment.
- LLM CSV refuses an unknown `?kind=`.

## Found, not fixed

- `compare.Validate` still says `--rounds N is out of range: use 1-100` for a negative or >100 value in API and MCP. It is shared with `brench gate`, which takes 2-100, so I left it.
- `bench.Compare` (library) still accepts 1-2 rounds and returns no verdict. The lib workstream owns it: one `compare.CheckRounds` call would fix it.
- web `compare.js` describes the CSV as "both sides, B/A, the 95% CI and p". That is still true; no web change is needed.

## Checks

After the merge with sprint17 f3de7ed: gofmt clean, `go vet ./...` ok, `golangci-lint run` 0 issues, sitegen/mangen/schemagen `-check` ok. `go test ./... -count=1`: all 39 packages ok, no failures.
