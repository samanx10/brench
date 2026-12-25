# Handoff: s13-safety (Sprint 13)

Status: **done.** Branch `s13/safety` in `../brench-wt/s13-safety`, cut from `sprint12` `8caf183`. Local commits only, nothing pushed. Servers used for the browser pass (serve on 127.0.0.1:19620) were stopped by PID.

## What landed

| # | Item | Verdict | Fix | Test | Commit |
|---|---|---|---|---|---|
| 1 | Config file paths resolved from the cwd | real | `resolveConfigPaths` (internal/cli/configpaths.go), called in `LoadConfigFileEnv`: `tls.caFile/certFile/keyFile`, `grpc.protoset/protoFiles/importPaths`, `data.file` (top level and steps) join the config file's dir; absolute, rooted and drive-qualified paths unchanged; `protoFiles` without `importPaths` get the config dir as import path. The old data-only join in `applyData` removed (would double-join). Flag paths stay cwd-relative. Docs: config.md, grpc.md. | `TestConfigFileCAFileIsRelativeToTheConfig`, `TestConfigFileProtoFilesAreRelativeToTheConfig`, `TestResolveConfigPaths`, existing `TestRunConfigDataPathIsRelativeToTheConfig` (the 3 e2e tests fail without the call) | `92ed62b` |
| 2 | Inline `tls.caPem` (up to 64 KiB) in stored runs | real | `loadtest.RedactCAPEM` -> `[redacted: N bytes, sha256 <16 hex>]` in `RedactClientOptions` (store, API, compare, MCP, CLI `--json`); old stored runs redacted on read. A config sending the placeholder back is refused: "saved runs keep only the CA's size and fingerprint ... Give the CA again". Web Run again stops and names the CA (Copy CLI + `--cacert`, or the API). Docs: config.md, web-ui.md. | `TestHistoryKeepsOnlyTheCASizeAndFingerprint` (fails without the fix), `TestWebRerunDropsRedactedCredentials` | `3448bac` |
| 3a | `--proxy` bypassed the private-address guard (dialer saw only the proxy) | real | `internal/loadtest/proxyguard.go`: with a proxy URL and private targets blocked, targets are resolved here (cached per host:port for the run), any private address (also after connectTo) refused; https = brench's own `CONNECT ip:port` then normal TLS with the URL host as SNI; http = `ip:port` in the request line (`URL.Opaque`) and the original Host header; socks5 = brench's own SOCKS5 CONNECT with the IP (user/pass). Proxy dialled through the guarded dialer. Unresolvable names fail as DNS errors. `env` not guarded (CLI only). `TransportOptions.apply(t, allowPrivate)` returns the client's RoundTripper. | `TestProxyGuardRefusesPrivateTargets`, `TestProxyGuardPinsThePublicAddress` | `5f97f4b` |
| 3b | Proxy for the serve API / MCP / agents / web form | safe with 3a: opened | `checkRemoteClientOptions` allows a proxy URL, refuses `env`. Agents: allowed too (each applies the guard under its own `--allow-private`); `run --agents --proxy URL` now sends it, `--proxy env` refused. Engine: `checkPrivate` moved after `applyConfigClient`, so a config's loopback proxy/connectTo is refused up front (before, a serve/MCP run started and failed every request as "blocked"). MCP `connection.proxy` (schema + struct; `remoteOnlyHint` no longer names proxy). Web: Proxy field in Advanced (HTTP only), summary "via host:port" (no login), Copy CLI `--proxy` (+ `--allow-private` for a private proxy), a stored `redacted@` proxy login is listed as "proxy login" and Run again asks for it. Docs: config.md, cli.md, web-ui.md, mcp.md; site regenerated. | `TestAPIProxy` (URL accepted and used, login hidden in results, `env` 400, loopback proxy 400 on a strict server), `TestRunBenchmarkThroughProxy`, `TestRunBenchmarkClientOptions` (env, loopback proxy), `TestWebClientOptions` (proxy field, CLI, summary, rerun login), `TestCheckRemoteConfig*`, cli `--agents --proxy env` | `f603a16` |
| 4 | Store write race | lock was already in sprint12 (`27cd5bf`, my paused handoff was wrong about that); a remaining real bug found | Change detection used mtime+size: another writer's save of the same size within one clock tick looked unchanged and the next save erased its run; a store that loaded outside the lock could record a newer file than it parsed. Now the file is read under the lock and merged whenever its SHA-256 differs from what this store last read or wrote. | `TestSameSizeSameTimeChangeIsMerged` (fails on old code), `TestSeparateProcessesKeepEveryRun` (the test binary as a second writer process, 2x50 saves; fails 3/3 without the lock), existing `TestConcurrentWritersKeepEveryRun` | `1f4021d` |

