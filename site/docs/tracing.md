# Traces, Server-Timing and arrival patterns

A benchmark tells you that p99 is 900 ms. These three features help with the next question: *why*, and *would real traffic see it*.

| Feature | Flag | What you get |
|---|---|---|
| Trace exemplars | `--trace`, `--trace-url` | Every request carries a W3C `traceparent`; the report lists the trace ids of the slowest and the failed requests, as links into your tracing UI. |
| Server-Timing harvest | automatic | When the target sends `Server-Timing` headers, the report shows where the server says its time went: `db is 61% of the server's time`. |
| Arrival patterns | `--arrival poisson`, `--arrival burst:N` | A fixed-rate run whose requests arrive at random (Poisson) or in bursts instead of evenly spaced. |

Only benchmark systems you own or may test.

## Trace exemplars: `--trace`

```bash
brench https://api.example.com/search --rate 200 -d 1m --trace \
  --trace-url 'https://grafana.example.com/explore?traceId={trace_id}'
```

With `--trace` every HTTP request (and every unary and streaming gRPC call, as metadata) carries a fresh [W3C trace context](https://www.w3.org/TR/trace-context/) header:

```
traceparent: 00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01
```

The trace id (32 hex digits) and the span id (16) are random per request and the last byte, `01`, says *sampled*: a backend that follows its caller's sampling decision (the OpenTelemetry default, `parentbased_*`) records every one of these requests. The span id is brench's own client span; brench does not export spans itself, so your trace starts with the server's span, under a parent that is not in the backend. Most UIs show that as a root span with a missing parent, which is expected.

brench keeps, per run:

- the **10 slowest** requests, by latency from the scheduled send time (so at a fixed rate, queueing counts),
- up to **10 failed** requests (a 4xx/5xx response, or no response), slowest first, unless already in the first list.

The terminal report lists the five slowest under **Traces**, with latency, status, step and when in the run they happened:

```
  Traces                                   trace ids of the slowest requests
       223 ms  41964c84c53f4af968e01b36465110df  200 · at 7.6s
       217 ms  0284168e0652a087283356f5e2a77a3a  200 · at 6.6s
       215 ms  9326c3a1eeb216bb7d7ed229d1407dc6  200 · at 4.6s
       215 ms  6f5c394d1261ddf70c7ad01382ec5c3c  200 · at 3.8s
       213 ms  ffcd760a3d5d29e873dc48997c1cde05  200 · at 3.4s
    open: https://jaeger.example.com/trace/{trace_id}
```

(A run of `brench run 'http://127.0.0.1:18090/app?slow=40' --allow-private --rate 200 -d 8s --warmup 2s --trace --trace-url ...` against `go run ./scripts/target`, whose `/app` route makes every 40th request 200 ms slower and logs its `traceparent`: all ten exemplars were requests the target had logged as slow.) Failed requests follow under `failed (N kept):`.

With `--trace-url` the ids are links: `{trace_id}` in the template is replaced by the id. In terminals that show OSC 8 hyperlinks (Windows Terminal, VS Code, iTerm2, WezTerm, kitty, GNOME Terminal, Konsole, Ghostty, ...) the id itself is clickable; elsewhere brench prints the template under the list. `BRENCH_HYPERLINKS=1` or `=0` overrides the detection. The HTML report (`--html`), the web UI and `--json` (`exemplars`, see the [report schema](https://samanx10.github.io/brench/docs/reference/report-schema.md#exemplars-exemplars-in-a-run-result)) carry the same list; the HTML report and web UI make the ids links.

Common templates (any URL works: open one trace in your UI, copy its address and replace the id with `{trace_id}`):

| Backend | `--trace-url` |
|---|---|
| Grafana (Tempo) | copy the link of any trace from Explore and put `{trace_id}` where its id is |
| Jaeger | `http://jaeger.example.com:16686/trace/{trace_id}` |
| Zipkin | `http://zipkin.example.com:9411/zipkin/traces/{trace_id}` |
| Honeycomb | `https://ui.honeycomb.io/<team>/environments/<env>/trace?trace_id={trace_id}` |
| Datadog | `https://app.datadoghq.com/apm/trace/{trace_id}` (needs W3C propagation on) |

In a config file: `trace: true` and `traceUrl: https://...`. A `traceUrl` turns `trace` on.

**Cost.** Drawing the ids and writing the header costs well under a microsecond per request. On brench's direct HTTP/1.1 path the prepared request bytes carry the header and the new id is written over the old one in place; other paths add one small string. A loopback benchmark (`go test -bench TraceOverhead ./internal/loadtest`) shows no difference in p50 or throughput beyond run-to-run noise.

**Privacy.** The ids are random and say nothing about this machine or the user. WebSocket runs refuse `--trace` (messages have no headers); gRPC bidi streams do not carry it (one stream holds many round trips).

**Distributed runs.** Every agent sends trace context and reports its exemplars; the merged report keeps the slowest and failed of all agents. Older agents are refused for a traced run.

## Server-Timing: what the server says

No flag needed. When responses carry [`Server-Timing`](https://developer.mozilla.org/en-US/docs/Web/HTTP/Headers/Server-Timing) headers, for example

```
Server-Timing: db;dur=53.2, cache;desc=miss, app;dur=12
```

brench reads them for every measured response and aggregates each metric name into an HDR histogram (p50, p99, ...) and counts its `desc` values. The terminal report adds a **Server says** section:

```
  Server says                       from its Server-Timing header, p50 / p99
    server        7.10 ms / 207 ms             its own time per response (sum of its metrics)
    db            5.10 ms / 205 ms             ████████░░ 83% of server time
    app           2.00 ms / 2.00 ms            ██░░░░░░░░ 17% of server time
    cache                                       hit 75% · miss 25%
    1,600 of 1,600 responses carried the header
    The server says db is 83% of its time (p99 205 ms).
```

(the same run as above), and the finding *The server says db is 83% of its time (p99 205 ms)* under "What this means", which also compares the server's own time with the time brench measured: the difference is the network, anything in front of the app (a proxy, a load balancer, a queue) and the client.

How the numbers are made:

- **server** is the response's `total` metric when the server sends one, else the sum of the response's `dur` values.
- **share** is a metric's summed `dur` over the summed server time, so the shares of a server without a `total` add up to 100%.
- **p99 share** (in the finding and the JSON) compares the metric's p99 with the server's p99: two percentiles, not one request's breakdown.
- Rails, Laravel, Django (django-server-timing), Next.js, ASP.NET Core, Fastly, Cloudflare and many Go and Node middlewares emit the header; adding one line to your app is often enough.

**Bounds.** brench reads at most 2 KiB and 16 entries of the header per response, and keeps at most 16 metric names per run (later names are counted as dropped). A `desc` longer than 32 characters, or with `.`, `:`, `/` or `@` (which may name a host, an address or a path), is counted as `other`, so a report never stores a host name from a header. A response without the header costs one map lookup.

The same table is in the HTML report, the web UI and the JSON (`serverTiming`, see the [report schema](https://samanx10.github.io/brench/docs/reference/report-schema.md#server-timing-servertiming-in-a-run-result)).

## Arrival patterns: `--arrival`

A fixed-rate run (`--rate`, `--stages`) spaces requests evenly by default: at 100 req/s one every 10 ms. Real traffic is not a metronome. Users act independently, so requests arrive at random moments, sometimes several close together. Evenly spaced load hides the queueing those clumps cause: a server at 80% utilisation can look idle under a metronome and show a long p99 under random arrivals ([Brooker, "Open and Closed, Omission and Collapse"](https://brooker.co.za/blog/2023/05/10/open-closed/); [Schroeder et al., NSDI '06](https://www.usenix.org/legacy/event/nsdi06/tech/full_papers/schroeder/schroeder_html/index.html)).

| `--arrival` | Requests arrive | Use it for |
|---|---|---|
| `uniform` (default) | evenly spaced at the rate | the steadiest, most repeatable number; comparing builds |
| `poisson` | at random, independent moments: exponential gaps, the same average rate | "what do many independent users see?"; capacity and p99 under realistic load |
| `burst:N` (`burst` = `burst:10`) | N at the same instant, every N/rate seconds | traffic that comes in batches (a fan-out, a cron, a page that loads N resources at once); how the server and its pools cope with spikes |

```bash
brench https://api.example.com/ --rate 500 -d 2m --arrival poisson
brench https://api.example.com/ --rate 500 -d 2m --arrival burst:50
brench https://api.example.com/ --stages 1m:100,2m:800 --arrival poisson --seed 7
```

The average rate is the same for all three, and every arrival keeps an absolute due time: **latency still counts from each request's intended send time**, so queueing in brench or at the server is measured, never hidden (the coordinated-omission correction is the same). Ramps, warmup, stages, `-n` and `--max-in-flight` work as with even spacing; with stages or a ramp a Poisson run is a Poisson process whose rate follows the schedule.

**Repeatable.** A Poisson run draws its gaps from a seed. With `--seed N` the arrival seed comes from N; without it brench picks one. Either way the seed is recorded in the report (`test.config.arrivalSeed`, and the header line `poisson arrivals (seed …)`), and `arrivalSeed: <that number>` in a config file repeats the exact same arrival times.

**What to expect.** At the same rate, Poisson arrivals give a higher p99 than uniform ones on any server that queues, and more `late starts` and `dropped` when `--max-in-flight` is tight: that is the realistic number, not noise. Bursts of N need at least N in flight at once; raise `--max-in-flight` if the report shows dropped requests at the burst moments.

**Scenarios with a set-up.** Arrivals are only the scheduled requests. A scenario's [once steps](https://samanx10.github.io/brench/docs/config.md#step-fields) (a login, an MCP `initialize`) run when a new virtual user starts, before its first arrival, and take no arrival slot; new users start only when an arrival finds every started user busy, so the set-ups show up as their own step, measured from their actual send.

**Distributed runs.** Agents that each run their own part of the rate draw independent Poisson processes (independent Poisson processes add up to one at the total rate); agents that share one schedule (stages, `-n`) draw the same one and take their interleaved slots. Bursts split across agents arrive at the same instant on every agent. Older agents are refused.

In a config file: `arrival: poisson` (or `burst:20`) and optionally `arrivalSeed: 12345`. Closed-loop runs (`-c` without `--rate`) refuse `--arrival`: their requests are sent when the previous one returns, not on a schedule.
