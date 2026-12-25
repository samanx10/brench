# Handoff: s10-audit (Sprint 10, core audit)

Status: done (one known item documented instead of built: h1 wantConn hand-off)

Branch `s10/audit` in `../brench-wt/s10-audit`, cut from `sprint9` (`82eec23`). Local commits only, nothing pushed.

Method: three read-and-probe passes (engine; server/dist/mcp/store security; compare/gate/importer/llm), every finding proven by a failing probe test or a real-binary run before fixing; each fix has a regression test. Unproven suspicions are listed at the end, not fixed.

## Findings (ranked by user impact)

| # | Bug | Impact | Repro (proof) | Fix | Test | Commit |
|---|---|---|---|---|---|---|
| 1 | `POST /api/llm` sent the operator's key (`BRENCH_LLM_API_KEY_ENV`) to any `baseUrl` in the request; with CORS `*` and no Content-Type check, any web page could trigger it | high (secret exfiltration) | probe: attacker server received `Bearer sk-operator-secret` (cross-origin text/plain POST, 202) | `llm.ServiceKey`: key only to hosts in `BRENCH_LLM_API_KEY_HOSTS`; key without list = refused (serve and MCP) | `TestServiceKeyGoesOnlyToListedHosts`, `TestLLMKeyNotSentToUnlistedHost` | `6c5ad17` |
| 2 | serve history/API kept Authorization, Cookie, URL userinfo and `?api_key=` values; readable cross-origin (`ACAO: *`) | high (principle 5) | probe: `GET /api/tests` with `Origin: evil` returned all three secrets; store kept `Bearer hdr-secret` | `loadtest.RedactCredentials` in `shownConfig` (store, API, WS final frame) and on store reads (old history) | `TestHistoryRedactsCredentials` | `57f20b5` |
| 3 | cross-site `text/plain` POST started runs (no preflight), WS `CheckOrigin` always true, no Host check (DNS rebinding), CORS default `*` | high | probe: 15 cross-origin runs; real serve: same POST now 403 | `originGuard`: non-GET and WS upgrades from other origins 403 unless `--cors` lists them; loopback listener refuses non-loopback `Host`; CORS default `""` (same origin; `"*"` opt-in) | `TestCrossOriginWritesRefused`, `TestLoopbackListenerRefusesForeignHost` | `57f20b5` |
| 4 | OpenAPI spec fetched by URL: `$ref: "C:/Users/x/secret.json"` parsed as scheme `c`, read from disk into a body sent to the target | high (local file read, Windows) | probe: `ReadFile("c:/Users/victim/secret.json")`, body held the file | `join`: a ref in a remote document must resolve to http(s) | `TestRemoteSpecNeverReadsLocalFiles` | `06a74fa` |
| 5 | h1 (default client) dropped Basic auth from URL userinfo (`http://u:p@host/`): 100% 401 vs 100% 200 on net/http | high | probe: h1 5661/5661 x 401, nethttp 3678 x 200 | `prepareStep` turns userinfo into the Authorization header (explicit header wins) and strips it from the URL | `TestURLUserinfoSendsBasicAuthOnBothClients` | `6940c78` |
| 6 | interleaved gate passed a current build that completed 0 requests (0 ratios dropped, errorRate 0) | high (CI passes a dead build) | probe: 8 rounds -> `pass` | gate `errorRate`: a run with a config and 0 requests is 100% | `TestDeadBuildFailsTheGate` | `5d27a9d` |
| 7 | `[::]` not private: `http://[::]:port/` passes the guard (connects to loopback on Linux/macOS); 100.64/10 (CGNAT/Tailscale) not private | med-high | `isPrivateIP(::)=false`; serve `POST /api/tests http://[::]:19017/` -> 201; real binary now refuses | `IsUnspecified()` and 100.64.0.0/10 in `isPrivateIP` (all guards share it) | `TestPrivateIPCoversUnspecifiedAndSharedSpace` | `e875ea3` |
| 8 | rate limits trusted client-sent `X-Forwarded-For`/`X-Real-IP` | med | probe: 15 runs from one client | trusted only from a loopback peer | `TestClientIPIgnoresForwardedHeadersFromRemotePeers` | `57f20b5` |
| 9 | "one active test" check-then-act race: concurrent POSTs started N engines (worker limit bypassed, orphans) | med | probe: 3 and 2 runs created together | `busyLocked` re-checked under the lock that claims the slot, `testStarting` until `Start` returns (compare checks it too) | `TestOnlyOneTestStartsUnderConcurrentCreates` | `57f20b5` |
| 10 | `/ws/tests/{id}` ping goroutine + ticker never exited; snapshot writes had no deadline | med (leak per connection) | probe: 20 goroutines alive after 20 clients left | stop channel; 10 s write deadline | `TestWSPingGoroutineEndsWithTheConnection` | `57f20b5` |
| 11 | OpenAPI example generation had no budget: fan-out schemas hang the import | med | 5 KB spec, 6 levels x 14: 50.9 s (old) -> 10 ms | per-value budget (2,000 then required only, 20,000 hard) with a note; JSON-pointer replacer hoisted, `%` decoded first (RFC 6901) | `TestOpenAPIFanOutSchemaImportsQuickly` | `eb45ff6` |
| 12 | `brench vs`: a 0.001% error rate on one side ("significant") refused a 3x p99 winner, message "failed 0% (A 0%)" | med | probe | refuse only when the gap > 1 pp (`MinErrorRateGap`, like the gate) or a side > 5% | `TestTinyErrorRateDoesNotBlockWinner` | `18e11f2` |
| 13 | weighted mode: a step that needs only a cookie did not wait (known item b) | med | Sprint 9 smoke: 10-13 x 401 on `/welcome` | additive `steps[].needsCookies` (needs `cookies: true`, weighted only); sender tracks jar cookie names (deletes count); `import har --weighted` fills it | `TestWeightedStepWaitsForItsCookies`, `TestNeedsCookiesPlan`, `TestStoreCookiesTracksDeletes`, weighted golden | `9f4e163` |
| 14 | distributed closed-loop agent lines read "share 2 workers, 0 calls/s" (known item a) | low-med | Sprint 9 smoke | `AgentReport.RPS` (requests / measured duration); line says `2 workers, 1500.0 calls/s measured`; constant-rate keeps the target | `TestAgentShareTextClosedLoopShowsMeasuredRate`, `TestTwoPipeAgentsMergeToTheSum` | `55eda78` |
| 15 | store lost update: serve's next save erased runs `brench mcp` saved into the same file | med-low | probe | merge unknown, not-deleted runs from the file when it changed since last read/write | `TestStoresSharingAFileKeepEachOthersRuns` | `3ed389a` |
| 16 | partial distributed constant-rate result: targetRps = full rate (100) vs 50 measured | low-med (false "fell behind") | probe | targetRps = sum of reporting agents' `Rate` | `TestPartialMergeTargetIsTheReportingShares` | `28d7221` |
| 17 | h1 reused an idle connection with unsolicited buffered bytes (server wrote past Content-Length): next GET failed "malformed HTTP version" | low-med | probe vs net/http | drop idle conns with `Buffered() > 0` for every method (the `connGone` poll stays non-replayable only) | `TestH1DropsIdleConnWithUnsolicitedBytes` | `db5e40a` |
| 18 | `--json`/share/Markdown kept URL userinfo and query secrets (curl `-u` + URL creds left `u2:p2@`) | low-med | probe | `loadtest.RedactURL` in cli `redactResult`; curl import always strips userinfo | `TestRedactResultHidesURLCredentials`, `TestCurlUserFlagStillStripsURLCredentials`, `TestRedactURL` | `abeda56`, `08b7935` |
| 19 | curl `-H 'Content-Type:'` did not remove the default header | low | probe | removed names suppress defaults and earlier values | `TestCurlEmptyHeaderRemovesDefault` | `08b7935` |
| 20 | LLM per-stream tok/s = n/(e2e-ttft), n/(n-1) too high (14% at 8 tokens) | low | probe: 2 tokens 100 ms apart -> 20 tok/s | (n-1)/(e2e-ttft) = 1/ITL; schema doc and case-study derivation updated | `TestPerStreamTokensPerSecCountsTokensAfterTheFirst` | `8395a6f` |
| 21 | SSE lines ending in a lone CR were one line | low | probe | byte reader: LF, CRLF, CR; a CR line is not held back for the next byte | `TestSSELineEnds` | `88416db` |

