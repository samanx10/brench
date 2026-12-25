# Handoff: s7-grpc (branch `s7/grpc`, Windows)

Date: 2026-12-25. Base: `614eafa`. Windows 11, Go 1.27.5, 8 CPUs, no gcc (no `-race`). Ports: 18620/18621 (CLI test TLS agents), 18630 (grpctarget), 18631 (grpctarget `-v1alpha-only`), 18632/18633 (real TLS agents). All stopped by PID; nothing listens on 18620–18639.

## Commits

| Hash | Commit |
|---|---|
| 2e4c401 | feat(engine): gRPC streaming calls, .proto sources and reflection v1alpha fallback |
| 8e2f217 | feat(dist): WebSocket and gRPC runs on agents |
| ba5d29e | feat(cli): grpc --proto, --import-path, --stream-messages, --stream-rate and --agents for ws/grpc |
| 4d1ac1b | style(engine): mark the deliberate v1alpha reflection use for staticcheck |
| c3ec168 | docs: gRPC streaming, .proto sources, v1alpha fallback and distributed ws/grpc |

## Design

- **Kind** comes from the method descriptor (`methodKind`); `environment.protocol` is `grpc unary|server-streaming|client-streaming|bidi-streaming` (from `protoClient.describe()`).
- `protoSession.do(ctx, intended, measured)` (signature change; ws ignores the new args).
- **Server streaming**: one iteration = one call to end of stream (or `--stream-messages` N, then cancel = success). Per-session `streamTotals` record time to first message *from the intended start* (CO-correct), gaps between messages, messages, streams.
- **Client streaming**: N messages (default 10), paced `intended + i/streamRate`, half-close, reply. Records half-close→reply.
- **Bidi**: stream kept per session; one iteration = one send+recv, so the executor schedule makes it CO-correct. A per-session `time.AfterFunc` timer (Reset per message) enforces `--timeout` → `grpc DeadlineExceeded`. `--stream-messages` N reopens after N. `--stream-rate R` on bidi: the engine, after learning the kind, switches to constant rate R×workers with max-in-flight = workers (refused with `--rate`; checked against MAX_RPS); `e.config` is updated so the report shows the schedule.
- `--stream-rate` on unary/server-streaming and `--stream-messages` on unary are refused (no silently ignored flags).
- **Report**: `FinalResult.stream` (`models.StreamStats`), terminal "Streams" block, Markdown block, protocolNote per kind (`protocolNote` now takes the FinalResult).
- **.proto**: `GRPCConfig.protoFiles/importPaths` compiled with `github.com/bufbuild/protocompile v0.14.1` (pure Go, Apache-2.0, Buf; adds `golang.org/x/sync`) with standard imports. `relToImportPath` makes `--proto dir/x.proto --import-path dir` work. Inline `descriptorSet []byte` (≤16 MB). Only one source may be set.
- **Reflection**: v1, then v1alpha on Unimplemented (`reflectWith` shared, `reflector` adapter). Error when neither names `--proto`/`--protoset`.
- **Remote configs**: `CheckRemoteConfig` also refuses `protoFiles`/`importPaths`; inline `descriptorSet` is accepted (data, not a path).
- **Dist**: `loadtest.InlineDescriptors` on the controller turns proto/protoset into `descriptorSet`. Hello gets `caps: ["proto1"]` (additive; protocol stays v2). Controller refuses ws/grpc on agents lacking it: "agent runs brench X, which cannot run distributed grpc benchmarks: install the same brench version…". `SplitConfig` splits `grpc.connections`. `Partial.stream` (encoded histograms) and `Partial.executor/rate/maxInFlight` (effective schedule) are optional fields; `MergePartials` merges stream totals exactly, sets `environment.protocol` from agents and, if every agent ran constant rate while the sent config was closed (bidi `--stream-rate`), reports the summed schedule.
- Redaction: stored reports keep `protoFiles` base names only, drop `importPaths` and `descriptorSet`.
- `prototarget`: `Stream`, `Collect`, `Chat` + `count`, `interval_ms` fields; `NewGRPCServerWith(ServerOptions{NoReflectionV1, NoReflectionV1Alpha})`; v1alpha registered by default. `scripts/grpctarget -v1alpha-only`.

## Evidence

