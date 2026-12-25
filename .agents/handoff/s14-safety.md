# Handoff: s14-safety (Sprint 14)

Status: **done.** Branch `s14/safety` in `../brench-wt/s14-safety`, cut from `sprint13` `1331d55`. Local commits only, nothing pushed. The smoke target (127.0.0.1:19800) was stopped by PID.

## What landed

| # | Item | Fix | Test | Commit |
|---|---|---|---|---|
| 1 | `POST /api/tests` create response echoed headers, proxy login, URL secrets and caPem | `config` is now `RedactCredentials(RedactProtocol(shown))`, like history. Checked every other config echo: GET `/api/tests[/{id}[/results\|report.html\|csv]]`, WS frames (`shownResult`), compare create/list/get (`compare.Redact`), LLM create/list/get (stored redacted, `redactLLM`), posted `/api/csv` and `/api/report.html`, MCP `run_benchmark`/`compare_targets`/`benchmark_llm` (`redactResult`, `compare.Redact`, `RedactURL`): all already redacted. Not changed: `/api/profiles` (saved setups keep headers on purpose; file 0600). Docs: web-ui.md. | `TestCreateResponseIsRedactedLikeHistory` (fails without the fix) | `1d0c87d` |
| 2 | Template values not URL-escaped | `internal/loadtest/urlescape.go`: at plan time each printing action of a URL template is classified by the literal text before it: path -> one segment (`url.PathEscape`, `/` -> `%2F`), query -> key/value (`url.QueryEscape`), scheme/host and fragment -> as written. Actions using `urlquery`, `pathescape`, `queryescape`, `relpath`, `slice` or the new `raw` are left alone. Bodies, headers and checks unchanged. New template funcs `pathescape`, `queryescape`, `raw`. Implementation: the escaped action is wrapped in two marker TextNodes; text/template writes a TextNode with one `Write` of the node's own slice, so the sender's `urlWriter` recognises markers by slice address (a value cannot fake one) and escapes in place: no extra allocations. `brench import` (correlate.go) writes `{{raw .Vars.x}}` where the recording sent a value that escaping would change. Docs: config.md Templates. | `TestURLTemplatesEscapeValues` (17 cases incl. if/with, `$x :=`, missing value), `TestBodiesAndHeadersAreNotEscaped` (real engine run), `TestEscapeTablesMatchNetURL` (all 256 bytes vs net/url), `TestValuesCannotFakeEscapeMarkers`, `TestCorrelateUnescapedURLValueUsesRaw`; real binary: `/users/{{.Data.id}}?q={{.Data.q}}` with `Ann Lee`/`shoes & socks` and `a/b`/`x#y?z` sent `/users/Ann%20Lee?q=shoes+%26+socks` and `/users/a%2Fb?q=x%23y%3Fz` (server decoded q correctly) | `5794aaf` |
| 3a | (found) a proxy answering CONNECT with non-2xx crashed the process: `conn, err = g.httpConnect(...)` set conn to nil, then `conn.Close()` | keep the dialled conn separate from the tunnel | `TestProxyGuardRefusedTunnelIsAnError` (panics on the old code) | `39ac95d` |
| 3b | Proxy guard pinned one IP per host:port for the whole run | Pin now lasts `pinTTL` 30 s, then resolve again and check **every** address again (rebinding to private, or a mixed answer, is refused and the old pin is dropped, never reused). Moves to another public IP are followed (stays on the current IP if still in the answer). A refused tunnel (CONNECT non-2xx, SOCKS5 failure code) moves to the next checked address of the same answer; once all failed, the next dial re-resolves. Temporary DNS failure at re-resolution keeps the old checked addresses for `pinRetry` 5 s. One caller re-resolves while others keep the old pin (no stampede). IP literals never re-resolved. IPv4 still first, IPv6 kept as fallbacks. Docs: config.md connection.proxy. | `TestProxyGuardReresolvesAfterTTL`, `TestProxyGuardKeepsCheckedAddressWhileDNSIsDown`, `TestProxyGuardMovesOnWhenATunnelFails` (fake DNS + fake clock + fake proxy) | `a231e28` |
| 4 | "ended after 0.0 s of the measured window" | `measuredFor`: `< 1 ms` -> "ended as the measured window started", `< 1 s` -> "after N ms", else "after 12.4 s" | `TestDataNoteShortRuns` | `c3ec82b` |
| 5a | (security pass) `POST /api/llm` and MCP `benchmark_llm` ignored `MAX_WORKERS` (256 streams allowed) and a `requestsPerLevel` sweep had no time bound (only `duration x levels` was checked) | `llm.CheckServerLimits` (levels <= MaxWorkers; duration sweep <= MaxDuration) and `llm.RunWithin` (a `-n` sweep gets a MaxDuration deadline, ends `cancelled` with an Error naming the limit). Docs: web-ui.md. | `TestLLMAPIKeepsServerLimits` (fails without the fix: 202 for 64 streams on an 8-worker server) | `0961ec0` |
| 5b | (security pass) `POST /api/insights`, `/api/csv`, `/api/report.html` take 16 MiB each with no concurrency bound (memory DoS on a published serve) | at most 4 in flight (`bigPost`), more get 503 + `Retry-After: 1`. Docs: web-ui.md. | `TestBigResultUploadsAreBounded` | `311773a` |
| - | site | `go run ./scripts/sitegen` (config.html, web-ui.html); mangen not needed (no flag help changed) | `sitegen -check` ok | `c7f1fd5` |