Docs touched (one-liners, other owners): `docs/guide/cli.md` + `README.md` + `internal/cli/app.go` help (`--cors` default), `docs/guide/llm.md` (`BRENCH_LLM_API_KEY_HOSTS`), `docs/guide/config.md` + `import.md` (`needsCookies`), `docs/guide/faq.md` (blocked ranges), `docs/report-schema.md` (`needsCookies`, per-stream formula), `docs/case-studies/llm-streaming-knee.md` (derivation). `site/docs` regenerated (`sitegen -check` ok). `internal/models/models.go`: additive `Step.NeedsCookies`.

## Known item (c): h1 wantConn hand-off - not implemented, why

net/http lets a request waiting on its own dial take a connection another request just freed; the dial then finishes into the idle pool. Doing that in h1 changes what brench measures: the abandoned dial's httptrace callbacks (DNS/connect/TLS start/done) fire on the sender's tracer after that sender has moved on, so they land in a later request's phase breakdown. Each sender reuses one tracer (`tr.reset()` per request), and the tracer timestamps events when the callback runs, so they cannot be replayed onto the right request afterwards. Keeping phases identical needs a per-dial trace recorder with explicit timestamps (tracer API change in the hot path) and a dial goroutine per miss. The connection count difference (h1 50 vs net/http 19-45 at 50 workers) is real and only in new-connection counts, not in latency or throughput. Suggest: a separate engine task with the tracer change and `BenchmarkSendLateness`/CPU checks.

