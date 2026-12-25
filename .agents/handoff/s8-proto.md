# Sprint 8 handoff: proto (WebSocket/gRPC gaps)

Branch `s8/proto` from `sprint7`. Windows 11, Go 1.27.5. Not pushed.

## Landed

| Commit | What |
|---|---|
| 0aebea0 | Terminal report latency hints use protocol words: messages (ws echo), handshakes (connect), gaps ("were shorter", subscribe), calls (unary), streams (server/client streaming), round trips (bidi). "needs N+ ..." and the Distribution heading too. |
| 27f78e4 | `LiveView.Stream` (engine) and `tui.RunFrame.Stream/StreamRate`: live stream rows (streams, messages sent/received/round trips, msg/s over the last second, first msg and gap p50/p99/p99.9, after close). New goldens `run-stream-{60,80,120}.{plain,color}.txt`; existing goldens unchanged. |
| bc6fa88 | Bidi `--stream-rate` on agents: `resolveShare` puts the agent's resolved schedule (from its Partial) into `AgentReport.Share`, so the CLI agent table and `environment.agents[].rate` show 50 req/s instead of 0. The dist live dashboard switches to open-model view once agents report a `TargetRPS`. |
| ddd3f63 | Contract (additive, schema v2): `Sample.ok` (*bool) and `Sample.error` on WebSocket/gRPC samples; `status` -1 documented. HTML (`report.go`) and web (`charts.js` `sampleClass`) scatter draw failures in the 5xx colour, legend "succeeded/failed", samples note updated; older proto samples keep the old note. Also fixes HTML proto scatter drawing nothing (status -1 matched no group). docs/report-schema.md updated. |
| 3e18571 | `GRPCDiscoverOptions.Metadata` (validated: lowercase token keys, no `grpc-*`, one-line values, max 32). `POST /api/grpc/methods {target, plaintext, insecure, headers}` (GET kept); headers filled with `${env:}` only under `--expand-env --env-allow`; never stored/echoed. Web Discover now POSTs the form's header rows. Unauthenticated reflection error says to send metadata. `prototarget.ServerOptions.ReflectionToken` + `grpctarget -reflection-token`. CLI reflection already sent `-H`; now tested. Docs: grpc.md, web-ui.md. |
| b113326 | `envexpand.Config/Uses/Save/Restore` cover `websocket.message` and `grpc.data` (blocks copied before change so saved copies keep placeholders). CLI config files, `POST /api/tests` under the opt-in. Docs: config.md, import.md. |
| 2d59b17 | Test fix (HTML report path). |

`site/docs` regenerated; `sitegen -check` passes.

## Smoke (real binaries, 127.0.0.1:18830-18834)

- grpctarget `-reflection-token tok123`: `brench grpc` without `-H` fails with the metadata hint; with it, 400 calls, samples `{"status":-1,"ok":false,"error":"grpc Unavailable"}`, no token in JSON. Percentile hints say "calls".
- ttycheck 60/80/120 on a server-streaming `--live` run: in place, width ok, stream rows shown. Its "report" check fails because a gRPC report has no "Responses" section: this was already the case, not a regression.
- Two TCP agents, bidi `--stream-rate 25 -c 4`: the agent table says `share 2 workers, 50 req/s`, the report agents have rate 50, and the live dashboard shows `49.9 / 50.0` per agent and "fixed rate 100".
- `brench serve --expand-env --env-allow WS_MSG,GTOK`: GET discovery gets 502 Unauthenticated; POST with `${env:GTOK}` lists 4 methods. A ws run with `message: ${env:WS_MSG}` and `expect: s3cret` had 24,001 messages and 0 failed, so the message was filled. No value in the API, history file or report.html. The report.html of a failing gRPC run has only c5xx dots and the new note.

## Not done / for the integrator

- Files outside proto ownership (the brief asked for these): `internal/models/models.go` (`Sample.ok/error`), `docs/report-schema.md`, `internal/server/report.go` (scatter groups, legend), `web/js/{charts,report,proto,config}.js`, `internal/dist/controller.go`, `internal/tui/run.go`.

- No browser pass: the shared Playwright browser was in use by another agent. The web scatter is covered by a node test of `sampleClass` plus `node --check`.
- The distributed live view has no stream rows, because `dist.Live` carries no stream counters. That needs a protocol field in agent progress.
- Stale text left in place: the web UI still says "Streaming: brench sends unary calls only" / "streaming, not supported" (proto.js), and web-ui.md says streaming methods "cannot be run". Streaming runs since Sprint 7.
- The TUI latency hint "request sent to response" and the `rate ... req/s` cells are still HTTP wording on ws/grpc frames.
- CHANGELOG, board, HANDOFF, ROADMAP were not touched. Lines for the CHANGELOG are the commit subjects above.

## Checks

gofmt clean, `go vet ./...` clean, `sitegen -check` ok. `go test ./... -count=1`: every package passes except one failure in `internal/dist`, `TestDistWSSubscribeMergesGaps` (gap p50 0.02 ms under four-agent machine load, agents got 188 vs 72 messages, so the server's push ticker was catching up). It passes `-count=3` on its own. I did not change that code path. The test needs starved-host tolerance, like the other timing tests. `-race` was not run: no gcc on Windows.
