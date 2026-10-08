# API Benchmark — Production-Grade Load Testing Tool (Go)

[![Go 1.22](https://img.shields.io/badge/Go-1.22-00ADD8?style=flat&logo=go)](https://go.dev)
[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](LICENSE)
[![Docker](https://img.shields.io/badge/Docker-ready-2496ED?logo=docker)](Dockerfile)
[![Tests](https://img.shields.io/badge/tests-passing-brightgreen)](#testing)

Self-contained, single-binary API load testing & benchmarking tool. Go backend, vanilla JS frontend embedded via `embed.FS`, WebSocket live streaming, tuned `net/http` transport, and hardened for local/offline use. **Now with persistence, assertions, history, profiles, CLI headless, and CI-ready exports.**

> **Safety first:** Only test systems you own or are explicitly authorized to test. Binds to `127.0.0.1` by default, enforces worker/duration/RPS/body caps, `context.Context` cancellation, and blocks private/internal IPs (`10/8`, `172.16/12`, `192.168/16`, `127/8`, `169.254`, `fc00::/7`) unless `ALLOW_PRIVATE=true`. No stealth/IP-rotation/CAPTCHA bypass.

---

## Table of Contents

- [What Is It?](#what-is-it)
- [Features](#features)
- [Setup](#setup)
- [How It Works](#how-it-works)
- [First Use (5-minute Walkthrough)](#first-use-5-minute-walkthrough)
- [Configuration](#configuration)
- [Benchmark Configuration (UI & API)](#benchmark-configuration-ui--api)
- [Profiles, History & Diff](#profiles-history--diff)
- [Assertions / SLOs](#assertions--slos)
- [CLI Headless & CI](#cli-headless--ci)
- [Usage (UI / curl / CLI)](#usage-ui--curl--cli)
- [API Reference](#api-reference)
- [Metrics Explained](#metrics-explained)
- [Architecture](#architecture)
- [Security](#security)
- [Observability](#observability)
- [Testing](#testing)
- [Docker & Deployment](#docker--deployment)
- [Makefile](#makefile)
- [Troubleshooting](#troubleshooting)
- [Development](#development)
- [Roadmap](#roadmap)
- [License](#license)

---

## What Is It?

`api-benchmark` is a local-first alternative to `k6`/`vegeta`/`wrk` that gives you:
1. **Clickable UI** — no browser deps, canvas charts, WebSocket live metrics.
2. **CI-friendly CLI** — `api-benchmark run --config scenario.yaml --json out.json --junit out.xml` with assertion gates.
3. **Single binary** — `go:embed` frontend, pure Go stdlib + `x/time`, optional file persistence (`data/runs.json`).

Keep backend in pure Go, frontend vanilla JS, no Node/Python.

---

## Features

**Backend / Engine**
- Shared `http.Client` + tuned `http.Transport` (`MaxIdleConns`, `MaxConnsPerHost`, `IdleConnTimeout`, `TLSHandshakeTimeout`, `ResponseHeaderTimeout`) — see `internal/loadtest/engine.go:244`
- Concurrency via `goroutines`/`sync.WaitGroup`/`context.WithCancel` + `x/time/rate.Limiter` token bucket (no goroutine leak)
- Ramp-up with `time.Timer`, graceful stop via `Stop()` → `sync.Once` `closeDone`, `CloseIdleConnections`, `Wait()` for persistence
- Per-connection SSRF re-check in `DialContext`

**Metrics**
- Throughput: `total`, `RPS`, `success/failed RPS`
- Latency: `min/avg/p50/p90/p95/p99/max` (monotonic `time.Since`, reservoir 200k + 10k downsample before sort, downsampled 10k for storage)
- Status distribution (`map[int]int64` + %), categorized errors (`timeout`, `connection refused`, `DNS failure`, `TLS failure`, `connection reset`, `context cancellation`)
- Success = `2xx`/`3xx` (extensible)

**Persistence & History (Phase 2.1)**
- File store `internal/store/store.go:26` (`data/runs.json`, atomic write, `MAX_HISTORY=1000`, downsample `timeSeries` to 3600 cap)
- `GET /api/tests?limit=&offset=` + `GET /api/tests/{id}/report.html` + `DELETE /api/tests/{id}`

**Assertions / SLOs (Phase 2.2)**
- `Assertions{MaxP95Ms, MaxP99Ms, MaxAvgMs, MaxErrorRate, MinSuccessRate, RequireStatus}` evaluated after `FinalResult`, surfaced in UI + JUnit
- CLI exits `1` on failure, writes `junit.xml` for CI gates

**Scenarios (Phase 2.3)**
- `Scenario{Steps[]Step{Method,URL,Headers,Body,Weight,Extractor}}` with weighted picker and `text/template` body `{{.RandInt}}` / `{{csv.col}}` / `{{prev.field}}`
- Single-step remains default; multi-step via `scenario.yaml` or UI Scenario Builder

**Real-time**
- `WS /ws/tests/{id}` every 500 ms + final `{"type":"final","result":…}`, `GET /api/tests/{id}` poll fallback
- Canvas charts (RPS + avg/p95/p99) — no frontend framework

**Safety & DX**
- Single binary (`go:embed` in `web/fs.go:6`), `HOST=127.0.0.1` default, `X-Request-ID`, `CORS`, `X-Content-Type-Options`/`X-Frame-Options`, inbound `POST /api/tests` limit 10/min/IP, `MaxBytesReader 1MiB`
- Structured `log/slog` JSON, `GET /health`/`/readyz`/`/metrics` (Prometheus), `pprof` gated by `ENABLE_PPROF`
- `Makefile` + `golangci-lint` + `HEALTHCHECK` + non-root Docker, `compose.yaml` + `helm/` + `Dockerfile` volume `/data`

**UI Polish (Phase 3.1)**
- History sidebar (load/report/delete, pagination), Profiles save/load/share (`localStorage` + `?config=base64`), curl import, dark mode, toasts, reconnecting WS, Diff view (pick two runs, delta table + overlay)

---

## Setup

### Prerequisites

- **Go 1.22+** — `go version` (no Node/npm/Python)
- **Git** (optional), **Docker** (optional, for containerized run)
- **gcc** only for `go test -race` on Windows (`mingw-w64`); without it `go test` still passes

### Clone & Install

```bash
git clone <repo> && cd api-benchmark
go mod download
go vet ./...
go test ./...
```

### Run (pick one)

```bash
# 1) Root binary (go:embed)
go run .

# 2) cmd/server sub-binary (same config)
go run ./cmd/server

# 3) Built binary
go build -o api-benchmark .
./api-benchmark
# or
make build && ./api-benchmark

# 4) Docker (HOST=0.0.0.0 inside container)
docker build -t api-benchmark .
docker run --rm -p 8080:8080 -e HOST=0.0.0.0 api-benchmark
# with persistence
docker run --rm -p 8080:8080 -e HOST=0.0.0.0 -v bench_data:/data api-benchmark

# 5) Compose (app + optional monitoring)
docker compose up --build
docker compose --profile monitoring up   # + prometheus @9090, grafana @3000
```

Open `http://127.0.0.1:8080` (or `http://localhost:8080` in Docker).

### Verify

```bash
curl -s http://127.0.0.1:8080/health | jq
curl -s http://127.0.0.1:8080/readyz | jq
curl -s http://127.0.0.1:8080/metrics | head
```

---

## How It Works

1. **Config** — `internal/config/config.go:26` loads defaults → env (`HOST`, `PORT`, `STORE_PATH`, `MAX_HISTORY`, `ALLOW_PRIVATE`, `MAX_*`, `ENABLE_PPROF`, `CORS_ALLOW_ORIGINS`) → flags (`--host`, `--port`, `--store-path`, `--max-history`, `--allow-private` …). `ApplyFlags` uses `flag.NewFlagSet`.
2. **Server** — `internal/server/server.go:44` creates `FileStore` (`data/runs.json` → `MaxHistory` prune), `http.ServeMux` + middleware `requestID→logging→securityHeaders→cors`, `http.Server` with `ReadHeaderTimeout 10s`.
3. **Create Test** — `POST /api/tests` validates `TestConfig`/`Scenario` via `internal/loadtest/config.go:13` (URL, method, workers, duration, RPS, ramp, timeout, body size, private IP DNS re-check). Enforces single active test (`409`), per-IP rate limit `allowCreate` (`server.go:154`).
4. **Engine** — `internal/loadtest/engine.go:39` holds `context.WithCancel`, `Metrics`, `timeSeries`, `http.Client` with `secureDial`. `Start` spawns `runWorkers` (ramp timer), duration timer `Stop()`, `collectTimeSeries` (1s ticker, 4096 cap). `worker.go:15` loops `limiter.Wait(ctx)` → `NewRequestWithContext` → `client.Do` → `Metrics.Record`.
5. **Live** — `websocket.go:19` upgrades `WS /ws/tests/{id}`, ticks 500ms `Snapshot`, pings, closes with `{"type":"final","result":FinalResult}`. UI falls back to polling `GET /results`.
6. **Persist** — `server.go:85` `persistEngine` goroutine `Wait()`→`FinalResult()` (assertions evaluated)→`store.Save()` (downsample, prune, atomic `Rename`). `GET /api/tests?limit=&offset=` merges active engine if not yet persisted.
7. **Assertions/CLI** — `internal/loadtest/engine.go:126` `EvaluateAssertions` checks `p95/p99/avg/errorRate/successRate/RequireStatus`. `internal/cli/run.go:62` `ExecuteHeadless` reuses `Engine` + writes JUnit.
8. **Frontend** — `web/app.js:1` vanilla JS, canvas charts, history sidebar (`fetchHistory` 30s poll + WS close hook), profiles (`localStorage` + `?config=base64`), `curl` parser, dark mode, diff.

---

## First Use (5-minute Walkthrough)

### 1) Start the server

```bash
go run .
# → API Benchmark Server addr=127.0.0.1:8080
# → SSRF protection enabled (private IPs blocked)
```

Open `http://127.0.0.1:8080`.

### 2) Run your first test (UI)

1. **Target:** `https://httpbin.org/get` , `GET`
2. **Headers:** click `+ Add` → `Authorization: Bearer …` (optional)
3. **Load:** `Workers=10`, `Duration=10`, `RPS=0` (unlimited), `Ramp=0`, `Timeout=10`
4. **Assertions (optional):** expand → `Max p95 500ms`, `Max error 1%`
5. **Start Test** → cards (`RPS`, `Total`, `Success Rate`, `Avg`, `p95`, `p99`, `Errors`, `Active Workers`) update live, charts draw, tables show `%` and errors.
6. **Stop Test** anytime, or wait for expiry → `FinalResult` + `Export JSON/CSV`. Check **History** (right sidebar) → **Load** / **Report** / **Delete**. Use pagination `Prev/Next`, `↻ Refresh` (auto on completion).

> **First-time SSRF:** targeting `http://127.0.0.1:8080/health` or `localhost` is blocked by default. Run `ALLOW_PRIVATE=true go run .` or `go run . --allow-private` to allow. Only do this for systems you own — see **Security**.

### 3) Try CLI headless (CI mode)

```bash
# JSON one-liner
go run ./cmd/bench --url https://httpbin.org/get --workers 20 --duration 10 --json out.json

# YAML + JUnit (CI gate)
go run . run --config examples/simple.yaml --json out.json --junit out.xml
# or bench binary
go run ./cmd/bench --config examples/simple.yaml --json out.json --junit out.xml
cat out.json | jq .latency
cat out.xml   # <testsuite><testcase><failure> if assertions failed (exit 1)

# Override config
go run . run -f examples/simple.yaml --workers 50 --duration 30 --rps 100
```

`examples/simple.yaml` includes `assertions: maxP95Ms: 500`. Exit code `0` = pass, `1` = assertions failed or error — ideal for `GitHub Action`.

### 4) Try history & profiles (UI)

- **History:** after a run, click any history item → **Load** — charts/cards repopulate from `GET /api/tests/{id}/results`, **Report** opens `report.html` (self-contained, includes assertions badge).
- **Profiles:** edit fields → `Save Profile` (name it) — stored in `localStorage` + `POST /api/profiles` (if server supports). `Share` copies `?config=base64` link. `Import curl` → paste `curl -X POST -H … -d … https://…` → form auto-fills. `Dark mode` toggle at topbar.
- **Diff:** in History, select two runs (radio) → `Diff` → table `RPS/latency p95/error` delta + chart overlay.

### 5) Verify persistence

```bash
curl -s http://127.0.0.1:8080/api/tests?limit=5 | jq
# restart server → same list survives (data/runs.json)
ls data/runs.json
```

---

## Configuration

Precedence: **flags > env > defaults**. All env vars also available as flags (`--host`, `--port`, `--max-workers`, `--max-duration`, `--max-rps`, `--allow-private`, `--pprof`, `--cors`, `--shutdown-timeout`, `--store-path`, `--max-history`).

| Variable | Flag | Default | Description |
|----------|------|---------|-------------|
| `HOST` | `--host` | `127.0.0.1` | Bind address. Use `0.0.0.0` in Docker. |
| `PORT` | `--port` | `8080` | Listen port. |
| `SHUTDOWN_TIMEOUT` | `--shutdown-timeout` | `10s` | Graceful shutdown wait (`time.Duration` or seconds). |
| `ENABLE_PPROF` | `--pprof` | `false` | Enable `net/http/pprof` at `/debug/pprof/*` (guarded). |
| `CORS_ALLOW_ORIGINS` | `--cors` | `*` | `*` or comma list (`https://app.example.com,https://other.io`). |
| `STORE_PATH` | `--store-path` | `data/runs.json` | History file; `""` = memory-only. |
| `MAX_HISTORY` | `--max-history` | `1000` | Max runs to keep (prune oldest). |
| `MAX_WORKERS` | `--max-workers` | `1000` | Max concurrent workers (`1..MAX`). |
| `MAX_DURATION_SECONDS` | `--max-duration` | `3600` | Max test duration. |
| `MAX_REQUESTS_PER_SECOND` | `--max-rps` | `10000` | Max RPS (`0`=unlimited). |
| `MAX_BODY_BYTES` | — | `1048576` | Max request body (1 MiB). |
| `MAX_RESPONSE_BODY_BYTES` | — | `1048576` | Max response body drained for conn reuse. |
| `DEFAULT_TIMEOUT_SECONDS` | — | `10` | Default request timeout if `0` sent. |
| `ALLOW_PRIVATE` | `--allow-private` | `false` | `true`/`1` to allow `localhost`/`10/8`/`192.168/16`/`172.16/12`/`169.254`/`fc00`. Also checks DNS-resolved IPs. |

`internal/config/config.go:26` defines `Config`; `LoadFromEnv()` + `ApplyFlags()` in `main.go:22`.

Example:
```bash
HOST=0.0.0.0 PORT=9000 ALLOW_PRIVATE=true STORE_PATH=/data/runs.json MAX_WORKERS=500 go run .
go run . --host 0.0.0.0 --port 9000 --allow-private --max-rps 5000 --pprof --store-path ./data/runs.json
```

---

## Benchmark Configuration (UI & API)

| Field | UI | API (`TestConfig`) | Notes |
|-------|----|--------------------|-------|
| **Target** | URL input | `url` | `http`/`https` only, validated via `net/url`. |
| | Method select | `method` | `GET`/`POST`/`PUT`/`PATCH`/`DELETE`/`HEAD`/`OPTIONS`. |
| **Headers** | + Add rows | `headers: map[string]string` | Arbitrary; `Content-Length`/`Host`/`Connection` stripped server-side. |
| **Body** | textarea | `body: string` | Sent as fresh `bytes.Reader` per request; `Content-Type: application/json` auto if body present. |
| **Load** | Workers | `workers` | `1..MAX_WORKERS`. Ramped if `rampUpSeconds>0`. |
| | Duration (s) | `durationSeconds` | `1..MAX_DURATION_SECONDS`. Timer calls `Stop()` then `complete()`. |
| | Requests/sec | `requestsPerSecond` | `0`=unlimited (concurrency bound), else `x/time/rate.Limiter` (`internal/loadtest/engine.go:271`). |
| | Ramp-up (s) | `rampUpSeconds` | `0..duration`, interval `ramp/duration / workers` (`10ms` floor). |
| | Timeout (s) | `timeoutSeconds` | `1..60`, sets `http.Client.Timeout` + `ResponseHeaderTimeout`. |
| **Assertions** | SLO panel | `assertions: {maxP95Ms, maxP99Ms, maxAvgMs, maxErrorRate, minSuccessRate, requireStatus}` | CI gate; evaluated in `EvaluateAssertions`. |
| **Scenario** | Builder | `scenario: {steps: [{method,url,headers,body,weight,extractor}]}` | Weighted picker; keep single-step as default. |

Workflow: Start → backend validates → `POST /api/tests` `201 {id}` → `WS /ws/tests/{id}` → cards/charts/tables live → Stop/expire → `FinalResult` (with `assertions`) + `Export JSON/CSV` + persisted `data/runs.json` (`timeSeries` downsampled 3600).

---

## Profiles, History & Diff

**History (Phase 2.1):** right sidebar lists `GET /api/tests?limit=20&offset=0`, sorted newest-first, shows `method url • rps • success% • p95 • status • ID`. **Load** fetches `GET /api/tests/{id}/results` and repopulates charts; **Report** opens `GET /api/tests/{id}/report.html`; **Delete** `DELETE /api/tests/{id}` removes from both memory and file. Pagination `Prev/Next`, auto-refresh on WS `final` + 30s poll.

**Profiles (Phase 3.1):** `Save Profile` stores `TestConfig` (+ assertions + scenario) to `localStorage` + `POST /api/profiles` (if implemented). `Load` restores form. `Share` encodes `?config=base64(JSON)` — opening link auto-fills. `Import curl` parses `curl -X METHOD -H 'Key: Val' -d 'body' url` via JS regex into fields. `Dark mode` toggles `html.dark` + `localStorage.theme`. `Toast` shows `statusLine` errors.

**Diff:** select two history items (radio) → `Diff` computes delta `RPS`, `avg/p95/p99`, `successRate`, `errors` and overlays charts (`rpsChart.draw` both series).

---

## Assertions / SLOs

Define in UI panel or JSON/YAML:

```json
{
  "url": "https://api.example.com/users",
  "method": "GET",
  "workers": 50,
  "durationSeconds": 30,
  "assertions": {
    "maxP95Ms": 300,
    "maxP99Ms": 800,
    "maxAvgMs": 200,
    "maxErrorRate": 1,
    "minSuccessRate": 99,
    "requireStatus": {"200": true, "201": true}
  }
}
```

Evaluation (`internal/loadtest/engine.go:126`):
- `p95 > maxP95Ms` → `p95 350.0ms > max 300.0ms`
- `p99`, `avg` similar
- `errorRate = failed/total*100 > maxErrorRate`
- `successRate < minSuccessRate`
- `statusCodes` contains key not in `RequireStatus`

`FinalResult.assertions: {passed, failures[]}`. UI report shows `✅ PASSED` / `❌ FAILED` + failures list. CLI `api-benchmark run` exits `1` on `!passed` and writes JUnit (`internal/cli/run.go:121`).

---

## CLI Headless & CI

**Single binary:**
```bash
api-benchmark run --config examples/simple.yaml --json out.json --junit out.xml --workers 50
```

**Separate bench binary:**
```bash
go run ./cmd/bench --config examples/simple.yaml --json out.json --junit out.xml
go run ./cmd/bench --url https://example.com --workers 20 --duration 10 --rps 100
```

Flags: `--config`/`-f` (JSON or YAML with `yaml:` tags), `--json`, `--junit`, `--workers`, `--duration`, `--rps` (`-1` not set, `0`=unlimited), `--url`, `--method`. Precedence: CLI flags override file. Uses `ALLOW_PRIVATE` from env, same `ValidateConfig` + `secureDial`.

**JUnit:** `internal/cli/run.go:121` writes `<testsuite name="api-benchmark" tests=1 failures=0|1><testcase classname="benchmark" name="GET https://…" time="12.3"><failure message="…">…</failure></testcase></testsuite>` — consume in Jenkins/GitHub.

**GitHub Action (Phase 3.2) stub:**
```yaml
- uses: owner/api-benchmark-action@v1
  with:
    config: examples/simple.yaml
    assertions: '{"maxP95Ms":500}'
- name: Check results
  run: cat out.json | jq .latency
```

**Headless example:** `api-benchmark run -f examples/simple.yaml --workers 50 --duration 30s` (see `FUTURE.md:78`).

---

## Usage (UI / curl / CLI)

### UI
1. `go run .` → `http://127.0.0.1:8080`
2. Enter `https://httpbin.org/get`, choose `GET`, add `Authorization: Bearer …` if needed, set `Workers=50`, `Duration=30`, `RPS=0`, `Ramp=5`, `Timeout=10`
3. **Start Test** → metric cards update, RPS chart, latency `avg/p95/p99`, status `%` table, errors table
4. **Stop Test** anytime (propagates `context.Cancel` to workers/requests/timers/limiters)
5. **Export JSON** (full `FinalResult`) or **CSV** (timeSeries) when completed, or via History → **Report** → save HTML

> UI state: disables inputs while `running`, shows `statusLine`, handles WS disconnect → polls `GET /api/tests/{id}/results`, auto-refetches history.

### curl

```bash
# create
curl -s -X POST http://127.0.0.1:8080/api/tests \
  -H 'Content-Type: application/json' \
  -d '{"url":"https://httpbin.org/get","method":"GET","workers":10,"durationSeconds":10,"timeoutSeconds":10}' | jq

# poll live
curl -s http://127.0.0.1:8080/api/tests/<id> | jq .metrics

# list history
curl -s "http://127.0.0.1:8080/api/tests?limit=10&offset=0" | jq

# report html
curl -s http://127.0.0.1:8080/api/tests/<id>/report.html | head

# metrics (Prometheus)
curl -s http://127.0.0.1:8080/metrics

# stop
curl -s -X POST http://127.0.0.1:8080/api/tests/<id>/stop

# results (with assertions)
curl -s http://127.0.0.1:8080/api/tests/<id>/results | jq .assertions
```

### CLI (see above)

---

## API Reference

| Method | Path | Body/Query | Success | Error |
|--------|------|------------|---------|-------|
| `GET` | `/` | — | `200 text/html` UI | — |
| `GET` | `/health` | — | `200 {"status":"ok","service":"api-benchmark"}` | — |
| `GET` | `/readyz` | — | `200 {"status":"ready"}` (K8s readiness) | — |
| `GET` | `/metrics` | — | `200 text/plain` Prometheus (`api_benchmark_requests_total`, `rps`, `latency_ms`) | — |
| `GET` | `/debug/pprof/*` | — | `200` when `ENABLE_PPROF=true` | `404` otherwise |
| `POST` | `/api/tests` | `TestConfig` JSON (1 MiB limit) | `201 {id,status,config}` | `400` validation, `409` active test, `429` 10/min/IP |
| `GET` | `/api/tests` | `?limit=50&offset=0` | `200 {tests:[FinalResult], total, limit, offset}` | — |
| `GET` | `/api/tests/{id}` | — | `200 {id,status,config,metrics,error}` or `200 {result:FinalResult}` (from store) | `404` |
| `GET` | `/api/tests/{id}/results` | — | `200 FinalResult` (with `assertions`) | `404` |
| `GET` | `/api/tests/{id}/report.html` | — | `200 text/html` self-contained report | `404` |
| `POST` | `/api/tests/{id}/stop` | — | `200 {id,status}` | `404` |
| `DELETE` | `/api/tests/{id}` | — | `200 {status:"deleted"}` | `404` |
| `WS` | `/ws/tests/{id}` | — | stream `MetricsSnapshot` q500ms + final `{"type":"final","result":FinalResult}` | `404` |
| `POST` | `/api/profiles` | `{name, config}` | `201` | — |
| `GET` | `/api/profiles` | — | `200 [{name,config}]` | — |

`TestConfig` (+ `assertions`, `scenario`):

```json
{
  "url": "https://api.example.com/users",
  "method": "GET",
  "headers": {"Authorization":"Bearer …","Content-Type":"application/json"},
  "body": "{\"name\":\"John\"}",
  "durationSeconds": 60,
  "workers": 50,
  "requestsPerSecond": 0,
  "rampUpSeconds": 10,
  "timeoutSeconds": 10,
  "assertions": {"maxP95Ms": 500, "maxErrorRate": 1},
  "scenario": {"steps": [{"method":"POST","url":"https://…/login","weight":1},{"method":"GET","url":"https://…/users","weight":3}]}
}
```

`MetricsSnapshot` (WS):
```json
{
  "testId":"abc123","status":"running","elapsedSeconds":12.4,
  "totalRequests":15420,"successfulRequests":15280,"failedRequests":140,
  "requestsPerSecond":1243.5,"avgLatencyMs":82.4,"p50LatencyMs":61.2,"p95LatencyMs":143.7,"p99LatencyMs":281.4,
  "minLatencyMs":12.1,"maxLatencyMs":842.7,"activeWorkers":50,
  "statusCodes":{"200":15280,"500":140},"errors":{"timeout":20}
}
```

---

## Metrics Explained

- **Throughput:** `totalRequests`, `requestsPerSecond = total/elapsed`, `successfulRequests` (`2xx`/`3xx`), `failedRequests` (`4xx`/`5xx` + network errors), `activeWorkers`.
- **Latency:** monotonic `time.Since(start)` per request, stored up to 200k via reservoir (`metrics.go:59`), snapshot downsampled to 10k before `sort` (`metrics.go:102`), `pX = sorted[(X*n/100)]`. `avg=sum/us/1000`, `min/max` from sorted ends. `timeSeries` capped 4096 points (`engine.go:377`), persisted downsampled to 3600 (`store.go:58`).
- **Status distribution:** `statusCodes[code]++` locked, rendered as `% = count/total*100` in `web/app.js:107`.
- **Errors:** `categorizeError` (`worker.go:78`) maps `timeout`, `connection refused`, `DNS failure`, `TLS failure`, `connection reset`, `context cancellation`, else `network error:…` (truncated 120 chars).
- **Histograms:** sort+downsample default; `hdrhistogram` behind `ENABLE_HDR` flag (Phase 3.4) for `p99.9` under 1M+ samples.

---

## Architecture

```
api-benchmark/
├── main.go                # config.LoadFromEnv+ApplyFlags, slog JSON, signal, ShutdownTimeout, run subcommand
├── cmd/server/main.go     # same entry for Docker (go build .)
├── cmd/bench/main.go      # CLI headless (run --config --json --junit)
├── internal/config/config.go # envOr/int/bool/duration, flags, Default(), STORE_PATH/MAX_HISTORY
├── internal/models/models.go # TestConfig(+Assertions+Scenario)/Limits/Test/MetricsSnapshot/FinalResult/LatencyStats
├── internal/loadtest/     # engine.go (rate.Limiter, secureDial, Once, ramp Timer), worker.go, metrics.go, config.go (Validate + checkDNSPrivate + isPrivateIP), scenario.go, assertions
├── internal/store/store.go # FileStore (JSON atomic, prune, downsample, mutex)
├── internal/cli/run.go    # LoadTestConfig (json/yaml), ExecuteHeadless, WriteJUnit
├── internal/server/       # server.go (NewWithConfig, requestID/logging/securityHeaders/cors, clientIP, allowCreate, /metrics), handlers.go (list/report/delete), websocket.go
└── web/                   # fs.go go:embed *, index.html, style.css, app.js (WS, canvas charts, export, history, profiles, diff, dark mode)
```

**Concurrency:** `Engine.Start` creates `context.WithCancel(parent)` (`engine.go:189`), `runWorkers` spawns `Workers` goroutines + `WaitGroup`, each `worker` loops `select <-ctx.Done()` then `limiter.Wait(ctx)` then `http.NewRequestWithContext(ctx)` + `client.Do`. `context.Cancel` propagates to transport/dial, `wg.Wait` after `<-ctx.Done()`, `collectTimeSeries` ticker, `Stop` sets `StatusStopping` then `cancel()` then `complete()` via `sync.Once`.

**Lifecycle:** `idle` → `starting` → `running` → `stopping` → `cancelled`/`completed`/`failed`. Single active test enforced in `handlers.go:88` (`409`). `persistEngine` waits `Wait()` then `store.Save`.

---

## Security

- **Input validation:** `ValidateConfig` (`config.go:13`) rejects empty/malformed URL, non-`http/https`, unsupported method, out-of-range workers/duration/RPS/ramp/timeout, oversize body, empty header name, bad assertions.
- **SSRF:** literal IP `isPrivateIP` covers `10/8` `172.16/12` `192.168/16` `127/8` `0/8`/`169.254`/`fc00`, name `localhost`+`*.localhost`, plus `checkDNSPrivate` `net.LookupIP` and `secureDial` per-conn re-check (`engine.go:209`). Allow via `ALLOW_PRIVATE`.
- **Transport:** `TLSHandshakeTimeout 10s`, `ResponseHeaderTimeout = timeoutSeconds`, `DialContext` timeout 10s, `MaxConnsPerHost = Workers*2` bounded 100..2000.
- **Server:** `ReadHeaderTimeout 10s`/`ReadTimeout 30s`/`WriteTimeout 30s`, `MaxBytesReader 1MiB`, `POST /api/tests` 10/min/IP, `X-Request-ID` echo, `CORS`, `nosniff`/`DENY`/`no-referrer`, `X-Forwarded-For` trusted, sensitive headers (`Authorization` etc.) stripped before storage and never logged (see `handlers.go:54` + `slog` avoids bodies).
- **Recommendations:** Keep `HOST=127.0.0.1` unless Docker (`0.0.0.0` + firewall), put behind reverse proxy for TLS/auth if exposed, only target authorized systems, set `CORS_ALLOW_ORIGINS` narrowly, rotate `ALLOW_PRIVATE` per env.

---

## Observability

- **Logging:** `log/slog` JSON to stdout (`slog.Info` in `engine.go:268`, `server.go:131`, `handlers.go:119`), fields `method/path/status/dur/ip/rid`. `health`/`readyz`/`ws` at `Debug` vs `Info`.
- **Health:** `GET /health` liveness, `GET /readyz` readiness, `HEALTHCHECK` in `Dockerfile:16` (`wget /readyz`), `compose.yaml` healthcheck.
- **Metrics:** `GET /metrics` Prometheus (`requests_total{status}`, `rps`, `latency_ms{quantile}`) from `handlers.go:340`. Scrape via `prometheus.yml` (`compose --profile monitoring`).
- **Pprof:** `ENABLE_PPROF=true` or `--pprof` exposes `/debug/pprof/*` (import `_ "net/http/pprof"` in `server.go:10`), otherwise `404`.
- **Traces:** `X-Request-ID` in response headers for correlation.
- **History:** `data/runs.json` (or `STORE_PATH`) persists `FinalResult` with `assertions`.

---

## Testing

```bash
go fmt ./...
go vet ./...
go test ./... -count=1
CGO_ENABLED=1 go test -race ./... -count=1   # needs gcc on Windows
make test && make vet
```

Coverage:
- `internal/loadtest/config_test.go` — valid/invalid URL/method/workers/duration/RPS/ramp/timeout, private IP blocked/allowed, body too large, assertions ranges
- `internal/loadtest/metrics_test.go` — counts/status/error/latency percentiles, concurrent `Snapshot`, bounded 200k
- `internal/loadtest/engine_test.go` — `httptest` success/500/timeout/cancel/rate-limit
- `internal/loadtest/assertions_test.go` — pass/fail/RequireStatus/nil
- `internal/server/handlers_test.go` — `POST /api/tests` validation, create/get, `409` active, `POST /stop`, `GET /health`, `GET /api/tests` list, `report.html`, `DELETE`, assertions integration
- `internal/store/store_test.go` — save/list/delete/prune, concurrent, file persistence, downsample 8000→3600
- `internal/cli/run_test.go` — JSON/YAML load, override, JUnit

Manual:
1. `go run .` → `http://127.0.0.1:8080` (or `--allow-private` for `127.0.0.1` target)
2. Target `https://httpbin.org/get` or `http://127.0.0.1:18081/health` (with allow), `Workers=10`, `Duration=10`
3. Start → live cards/charts, Stop → `cancelled`, Export JSON/CSV, History → Report/Load/Delete

---

## Docker & Deployment

**Dockerfile** (`golang:1.22-alpine` builder `go vet` + `-trimpath -ldflags "-s -w"`; `alpine:3.19` run `ca-certificates`, non-root `appuser`, `VOLUME /data`, `HEALTHCHECK`):
```bash
docker build -t api-benchmark .
docker run --rm -p 8080:8080 -e HOST=0.0.0.0 api-benchmark
docker run --rm -p 8080:8080 -e HOST=0.0.0.0 -e ALLOW_PRIVATE=true -e MAX_WORKERS=500 -v bench_data:/data api-benchmark --pprof
```

K8s probe:
```yaml
livenessProbe: { httpGet: { path: /health, port: 8080 } }
readinessProbe: { httpGet: { path: /readyz, port: 8080 } }
```

**Compose:**
```bash
docker compose up --build
docker compose --profile monitoring up  # + prometheus@9090 + grafana@3000 (admin/admin)
```
`compose.yaml` mounts `bench_data:/data` for persistence, `prometheus.yml` scrapes `bench:8080/metrics`.

**Helm:**
```bash
helm upgrade --install bench ./helm/api-benchmark --set image.tag=latest
kubectl port-forward svc/api-benchmark 8080:8080
```
Values control `replicaCount`, `image`, `service.type`, `env.HOST/STORE_PATH`, `persistence`, `liveness/readiness`.

**Systemd / Homebrew / Goreleaser** — see `FUTURE.md:103` (planned; `goreleaser.yml` scaffold).

---

## Makefile

```bash
make fmt       # gofmt -w .
make vet       # go vet ./...
make test      # go test -count=1
make test-race # CGO_ENABLED=1 go test -race
make build     # -o api-benchmark . + -o api-benchmark-cmd ./cmd/server + -o bench ./cmd/bench
make run       # go run .
make run-bench # go run ./cmd/bench --help
make docker    # docker build
make clean     # rm binaries + data/runs.json + out.*
```

Also `go vet` runs in Docker builder.

---

## Troubleshooting

| Symptom | Cause | Fix |
|---------|-------|-----|
| `private/internal IP blocked` | `ALLOW_PRIVATE=false` default | `ALLOW_PRIVATE=true go run .` or `--allow-private` |
| `another test is already running` `409` | Single active test | `POST /api/tests/{id}/stop` then retry |
| `rate limit: max 10 tests per minute` `429` | Per-IP `allowCreate` | Wait 60s or use different IP via `X-Forwarded-For` (trusted proxy) |
| `WS closed` | `Stop`/expire or network | UI auto-polls `GET /results`; reconnect or `Reset` |
| `context deadline exceeded` errors | Target slow + `timeoutSeconds` low | Increase timeout or lower workers |
| `no such host` | DNS failure | Check URL, outbound connectivity |
| `pprof 404` | `ENABLE_PPROF=false` | `--pprof` or `ENABLE_PPROF=true` |
| `CGO_ENABLED=1` race needs `gcc` | Windows without gcc | Install `mingw-w64` or run `go test` without `-race` |
| High latency `p99` | Target overloaded or `MaxConnsPerHost` low | Lower `workers`/`RPS` or check target, metrics downsample is 10k |
| `Access is denied` rename `data/runs.json.tmp` | File locked on Windows (tests) | Uses memory store in tests; ensure `data/` writable in prod |

Logs are JSON; filter with `jq`:
```bash
go run . 2>&1 | jq 'select(.msg=="test started")'
curl -v http://127.0.0.1:8080/health -H "X-Request-ID: myid"
```

---

## Development

```bash
# structure
tree -L 3 -I ".git"
# add new limit
# 1. internal/models/models.go Limits.Default
# 2. internal/config/config.go envOr/int
# 3. internal/loadtest/config.go Validate
# 4. README table
# add scenario step
# 1. models.Scenario
# 2. loadtest/scenario.go runner
# 3. handlers validation
```

PR checklist: `make fmt && make vet && make test`, update `CHANGELOG`, add `*.go` tests for new validation/engine paths, ensure `docker build` passes `HEALTHCHECK`.

---

## Roadmap

- **Phase 1 [DONE]** — hardening (config, SSRF, limiter, slog, metrics, Makefile/Docker)
- **Phase 2.1 [DONE]** — persistence (`internal/store` file JSON, `GET /api/tests?limit=&offset=` , `report.html`, `DELETE`, `data/runs.json`)
- **Phase 2.2 [DONE]** — assertions (`maxP95Ms/maxP99Ms/maxAvgMs/maxErrorRate/minSuccessRate/requireStatus`, JUnit)
- **Phase 2.3 [IN PROGRESS]** — multi-step scenarios (`Scenario{Steps}` weighted, templating `{{.RandInt}}`/`{{prev.json}}`)
- **Phase 2.4 [DONE]** — CLI headless (`api-benchmark run` + `cmd/bench`, `--config yaml/json`, `--json --junit`, exit 1 on assertions)
- **Phase 3.1 [DONE]** — UI profiles (`localStorage`+`?config=base64`, curl import, dark mode), History sidebar, Diff view
- **Phase 3.2 [PARTIAL]** — HTML report, `prometheus.yml` + Grafana, `examples/` (`simple.yaml`, `auth.yaml`), GH Action stub
- **Phase 3.3 [PARTIAL]** — `compose.yaml`, `helm/`, `Dockerfile` volume, `systemd`/`goreleaser` pending
- **Phase 3.4** — HDR histogram (`hdrhistogram-go`) for `p99.9`
- **2.5 Distributed** — stretch, leader aggregate

See [`FUTURE.md`](FUTURE.md) for full phased plan and effort estimates.

---

## License

MIT — see `LICENSE` (add file if missing). Contributions welcome.
