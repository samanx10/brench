# Report schema v2

Every run produces one `FinalResult` (Go: `internal/models`). It is what `--json` writes, what `GET /api/tests/{id}/results` returns, what the history store keeps and what the UI and HTML report render. All times are milliseconds unless the name ends in `Sec`/`Seconds` or the field is `t`.

`schemaVersion: 2`. Runs saved by older builds have no `schemaVersion` (treat as 1): they have a cumulative `timeSeries` and sampled percentiles, and none of the v2 sections below.

## Top level

| Field | Type | Meaning |
|---|---|---|
| `schemaVersion` | int | 2 |
| `test` | Test | id, config (as run), status, timestamps, error |
| `metrics` | MetricsSnapshot | final cumulative snapshot (same shape as the live WebSocket message) |
| `durationSec` | number | measured window only; warmup excluded |
| `warmupSec` | number | warmup that ran but is not counted |
| `successRate` | number | % of requests with 2xx/3xx |
| `throughput` | number | achieved requests/s over the measured window |
| `targetRps` | number | constant-rate target, if any |
| `latency` | LatencyStats | **the number users felt.** Constant-rate: from intended send time (corrected). Closed: service time |
| `serviceTime` | LatencyStats? | constant-rate only: actual send → response |
| `omission` | OmissionReport? | coordinated-omission explanation |
| `phases` | PhaseStats? | httptrace breakdown |
| `histogram` | HistogramBucket[] | log-spaced latency distribution of `latency` |
| `samples` | Sample[] | ≤ 5000 requests, uniform reservoir, for scatter plots |
| `steps` | StepStats[] | per scenario step |
| `statusCodes` | {code: count} | 0 = no HTTP response (network error) |
| `errors` | {category: count} | `timeout`, `connection refused`, `DNS failure`, `TLS failure`, `connection reset`, `network error: …` |
| `intervals` | IntervalStat[] | one per second of the measured window, **not cumulative** |
| `timeSeries` | MetricsSnapshot[] | schema 1 only (kept so old history loads) |
| `environment` | Environment? | brench/Go version, OS, arch, CPUs, GOMAXPROCS. Never hostnames or IPs |
| `assertions` | AssertionResult? | `passed` + human `failures[]` |

## Config additions in v2

| Field | Default | Meaning |
|---|---|---|
| `name` | "" | label for history and reports |
| `executor` | rate > 0 ? `constant-rate` : `closed` | load model |
| `maxInFlight` | workers, else 1000 | constant-rate concurrency cap; overflow → dropped iterations |
| `warmupSeconds` | 0 | excluded from results |
| `rampUpSeconds` | 0 | closed: workers start gradually; constant-rate: rate ramps from 0 |
| `scenario.mode` | `weighted` | or `sequence`: every step in order per iteration |
| `steps[].name` | "METHOD path" | per-step label |
| `steps[].extract` | {} | `{var: "data.token"}` → `{{.Vars.var}}` in later steps of the same iteration |
| `steps[].thinkTimeMs` | 0 | pause after the step (sequence mode) |
| `assertions.maxP999Ms`, `assertions.minRps` | — | new gates |

## Sections

**LatencyStats** `{count, min, avg, stdDev, p50, p90, p95, p99, p999, max}` — from an HDR histogram over every request (3 significant digits). `max` is exact.

**IntervalStat** `{t, requests, rps, ok, failed, p50Ms, p95Ms, p99Ms, maxMs, inFlight, dropped}` — `t` is the window end in seconds since the measured window began.

**HistogramBucket** `{leMs, count}` — upper bound inclusive.

**Sample** `{t, latencyMs, status, step}` — `t` = intended start, seconds into the measured window.

**PhaseStats** `{dns, connect, tls, ttfb, transfer: LatencyStats, connReusePct, newConns}` — DNS/connect/TLS counted only for requests that opened a connection.

**OmissionReport** `{executor, corrected, serviceP99Ms, correctedP99Ms, hiddenP99Ms, maxQueueDelayMs, lateStartsPct, droppedIterations, verdict}` — `verdict` is one sentence a beginner can read.

**StepStats** `{name, requests, failed, latency, statusCodes, errors}`.

**MetricsSnapshot** (live, every ~500 ms) adds `phase` (`warmup`/`measure`), `p999LatencyMs`, `inFlight`, `droppedIterations`, and `interval` (the last closed 1 s window).