- `gofmt` clean; `go vet ./...` clean; `golangci-lint run` (v2.16.0) **0 issues** for GOOS=windows, linux, darwin; `go test ./... -count=1` all ok; `go run ./scripts/sitegen` then `-check`: 35 pages up to date, links ok.
- New tests, `internal/loadtest/proto_stream_test.go` (numbers from one run):
  - server stream (20 ms first, 4 × 10 ms): first p50 **20.8 ms**, gap p50 **10.4 ms**, stream p50 **62.3 ms**, 250 msg/s, sent+dropped = 100 slots, gap count = 4/stream;
  - stop after N; client stream (5 at 100/s + 20 ms): half-close p50 ≥ 19.5, call p50 ≥ 59.5, sent+dropped = 40;
  - bidi round trip (10 ms): sent+dropped = 200, p50 ≥ 9.5; bidi `--stream-rate` stall 300 ms/1 s: config as run = 200/s constant rate, sent+dropped = 600, corrected p99 **293 ms**, service p99 **12.4 ms**; bidi reopen after N; stream errors (ResourceExhausted, bidi DeadlineExceeded); option refusals;
  - v1alpha-only server works, no-reflection error text; `.proto` (two files, import path, well-known import) against a server with no reflection; `InlineDescriptors` + `CheckRemoteConfig`; `MergePartials` stream totals = sum.
  Lower bounds are tight (no call can beat the server delay), upper bounds loose for a busy machine; sent+dropped = slots is exact.
- `internal/dist/proto_dist_test.go`: two pipe agents, grpc server-stream (connections 4 → 2+2, rate 20+20, sent+dropped = 80, merged streams/messages/gaps = sum); ws subscribe gaps merged (latency count = sum); bidi `--stream-rate` merges as constant rate 40/s, sent+dropped = 80; agent without `proto1` refused with its version.
- `internal/cli/cmd_proto_test.go`: server stream with `--proto` (stored config keeps `target.proto` only), bidi terminal report, **dist grpc client-stream with `--proto` over two real TLS agents (18620/18621)**: sent+dropped = 20, no `descriptorSet` in the stored JSON; new usage cases.
- Real binaries (binary rebuilt as `brench-s7grpc.exe` after another agent overwrote `scratchpad/brench.exe`; all rows below re-measured with it). **CPU was at 100% from other work**, so the numbers carry a lot of scheduler noise (a unary 5 ms echo at 500/s gave p50 9.42 ms):

| Run | Result |
|---|---|
| Stream count 10, delay 20, interval 5, `--rate 20 -c 50 -d 3s` | 60 streams, 600 msgs, 200 msg/s, first p50 28.1 ms, gap p50 6.70 ms |
| Collect 5 @ `--stream-rate 100`, delay 10, `--rate 50 -c 20 -d 3s` | 150 calls, 750 sent, half-close p50 27.1 ms, call p50 73.0 ms |
| Chat delay 5, `--stream-rate 20 -c 10 -d 3s` | 600 round trips, 200/s (p50 71 ms: starved box) |
| Chat stall 500 ms/2 s, `--stream-rate 20 -c 10 -d 6s` | 1,165 at 194/s, corrected p99 1.38 s, service p99 539 ms |
| Chat same stall, closed `-c 10` | 192.8/s, p99 552 ms (box starved; earlier, quieter run: 1,045/s, p99 70.5 ms) |
| Echo on `-v1alpha-only` server `--rate 200 -d 2s` | 396 calls, 0 errors |
| Stream with `--proto`, 2 TLS agents, `--rate 40 -d 3s` | 60+60 calls, 600 msgs, gap ×480 merged, label "gRPC … from 2 agents" |
| Chat `--stream-rate 20 -c 10`, 2 TLS agents | merged "fixed rate 200 req/s", 600 round trips, p50 5.27 ms |

## Files outside this workstream (for the orchestrator)

- `internal/models/models.go`: **contract change, additive**: `GRPCConfig.protoFiles, importPaths, descriptorSet, streamMessages, streamRate`; `GRPC*` kind constants; `StreamStats`; `FinalResult.stream`. Documented in `docs/report-schema.md` (GRPC paragraph + StreamStats).
- `internal/dist/*` (protocol caps, split, refusal), `go.mod` (+protocompile, +x/sync indirect), `docs/ROADMAP.md` one line, `CHANGELOG.md`.
- Not touched: `web/`, `internal/server/` (the API refuses path fields through `CheckRemoteConfig`; the HTML report has no Streams block yet, it shows the main latency only).

## Left / notes

- HTML report (`internal/server/report.go`) and web UI do not show `stream` yet (UI agent's area).
- No `-race` (no gcc): bidi session has a timer + mutex-guarded stream; run `-race ./internal/loadtest` on the Mac/CI.
- No ghz comparison (not installed). Real-binary numbers were taken on a saturated box; the tests are the reliable evidence.
- Live view has no stream rows (stream totals appear at the end only).
- Server streaming counts messages of failed streams but `streams` only counts successful ones (documented in the type comment as measured calls).
- Bidi `--stream-rate` dist agents show "share 5 workers, 0 req/s" in the agent table (the share sent, before the agent resolved the kind); the merged report is right.

Status: done
