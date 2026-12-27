# gRPC benchmarks

`brench grpc` benchmarks unary, server-streaming, client-streaming and bidirectional-streaming gRPC methods and reports them like any other run: HDR percentiles over every call, per-second windows, latency from the intended send time with `--rate`, errors by gRPC status code, and the same terminal, JSON, Markdown and share outputs. The call kind comes from the method's descriptor; there is no flag for it.

```bash
brench grpc api.example.com:443 --method helloworld.Greeter/SayHello --data '{"name":"x"}' -c 20 -d 30s
brench grpc api.example.com:443 --method shop.Catalog/Get --data '{"id":7}' --rate 300 -H "authorization: Bearer $TOKEN"
brench grpc 127.0.0.1:18550 --plaintext --allow-private --method brench.target.Target/Echo --data '{"delayMs":5}' --rate 200
brench grpc 127.0.0.1:18550 --plaintext --allow-private --method brench.target.Target/Stream --data '{"count":20,"intervalMs":5}' --rate 20
brench grpc 127.0.0.1:18550 --plaintext --allow-private --method brench.target.Target/Chat --stream-rate 50 -c 10
brench grpc api.example.com:443 --proto api/shop/v1/catalog.proto --import-path api --method shop.v1.Catalog/Get --data '{"id":7}'
```

