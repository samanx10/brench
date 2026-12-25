# Handoff: s7-uiproto (branch `s7/uiproto`, Windows)

Status: done

Date: 2026-12-25. Base: `614eafa` (sprint6). Windows 11, Go 1.27.5, 8 CPUs, no gcc (no `-race`). Ports used: 18600 (scripts/target), 18601 (scripts/grpctarget), 18602 (brench serve). I stopped all three by PID. Local commits only, with no AI trailers.

## Commits

| Hash | Commit |
|---|---|
| f42fdbd | feat(server): GET /api/grpc/methods lists methods by reflection with request templates |
| ea678a5 | fix(server): history stores WebSocket messages and gRPC data as sizes only |
| 39a450d | feat(ui): protocol selector with WebSocket and gRPC fields on the run and compare forms |
| 233fc15 | feat(ui): protocol-aware web and HTML reports for WebSocket and gRPC runs |
| fb658b9 | fix(ui): the empty state's quick-check button wraps instead of widening the page at 375 px |
| 20757a2 | docs: web UI fields for WebSocket and gRPC, method discovery, history redaction |
| (this) | docs(agents): s7-uiproto handoff and screenshots |

## What landed

### Discovery endpoint

- **Engine:** `loadtest.DiscoverGRPC` (`internal/loadtest/grpc_discover.go`).
  - Gets the service list through reflection v1, then reuses `reflectFiles` for each service. `grpc.reflection.*` services are left out.
  - Returns `GRPCMethodInfo{name, input, output, template, streaming}`. At most 64 services and 512 methods.
  - `JSONTemplate` writes protobuf JSON with every field at its zero value:
    - fields in field order, under their JSON names;
    - enums take the first value, and 64-bit integers are written as strings;
    - nested messages are filled to depth 3, with a recursion guard;
    - well-known types get their JSON forms.
  - Before dialing it applies `checkHost` (the private-address rule). The dial then goes through the same `protoDialer` Control check.
  - Errors come back as `DiscoverError{Kind: target|timeout|reflection}`.
- **Server:** `GET /api/grpc/methods?target=&plaintext=1&insecure=1` (`internal/server/api_grpc.go`).
  - Status codes: 400 for a bad or private target, 504 on timeout, 502 for other reflection failures.
  - The timeout is 5 s (`grpcDiscoverTimeout`; tests shorten it).
  - Rate limit: 30 lookups per minute per IP, through the new generic `Server.allow(key, n)`. `allowCreate` is now `allow(ip, 10)`.
  - No metadata is sent during discovery (documented).

### History redaction

- `loadtest.RedactProtocol` moved out of `internal/cli/outputs.go` into `internal/loadtest/redact.go`. It now leaves already-redacted values alone.
- The cli wrapper, `compare.redactConfig` and the server's `shownResult`/`shownConfig` all call it, and so does the POST response's `config`.
- So everything serve stores or returns keeps ws `message`/`expect` and grpc `data` as `[redacted: N bytes]`. This covers stored comparisons too.
- HTTP bodies are unchanged.

### Web UI

- New `web/js/proto.js` holds the shared pieces:
  - field markup for the ws and grpc fields;
  - Discover wiring;
  - read, apply and validate functions that mirror `validateWS`/`validateGRPC`;
  - the CLI line builder;
  - protocol words (`protoOf`) and gRPC code meanings.
- Run form (`index.html`, `config.js`):
  - Protocol segment control. Method, body and Scenario are hidden for ws/grpc.
  - Labels change per protocol: URL/Target, Headers/Upgrade headers/Metadata, and Rate (msg/s, calls/s).
  - Subscribe mode disables Fixed rate and hides Throttle, because the API refuses a rate.
  - Echo mode at a fixed rate gets a "Rate per connection" field. It sets rate = N × max in-flight (10 if empty) and caps in-flight at that number, the same as `--rate-per-conn`.
  - The default `Content-Type: application/json` row is dropped when switching to ws/grpc.
  - The CLI line becomes `brench ws …` or `brench grpc …`.
  - Opening a redacted history run leaves the payload empty and shows a toast saying so.
- Compare form (`compare.js`): the same protocol switch and fields. Discover uses side A's target, and each side's URL is validated for the chosen protocol. The comparison view's load line uses the protocol's rate unit.

### Reports