## Security pass: what I checked (Sprints 12-13 additions)

- Origin/Host guard (`originGuard`): every non-GET and WS upgrade needs no Origin, same host, or `--cors`; loopback listener requires a loopback Host unless `--allowed-hosts` adds names; health probes only for GET /health,/readyz. `Origin: null` refused. OK.
- `/api/csv`, `/api/report.html`: POST only, origin guard, 16 MiB `MaxBytesReader`, credentials redacted (`RedactCredentials`/`redactLLM`), filenames via `rptSafeName`, HTML via html/template with CSP `default-src 'none'`; every `template.HTML` cast is numbers or escaped text; `bg` CSS colours are constants. CSV cells starting with `= + - @ \t \r` are quoted against formula injection (render/csv.go). Added the concurrency bound (5b).
- LLM routes: create rate limit 10/min, 1 MiB body, private-address rule, key from env only; GET returns stored-redacted runs; report/CSV redacted. Added server limits (5a).
- `--allowed-hosts`: exact names, `loopback`, `*` (warns); `/demo` answers self peers only. OK.
- `/metrics` (serve): GET, read-only; labels are run name, protocol, step/check names (config text, templates unrendered), data source names (file name only), bounded error kinds; no URLs or values. OK.
- Data feeders: `data.file` (top and steps) refused from API/MCP/agents; inline rows capped (10,000 rows / 1 MiB API+MCP, 12 MiB agents); files 1 GiB max, CLI only. A config file can name any readable file as data (relative to the config dir or absolute): inherent to running a local config, like `curl -K`; not changed.
- Proxy fields: scheme allow-list (http, https, socks5, socks5h), `env` refused remotely, loopback proxy refused up front, guard now re-resolves (3b), the nil-conn crash fixed (3a).
- MCP: stdio only (no network listener). `explain_result`/`check_regression` read any `.json` path up to 64 MiB the MCP client names: local trust boundary, output is derived (no file echo). `writeReport` file name from `mcp-<nanos>`. OK.
- Regex checks/extracts are RE2 (no ReDoS). `/api/profiles`: 200 x 1 MiB, name <= 64; whole file rewritten per save (not changed, noted below).

## Behaviour changes (for CHANGELOG)

- **URL template values are escaped** for the path segment or query value they stand in. Configs that put URL syntax in a value (a whole query string `a=1&b=2`, several path segments `items/42`) need `{{raw .Data.x}}`. New template funcs `pathescape`, `queryescape`, `raw`. `brench import` emits `raw` where the recording sent an unescaped value. Documented in docs/guide/config.md.
- Proxy guard re-resolves each target every 30 s (every address checked each time) and fails over to the next checked address when the proxy cannot open a tunnel.
- `POST /api/tests` create response redacts the echoed config.
- `POST /api/llm` / MCP `benchmark_llm`: concurrency above `MAX_WORKERS` refused; `requestsPerLevel` sweeps stop at `MAX_DURATION` (status `cancelled`, error names the limit).
- Result uploads: 4 at once, then 503.
- Data-exhausted note in ms under a second.

## Benchmarks (Windows, 8 CPUs, noisy box: other agents running)

