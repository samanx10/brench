# Sprint 10 — cli workstream handoff

Branch `s10/cli` (from `sprint9`), worktree `brench-wt/s10-cli`. Not pushed.

## Landed

| Commit | What |
|---|---|
| `feat(engine): transport options ...` | `internal/loadtest/options.go` (new): `TransportOptions` (HTTP version, proxy, connect-to, connect timeout, `MaxConnsPerHost`, `DisableKeepAlives`), `SetTransportOptions`, `SetMaxRequests` (-n), `SetSeed`. Small edits in `engine.go` (fields, apply after `newHTTPClient`, h1 path gated by `directH1()`, closed-loop budget, `finish` ends the window at the last counted request), `sender.go` (seeded rng), `proto_ws.go`/`proto_grpc.go` (`wrapDial`). Tests `options_test.go`. |
| `feat(slo): ...` | `internal/slo` (new, unit tests); models: `TestConfig.SLO string`, `FinalResult.SLO *SLOResult`, `SLOResult`, `SLOCheck` (additive). |
| `feat(engine): staged constant-rate schedules` | `internal/loadtest/stages.go` (new): piecewise-linear schedule behind `rateSchedule.at/countBefore`; `validateStages` called from `ValidateConfig`; `targetRps` = scheduled average for staged runs; live target = current stage rate. models: `TestConfig.Stages []Stage`, `Stage{durationSeconds, rate}`. Tests `stages_test.go`. |
| `feat(compare): SetEngineSetup` | `internal/compare/compare.go`: hook so vs and interleaved gate apply TLS/transport flags per round engine. |
| `feat(cli): ...` | all new flags, `-o`, `--html`, `--csv`, completion, help, fixes (below). Tests `internal/cli/runflags_test.go`. |
| `docs: ...` | `docs/guide/cli.md`, `docs/guide/config.md`, `docs/report-schema.md`, `site/docs/*` regenerated. |

Files outside the cli ownership touched (minimal, listed for the integrator): `internal/loadtest/{engine,sender,proto_ws,proto_grpc,schedule,result,export_live,config}.go` (a few lines each, plus new `options.go`, `stages.go`), `internal/models/models.go` (additive fields), `internal/compare/compare.go`, `docs/report-schema.md`, `internal/cli/cmd_doctor.go` (Examples in help only — the start workstream may also edit doctor).

## New and changed flags (run; also curl, ws, grpc unless noted)

Load: `-n/--requests N` (closed loop; with `--rate` only a multiple of the rate; not vs/gate/--agents/subscribe), `--max-rate N` (closed + throttle), `--stages 30s:100,1m:100,30s:0` (constant-rate; not with --rate/--max-rate/--ramp/--warmup/-n/vs/gate/--agents; config `stages:`), `--seed N`.
Request: `--header-file PATH`, `-u/--basic-auth U:P` (alias `--user`), `--bearer TOKEN`, `--content-type T`, `-b @file`; `-X` documented as `-m` alias.
TLS: `--cacert FILE` (repeatable, alias `--ca-cert`; adds to system roots), `--cert`/`--key`, `-k/--insecure`, `--sni`, `--tls-min`. Work for run, curl, ws, grpc, vs, gate. curl's `-k` now maps to `--insecure` (importer's "ignored" note is rewritten in cmd_import.go).
Connection: `--http1` (alias `--http1.1`), `--http2` (h2 over TLS, h2c prior knowledge over http), `-x/--proxy URL|env` (default still: never a proxy), `--resolve H:P:ADDR`, `--connect-to H:P:H2:P2`, `--connect-timeout D`, `--max-conns N`, `--disable-keepalive` (alias `--no-keepalive`). http1/2, proxy, max-conns, disable-keepalive are HTTP only and force net/http (no direct h1 path). All TLS/connection flags, `-n` and `--seed` are refused with `--agents`.
Thresholds: `--slo LIST` (repeatable; config `slo:`); exit 1 on a miss; terminal SLO section, quiet line, Markdown table, JUnit failure, JSON `slo`.
Output: `-o/--output FORMAT|FILE` (json, md, junit, html, csv, text, quiet; or by extension), `--html PATH`, `--csv PATH` (per-second windows). One stdout output at a time (message changed).
Rejections: `--live` + `--no-live`, `-q` + `--live`, `--timeout 0` (was silently 10s), vs/gate refuse `--slo`, `-n`, `--stages`, `-o`, `--html`, `--csv`.
New command: `brench completion bash|zsh|fish|powershell` (flags parsed from each help text).
Help: run flags grouped (Load, Request, TLS, Connection, Thresholds, Output, Safety); Examples added to gate, agent, mcp, serve, doctor; main help lists completion and new examples. A "hint:" after a run with TLS failures suggests `--cacert`/`-k`.

## Fixes found

- `brench URL --agents ...` (the shortcut) went to `a.run`, which said `unknown flag --agents (did you mean --agents?)`. It now goes through `runOrDist`.
- `brench run` had no way to trust a self-signed server (HANDOFF known gap): `--cacert`/`-k`.
- `--timeout 0` silently became 10s.

## Evidence

- `go test ./internal/loadtest -run 'TestMaxRequests|TestSeed|TestForceHTTP|TestConnectTo|TestProxy|TestDisableKeep|TestValidateTransport|TestStaged|TestValidateStages'` ok; `go test ./internal/slo` ok; new cli tests ok; `TestRunHelpMatchesFlags` keeps help and parser in step.
- Binary smoke on 127.0.0.1:19020/19021 (scripts/target, self-signed TLS): untrusted https 0% ok + hint; `--cacert ca.pem` 3,837 req/s 100% ok; `-n 500 -k --http1 --slo ...` exactly 500, SLO met, exit 0; `--slo p99<0.001ms` exit 1; `ws wss://... --cacert -n 50` ok; `ws --resolve localhost.invalid:19021:127.0.0.1 -k` ok; `--stages 2s:500,1s:0 --csv -` windows 125/375/250 = 750 exactly.
- `gofmt` clean, `go vet ./...` clean, `go run ./scripts/sitegen -check` ok. Full `go test ./... -count=1`: all 24 packages ok on the final code.

## Left / notes

- Stages are rate stages only (no worker stages for the closed loop); not split across agents (dist.SplitConfig would need to scale stage rates).
- `-n` with `--rate` needs a multiple of the rate; an exact count on an open schedule would need the dropped accounting to know the cap.
- `--seed` does not cover `{{randInt}}` (global rand in plan.go templateFuncs).
- SLO in web/HTML: JSON shape documented in docs/report-schema.md; render/web not wired (integrator).
- TLS/connection options are CLI-only (not in TestConfig), so serve/API/mcp do not take them.
- Fixed agent ports in `cmd_agent_dist_test.go` (18308/18309) hung once for 10 min while other worktrees ran tests at the same time; passed alone.