- Web report (`report.js`, `live.js`, `normalize.js`):
  - `say()` rewrites the HTTP hints into the protocol's words.
  - A protocol pill is shown.
  - Units are msg/s, handshakes/s or calls/s; the count tile reads Messages, Calls or Handshakes.
  - gRPC runs get a "gRPC status" table (OK plus each code, with its meaning). WebSocket runs get an "Outcomes" table, plus "HTTP status on the upgrade" when there are status codes (connect mode's 101, or a refused upgrade).
  - Phases are not shown.
  - Subscribe runs read as a feed: "p99 gap", gap percentiles, gap histogram text, and a "What this subscribe run measures" block in place of the omission block.
  - The scatter uses one colour, and a note explains why (samples carry `status:-1` with no outcome).
  - Setup gains rows for protocol, message/data size, method, transport and connections.
- HTML report (`report.go` plus the new `report_proto.go`): the same rules, applied as one post-pass, `rptProtoView`, at the end of `buildReportView`. The HTTP path is unchanged.

## Evidence

**Tests:**

- `TestGRPCMethodsDiscoversByReflection`: in-process `prototarget` server. Returns only `brench.target.Target/Echo`, and the template parses as JSON with `delayMs` in it.
- `TestGRPCMethodsRefusesPrivateTarget`: 127.0.0.1:port, `localhost` and 10.0.0.1 each get 400 naming the private rule. Bad targets, a scheme or plaintext+insecure also get 400.
- `TestGRPCMethodsTimesOut`: a silent TCP listener gives 504 in about 300 ms.
- `TestHistoryRedactsProtocolPayloads`: real ws, grpc and HTTP runs through `POST /api/tests`.
  - Stored config and list hold no payload: `[redacted: 10 bytes]` for ws and `[redacted: 25 bytes]` for grpc.
  - The gRPC calls succeeded, and the HTTP body is stored as sent.
- `TestJSONTemplateIsValidProtobufJSON`: protojson accepts templates for `FieldDescriptorProto` (enum, nested) and the recursive `DescriptorProto`.
- `TestHTMLReportSpeaksTheProtocol`:
  - grpc: calls/s, gRPC status, ResourceExhausted with its hint, "12 bytes (text not stored)", Metadata sent; no "Where the time went", "Status codes", "Network errors" or "req/s".
  - subscribe: p99 gap, msg/s, subscribe block, Gap ms.
  - connect: upgrade status table with 101 Switching Protocols.
  - The HTTP report is unchanged.
- `TestJSSyntax` (`internal/server/webjs_test.go`): `node --check` on every `web/js/*.js`; skips without node. It is not under `web/`, because `//go:embed *` would ship it.

**Checks:**

- `gofmt -l` is clean.
- `go vet ./...` is clean for windows and linux; `GOOS=darwin go build ./...` succeeds.
- `go test ./... -count=1`: every package ok except `internal/loadtest`, where `TestWSSubscribeCountsMessages` failed once with `errors: map[timeout:1]`. That run had serve, target and grpctarget running beside the parallel suite. The test passed 3/3 alone and the package passed in a full rerun. The branch adds files to loadtest but changes no engine code, so this is load-sensitivity in an existing test.
- `go run ./scripts/sitegen` then `-check`: 35 pages up to date, links ok.

**Verified browser pass:**

- Setup: Edge headless through playwright-core from the global `@playwright/cli`. The Playwright MCP browser was in use by another session. Served by `brench serve --allow-private` on 127.0.0.1:18602.
- At 375 and 1440, light and dark, each pass ran two runs through the form:
  - a ws echo run against `scripts/target` `/ws/echo?delay_ms=5` (fixed rate 50, 3 s);
  - a grpc run against `scripts/grpctarget`: Discover filled the template, then data `{"message":"hi","delayMs":3}`, plaintext, rate 100, 3 s.
- Every run completed: 150 messages at 50.0 msg/s and 300 calls at 100 calls/s, 100% success.
- 0 console errors, and 0 px horizontal overflow on the form, the web report and the HTML report. The first pass found a 33 px overflow at 375: the empty state's quick-check button with a long ws URL. Fixed in fb658b9.
- Screenshots: `.agents/handoff/s7-uiproto-shots/{ws,grpc}-{form,report,html}-{375,1440}-{light,dark}.png`, quantized to 2.4 MB in total.
- A second pass at 1440 (light only) covered:
  - Form validation messages: bad ws URL, echo with no message, bad method shape, invalid JSON. Insecure is disabled when plaintext is ticked.
  - Per connection 10 × 4 → rate 40, CLI `--rate-per-conn 10 --max-in-flight 4`.
  - Subscribe: Fixed rate disabled; run completed with 591 messages, 197 msg/s, "p99 gap", "What this subscribe run measures".
  - A grpc comparison started from the Compare form: 3 rounds × 1 s, completed with a verdict.
  - 0 console errors.
- Serve's stored `runs.json` held only `[redacted: N bytes]` for ws and grpc payloads.

## Files outside UI ownership (minimal)

- `internal/loadtest/grpc_discover.go`, `redact.go` (engine).
- `internal/server/api_grpc.go`, `server.go` (route plus the generic limiter), `envexpand.go`, `handlers.go` (orchestrator-owned server files).
- `internal/cli/outputs.go`: `redactProtocol` now delegates.
- `internal/compare/redact.go`: one call.
- No contract change in `internal/models`.

## Leftovers

- Discovery sends no metadata, so a server that requires auth for reflection cannot be listed (documented). There is also no v1alpha fallback.
- Samples for ws/grpc have `status: -1` whether the call succeeded or failed, so the scatter cannot colour failures. A contract request could add an outcome bit per sample.
- The compare *result* view only changes the load line to the protocol's unit. Its metric names (Throughput "req/s" in the table rows, the error-rate hint) are still HTTP wording.
- The run form's brand tag still reads "honest HTTP benchmarks". I only changed the page title.
- The board (`.agents/board.md`, orchestrator-owned) is not updated. These "Sprint 6 remaining" items can be ticked: "Web UI fields for WebSocket and gRPC" and "serve history stores ws/grpc configs as sent".
- Not run: `-race` (no gcc), golangci-lint, Mac.