- `BenchmarkNewRequest/static` (no template, the common path): unchanged code path; 227-248 ns/op, 384 B, 3 allocs after.
- New `BenchmarkRenderURL` (path + query value): before 685-746 ns/op (best runs), after 747-1002 ns/op in the same quiet window, both **304 B/op, 11 allocs/op**. A first version using an appended template function cost ~2x and +6 allocs; replaced by the marker writer. Numbers are from `-benchtime=1s -count=6`, before (plan.go/sender.go stashed) and after run back to back.

## Tests

- Package runs: loadtest, importer, server, cli, mcp, llm ok after each change (one loadtest run hit `TestEngineEvaluatesConfigSLO: hard deadline exceeded` under heavy machine load, 474 s package time; rerun of that test 3x ok; it does not use templates or the proxy).
- gofmt clean, `go vet ./...` clean, golangci-lint (loadtest, importer, server, cli, llm): 0 issues. No `-race` here (CGO off on Windows).
- Full `go test ./... -count=1` on `c7f1fd5`: 28 packages ok, 1 failed: `internal/loadtest` `TestEngineRecordsClientCPU` ("-n run: clientCpuPct 0"). **Pre-existing flake, not from this branch:** on a detached checkout of `sprint13` `1331d55` it fails 2 of 10 runs (`-count=10`), here 1 of 5. The -n part measures 80 requests over 0.8 s; Windows process times tick every 15.6 ms, so the window can show 0 CPU. Engine owner: relax that assertion (>= 0, or a longer/heavier window). The `loadtest` package otherwise passed (and passed whole in an earlier package run on this branch).

## Left / for the integrator


- Owner files touched outside "engine": `internal/importer/correlate.go` (raw for unescaped URL values), `internal/llm/limits.go` (new), `internal/cli/mcp_backends.go` (uses it), `internal/server/*` (orchestrator-owned: handlers.go create response, api_llm.go, api_ui.go, server.go `bigPosts`).
- `docs/report-schema.md` untouched (no schema change).
- Not done: http:// forward requests through a proxy re-resolve on TTL but do not fail over on a proxy 502 (a 502 can be the target's own answer). Proxy guard still cannot be exercised end to end with a real binary on one machine (loopback proxy needs `--allow-private`, which turns the guard off).
- Templates in a URL before the path (`http://{{.Data.host}}/`) stay raw (documented as unsupported anyway); `{{define}}`/`{{template}}` sub-templates inside a URL are not rewritten (raw).
- The marker writer relies on text/template writing each TextNode with one `Write(node.Text)` (true in Go 1.27 exec.go); `TestURLTemplatesEscapeValues` would fail if that ever changes.

## Follow-ups (coordinator, same session)

| Item | Fix | Test | Commit |
|---|---|---|---|
| `TestEngineRecordsClientCPU` flake (2/10 on sprint13: 80 requests over 0.8 s used less CPU than one 15.6 ms Windows process-time tick, so the share rounded to 0) | Production behaviour kept (a share that rounds to 0 is omitted, as report-schema.md says). The -n part of the test now targets a handler that spins 3 ms per request (~240 ms CPU in the window, well above the tick). | 20 consecutive passes: `go test ./internal/loadtest -run '^TestEngineRecordsClientCPU$' -count=20` -> 20/20 PASS | `8c375cd` |
| `/api/profiles` could hold 200 x 1 MiB and rewrote the whole file (up to 200 MiB) on every save/delete | Each setup at most 1 MiB of JSON (413), all setups at most 8 MiB together (409, "delete some first"), count 200 as before; replacing counts only the new size, delete frees it; a file over the limits loads only what fits (logged). So one request rewrites at most 8 MiB. Docs: web-ui.md, site regenerated. Note: the web UI ignores the server's answer when saving (keeps the setup in the browser), as it already did for the 200-count refusal; showing the 409 is UI-owned work. | `TestProfilesAreCappedInTotalSize`, existing `TestProfilesFollowStorePathAndAreCapped` | `8586300` |

Second full `go test ./... -count=1` (on `8586300`): 28 packages ok, 1 failed: `scripts/fakellm` `TestKneeFromSaturatedServer` (timing under load: "c=8: brench TTFT p50 25.8ms is below the server's 41.8ms"). It calls `llm.Run` directly, not code this branch changed. Rerun with `-count=5`: ok. `internal/loadtest` (incl. the client CPU test) and `internal/server` passed in that run and in the package run before it. gofmt, `go vet ./...`, golangci-lint (loadtest, server): clean.
