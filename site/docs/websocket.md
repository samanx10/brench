# WebSocket benchmarks

`brench ws` sends load to a WebSocket server and reports it like any other run: HDR percentiles over every message, per-second windows, latency from the intended send time with `--rate`, errors by class, and the same terminal, JSON, Markdown and share outputs.

```bash
brench ws wss://echo.example.com/ --message ping -c 20 -d 30s
brench ws wss://echo.example.com/ --message ping --rate 500 -c 50 --json ws.json
brench ws wss://feed.example.com/prices --mode subscribe -c 5 -d 1m
brench ws wss://example.com/socket --mode connect --rate 50 -d 20s
```

Every [run flag](https://samanx10.github.io/brench/docs/cli.md#brench-run) works: `-c`, `-d`, `--rate`, `--warmup`, `--ramp`, `--timeout`, `--max-in-flight`, `--json`, `--md`, `--share-dir`, `--allow-private`. `-H` headers go on the upgrade request (an `Authorization` header is redacted in reports, as for HTTP; `--json`, `--share-dir` and share links keep only the size of `--message` and `--expect`, like a request body). `-m`, `-b` and `--body-file` are HTTP flags and are refused.

## Modes

| Mode | One "request" is | Latency is |
|---|---|---|
| `echo` (default) | sending `--message` and reading the next message back, on a connection the sender keeps open | the round trip |
| `connect` | a full handshake (TCP, TLS, HTTP upgrade), then close | the handshake; `statusCodes` counts `101` |
| `subscribe` | one message the server pushed | the gap since the previous message on that connection |

### echo

Each of `-c` connections (with `--rate`: `--max-in-flight` connections) carries one message at a time. The first message on a connection pays for opening it, the way an HTTP request pays for its dial; a broken connection is re-opened by the next message.

- **Without `--rate`** (closed loop) a connection sends its next message as soon as the reply arrives. The numbers are service time and hide queueing; the report says so.
- **With `--rate N`** message *k* is due at `start + k/N` across all connections, and its latency is measured from that time. When every connection is waiting on a slow reply, due messages queue and their wait counts. Service time (real send to reply) is shown beside it; the gap is the queueing the server caused.
- **`--rate-per-conn N`** sets the rate per connection: `--rate` becomes N × connections and `--max-in-flight` the number of connections.

`--expect TEXT` checks every reply: one without `TEXT` counts as the error `unexpected response`. Without it, any next message is the reply, so a server that pushes unrelated messages on the same connection will look faster than it is.

### connect

Measures how fast the server accepts new WebSocket connections. Use `--rate` for a fixed number of handshakes per second. New connections are paced on Windows like HTTP dials (`--max-dials-per-sec`, default 500/s after a burst of 50); pass `--max-dials-per-sec 0` to turn that off.

### subscribe

`-c` connections open once, send `--message` once if you give one (a subscribe request), then count what arrives. Throughput is messages per second over all connections; the percentiles are gaps between consecutive messages on one connection, which shows a feed that bunches up or pauses. The first message on each connection only starts the clock and is not counted, so with `-c 4` you see four fewer messages than were sent. `--rate` is refused: the server sets the pace. A connection that drops is counted as an error and re-opened after one second.

## In the web UI

`brench serve` runs the same thing from the browser: pick *WebSocket* in the run or compare form, then the URL, mode, message (text or binary), *expect* and, for echo at a fixed rate, the rate per connection. See [Web UI](https://samanx10.github.io/brench/docs/web-ui.md#run-view-configure-a-run). The report says messages and `msg/s`, shows an outcomes table instead of HTTP status codes, and reads a subscribe run as gaps. Run history keeps only the size of the message and the expect text.

## Limits and safety

- Private and loopback hosts are refused unless `--allow-private`, checked before the run and again on every connection the dialer opens (after DNS), exactly as for HTTP.
- `--message` is limited to `MAX_BODY_BYTES` (1 MB by default). Replies are read up to the response size limit (1 MB); a larger one closes the connection and counts as `message over the size limit`.
- Each message waits at most `--timeout` (default 10 s) for its reply.
- No ambient proxy is used.

## Errors

| Error | Meaning |
|---|---|
| `websocket upgrade refused` | the server answered the upgrade with another status; that status is counted in `statusCodes` |
| `connection closed by server (close code N)` | the server sent a close frame |
| `network error: connection closed by server` | the connection ended without a close frame |
| `unexpected response` | a reply without the `--expect` text |
| `message over the size limit` | a reply over the response size limit |
| `timeout`, `connection refused`, `TLS failure`, ... | as for HTTP |

## Config file

```yaml
protocol: websocket
url: wss://echo.example.com/
websocket:
  mode: echo        # echo | connect | subscribe
  message: ping
  expect: ping      # optional
  binary: false
requestsPerSecond: 500
maxInFlight: 50
durationSeconds: 30
```

Run it with `brench run -f ws.yaml`. Scenarios are HTTP only.

## Distributed

`brench ws URL ... --agents LIST` spreads the connections and the rate over agents like an HTTP run (see [distributed](https://samanx10.github.io/brench/docs/distributed.md)). In subscribe mode each agent opens its share of `-c` connections; the merged gap percentiles come from the agents' histograms merged bucket by bucket, so they are exact, and messages per second add up. Agents must run a brench with WebSocket and gRPC agent support (it announces `proto1`); an older agent is refused with a message naming its version.

## Measured on the test server

`scripts/target` has `/ws/echo?delay_ms=N&every=S&for=MS` (echo after N ms, with stalls like `/stall`) and `/ws/subscribe?rate=N&size=B`. On a Windows 11 laptop (8 CPUs, Go 1.27.5, loopback, other work running):

| Run | Result |
|---|---|
| `echo`, server delay 10 ms, `--rate 200 -c 20 -d 3s` | 600 messages, 200.0/s, p50 10.9 ms, p99 30.0 ms, service p99 28.5 ms |
| `echo`, delay 20 ms, `--rate-per-conn 10 -c 20 -d 5s` | 1,000 messages, 200/s, p50 23.0 ms |
| `echo`, stall 500 ms every 2 s, `--rate 1000 -c 10 -d 6s` | p50 2.0 ms, **p99 487 ms**, service p99 9.9 ms, 4 of 6,000 slots dropped |
| `subscribe`, server 500 msg/s, `-c 4 -d 5s` | 1,996.8 msg/s (4 × 500, minus the first message per connection), gap p50 2.08 ms |
| `connect`, `--rate 200 -d 5s` | 1,000 handshakes, all `101`, p50 1.64 ms |

The stall row is the coordinated-omission check: the messages due during a stall waited up to half a second, and only the rate-scheduled latency shows it.
