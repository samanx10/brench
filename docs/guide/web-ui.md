# Web UI and HTTP API

`brench serve` starts a local dashboard and a small JSON API. Everything is embedded in the binary and makes no external requests.

## Start it

```bash
brench serve                              # http://127.0.0.1:8080
brench serve --port 9000 --allow-private  # also allow targets on your own machine
```

Open the printed address in a browser. Press Ctrl-C to stop; brench shuts down gracefully within `--shutdown-timeout` (10 s by default). Every serve flag and its environment variable is in the [CLI reference](cli.md#brench-serve).

Run history is saved to `data/runs.json` relative to where you started brench. Pass `--store-path ""` to keep history in memory only. An empty `STORE_PATH` variable does not do this; it falls back to the default. At most `--max-history` runs (1000) are kept.

## Run view: configure a run

The left panel holds the run config, in folding sections. Each section shows a one-line summary when it is closed.

- **Target.** Optional name, method, URL, headers and body. Bodies accept `{{.RandInt}}`, and `{{.Vars.name}}` inside scenarios.
- **Load model.** *Fixed rate* (open model, like real users) with a rate and a max in-flight limit, or *Concurrency* (closed model, N clients) with workers and an optional throttle. Then duration, warmup, ramp-up and timeout. Each field has a one-line hint.
- **Scenario.** Turn on a multi-step scenario in *sequence* or *weighted* mode. Each step has a name, extract rows and a think time (sequence) or a weight (weighted).
- **Pass / fail gates.** Max p95, p99, p99.9 and average latency, max error rate and min req/s. Leave a gate empty to skip it.
- **Profiles.** Save the config under a name and load it later. *Copy config link* puts the whole config in a URL, headers included, so share it only with people who may see them.

**Import curl** in the top bar fills the form from a curl command. It reads the URL, `-X`, `-H` and `-d`/`--data`. Nothing is sent until you press **Start run**.

## Run view: live and final report

While a run is going the right side shows live per-second charts:

- requests per second, with the target rate and dropped requests;
- p50, p95, p99 and max latency for each second;
- failed requests per second, with requests in flight.

Each point is one independent second, never a running average. When the run ends, the same area shows the full report:

- the headline numbers and percentiles up to p99.9, each with a plain-English hint;
- the coordinated-omission callout with the "truth bar": service-time p99 against the p99 users felt, with the gap marked;
- a latency histogram and a scatter of sampled requests over time (at most 5,000 points; no number is computed from them);
- where the time went: DNS, connect, TLS, time to first byte, transfer and connection reuse;
- per-step numbers for scenarios, status codes and errors, and assertion results.

Green appears only for gates that passed.

## History

The History tab lists past runs. Open one to see its report again, pick two to compare them side by side, or delete runs. Compare warns when the two runs used different load models or targets, and reminds you that one run per side is not a statistical test; use [`brench vs`](compare.md) for that. Runs saved by older builds (schema 1) are marked and shown with their limits explained.

Comparisons from `brench vs` and LLM runs are kept in history too, each with its own view: side-by-side numbers with ratio bars and confidence intervals for a comparison, and TTFT, inter-token latency and tokens per second against concurrency for an LLM run.

## HTML report

Every run has a self-contained HTML report at `/api/tests/{id}/report.html`: one file, inline CSS and SVG charts, no scripts and no external requests. Add `?download=1` to save it as a file. It prints cleanly. Header names are shown, never their values or request bodies.

## HTTP API

The UI talks to this API, and you can script against it. All bodies are JSON.

| Method and path | Does |
|---|---|
| `POST /api/tests` | Start a run. Body: a config as in [Config files](config.md). At most 10 per minute per client IP. |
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
| `GET /ws/tests/{id}` | WebSocket of live snapshots. |
| `GET /ws/compare/{id}` | WebSocket of comparison progress. |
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
