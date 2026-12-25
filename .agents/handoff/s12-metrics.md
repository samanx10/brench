# s12-metrics handoff

Branch `s12/metrics` from `sprint11` 423649e. Worktree `../brench-wt/s12-metrics`.

## Landed

| Commit | What |
|---|---|
| 9aa9492 | `feat(engine)`: `Engine.MetricsView()` (one lock per shard per call: counters, corrected and service HDR histograms, per-step, plus scheduled/backlog/target rate/dropped/last window/stream), `Histogram.CumulativeCounts` and `Sum`; `dist.Live.LatencyHist/ServiceHist`, `dist.Result.Latency/Service` (merged from the final partials). |
| 87efe8a | `feat(cli)`: new `internal/metrics` (Snapshot from engine / dist live / dist final / saved result; Collector with monotonic guard and Freeze; hand-written Prometheus text, OTLP/HTTP JSON and Influx line protocol; `/metrics` server; Pusher; `ParseProm` strict validator). Flags on `run` (and ws/grpc/curl/`--agents`): `--prometheus`, `--prometheus-public`, `--metrics-linger`, `--otlp`, `--influx`, `--metrics-interval`, `--metrics-header`, `--metrics-label`, `--metrics-buckets`. `brench report --prometheus-textfile PATH [--metrics-label]`. vs/gate refuse the flags. |
| d44d080 | `feat(examples)`: `examples/grafana/` dashboard JSON, prometheus.yml, provisioning, compose.yaml; test keeps panel queries on published metric names. |
| eee1c3c | `docs`: `docs/guide/metrics.md` (new, in sitegen nav as "Metrics export"), cli.md flag tables, guide index; site regenerated. |

## Decisions

- **Naming:** protocol-neutral `brench_*` names plus a `protocol` label (`http`/`ws`/`grpc`); a "request" is the run's unit (protowords). Labels: `run` (config name, omitted when empty), `protocol`, user `--metrics-label`; never hosts/URLs. OTLP sums drop `_total`.
- `brench_requests_total{outcome}` and `brench_responses_total{status_class}` are separate (a 200 can be failed). Histograms `brench_latency_seconds` (corrected) and `brench_service_time_seconds`, buckets 0.5 ms..30 s; exact quantile gauges `*_quantile_seconds{quantile=0.5,0.9,0.99,0.999}` and per-window `brench_window_latency_seconds`.
- Loopback-only unless `--prometheus-public` (like `agent --listen-public`). Bind happens before load starts (busy port = exit 3, no requests sent).
- **Remote configs:** export options are CLI flags only, not TestConfig fields, so serve/MCP/agents can never carry them (`TestMetricsFlagsNotInTestConfig`; config file `otlp:` is an unknown field). Nothing added to `CheckRemoteConfig` because there is nothing to refuse.
- Saved results have no HDR histogram, so `--prometheus-textfile` writes quantile gauges and counters, no invented buckets.
- Push failures warn at the end, never change the exit code. Credentials in collector URLs are refused; errors drop query strings.

## Evidence

- Real run against `scripts/target` with scrapes every 200 ms: `scripts/target/metrics_e2e_test.go` (ParseProm on every scrape, monotonic counters, linger scrape == JSON result counts/p99/scheduled, OTLP collector got the final push).
- Distributed: `internal/metrics` `TestDistributedMergedMetrics` (two in-process pipe agents, live scrapes, final == merged result) and `internal/cli` `TestDistRunPushesMergedMetrics` (two TLS agents, `--otlp`).
- OTLP JSON shape checked by a local httptest collector (`checkOTLP`: int64-as-string, cumulative temporality, bucketCounts = bounds+1 and sum to count).
- Hot path: `BenchmarkRecordWhileScraped` vs `BenchmarkRecord`, -count=5 -benchtime=2s on a busy shared box: medians 77.0 vs 77.7 ns/op, 0 allocs (two noisy outliers ~105 ns with fewer scrapes completed, i.e. machine contention). No per-request code changed.
- `gofmt -l` clean, `go vet ./...` clean, `go test ./... -count=1` passes. `-race` not run (no gcc on Windows; run it in the Linux container).

## Left / notes for the integrator

- Files outside the usual metrics ownership touched: `internal/cli/{app.go,flags.go,run.go,cmd_agent.go,cmd_vs.go,cmd_gate.go,cmd_report.go}`, `internal/dist/{live.go,controller.go}`, `internal/loadtest/export_metrics.go` (new), `scripts/sitegen/main.go`, `examples/README.md`. All additive.
- `internal/server` `/metrics` (serve) still uses its old `brench_requests_total{test_id,status}` shape; not changed (orchestrator-owned). Same name, different labels: consider moving serve to `internal/metrics` later.
- Grafana/compose example is not exercised by tests (no Docker here); only the dashboard JSON is checked.
- `brench_scheduled_total`, `brench_workers` and step series are single-machine only (agent progress does not carry them).
- No CHANGELOG/HANDOFF/board edits (per rules).
