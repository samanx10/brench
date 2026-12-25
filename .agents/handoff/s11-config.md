# Sprint 11 — config workstream handoff

Branch `s11/config` (from `sprint10`, `cb08932`), worktree `brench-wt/s11-config`. Local commits only, not pushed.

## Landed

| Commit | What |
|---|---|
| `f05c484` feat(engine) | models: `TestConfig.TLS *TLSOptions {insecure, sni, minVersion, caFile, caPem, certFile, keyFile}`, `HTTP *HTTPOptions {version}`, `Connection *ConnectionOptions {proxy, resolve[], connectTo[], connectTimeoutMs, maxConns, disableKeepAlive}` (additive, schema 2). New `internal/loadtest/client_config.go`: `validateClientOptions` (called from `ValidateConfig`; resolve/connectTo destinations go through `checkHost` with `limits.AllowPrivate`), `checkRemoteClientOptions` (called at the end of `CheckRemoteConfig`: refuses caFile/certFile/keyFile/proxy, caps caPem at 64 KiB), `ClientOptionsFromConfig`, `Engine.applyConfigClient` (in `Start` before `newHTTPClient`: builds TLS only if `e.tlsConfig == nil`, transport only if `transportOpts` is zero; never reads files), `RedactClientOptions` (proxy userinfo, tls file base names; called from `RedactCredentials`). |
| `d74e63f` feat(cli) | `configclient.go`: `runOptions.withConfigClient(cfg)` at the top of `engineSetup` fills unset flags from the file (flags win per field; contradicting flag drops the file value). `runOptions.caPEM` (no flag) handled in `tlsConfig`. `--agents`: `inlineClientFiles` (caFile -> caPem) + `CheckRemoteConfig` before dialling. `redactResult` calls `RedactClientOptions`. |
| `43babab` feat(dist) | `CapConn = "conn1"` announced by agents; controller refuses a config with client options on an agent without it. Agents already run `CheckRemoteConfig` + `ValidateConfig` (own `--allow-private`). |
| `175a2c0` feat(server) | `GET /api/tests/{id}/csv?kind=windows|steps` (`internal/server/csv.go`, `render.RunCSV`), engine and store branches. API refusal tests. |
| `01231d6` feat(mcp) | `run_benchmark`: `tls {insecure, sni, minVersion, caPem}`, `http {version}`, `connection {resolve, connectTo, connectTimeoutMs, maxConns, disableKeepAlive}` (mcp-local structs, strict decoder; caFile/certFile/keyFile/proxy get a "local-only" hint). Schema in tools.go. |
| `9268735` feat(ui) | Advanced > "TLS & connection" fieldset (index.html, 3 CSS lines in style.css, config.js: `clientOptions`, `clientCli`, `clientSummary`, form read/apply, HTTP-only fields hidden for ws/grpc, insecure warning banner). Copy CLI emits flags; `caPem` -> needsFile. Node test `internal/server/webui_conn_test.go`. |
| `64724f6` fix(ui) | report.js CSV button is now a link to the server CSV (+ "Steps CSV" for scenario runs); disabled for runs the server does not hold and schema-1 runs. `intervalsCsv` removed from normalize.js. |
| `62022a0` docs | config.md (new "TLS and connections" section), report-schema.md (TestConfig rows), cli.md (--agents note), web-ui.md (Advanced, CSV, API rows), mcp.md. `site/docs` regenerated (`sitegen -check` ok). |

## For the integrator / other workstreams

- Files outside the cli/config area touched: `internal/models/models.go` (additive), `internal/loadtest/{config,proto_config,engine,redact}.go` (one call each), `internal/dist/{protocol,agent,controller}.go`, `internal/server/handlers.go` (two csv branches), `docs/report-schema.md`. `options.go` untouched.
- load workstream also touches the dist protocol: my capability is the separate `conn1`; agent hello now sends `Caps: []string{CapProto, CapConn}` — merge both additions.
- ux: I touched only the TLS fieldset in index.html/style.css, `config.js` (new functions + 4 call sites: needsFile, cliCommand, summarize's `sumAdvanced`, collectConfig return, applyConfig) and the CSV button in report.js. No `data-help` keys were added for the new fields (help buttons are ux's): keys to add if wanted: tlsInsecure, tlsSni, tlsMin, httpVersion, connectTimeoutMs, maxConns, keepAlive.
- CLI flags are still refused with `--agents` (unchanged); options reach agents only through the config file.
- `connection.maxConns` is per agent (not split).

## Evidence

- `gofmt` clean, `go vet ./...` clean, full `go test ./... -count=1`: 25 packages ok (Windows 11, Go 1.27.5, node present so web tests ran).
- Real binaries, 127.0.0.1:19240 (serve --allow-private) and 19241/19242 (scripts/target, self-signed TLS): API run with `tls.caPem` + `minVersion 1.3` + `http.version 1.1` + `maxConns 2`: 21,308 req, 0 failed; CSV endpoint headers `text/csv`, attachment `brench-<id>-windows.csv`; caFile and proxy -> 400 with the field named. Browser (Playwright, 1440 and 375 px): section renders, warning shows when skip-verify is checked, summary "skip cert checks · HTTP/1.1 · connect 2000 ms"; a run started from the form used `{tls:{insecure}, http:{1.1}, connection:{connectTimeoutMs:2000}}` (4,811 req, 0 failed) and the CSV link pointed at `/api/tests/<id>/csv?kind=windows`, first row `t_s,requests,throughput_per_s,...`. `brench run -f cfg.yaml` (caFile, minVersion 1.3, http 2, maxConns 2): 28,128 req 100% ok; with `--http1` override 22,118 req, report tls `{minVersion, caFile: "ca.pem"}`.
- Screenshots: scratchpad `s11-config/adv-1440.png`, `adv-375.png` (temporary).

## Left / notes

- Config file paths resolve from the current directory (same as grpc.protoset), not from the config file's directory.
- No `examples/` config for TLS (examples are validated and would need real cert files).
- `-race` not run (no gcc on Windows).
