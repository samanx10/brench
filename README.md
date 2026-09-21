# API Benchmark — Production-Grade Load Testing Tool (Go)

[![Go 1.22](https://img.shields.io/badge/Go-1.22-00ADD8?style=flat&logo=go)](https://go.dev)
[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](LICENSE)
[![Docker](https://img.shields.io/badge/Docker-ready-2496ED?logo=docker)](Dockerfile)
[![Tests](https://img.shields.io/badge/tests-passing-brightgreen)](#testing)

Self-contained, single-binary API load testing & benchmarking tool. Go backend, vanilla JS frontend embedded via `embed.FS`, WebSocket live streaming, tuned `net/http` transport, and hardened for local/offline use. **Run `go run .` → open `http://127.0.0.1:8080` → configure target → Start.**

> **Safety first:** Only test systems you own or are explicitly authorized to test. Binds to `127.0.0.1` by default, enforces worker/duration/RPS/body caps, `context.Context` cancellation, and blocks private/internal IPs (`10/8`, `172.16/12`, `192.168/16`, `127/8`, `169.254`, `fc00::/7`) unless `ALLOW_PRIVATE=true`. No stealth/IP-rotation/CAPTCHA bypass.

---

## Table of Contents

- [Features](#features)
- [Quick Start](#quick-start)
- [Installation](#installation)
- [Configuration](#configuration)
- [Benchmark Configuration (UI)](#benchmark-configuration-ui)
- [Usage](#usage)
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

## Features

**Backend / Engine**
- Shared `http.Client` + tuned `http.Transport` (`MaxIdleConns`, `MaxConnsPerHost`, `IdleConnTimeout`, `TLSHandshakeTimeout`, `ResponseHeaderTimeout`) — see `internal/loadtest/engine.go:165`
- Concurrency via `goroutines`/`sync.WaitGroup`/`context.WithCancel` + `x/time/rate.Limiter` token bucket (no goroutine leak)
- Ramp-up with `time.Timer`, graceful stop via `Stop()` → `sync.Once` `closeDone`, `CloseIdleConnections`
- Per-connection SSRF re-check in `DialContext`

**Metrics**
- Throughput: `total`, `RPS`, `success/failed RPS`
- Latency: `min/avg/p50/p90/p95/p99/max` (monotonic `time.Since`, reservoir 200k + 10k downsample before sort)
- Status distribution (`map[int]int64` + %), categorized errors (`timeout`, `connection refused`, `DNS failure`, `TLS failure`, `connection reset`, `context cancellation`)
- Success = `2xx`/`3xx` (extensible)

**Real-time**
- `WS /ws/tests/{id}` every 500 ms + final `{"type":"final","result":…}`, `GET /api/tests/{id}` poll fallback
- Canvas charts (RPS + avg/p95/p99) — no frontend framework

**Safety & DX**
- Single binary (`go:embed` in `web/fs.go:5`), `HOST=127.0.0.1` default, `X-Request-ID`, `CORS`, `X-Content-Type-Options`/`X-Frame-Options`, inbound `POST /api/tests` limit 10/min/IP, `MaxBytesReader 1MiB`
- Structured `log/slog` JSON, `GET /health`/`/readyz`/`/metrics` (Prometheus), `pprof` gated by `ENABLE_PPROF`
- `Makefile` + `golangci-lint` + `HEALTHCHECK` + non-root Docker

---

## Quick Start

```bash
# 1. Clone
git clone <repo> && cd api-benchmark

# 2. Run (root or cmd)
go run .
# or
go run ./cmd/server

# 3. Open UI
open http://127.0.0.1:8080
```

Custom host/port:
```bash
HOST=127.0.0.1 PORT=8080 go run .
go run . --host 127.0.0.1 --port 8080 --max-workers 500
```

Build:
```bash
go build -o api-benchmark .
./api-benchmark
go build -o api-benchmark ./cmd/server && ./cmd/server/api-benchmark
```

Docker:
```bash
docker build -t api-benchmark .
docker run --rm -p 8080:8080 -e HOST=0.0.0.0 api-benchmark
open http://localhost:8080
```

`docker compose`:
```yaml
services:
  bench:
    build: .
    ports: ["8080:8080"]
    environment: { HOST: "0.0.0.0", ALLOW_PRIVATE: "false" }
```

---

## Installation

Requirements: Go 1.22+, no Node/npm/Python. `git` + `docker` optional.

```bash
go version  # 1.22+
go mod download
go vet ./...
go test ./...
```

Windows: `CGO_ENABLED=1` + `gcc` required only for `go test -race`. Without `gcc`, `go test` (without `-race`) still passes.

---

## Configuration

Precedence: **flags > env > defaults**. All env vars also available as flags (`--host`, `--port`, `--max-workers`, `--max-duration`, `--max-rps`, `--allow-private`, `--pprof`, `--cors`, `--shutdown-timeout`).

| Variable | Flag | Default | Description |
|----------|------|---------|-------------|
| `HOST` | `--host` | `127.0.0.1` | Bind address. Use `0.0.0.0` in Docker. |
| `PORT` | `--port` | `8080` | Listen port. |
| `SHUTDOWN_TIMEOUT` | `--shutdown-timeout` | `10s` | Graceful shutdown wait (`time.Duration` or seconds). |
| `ENABLE_PPROF` | `--pprof` | `false` | Enable `net/http/pprof` at `/debug/pprof/*` (guarded). |
| `CORS_ALLOW_ORIGINS` | `--cors` | `*` | `*` or comma list (`https://app.example.com,https://other.io`). |
| `MAX_WORKERS` | `--max-workers` | `1000` | Max concurrent workers (`1..MAX`). |
| `MAX_DURATION_SECONDS` | `--max-duration` | `3600` | Max test duration. |
| `MAX_REQUESTS_PER_SECOND` | `--max-rps` | `10000` | Max RPS (`0`=unlimited). |
| `MAX_BODY_BYTES` | — | `1048576` | Max request body (1 MiB). |
| `MAX_RESPONSE_BODY_BYTES` | — | `1048576` | Max response body drained for conn reuse. |
| `DEFAULT_TIMEOUT_SECONDS` | — | `10` | Default request timeout if `0` sent. |
| `ALLOW_PRIVATE` | `--allow-private` | `false` | `true`/`1` to allow `localhost`/`10/8`/`192.168/16`/`172.16/12`/`169.254`/`fc00`. Also checks DNS-resolved IPs. |

`internal/config/config.go:14` defines `Config`; `LoadFromEnv()` + `ApplyFlags()` in both `main.go:16`.

Example:
```bash
HOST=0.0.0.0 PORT=9000 ALLOW_PRIVATE=true MAX_WORKERS=500 go run .
go run . --host 0.0.0.0 --port 9000 --allow-private --max-rps 5000 --pprof
```

---

## Benchmark Configuration (UI)

| Field | UI | API (`TestConfig`) | Notes |
|-------|----|--------------------|-------|
| **Target** | URL input | `url` | `http`/`https` only, validated via `net/url`. |
| | Method select | `method` | `GET`/`POST`/`PUT`/`PATCH`/`DELETE`/`HEAD`/`OPTIONS`. |
| **Headers** | + Add rows | `headers: map[string]string` | Arbitrary; `Content-Length`/`Host`/`Connection` stripped server-side. |
| **Body** | textarea | `body: string` | Sent as fresh `bytes.Reader` per request; `Content-Type: application/json` auto if body present. |
| **Load** | Workers | `workers` | `1..MAX_WORKERS`. Ramped if `rampUpSeconds>0`. |
| | Duration (s) | `durationSeconds` | `1..MAX_DURATION_SECONDS`. Timer calls `Stop()` then `complete()`. |
| | Requests/sec | `requestsPerSecond` | `0`=unlimited (concurrency bound), else `x/time/rate.Limiter` (`internal/loadtest/engine.go:185`). Rate gates workers. |
| | Ramp-up (s) | `rampUpSeconds` | `0..duration`, interval `ramp/duration / workers` (`10ms` floor). |
| | Timeout (s) | `timeoutSeconds` | `1..60`, sets `http.Client.Timeout` + `ResponseHeaderTimeout`. |

Workflow: Start → backend validates → `POST /api/tests` `201 {id}` → `WS /ws/tests/{id}` → cards/charts/tables live → Stop/expire → `FinalResult` + `Export JSON/CSV` (timeSeries `timestamp,elapsed,rps,avg,p50,p95,p99,errors`).

---

## Usage

### UI

1. `go run .` → `http://127.0.0.1:8080`
2. Enter `https://httpbin.org/get`, choose `GET`, add `Authorization: Bearer …` if needed, set `Workers=50`, `Duration=30`, `RPS=0`, `Ramp=5`, `Timeout=10`
3. **Start Test** → metric cards update, RPS chart, latency `avg/p95/p99`, status `%` table, errors table
4. **Stop Test** anytime (propagates `context.Cancel` to workers/requests/timers/limiters)
5. **Export JSON** (full `FinalResult`) or **CSV** (timeSeries) when completed

> UI state: disables inputs while `running`, shows `statusLine`, handles WS disconnect → polls `GET /api/tests/{id}/results`.

### CLI / curl

```bash
# create
curl -s -X POST http://127.0.0.1:8080/api/tests \
  -H 'Content-Type: application/json' \
  -d '{"url":"https://httpbin.org/get","method":"GET","workers":10,"durationSeconds":10,"timeoutSeconds":10}' | jq

# poll
curl -s http://127.0.0.1:8080/api/tests/<id> | jq .metrics

# metrics (Prometheus)
curl -s http://127.0.0.1:8080/metrics

# stop
curl -s -X POST http://127.0.0.1:8080/api/tests/<id>/stop

# results
curl -s http://127.0.0.1:8080/api/tests/<id>/results | jq .latency
```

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
| `GET` | `/api/tests/{id}` | — | `200 {id,status,config,metrics,error}` | `404` |
| `GET` | `/api/tests/{id}/results` | — | `200 FinalResult` | `404` |
| `POST` | `/api/tests/{id}/stop` | — | `200 {id,status}` | `404` |
| `WS` | `/ws/tests/{id}` | — | stream `MetricsSnapshot` q500ms + final `{"type":"final","result":FinalResult}` | `404` |

`TestConfig`:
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
  "timeoutSeconds": 10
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
- **Latency:** monotonic `time.Since(start)` per request, stored up to 200k via reservoir (`metrics.go:59`), snapshot downsampled to 10k before `sort` (`metrics.go:102`), `pX = sorted[(X*n/100)]`. `avg=sum/us/1000`, `min/max` from sorted ends. `timeSeries` capped 4096 points (`engine.go:280`).
- **Status distribution:** `statusCodes[code]++` locked, rendered as `% = count/total*100` in `web/app.js:130`.
- **Errors:** `categorizeError` (`worker.go:78`) maps `timeout`, `connection refused`, `DNS failure`, `TLS failure`, `connection reset`, `context cancellation`, else `network error:…` (truncated 120 chars).

---

## Architecture

```
api-benchmark/
├── main.go                # config.LoadFromEnv+ApplyFlags, slog JSON, signal, ShutdownTimeout
├── cmd/server/main.go     # same entry for Docker (go build .)
├── internal/config/config.go # envOr/int/bool/duration, flags, Default()
├── internal/models/models.go # TestConfig/Limits/Test/MetricsSnapshot/FinalResult/LatencyStats
├── internal/loadtest/     # engine.go (rate.Limiter, secureDial, Once, ramp Timer), worker.go, metrics.go, config.go (Validate + checkDNSPrivate + isPrivateIP)
├── internal/server/       # server.go (NewWithConfig, requestID/logging/securityHeaders/cors, clientIP, allowCreate, /metrics), handlers.go, websocket.go
└── web/                   # fs.go go:embed *, index.html, style.css, app.js (WS, canvas charts, export)
```

**Concurrency:** `Engine.Start` creates `context.WithCancel(parent)` (`engine.go:135`), `runWorkers` spawns `Workers` goroutines + `WaitGroup`, each `worker` loops `select <-ctx.Done()` then `limiter.Wait(ctx)` then `http.NewRequestWithContext(ctx)` + `client.Do`. `context.Cancel` propagates to transport/dial, `wg.Wait` after `<-ctx.Done()`, `collectTimeSeries` ticker, `Stop` sets `StatusStopping` then `cancel()` then `complete()` via `sync.Once`.

**Lifecycle:** `idle` → `starting` → `running` → `stopping` → `cancelled`/`completed`/`failed`. Single active test enforced in `handlers.go:58` (`409`).

---

## Security

- **Input validation:** `ValidateConfig` (`config.go:13`) rejects empty/malformed URL, non-`http/https`, unsupported method, out-of-range workers/duration/RPS/ramp/timeout, oversize body, empty header name.
- **SSRF:** literal IP `isPrivateIP` covers `10/8` `172.16/12` `192.168/16` `127/8` `0/8`/`169.254`/`fc00`, name `localhost`+`*.localhost`, plus `checkDNSPrivate` `net.LookupIP` and `secureDial` per-conn re-check (`engine.go:150`). Allow via `ALLOW_PRIVATE`.
- **Transport:** `TLSHandshakeTimeout 10s`, `ResponseHeaderTimeout = timeoutSeconds`, `DialContext` timeout 10s, `MaxConnsPerHost = Workers*2` bounded 100..2000.
- **Server:** `ReadHeaderTimeout 10s`/`ReadTimeout 30s`/`WriteTimeout 30s`, `MaxBytesReader 1MiB`, `POST /api/tests` 10/min/IP, `X-Request-ID` echo, `CORS`, `nosniff`/`DENY`/`no-referrer`, `X-Forwarded-For` trusted, sensitive headers (`Authorization` etc.) stripped before storage and never logged (see `handlers.go:40` + `slog` avoids bodies).
- **Recommendations:** Keep `HOST=127.0.0.1` unless Docker (`0.0.0.0` + firewall), put behind reverse proxy for TLS/auth if exposed, only target authorized systems, set `CORS_ALLOW_ORIGINS` narrowly, rotate `ALLOW_PRIVATE` per env.

---

## Observability

- **Logging:** `log/slog` JSON to stdout (`slog.Info` in `engine.go:205`, `server.go:90`, `handlers.go:88`), fields `method/path/status/dur/ip/rid`. `health`/`readyz`/`ws` at `Debug` vs `Info`.
- **Health:** `GET /health` liveness, `GET /readyz` readiness, `HEALTHCHECK` in `Dockerfile:13` (`wget /readyz`).
- **Metrics:** `GET /metrics` Prometheus (`requests_total{status}`, `rps`, `latency_ms{quantile}`) from `handlers.go:150`.
- **Pprof:** `ENABLE_PPROF=true` or `--pprof` exposes `/debug/pprof/*` (import `_ "net/http/pprof"` in `server.go:6`), otherwise `404`.
- **Traces:** `X-Request-ID` in response headers for correlation.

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
- `internal/loadtest/config_test.go` — valid/invalid URL/method/workers/duration/RPS/ramp/timeout, private IP blocked/allowed, body too large
- `internal/loadtest/metrics_test.go` — counts/status/error/latency percentiles, concurrent `Snapshot`, bounded 200k
- `internal/loadtest/engine_test.go` — `httptest` success/500/timeout/cancel/rate-limit, `httptest` 2-10s runs
- `internal/server/handlers_test.go` — `POST /api/tests` validation, create/get, `409` active, `POST /stop`, `GET /health`

Manual:
1. `go run .` → `http://127.0.0.1:8080` (or `--allow-private` for `127.0.0.1` target)
2. Target `https://httpbin.org/get` or `http://127.0.0.1:18081/health` (with allow), `Workers=10`, `Duration=10`
3. Start → live cards/charts, Stop → `cancelled`, Export JSON/CSV

---

## Docker & Deployment

**Dockerfile** (`golang:1.22-alpine` builder `go vet` + `-trimpath -ldflags "-s -w"`; `alpine:3.19` run `ca-certificates`, non-root `appuser`, `HEALTHCHECK`):
```bash
docker build -t api-benchmark .
docker run --rm -p 8080:8080 -e HOST=0.0.0.0 api-benchmark
docker run --rm -p 8080:8080 -e HOST=0.0.0.0 -e ALLOW_PRIVATE=true -e MAX_WORKERS=500 api-benchmark --pprof
```

K8s probe:
```yaml
livenessProbe: { httpGet: { path: /health, port: 8080 } }
readinessProbe: { httpGet: { path: /readyz, port: 8080 } }
```

Compose, Helm, `systemd` examples in `FUTURE.md` (planned).

---

## Makefile

```bash
make fmt       # gofmt -w .
make vet       # go vet ./...
make test      # go test -count=1
make test-race # CGO_ENABLED=1 go test -race
make build     # -o api-benchmark . and ./cmd/server
make run       # go run .
make docker    # docker build
make clean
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
```

PR checklist: `make fmt && make vet && make test`, update `CHANGELOG`, add `*.go` tests for new validation/engine paths, ensure `docker build` passes `HEALTHCHECK`.

---

## Roadmap

See [`FUTURE.md`](FUTURE.md) for phased plan: **Phase 2** (persistence, assertions, multi-scenario, CLI), **Phase 3** (UI profiles/diff, helm/compose, distributed). Phase 1 (this README) is hardening already shipped.

---

## License

MIT — see `LICENSE` (add file if missing). Contributions welcome.