The target is `host:port`, without a scheme. Every [run flag](https://samanx10.github.io/brench/docs/cli.md#brench-run) works: `-c`, `-d`, `--rate`, `--warmup`, `--ramp`, `--timeout`, `--max-in-flight`, `--json`, `--md`, `--share-dir`, `--allow-private`, `--agents`. `-H "key: value"` sends gRPC metadata (keys are lower-cased; `authorization` is redacted in reports).

## Flags

| Flag | Default | Meaning |
|---|---|---|
| `--method M` | required | `package.Service/Method` (`package.Service.Method` works too). Unary or streaming. |
| `--data JSON` | empty message | The request in protobuf JSON (`{"fieldName": ...}`, the field's JSON name or its proto name). |
| `--data-file PATH` | | Read the request JSON from a file. |
| `--plaintext` | TLS | HTTP/2 without TLS (h2c), for local and test servers. |
| `--insecure` | verify | TLS without certificate checks, for self-signed test servers. |
| `--proto FILE` | reflection | Message types from `.proto` sources, parsed inside brench (repeatable). |
| `--import-path DIR` | current directory | Where `--proto` files and their imports are found (repeatable). |
| `--protoset FILE` | reflection | Message types from a FileDescriptorSet instead of server reflection. |
| `--connections N` | 1 | HTTP/2 connections the senders share (max 64). |
| `--stream-messages N` | see below | Client streaming: messages per call (default 10). Server streaming: stop reading after N messages (default: until the server ends the stream). Bidi: close and reopen the stream after N round trips (default: one stream per sender for the whole run). |
| `--stream-rate N` | as fast as possible | Client streaming: messages per second inside one call. Bidi: round trips per second on each stream (`-c` streams), which sets a fixed schedule. Refused for unary and server streaming. |

## How it finds the message types

In this order, before the run starts:

1. `--proto FILE.proto` (with `--import-path DIR`): the sources are parsed and linked inside brench by [protocompile](https://github.com/bufbuild/protocompile), the pure-Go compiler `buf` uses, so no `protoc` is needed. Imports are looked up in the import paths (the current directory when none is given); a file given as a path under an import path (`--proto api/v1/x.proto --import-path api`) is taken relative to it. `google/protobuf/*.proto` are built in.
2. `--protoset FILE`: a FileDescriptorSet (`protoc --descriptor_set_out=FILE --include_imports`, or `buf build -o FILE`).
3. Server reflection: `grpc.reflection.v1` first, then `grpc.reflection.v1alpha` when the server answers v1 with Unimplemented (older grpc-java and grpc-go servers only have v1alpha). A server with neither gets an error pointing at `--proto` and `--protoset`.

brench builds the request from `--data` once and checks that the method exists. Well-known types are built in, so a set or server that leaves them out still works.

`--proto`, `--import-path` and `--protoset` are for the CLI and config files only. `brench serve`'s API refuses a config that names them, so nobody who can reach the API can make brench read a file on its machine; send gRPC runs through the API with inline `grpc.data` against a server with reflection. The MCP tools do not run gRPC. For a distributed run the controller compiles the files and sends the descriptors inline (`grpc.descriptorSet`): agents never read a path they were sent. Stored reports keep only the file names (no directories) and never the descriptor bytes.

**Why a dependency.** Parsing `.proto` correctly (imports, options, editions, name resolution) takes a real compiler. protocompile is pure Go (no CGO), Apache-2.0, maintained by Buf and used by `buf` itself, and it adds only `golang.org/x/sync`. Without it, users would need `protoc` or `buf` installed to make a protoset first.

## In the web UI

Pick *gRPC* in the run or compare form of `brench serve`, type the target (`host:port`), tick *Plaintext* for an h2c server, and press **Discover**: brench lists the server's methods by reflection and fills the data box with a template of the request message (every field at its zero value, 64-bit integers as strings as protobuf JSON writes them). Edit it and start the run; metadata rows go out as gRPC metadata. The terminal line under the form is the matching `brench grpc` command. The report counts calls and `calls/s` and has a **gRPC status** table (OK and each status code) in place of HTTP status codes. Discovery is `POST /api/grpc/methods` ([Web UI](https://samanx10.github.io/brench/docs/web-ui.md#http-api)): same private-target rule as a run, 5 s timeout, and the form's metadata rows are sent with the reflection requests, so a server that lists its methods only to authenticated clients can be listed (the metadata is not stored or echoed). On the command line `brench grpc HOST:PORT --list` prints the same list (add `--plaintext` for h2c, `--allow-private` for a local server), and `-H` metadata goes with reflection too. Run history keeps only the size of `grpc.data`.

## What is measured

- **Unary.** One "request" is one call: from handing the pre-encoded request to gRPC to the end of the reply. Replies are read but not decoded, so the load generator does not spend CPU on them.
- **Server streaming.** One request is one call, from sending the request to the end of the stream (or the `--stream-messages`th message). The report adds a **Streams** block: streams and messages received, messages/s, **time to first message** measured from the intended start (so with `--rate` it includes queueing, like the main latency), and the **gap** between consecutive messages of one stream.
- **Client streaming.** One request is one call: `--stream-messages` messages (default 10), sent back to back or paced at `--stream-rate` from the intended start, then half-close and the reply. The Streams block adds **half-close to reply**, the server's work once it has everything.
- **Bidirectional streaming.** One request is one round trip, a message sent and its reply read, on a stream each sender keeps open (reopened after an error and after `--stream-messages` round trips). Each round trip is one iteration of the executor, so `--rate N` (a total) or `--stream-rate N` (per stream: the rate becomes N x `-c`, with `-c` in flight) gives a fixed schedule, and latency counts from each message's intended send: messages queued behind a stalled stream count with their wait. A round trip over `--timeout` counts as `grpc DeadlineExceeded`.
- **Without `--rate`** (closed loop) each of `-c` senders calls again as soon as its reply arrives: service time, which hides queueing (the report says so).
- **With `--rate N`** call *k* is due at `start + k/N` and measured from then; service time is shown beside it. Calls that queue behind a stalled server are counted with their wait. Sent + dropped always equals the number of scheduled slots.
- Senders share `--connections` HTTP/2 connections (default 1), multiplexing their calls the way a gRPC client does. Raise it if one connection's stream limit or one server thread becomes the bottleneck.
- `statusCodes` stays empty (gRPC calls have no HTTP status) and `phases` (DNS, connect, TLS, TTFB) is not reported. `environment.protocol` is `grpc unary`, `grpc server-streaming`, `grpc client-streaming` or `grpc bidi-streaming`; streaming runs add `stream` to the report (see the [report schema](https://samanx10.github.io/brench/docs/reference/report-schema.md)).

## Errors

A call that fails is counted under `grpc <Code>`: `grpc Unavailable`, `grpc DeadlineExceeded` (the call took longer than `--timeout`), `grpc ResourceExhausted`, `grpc Unimplemented`, and so on. `blocked: private address` means a name resolved to a private address while private targets are not allowed.

## Limits and safety

- Private and loopback hosts are refused unless `--allow-private`, checked before the run and again by the dialer on every connection (after DNS), exactly as for HTTP.
- `--data` is limited to `MAX_BODY_BYTES` (1 MB by default) and replies to the response size limit (1 MB); a larger reply fails with `grpc ResourceExhausted`.
- No ambient proxy is used.
- Distributed runs (`--agents`) work: rate, senders and `--connections` are split across agents, stream totals merge exactly (see [distributed](https://samanx10.github.io/brench/docs/distributed.md)).

## Config file

```yaml
protocol: grpc
url: api.example.com:443
grpc:
  method: shop.Catalog/Get
  data: '{"id": 7}'
  # plaintext: true
  # protoset: api.protoset
  # protoFiles: [api/shop/v1/catalog.proto]
  # importPaths: [api]
  # connections: 4
  # streamMessages: 10   # streaming methods only
  # streamRate: 50
headers:
  authorization: ${env:TOKEN}
requestsPerSecond: 300
durationSeconds: 30
```

Run it with `brench run -f grpc.yaml`. In a config file, `protoset`, `protoFiles` and `importPaths` are relative to the config file's directory (flags stay relative to where you run brench).

## Measured on the test server

`scripts/grpctarget` (127.0.0.1:18550, plaintext, reflection) serves `brench.target.Target/Echo` with `{"message", "delayMs", "code", "stallEveryS", "stallForMs"}`, and three streaming methods with the same request plus `count` and `intervalMs`: `Stream` (server streaming: first message after `delayMs`, then `count`-1 more `intervalMs` apart), `Collect` (client streaming: reads everything, waits the last message's `delayMs`, replies with the count) and `Chat` (bidi: replies to each message after its `delayMs`). Stalls hold every reply and streamed message; `-v1alpha-only` serves only the older reflection service. On a Windows 11 laptop (8 CPUs, Go 1.27.5, loopback, other work running):

| Run | Result |
|---|---|
| delay 5 ms, `--rate 500 -c 50 -d 3s` | 1,500 calls, 500.0/s, p50 5.76 ms, p99 7.51 ms, service p99 6.91 ms |
| stall 500 ms every 2 s, `-c 10 -d 6s` (closed) | 59,431 calls, 9,905/s, p99 **4.41 ms** |
| same stall, `--rate 1000 -c 10 -d 6s` | 6,000 calls, 0 dropped, p50 1.12 ms, p99 **483 ms**, service p99 6.35 ms |
| `{"code": 8}`, `-c 4 -d 2s` | 1,627 calls, all `grpc ResourceExhausted` |

The two stall rows are the coordinated-omission check: the closed loop reports a 4 ms p99 for a server that froze for half a second every two seconds; the rate-scheduled run shows what callers arriving at 1,000/s waited.

Streaming (Sprint 7) on the same laptop, measured while other work held the CPU at 100%, so absolute numbers carry tens of ms of scheduler noise. The in-process tests (`internal/loadtest/proto_stream_test.go`) assert the shape on every run; at a quieter moment they recovered first message p50 20.8 ms for a 20 ms delay, gap p50 10.4 ms for 10 ms, stream p50 62.3 ms for a 60 ms stream, and a bidi stall corrected p99 of 293 ms against a 12.4 ms service p99.

| Run | Result |
|---|---|
| `Stream` count 10, delay 20, interval 5, `--rate 20 -c 50 -d 3s` | 60 streams, 600 messages, 200 msg/s, first message p50 28.1 ms, gap p50 6.70 ms |
| `Collect` 5 messages at `--stream-rate 100`, delay 10, `--rate 50 -c 20 -d 3s` | 150 calls, 750 sent, half-close to reply p50 27.1 ms, call p50 73.0 ms |
| `Chat` stall 500 ms every 2 s, `--stream-rate 20 -c 10 -d 6s` | 1,165 round trips at 194/s, corrected p99 **1.38 s**, service p99 539 ms |
| `Echo` on a `-v1alpha-only` server, `--rate 200 -d 2s` | 396 calls, 0 errors: reflection fell back to v1alpha |
| `Stream` with `--proto`, two TLS agents, `--rate 40 -d 3s` | 60 + 60 calls, 600 messages merged, gap count 480 = 4 per stream |
| `Chat` `--stream-rate 20 -c 10`, two TLS agents | merged as fixed rate 200/s, 600 round trips, p50 5.27 ms |
