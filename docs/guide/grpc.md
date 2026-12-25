# gRPC benchmarks

`brench grpc` sends unary gRPC calls and reports them like any other run: HDR percentiles over every call, per-second windows, latency from the intended send time with `--rate`, errors by gRPC status code, and the same terminal, JSON, Markdown and share outputs.

```bash
brench grpc api.example.com:443 --method helloworld.Greeter/SayHello --data '{"name":"x"}' -c 20 -d 30s
brench grpc api.example.com:443 --method shop.Catalog/Get --data '{"id":7}' --rate 300 -H "authorization: Bearer $TOKEN"
brench grpc 127.0.0.1:18550 --plaintext --allow-private --method brench.target.Target/Echo --data '{"delayMs":5}' --rate 200
```

The target is `host:port`, without a scheme. Every [run flag](cli.md#brench-run) works: `-c`, `-d`, `--rate`, `--warmup`, `--ramp`, `--timeout`, `--max-in-flight`, `--json`, `--md`, `--share-dir`, `--allow-private`. `-H "key: value"` sends gRPC metadata (keys are lower-cased; `authorization` is redacted in reports).

## Flags

| Flag | Default | Meaning |
|---|---|---|
| `--method M` | required | `package.Service/Method` (`package.Service.Method` works too). Unary methods only. |
| `--data JSON` | empty message | The request in protobuf JSON (`{"fieldName": ...}`, the field's JSON name or its proto name). |
| `--data-file PATH` | | Read the request JSON from a file. |
| `--plaintext` | TLS | HTTP/2 without TLS (h2c), for local and test servers. |
| `--insecure` | verify | TLS without certificate checks, for self-signed test servers. |
| `--protoset FILE` | reflection | Message types from a FileDescriptorSet instead of server reflection. |
| `--connections N` | 1 | HTTP/2 connections the senders share (max 64). |

## How it finds the message types

By default brench asks the server through gRPC server reflection (`grpc.reflection.v1`) for the file that defines the service and the files it imports, builds the request from `--data` once, and checks that the method exists and is unary before the run starts. A server without reflection gets a clear error pointing at `--protoset`.

`.proto` files are not parsed (that would need a protobuf compiler inside brench). Make a descriptor set with the tool you already use and pass it to `--protoset`:

```bash
protoc --descriptor_set_out=api.protoset --include_imports -I proto proto/shop/catalog.proto
# or
buf build -o api.protoset
```

Well-known types (`google/protobuf/*.proto`) are built in, so a set or server that leaves them out still works.

`--protoset` (`grpc.protoset`) is for the CLI and config files only. `brench serve`'s API and distributed-run agents refuse a config that names a protoset, so nobody who can reach the API can make brench read a file on its machine; send gRPC runs through the API with inline `grpc.data` against a server with reflection. The MCP tools do not run gRPC.

## What is measured

- One "request" is one unary call: from handing the pre-encoded request to gRPC to the end of the reply. Replies are read but not decoded, so the load generator does not spend CPU on them.
- **Without `--rate`** (closed loop) each of `-c` senders calls again as soon as its reply arrives: service time, which hides queueing (the report says so).
- **With `--rate N`** call *k* is due at `start + k/N` and measured from then; service time is shown beside it. Calls that queue behind a stalled server are counted with their wait.
- Senders share `--connections` HTTP/2 connections (default 1), multiplexing their calls the way a gRPC client does. Raise it if one connection's stream limit or one server thread becomes the bottleneck.
- `statusCodes` stays empty (gRPC calls have no HTTP status) and `phases` (DNS, connect, TLS, TTFB) is not reported. `environment.protocol` is `grpc unary`.

## Errors

A call that fails is counted under `grpc <Code>`: `grpc Unavailable`, `grpc DeadlineExceeded` (the call took longer than `--timeout`), `grpc ResourceExhausted`, `grpc Unimplemented`, and so on. `blocked: private address` means a name resolved to a private address while private targets are not allowed.

## Limits and safety

- Private and loopback hosts are refused unless `--allow-private`, checked before the run and again by the dialer on every connection (after DNS), exactly as for HTTP.
- `--data` is limited to `MAX_BODY_BYTES` (1 MB by default) and replies to the response size limit (1 MB); a larger reply fails with `grpc ResourceExhausted`.
- No ambient proxy is used. Distributed runs (`--agents`) are HTTP only for now.

## Config file

```yaml
protocol: grpc
url: api.example.com:443
grpc:
  method: shop.Catalog/Get
  data: '{"id": 7}'
  # plaintext: true
  # protoset: api.protoset
  # connections: 4
headers:
  authorization: ${env:TOKEN}
requestsPerSecond: 300
durationSeconds: 30
```

Run it with `brench run -f grpc.yaml`.

## Measured on the test server

`scripts/grpctarget` (127.0.0.1:18550, plaintext, reflection) serves `brench.target.Target/Echo` with `{"message", "delayMs", "code", "stallEveryS", "stallForMs"}`. On a Windows 11 laptop (8 CPUs, Go 1.27.5, loopback, other work running):

| Run | Result |
|---|---|
| delay 5 ms, `--rate 500 -c 50 -d 3s` | 1,500 calls, 500.0/s, p50 5.76 ms, p99 7.51 ms, service p99 6.91 ms |
| stall 500 ms every 2 s, `-c 10 -d 6s` (closed) | 59,431 calls, 9,905/s, p99 **4.41 ms** |
| same stall, `--rate 1000 -c 10 -d 6s` | 6,000 calls, 0 dropped, p50 1.12 ms, p99 **483 ms**, service p99 6.35 ms |
| `{"code": 8}`, `-c 4 -d 2s` | 1,627 calls, all `grpc ResourceExhausted` |

The two stall rows are the coordinated-omission check: the closed loop reports a 4 ms p99 for a server that froze for half a second every two seconds; the rate-scheduled run shows what callers arriving at 1,000/s waited.
