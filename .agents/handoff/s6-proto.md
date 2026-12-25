# Handoff: s6/proto (branch `s6/proto`, Windows)

Date: 2026-12-25. Base: `96a3ef6`. Windows 11, Go 1.27.5, 8 CPUs, no gcc (no `-race`). Ports used: 18540 (target), 18550 (grpctarget), both stopped by PID.

## Commits

| Hash | Commit |
|---|---|
| 2ea9964 | feat(engine): WebSocket and gRPC load on the closed and constant-rate executors |
| 395288c | feat(cli): brench ws and brench grpc commands |
| 167b617 | docs: WebSocket and gRPC guides, CLI reference, report schema fields |

## Design

- `internal/loadtest/proto.go`: `protoClient` (per run) / `protoSession` (per sender). `sender.iteration` calls `execProto` when the run is not HTTP; the sender takes the clock around `do`, so corrected latency (from the slot), service time, intervals, omission report, drops and the drain/cut-off rules are the HTTP ones unchanged. Records carry `proto=true` (success = no error) and `status = noStatus (-1)`, which the recorder does not count in `statusCodes`. `phases` is nil for protocol runs; `environment.protocol` = `websocket echo|connect|subscribe` / `grpc unary`.
- WebSocket (`proto_ws.go`, gorilla/websocket, already a dep): echo keeps one connection per sender (first message pays the handshake, reconnect after errors), connect does handshake+close (status 101), subscribe is its own loop (`runSubscribe`): one record per received message from the previous message on that connection (gap), first message only starts the clock. `--expect` substring check. Read limit = MaxResponseBodyBytes; message ≤ MaxBodyBytes. `context.AfterFunc` closes the socket on Stop.
- gRPC (`proto_grpc.go`): `grpc.NewClient("passthrough:///host:port")` with our dialer, request built once (protojson → dynamicpb → bytes) and sent with a raw codec (reply bytes not decoded). Descriptors from reflection v1 (deps fetched by filename, well-known types from the Go registry) or `--protoset` (FileDescriptorSet, ≤ 16 MB). `.proto` parsing not done (would need protocompile); documented. Errors: `grpc <Code>`. `--connections` (default 1, max 64) HTTP/2 conns shared round-robin by sender index.
- SSRF: `protoDialer` = the HTTP dialer's `Control` check + dial pacing; `validateProtocol` applies the private rule to the ws host / grpc host before the run (`TestProtoDialerBlocksPrivate`, `TestProtocolValidation`).
- CLI (`cmd_proto.go`): own flags are pulled out, the rest goes through `runOrDist` with `a.baseConfig` (like `brench curl`), so every run flag/output works; typos get did-you-mean via `parseRunArgs(rest, ownFlags...)`. `--rate-per-conn N` → `--rate N×conns --max-in-flight conns`. `-f`, `-m/-b/--body-file` and `--agents` are refused for ws/grpc. `brench run -f` with `protocol:` in the file works.
- Reports: `methodURL`/`protocolNote` in cli (terminal + Markdown say what one request is), labels in render and the HTML report.

## Evidence (real binaries, loopback, box shared with other work)

| Run | Result |
|---|---|
| ws echo delay 10 ms, `--rate 200 -c 20 -d 3s` | 600, 200.0/s, p50 10.9, p99 30.0, svc p99 28.5 ms |
| ws echo delay 20 ms, `--rate-per-conn 10 -c 20 -d 5s` | 1,000, 200/s, p50 23.0 ms |
| ws echo stall 500 ms/2 s, `--rate 1000 -c 10 -d 6s` | p50 2.0, **p99 487 ms**, svc p99 9.9 ms, 4 dropped of 6,000 |
| ws subscribe 500 msg/s, `-c 4 -d 5s` | 1,996.8 msg/s, gap p50 2.08 ms |
| ws connect `--rate 200 -d 5s` | 1,000 handshakes, all 101, p50 1.64 ms |
| grpc delay 5 ms, `--rate 500 -c 50 -d 3s` | 1,500, 500.0/s, p50 5.76, p99 7.51, svc p99 6.91 ms |
| grpc stall 500 ms/2 s closed `-c 10 -d 6s` | 9,905/s, p99 **4.41 ms** (CO hides it) |
| grpc same stall `--rate 1000 -c 10 -d 6s` | 0 dropped, p99 **483 ms**, svc p99 6.35 ms |
| grpc `{"code":8}` `-c 4 -d 2s` | 1,627 calls, all `grpc ResourceExhausted` |
| no `--allow-private` on 127.0.0.1 | exit 2 with the private-target message (ws and grpc) |

Tests: `internal/loadtest/proto_test.go` (ws echo delay recovered 19.5–30 ms, ws/grpc CO stall corrected p99 ≥ 200 ms with service p90 ≤ 50 ms, constant rate sent+dropped = slots and throughput 95–101/s, subscribe 360–404 msg/s, connect 101s, expect mismatch, upgrade refused status, grpc status classes and DeadlineExceeded, protoset, setup errors, validation, dialer guard); `internal/cli/cmd_proto_test.go` (ws/grpc commands end to end, config file with protocol, usage errors, help); suggest_test cases. `gofmt` clean, `go vet` windows/linux/darwin clean, `go test ./... -count=1` all ok, `go run ./scripts/sitegen -check` 35 pages ok. Not run: `-race` (no gcc), golangci-lint, oha/ghz comparison (none on this box).

## Files outside proto ownership (minimal, for the orchestrator)

- `internal/models/models.go`: **contract change** (additive): `TestConfig.protocol`, `websocket {mode, message, binary, expect}`, `grpc {method, data, plaintext, insecure, protoset, connections}`, `Environment.protocol`. Documented in `docs/report-schema.md` (config table, WebSocket/GRPC paragraphs, new error categories).
- `internal/server/report.go` (ui): target label for ws/grpc. `internal/render/run.go`: method label. `internal/cli/cmd_agent.go`: `--agents` refused for non-HTTP.
- `go.mod`: + `google.golang.org/grpc v1.85.0`, `google.golang.org/protobuf v1.36.12` (indirect x/net, x/sys, x/text, genproto rpc). Justification: gRPC transport and dynamic messages have no reasonable stdlib substitute; both are the official Go implementations.

## Left / notes

- `serve`/web UI/MCP: the engine accepts protocol configs from the API too (ValidateConfig is shared), but the UI has no fields and the `grpc.protoset` path would be read on the server machine; decide whether the API should refuse non-HTTP protocols or the UI should grow fields.
- Distributed runs refuse ws/grpc (agents would need the same version; not tested).
- Reflection v1 only (no v1alpha fallback): older servers (some grpc-java versions) need `--protoset`.
- No streaming RPCs; no `.proto` parsing.
- Subscribe windows stay open while a connection waits for its next message (published at the end at the latest); intervals are correct, just later in the live view for slow feeds.
- WS echo with a server that pushes unrelated messages: without `--expect` any next message counts as the reply (documented).

Status: done
