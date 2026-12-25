# Web UI and HTTP API

`brench serve` starts a local dashboard and a small JSON API. Everything is embedded in the binary and makes no external requests.

## Start it

```bash
brench serve                              # http://127.0.0.1:8080
brench serve --port 9000 --allow-private  # also allow targets on your own machine
```

Open the printed address in a browser. Press Ctrl-C to stop; brench shuts down gracefully within `--shutdown-timeout` (10 s by default). Every serve flag and its environment variable is in the [CLI reference](cli.md#brench-serve).

Run history is saved to `data/runs.json` relative to where you started brench. Pass `--store-path ""` to keep history in memory only. An empty `STORE_PATH` variable does not do this; it falls back to the default. At most `--max-history` runs (1000) are kept.

## First run

With no run yet, the right side is a three-step guide:

1. **Choose a target.** Type a URL, paste a curl command, or press **Use the demo target**. The demo target is a tiny JSON endpoint built into `brench serve` at `/demo` (`?ms=` adds latency, `?jitter=` random latency on top, `?fail=` answers that percent with 503, `?bytes=` sets the body size; all capped). It runs on your machine, so it needs `brench serve --allow-private`; without it the guide says so instead of offering the button. It shares the CPU with the load generator, so its reports carry a caveat: it is for learning the UI, not a measurement.
2. **Pick what you want to learn.** Presets set the load section only: *Quick check* (10 s at 20/s), *Steady load* (30 s at 100/s), *Find the limit* (50 clients, no throttle, 20 s) and *Ramp up* (stages `20s:200,20s:200`: 0 to 200/s over 20 s, then 20 s at 200/s). The load section also has a **Stages** field (fixed rate, the `--stages` syntax) and the gates section an **SLO** field (the `--slo` syntax, e.g. `p99<200ms,error-rate<1%`). *Compare two URLs* opens the Compare tab.
3. **Press Start** (or <kbd>R</kbd>).

Every field in the forms has a small **?** button: what the field means and a sensible first value. Screen readers hear the same note as the field's description.

## Run view: configure a run

The left panel holds the run config, in folding sections. Each section shows a one-line summary when it is closed.

- **Target.** A protocol switch (*HTTP*, *WebSocket*, *gRPC*), an optional name, then the fields for that protocol:
  - *HTTP*: method, URL, headers and body. Bodies accept `{{.RandInt}}`, and `{{.Vars.name}}` inside scenarios.
  - *WebSocket*: a `ws://` or `wss://` URL, headers (sent on the upgrade request), the mode (*echo*, *connect* or *subscribe*), the message with a text/binary toggle, and an optional *expect* text every reply must contain. In echo mode with a fixed rate, *Rate per connection* sets the rate to that many messages per second on each connection (rate = per-connection rate × max in-flight, 10 connections if empty), like `--rate-per-conn`. Subscribe mode has no rate (the server sets the pace), so the form switches to *Concurrency*: the number of workers is the number of connections.
  - *gRPC*: the target as `host:port`, the method as `package.Service/Method`, the request as protobuf JSON, metadata rows, and *Plaintext* (h2c) or *Skip certificate checks* (one or the other). **Discover** asks the server for its methods by reflection (`POST /api/grpc/methods`, with the metadata rows) and fills the data box with a template of the method's request type: every field at its zero value, under its JSON name. Each method is listed with its kind (unary, server, client or bidi streaming). Streaming methods take two optional fields, shown for the kinds that use them: *Stream messages* (client streaming: messages per call, default 10; server streaming: stop after N; bidi: reopen the stream after N round trips) and *Stream rate* (client streaming: messages per second inside a call; bidi: round trips per second on each stream, which needs Concurrency with throttle 0 and gives a fixed schedule of rate × workers). They are `--stream-messages` and `--stream-rate` on the CLI line.

  The form checks the same rules as the API before it sends anything (URL scheme, echo needs a message, method shape, JSON data, plaintext and insecure together), and the *Same run from a terminal* line becomes `brench ws …` or `brench grpc …`. Scenarios are HTTP only, so the Scenario section is hidden for the other two.
- **Load model.** *Fixed rate* (open model, like real users) with a rate and a max in-flight limit, or *Concurrency* (closed model, N clients) with workers and an optional throttle. Then duration, warmup, ramp-up and timeout. Each field has a one-line hint.
- **Scenario.** Turn on a multi-step scenario in *sequence* or *weighted* mode. Each step has a name, extract rows and a think time (sequence) or a weight (weighted).
- **Pass / fail gates.** Max p95, p99, p99.9 and average latency, max error rate, min throughput, min success rate and (HTTP) allowed status codes, comma-separated. Leave a gate empty to skip it.
- **Scenario extras.** *Keep cookies per virtual user* (`scenario.cookies`), headers per step, and extract sources: a JSON path, `header:NAME`, `cookie:NAME` or `regex:PATTERN`.
- **gRPC connections.** How many HTTP/2 connections the workers share (1 to 64, `--connections`).
- **Saved setups.** Save the config under a name, load it or delete it later (kept in the browser and on the server, `/api/profiles`). *Copy config link* puts the whole config in a URL; *Download config file* saves it as `brench.json` for `brench run -f brench.json`. Both hold headers, so share them only with people who may see them.

The *Same run from a terminal* line repeats the setup exactly: stages become `--stages`, the SLO field and every gate except *Allowed status codes* become `--slo` checks with the same meaning (`p99<=300ms`, `error-rate<=1%`, ...). A scenario or a status-code gate has no `brench run` flag, so for those setups the line is `brench run -f brench.json` and a **Config file** button saves that file; it holds exactly the fields the API takes and loads with the CLI's strict config reader. TLS and connection options (`--cacert`, `--http2`, `--proxy`, ...) are CLI-only and not in the form.

The **Compare** tab's form has the same protocol switch: both sides get the same WebSocket or gRPC settings, and each side's URL is checked for its protocol (Discover uses side A's target). Its *Advanced* section adds the HTTP method, headers (one `Name: value` per line, metadata for gRPC), body, timeout, the significance level (*alpha*, default 0.05) and the smallest change that counts as a win (default 5%). Under the form, *Same comparison from a terminal* is the matching `brench vs` command for HTTP; `brench vs` has no WebSocket or gRPC flags, so those comparisons run from the page or `POST /api/compare`.

**Import curl** in the top bar fills the form from a curl command. It reads the URL, `-X`, `-H` and `-d`/`--data`. Nothing is sent until you press **Start run**.

## Run view: live and final report

While a run is going the right side shows live per-second charts:

- requests per second, with the target rate and dropped requests;
- p50, p95, p99 and max latency for each second;
- failed requests per second, with requests in flight.

Each point is one independent second, never a running average. Charts count a second by when its requests were due, so in a fixed-rate run the throughput line stays at the target even while a stalled target queues them. The *Completed* tile above the charts counts requests as they finish over the last second instead, the way the terminal dashboard does: it reads below the target during a stall and above it, marked *catching up*, while the backlog clears. When the run ends, the same area shows the full report. An SLO block lists each `slo` check as ok or miss. The report opens with **In plain words**: the verdict, the trust level (high, medium or low, with why) and the ranked findings with their next steps. This is the same reading as the terminal's *What this means*, the HTML report and MCP's `explain_result` (`internal/insights`, see [Reading results](reading-results.md)); the server sends it with the result, and the page reads a sample or older report through `POST /api/insights`. A run against the demo target adds a note that it shares the CPU with brench. **What next** turns the findings into runs (push the rate harder, back off, try a fixed rate at 80% of what a Concurrency run reached, run for 60 seconds, add an SLO 25% above this run, run again, compare). A suggestion fills the form and leaves Start to you; **Run again** in the report header starts the same setup at once (if the saved setup had credentials, which history stores as `[redacted]`, the form is filled without them and you are asked to re-enter them instead), and **Copy CLI** copies its command (or saves `brench.json`). Then:

- the headline numbers and percentiles up to p99.9, each with a plain-English hint;
- the coordinated-omission callout with the "truth bar": service-time p99 against the p99 users felt, with the gap marked;
- a latency histogram and a scatter of sampled requests over time (at most 5,000 points; no number is computed from them);
- where the time went: DNS, connect, TLS, time to first byte, transfer and connection reuse;
- per-step numbers for scenarios, status codes and errors, and assertion results.

Green appears only for gates that passed.

WebSocket and gRPC reports use the protocol's words: *messages*, *handshakes* or *calls* and `msg/s` or `calls/s` instead of requests and `req/s`. A gRPC report has a **gRPC status** table (OK plus each status code that came back, with what it means) instead of HTTP status codes; a WebSocket report has an **Outcomes** table, plus the upgrade's HTTP status when there is one (connect mode's `101`, or a refused upgrade). The *where the time went* panel is HTTP only and is left out. A subscribe run reads as a feed: *p99 gap*, gap percentiles and a note that there is nothing to queue, so no coordinated-omission correction applies. Per-request samples carry no outcome for these protocols, so the scatter is drawn in one colour and says so. The HTML report follows the same rules.

## History

The History tab lists past runs. A WebSocket message or *expect* text and gRPC request data are stored as their size only (`[redacted: N bytes]`), the same as in `--json` and share links; HTTP bodies are stored as sent. Opening such a run fills the form again without that text and says so. Open one to see its report again, **Rerun** it with the same setup, filter the page by name or URL, pick two to compare them side by side, or delete runs. Compare warns when the two runs used different load models or targets, and reminds you that one run per side is not a statistical test; use [`brench vs`](compare.md) for that. Runs saved by older builds (schema 1) are marked and shown with their limits explained.

Comparisons from `brench vs` and LLM runs are kept in history too, each with its own view: side-by-side numbers with ratio bars and confidence intervals for a comparison, and TTFT, inter-token latency and tokens per second against concurrency for an LLM run.

## Keyboard

Press <kbd>?</kbd> for the list and <kbd>Ctrl</kbd>+<kbd>K</kbd> (<kbd>⌘</kbd>+<kbd>K</kbd> on a Mac) for the command palette, which also lists the presets. Shortcuts are ignored while you type in a field (<kbd>Esc</kbd> leaves it).

| Key | Does |
|---|---|
| <kbd>R</kbd> / <kbd>S</kbd> | Start a run with the current setup / stop it |
| <kbd>/</kbd> | Jump to the URL field |
| <kbd>1</kbd>–<kbd>4</kbd>, or <kbd>G</kbd> then <kbd>R</kbd>/<kbd>C</kbd>/<kbd>L</kbd>/<kbd>H</kbd> | Switch view |
| <kbd>C</kbd> | Copy the CLI command for the current setup |
| <kbd>D</kbd> | Use the built-in demo target |
| <kbd>I</kbd> | Import a curl command |
| <kbd>T</kbd> | Switch light / dark |

## HTML report

Every run has a self-contained HTML report at `/api/tests/{id}/report.html`: one file, inline CSS and SVG charts, no scripts and no external requests. Add `?download=1` to save it as a file. It prints cleanly. Header names are shown, never their values or request bodies.

## HTTP API

The UI talks to this API, and you can script against it. All bodies are JSON.

| Method and path | Does |
|---|---|
| `POST /api/tests` | Start a run. Body: a config as in [Config files](config.md) (`slo` and `stages` included). At most 10 per minute per client IP. |
| `POST /api/insights` | Read any result: body a FinalResult, answer `{verdict, trust, trustWhy, findings[{id, severity, title, detail, next, trust}], next}`. `/api/tests/{id}/results` and the WebSocket `final` frame carry the same object as `insights` once a run finished. |
| `GET /api/tests?limit=&offset=` | List past runs. `limit` defaults to 50, at most 200. |
| `GET /api/tests/{id}` | Status of a run. |
| `POST /api/tests/{id}/stop` | Stop a run. |
| `GET /api/tests/{id}/results` | The report, schema v2 JSON. |
| `GET /api/tests/{id}/report.html` | Self-contained HTML report. |
| `GET /api/tests/{id}/poster.svg`, `/og.svg`, `/badge.svg` | Poster, social card and badge. See [Share](share.md). |
| `DELETE /api/tests/{id}` | Delete a run from history. |
| `POST /api/compare` | Start a `brench vs` comparison. Same safety rules and limits as tests. |
| `GET /api/compare`, `GET /api/compare/{id}` | List comparisons, or get one. |
| `POST /api/compare/{id}/stop`, `DELETE /api/compare/{id}` | Stop or delete a comparison. |
| `GET /api/compare/{id}/poster.svg`, `/og.svg`, `/badge.svg` | Share images for a comparison. |
| `POST /api/llm`, `GET /api/llm`, `GET /api/llm/{id}` | Start, list and get LLM runs. |
| `POST /api/llm/{id}/stop` | Stop an LLM run. |
| `GET /api/llm/{id}/poster.svg`, `/og.svg`, `/badge.svg` | Share images for an LLM run. |
| `GET, POST /api/profiles`, `GET, DELETE /api/profiles/{name}` | Saved configs. |
| `GET /api/grpc/methods?target=host:port[&plaintext=1][&insecure=1]`, `POST /api/grpc/methods` `{"target","plaintext","insecure","headers"}` | Methods of a gRPC server by reflection: `{"methods":[{"name","input","output","template","streaming","kind"}]}`, `kind` is `unary`, `server-streaming`, `client-streaming` or `bidi-streaming`. POST sends `headers` as metadata on the reflection requests (for servers that require auth to list methods); they travel in the body, not the URL, are never stored or echoed, and with `--expand-env` their `${env:NAME}` placeholders are filled from `--env-allow` as for a run. Keys are lowercase letters, digits, `-_.`, not `grpc-*` (400). Same private-target rule as a run (400), 5 s timeout (504), other reflection failures 502; 30 lookups per minute per client. |
| `GET /ws/tests/{id}` | WebSocket of live snapshots. |
| `GET /ws/compare/{id}` | WebSocket of comparison progress. |
| `GET /api/capabilities` | What this server offers the UI: `{"share":true,"allowPrivate","demo":{"path":"/demo","usable"},"limits":{"maxWorkers","maxDurationSeconds","maxRps","maxBodyBytes","defaultTimeoutSeconds"}}`. |
| `ANY /demo`, `/demo/...` | The built-in demo target: `?ms=` (0-2000), `?jitter=` (0-2000), `?fail=` (percent answered 503), `?bytes=` (0-65536). Not logged per request. |
| `GET /health`, `GET /readyz` | Liveness (`{"status":"ok","service":"brench"}`) and readiness. |
| `GET /metrics` | Prometheus metrics for the current run, named `brench_*`. |

Only one run is active at a time; tests and comparisons share that slot. Starting another while one is running returns `409 Conflict` with the `activeTestId` (or `activeCompareId`). LLM runs have their own slot, one at a time. Going over the start limit returns `429 Too Many Requests`.

```bash
curl -s -X POST http://127.0.0.1:8080/api/tests \
  -H 'Content-Type: application/json' \
  -d '{"url":"https://staging.example.com/","requestsPerSecond":100,"durationSeconds":10}'
```

## WebSocket

`/ws/tests/{id}` sends a snapshot about every 500 ms while the run is going. Each snapshot is a JSON object with:

- `status` and `phase` (`warmup` or `measure`), and `elapsedSeconds`;
- running totals: `totalRequests`, `successfulRequests`, `failedRequests`, `statusCodes`, `errors`, `inFlight`, `droppedIterations`;
- cumulative latency fields (`p50LatencyMs` to `p999LatencyMs`, min, max, average) and `requestsPerSecond`, a cumulative average;
- `interval`: the last closed one-second window (`t`, `requests`, `rps`, `ok`, `failed`, `p50Ms`, `p95Ms`, `p99Ms`, `maxMs`, `inFlight`, `dropped`).

Plot `interval`, not the cumulative fields, if you build your own live chart. The field list is in [report-schema.md](../report-schema.md).

## Safe binding

`brench serve` listens on `127.0.0.1` by default, so only your machine can reach it.

> [!WARNING]
> Do not run `brench serve --host 0.0.0.0 --allow-private`. Anyone who can reach the port could use your machine to send load into your private network. brench prints a warning if you listen on a non-loopback address with private targets allowed.

With Docker, publish the port on loopback only: `-p 127.0.0.1:8080:8080`. The API has no login; treat the port like a local development server.
