# Metrics export

Watch a brench run in the tools you already use: Prometheus and Grafana, an OpenTelemetry collector, or InfluxDB. brench publishes the same honest numbers as its report (measured window only, corrected latency from the intended send time, exact HDR percentiles) while the run lasts, and the final numbers when it ends.

| You use | Flag | How it works |
|---|---|---|
| Prometheus (pull) | `--prometheus 127.0.0.1:9464` | brench serves `/metrics`; Prometheus scrapes it. |
| OpenTelemetry collector | `--otlp http://127.0.0.1:4318` | brench pushes OTLP/HTTP JSON every `--metrics-interval` (default 10s) and once at the end. |
| InfluxDB | `--influx "http://127.0.0.1:8086/api/v2/write?org=me&bucket=brench"` | brench pushes line protocol on the same schedule. |
| node_exporter | `brench report run.json --prometheus-textfile brench.prom` | The final numbers of a saved run, for the textfile collector. |

Nothing is exported unless you pass one of these flags. Metrics are read from what brench already keeps (counters, HDR histograms, the per-second windows) once per scrape or push, never per request, so exporting does not slow the load generator down (`BenchmarkRecordWhileScraped` against `BenchmarkRecord` in `internal/loadtest`: the same cost per request, about 77 ns on the reference machine).

## Quick start: Prometheus

```bash
brench run https://staging.example.com/ --rate 500 -d 5m --name checkout \
  --prometheus 127.0.0.1:9464 --metrics-linger 30s
curl -s http://127.0.0.1:9464/metrics | grep brench_requests_total
```

```text
brench_requests_total{run="checkout",protocol="http",outcome="ok"} 41230
brench_requests_total{run="checkout",protocol="http",outcome="failed"} 12
```