## Audit suspicions (Sprint 10 list): verdicts

- abandoned-dial trace callbacks: bounded by design (s11, `TestAbandonedDialEventsDoNotLandInTheNextRequest`); exact attribution still needs the h1 per-dial recorder.
- `categorizeError` server bytes: fixed in s11 (`TestMalformedResponsesShareOneErrorKind`, `TestErrorKindsAreBounded`).
- `compare.Redact` query secrets in targets: fixed in s11 (`TestRedactScrubsTargetURLs`).
- serve profiles map: fixed in s11 (`TestProfilesFollowStorePathAndAreCapped`).
- TCP agent session slot: fixed in s11 (`TestUnauthenticatedPeersDoNotHoldTheAgent`).
- share-server limiter: fixed in s11 (`TestShareLimiterKeysIPv6By64AndNeverResets`).
- HAR `postData.params`: not a bug (s11; HAR 1.2 params are decoded pairs, text preferred).
- Swagger 2.0 default scheme: fixed in s11 (`TestSwaggerWithoutSchemesUsesTheDocumentScheme`).
- store write race: lock landed in sprint12; content-hash change detection added here (item 4).

## Left / for the integrator

- `docs/report-schema.md` (`tls` row: stored results keep only `[redacted: N bytes, sha256 ...]` for caPem; `connection.proxy` now allowed remotely as a URL) and the `TestConfig.TLS/HTTP/Connection` comment in `internal/models/models.go` ("connection.proxy ... local-only") are orchestrator-owned: please update.
- CHANGELOG (behaviour changes): config paths now relative to the config file; caPem placeholder in history; proxied runs without `--allow-private` resolve targets locally (a name only the proxy can resolve now fails as DNS); `run --agents --proxy URL` sends the proxy to agents.
- Store lock still falls back to an unlocked write after 3 s of contention (by design: never lose a save); one cross-process run with the lock lost 1 of 100 runs before the hash fix, none after.
- The proxy guard pins one IP per host:port for the run (no TTL) and prefers IPv4.
- The proxy guard cannot be exercised by a real-binary run on this machine (a local proxy is loopback, which needs `--allow-private`, which turns the guard off); covered by unit tests with fake DNS and an unguarded test dialer. Real-binary smoke: serve API refuses `env` and a loopback proxy; `http://intranet.invalid/` through `http://203.0.113.9:3128` gave 3983 x "DNS failure" and never contacted the proxy.

## Evidence

- Windows 11, Go 1.27.5. `gofmt -l` clean, `go vet ./...` clean, golangci-lint (cli, loadtest, store, mcp, server): 0 issues. `go run ./scripts/sitegen -check`: 53 pages up to date, links ok. mangen not needed (no flag help changed).
- Browser pass (Playwright, serve on 127.0.0.1:19620): Advanced > Proxy field at 1440 and 375 (no horizontal overflow, scrollWidth 360 at 375), summary "via proxy.example:3128", Copy CLI shows `--proxy`, 0 console errors. Screenshots: `C:\Users\Admin\AppData\Local\Temp\claude\s\191997941827\scratchpad\s13-safety\proxy-1440.png`, `proxy-375.png`.
- Full `go test ./... -count=1` on `f603a16`: 27 packages ok, 2 failed (`TestAgentRefusesUnsafeClientOptions` in dist and `TestAPIClientOptionsRules` in server still expected a proxy URL to be refused). Updated them to expect `env` refused (`test:` commit after `f603a16`); then `internal/server` and `internal/dist` full package runs: ok. I did not run a second full suite (one full run per the sprint rules).

## Notes

- Python on this box defaults to cp1252: use `PYTHONUTF8=1` and `open(..., newline='', encoding='utf-8')`, or non-ASCII characters (and CRLF) get mangled.