## For other workstreams

- web: history configs now show `[redacted]` for Authorization/Cookie/`*token*`... headers and `redacted@`/`?api_key=redacted` in URLs, so "edit and re-run" from history no longer carries credentials (by design, principle 5). The UI may want a hint to re-enter secrets.
- cli/start: `brench serve` CORS default is now same-origin; a separate UI on another origin needs `--cors https://that.origin`. `BRENCH_LLM_API_KEY_HOSTS` is new and required when `BRENCH_LLM_API_KEY_ENV` is set (serve, mcp); CHANGELOG entry needed (I did not edit CHANGELOG).
- orchestrator: `Step.NeedsCookies` (models, additive) documented in report-schema.md.

## Unproven suspicions (not fixed)

- net/http path: abandoned dials' trace callbacks may land in the next request's phases (the same reason as item c), not measured.
- `categorizeError` falls back to the innermost error text, which can carry server bytes (truncated to 120 chars) into reports.
- `compare.Redact` does not scrub query secrets in `A.Target`/`B.Target`; serve's profiles map ignores `--store-path` and has no count limit; TCP agent serves one session at a time (an unauthenticated peer can hold the slot ~10 s per connect); share-server `ipLimiter` resets after 10k addresses and limits per exact IPv6 address.
- compare Mann-Whitney uses the normal approximation for small n with ties (often for errorRate); HAR `postData.params` may double-encode; Swagger 2.0 without `schemes` defaults to https.
- Ramp-up overlaps warmup (looks like a design choice).
- store: a write by another process between the stat and the rename is still lost (no file lock).

## Evidence

- Windows 11, Go 1.27.5: `gofmt -l` clean, `go vet ./...` clean, touched packages' tests ok; full `go test ./... -count=1` on the final code tree (`926d402`): 23 packages ok, 0 failures.
- Real binaries (scratchpad, 127.0.0.1:19000-19001, stopped by PID): `brench http://[::]:19000/` refused ("is a private or loopback address"); `run http://alice:pw@127.0.0.1:19000/ --json` stores `http://redacted@127.0.0.1:19000/`; `serve --port 19001`: cross-origin text/plain POST 403, `Host: evil.example` 403, plain JSON POST 201, `localhost` UI 200, history shows `[redacted]` and not the bearer token.
- Old-code checks: server tests fail on the pre-fix server files (cross-origin 201, foreign Host 200, XFF ip, 12 secret leaks); OpenAPI fan-out test 50.9 s on old code.
- Not run: `-race` (no gcc on Windows; Docker container not used this time), Mac.