- `--prometheus ADDR` binds before any load is sent, so a busy port stops the run with an error instead of half-working. A bare port (`9464`) means `127.0.0.1:9464`.
- **Loopback only by default.** A non-loopback address (`0.0.0.0:9464`, `:9464`, a LAN address) is refused unless you add `--prometheus-public`, because anyone who can reach the port can read the run's numbers. Prefer scraping locally or through an ssh tunnel.
- `--metrics-linger 30s` keeps `/metrics` up for 30 seconds after the run, with the final numbers, so the last scrape sees them. Ctrl-C ends the linger early. Without it the endpoint closes when the report is printed.
- Prometheus scrape config: point a job at the address, ideally with `scrape_interval: 1s` (brench's windows are one second; runs are short). See [examples/grafana/prometheus.yml](https://github.com/samanx10/brench/blob/main/examples/grafana/prometheus.yml).

## Grafana

`examples/grafana/` has a ready dashboard and a compose file with Prometheus and Grafana:

```bash
docker compose -f examples/grafana/compose.yaml up -d
brench run https://staging.example.com/ --rate 500 -d 5m --name checkout \
  --prometheus 0.0.0.0:9464 --prometheus-public --metrics-linger 30s
# open http://127.0.0.1:3000 (admin / admin): dashboard "brench run"
```

The containers scrape the brench process on the host through `host.docker.internal`, which is why this example listens on `0.0.0.0` with `--prometheus-public`: keep the host firewalled, or listen on the docker bridge address instead. To import the dashboard into your own Grafana, upload `examples/grafana/brench-dashboard.json` and pick your Prometheus data source.

Panels: requests and errors, error rate, whole-run p99, backlog and phase; scheduled against completed throughput; per-second p50/p95/p99 (exact, from brench's windows); p99 latency against p99 service time from the histogram buckets (the gap is queueing); whole-run quantiles; in flight and workers; errors by kind; status classes; per-agent rate for distributed runs; gRPC stream messages.

## Push: OpenTelemetry and InfluxDB

```bash
brench run https://staging.example.com/ --rate 500 -d 5m --otlp http://127.0.0.1:4318
brench run https://staging.example.com/ --rate 500 -d 5m \
  --influx "http://127.0.0.1:8086/api/v2/write?org=me&bucket=brench" \
  --metrics-header "Authorization: Token $INFLUX_TOKEN" --metrics-interval 5s
```

- `--otlp URL`: a URL without a path gets the standard `/v1/metrics`; a URL with a path is used as given. The body is the OTLP JSON encoding of `ExportMetricsServiceRequest`: resource `service.name=brench`, counters as cumulative monotonic sums (named without the `_total` suffix, `brench_requests`), histograms as cumulative explicit-bucket histograms, the rest as gauges. brench writes it itself; there is no OpenTelemetry SDK inside.
- `--influx URL`: the full write URL. A bare host gets `/api/v2/write`; `precision=ns` is added when the URL does not set one. InfluxDB 1.x: `http://host:8086/write?db=brench`. Each series is one line with field `value` (counters as integers); histograms become `NAME_bucket` lines with an `le` tag, plus `NAME_sum` and `NAME_count`, like Prometheus.
- `--metrics-header "Name: value"` (repeatable) goes on every push; use it for tokens. Header values are never printed. Credentials in the URL (`http://user:pw@...`) are refused; error messages drop the query string, where tokens often travel.
- A failed push never stops the run. At the end brench prints `warning: --otlp: 2 of 31 pushes failed (last: ...)` and the exit code stays the run's own.
- Collector URLs may be private or loopback addresses: you chose them on your own command line.

## Final results: node_exporter textfile

```bash
brench run https://api.example.com/ --rate 200 -d 1m --name nightly --json run.json
brench report run.json --prometheus-textfile /var/lib/node_exporter/textfile/brench.prom --metrics-label env=ci
```

The file is written to a temporary name in the same directory and renamed, so the collector never reads half a file. A saved result keeps percentiles but not the HDR histogram, so the textfile has quantile gauges (`brench_latency_quantile_seconds`) and counters but no `_bucket` series: brench does not invent buckets it did not keep. `brench_run_end_timestamp_seconds` says when the run ended. Only run results (`brench run --json`) can be exported this way. `-` writes to stdout.

## What is published

Every series carries `protocol` (`http`, `ws`, `grpc`), `run` (the config's `name` or `--name`, left out when empty) and your `--metrics-label` labels. Names are protocol-neutral: a **request** is the unit the run measures, so it is an HTTP request, a WebSocket message round trip or a gRPC call (a round trip for bidi streams), the same words as in the report. Filter by `protocol` when one Prometheus holds several kinds of runs.

| Metric | Type | Meaning |
|---|---|---|
| `brench_run_info{executor,version}` | gauge | Always 1; says how load is generated (`constant-rate` or `closed`). |
| `brench_run_phase{phase}` | gauge | 1 for the current phase: `warmup`, `measure`, `done` (distributed also `connecting`, `starting`). Warmup is never counted. |
| `brench_run_elapsed_seconds` | gauge | Measured time so far. |
| `brench_run_end_timestamp_seconds` | gauge | When the run ended (only once done). |
| `brench_requests_total{outcome}` | counter | Measured requests, `outcome="ok"` or `"failed"`. |
| `brench_responses_total{status_class}` | counter | Measured responses by HTTP status class (`2xx` ... `5xx`). A response can be counted here and still be failed (for example a body read error). |
| `brench_errors_total{kind}` | counter | Failed requests by error kind (the same short texts as the report). |
| `brench_in_flight` | gauge | Requests on the wire now. |
| `brench_workers` | gauge | Active workers (single-machine runs). |
| `brench_target_rate` | gauge | The rate the schedule asks for right now, per second (constant-rate; follows `--stages` and ramps). |
| `brench_scheduled_total` | counter | Requests due in the measured window so far (constant-rate, single machine). Compare `rate(brench_scheduled_total[1m])` with `rate(brench_requests_total[1m])`: the difference is load the target did not absorb. |
| `brench_backlog` | gauge | Requests due but not sent yet because every sender was busy: the live coordinated-omission signal. |
| `brench_dropped_total` | counter | Due requests never sent before the run ended. Known when the run finishes (0 until then). |
| `brench_window_rate` | gauge | Requests per second in the newest published 1 s window. |
| `brench_window_latency_seconds{quantile}` | gauge | Exact p50, p95 and p99 of that window. A window is published once nothing can still land in it, so it lags by a second or more under backlog. |
| `brench_latency_seconds` | histogram | Corrected latency (from the intended send time). |
| `brench_service_time_seconds` | histogram | Service time (from the actual send). Equal to latency for closed-loop runs. |
| `brench_latency_quantile_seconds{quantile}` | gauge | Exact p50, p90, p99 and p99.9 over every measured request so far, from the HDR histogram. |
| `brench_service_time_quantile_seconds{quantile}` | gauge | The same for service time. |
| `brench_streams_total`, `brench_stream_messages_total` | counter | gRPC streaming: measured streams and messages received. |
| `brench_stream_first_message_quantile_seconds`, `brench_stream_gap_quantile_seconds`, `brench_stream_after_close_quantile_seconds` | gauge | Server streams: time to the first message and gaps between messages; client streams: half-close to the reply. |
| `brench_step_requests_total{step,outcome}`, `brench_step_skipped_total{step}`, `brench_step_latency_quantile_seconds{step,quantile}` | | Per scenario step (single-machine runs and saved results). |
| `brench_agent_up{agent}`, `brench_agent_requests_total{agent}`, `brench_agent_in_flight{agent}` | | Distributed runs: per agent, by label (`agent 1`, `agent 2`, ...), never its host name or address. |
| `brench_checks_total{step,check,outcome}` | counter | Response checks (`--check`, `check:` in a config) evaluated in the measured window, `outcome="pass"` or `"fail"`; `check` is the check's label (`status is 2xx`, or its `name`), `step` is set for scenario steps only. A failed check is not a failed request. Pass rate: `sum(rate(brench_checks_total{outcome="pass"}[1m])) / sum(rate(brench_checks_total[1m]))`. Distributed runs publish it live too (agents with the `livechecks1` capability stream their counts; older agents' counts join at the end). |
| `brench_data_rows{source}`, `brench_data_rows_used_total{source}`, `brench_data_exhausted{source}` | gauge, counter, gauge | Test data (`--data`, `data:`): rows in each source, rows taken so far (sequential and unique, warmup included), and 1 once a `unique` or `onEnd: stop` source ran out (the run then ends, `completed`). `source` is the file's base name, the source's `name` or `inline`; never row values. |

### Histogram buckets and quantiles

The histogram buckets default to 0.5 ms, 1, 2.5, 5, 10, 25, 50, 100, 250, 500 ms, 1, 2.5, 5, 10 and 30 s. Change them with `--metrics-buckets 1ms,5ms,25ms,100ms,500ms,2s`. Bucket counts come from brench's HDR histogram: a request counts under a bound only when it is at or below it (exact at 1 µs resolution below about 1 ms, within 0.1% above).

Two ways to read percentiles, and why both exist:

- `brench_latency_quantile_seconds` and `brench_window_latency_seconds` are **exact** values computed by brench. Use them for numbers you report.
- `histogram_quantile(0.99, sum by (le) (rate(brench_latency_seconds_bucket[1m])))` is computed by Prometheus from the buckets. It is **interpolated** between bucket bounds (with default buckets a p99 of 37 ms can read as anything between 25 and 50 ms), but it can be aggregated across runs and time ranges. Choose `--metrics-buckets` around the latencies you care about if you rely on it.

Never average quantile gauges across series; merge histograms instead.

### Counters stay monotonic

Counters and histogram buckets only go up within a run. If a later value would be lower (in a distributed run a failed agent drops out of the final merge), brench keeps publishing the highest value seen, so Prometheus never mistakes it for a counter reset. The JSON report is the source of truth for the final numbers.

## Distributed runs

With `--agents` the controller exports the merged view of every agent: counters are sums, histograms are merged bucket by bucket (exact), and `brench_agent_*` series show each agent. Agents never export anything themselves. Live, an agent reads its counters and its histograms one after the other, so for a moment they can differ by the requests that finished in between; the final export comes from the merged result and agrees with the report exactly. `brench_scheduled_total`, `brench_workers` and per-step series are single-machine only.

## Safety

- The export flags are command-line only. They are not fields of a config file or of the run config the API takes, so `brench serve`, `brench mcp` and distributed agents can never be told to open a port or send numbers to a host (`TestMetricsFlagsNotInTestConfig`). A config file with `otlp:` is refused as an unknown field.
- Labels never hold target hosts, URLs, headers or bodies: only the run name, protocol, step names, agent labels, error kinds and your own `--metrics-label` values.
- `brench serve` publishes the same families at its own `GET /metrics` for the web UI's current run, with one more label, `test_id` (the run's id in the history). Before Sprint 12 serve used other names (`brench_requests_total{test_id,status}`, `brench_rps`, `brench_latency_ms`); see the changelog.
- `brench vs` and `brench gate` refuse the export flags: they run many rounds, and a round's numbers are not a run.

## Troubleshooting

| Symptom | Fix |
|---|---|
| `--prometheus listens on loopback only` | Use `127.0.0.1:PORT`, or add `--prometheus-public` if you really need another interface. |
| `--prometheus: cannot listen on ...: port ... is already in use` | Another program (maybe another brench) has the port: pick another. |
| Grafana shows nothing | Check Prometheus' Targets page; with the compose example brench must listen on `0.0.0.0:9464` with `--prometheus-public`. Runs shorter than the scrape interval need `--metrics-linger`. |
| The last values are missing in Prometheus | Add `--metrics-linger` of at least one scrape interval. |
| `warning: --otlp: N of M pushes failed` | The collector was unreachable or answered non-2xx; the last error is printed. The run itself is unaffected. |
