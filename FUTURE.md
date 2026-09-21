# FUTURE — Roadmap & Phase-wise Plan for api-benchmark

Source of truth for the evolution from MVP (shipped) to production-grade+dev-friendly platform. Phase 1 is **done** (this repo at `D:\tester`). Phases 2–3 are planned, unimplemented.

---

## Snapshot (2026-09-21)

**Shipped MVP + Phase 1 hardening:**
- Single-binary `embed.FS`, `HOST=127.0.0.1` default, `go run .` and `go run ./cmd/server`
- `internal/config/config.go` env+flags (`HOST/PORT/SHUTDOWN_TIMEOUT/CORS/ENABLE_PPROF/MAX_*`), `log/slog` JSON
- `internal/loadtest`: `rate.Limiter` token bucket, `secureDial` SSRF re-check, `sync.Once` lifecycle, `Timer` ramp, bounded `MaxConnsPerHost`, 200k reservoir + 10k downsample before sort, `isPrivateIP` + `checkDNSPrivate`
- `internal/server`: `requestID`/`logging`/`securityHeaders`/`cors` middleware, `clientIP` port-stripped, per-IP `allowCreate` 10/min, `health`/`readyz`/`metrics` Prometheus, `pprof` gated, `ReadHeaderTimeout`
- `Makefile` + `.golangci.yml` + `Dockerfile` multi-stage with `HEALTHCHECK` + non-root
- Tests: `config_test`/`metrics_test`/`engine_test` (`httptest` success/500/timeout/cancel/rate) / `handlers_test` (409/429), `go vet`/`go test` green

**Remaining gaps (tracked below):** no persistence/history, no assertions, no multi-step scenarios, no CLI headless, no profiles/diff, no Helm/compose, histogram not HDR.

---

## Vision

Make `api-benchmark` the simplest local-first, single-binary alternative to `k6`/`vegeta`/`wrk` for teams that want a clickable UI **and** a CI-friendly CLI/headless mode, without Node/Python deps. Keep backend in pure Go stdlib+x/time, frontend vanilla.

**Top-level outcomes:**
1. **Power:** multi-endpoint scenarios, data parameterization, assertions, comparison, distributed.
2. **Dev-friendly:** save/share profiles, `curl` import, CLI `run --config`, JUnit/JSON export, GH Action, Helm, one-liners.

---

## Phase 1 — Hardening [DONE] (1–2 days)

Goal: ship MVP that won’t be misused and survives abuse/long runs.

| Area | Change | Files | Risk | Effort |
|------|--------|-------|------|--------|
| Config | `internal/config` env+flags, `Limits` unify, `main.go` dedupe | `config.go`, `main.go`, `cmd/server/main.go` | Low | S |
| Security | SSRF DNS re-check + `secureDial`, sanitize hop-by-hop, 10/min/IP limiter, `clientIP` port strip | `config.go:90`, `engine.go:150`, `handlers.go:40`, `server.go:292` | Med | S |
| Reliability | `rate.Limiter`, `MaxConns 100..2000`, `Timer` ramp, `sync.Once` done, `Wait` | `engine.go`, `worker.go` | Med | M |
| Metrics/perf | 200k reservoir, 10k downsample before sort, `timeSeries` cap 4096 | `metrics.go` | Low | S |
| Observability | `slog` JSON, `/readyz`, `/metrics` Prometheus, `pprof` guard, `X-Request-ID`, timeouts | `server.go`, `handlers.go`, `main.go` | Low | S |
| Build | `Makefile`, `.golangci.yml`, `Dockerfile` hardened | `Makefile`, `Dockerfile` | Low | S |
| Test | `go vet`/`go test` green, smoke `127.0.0.1` via `ALLOW_PRIVATE` | — | — | — |

**Verification:** `go vet ./...`, `go test ./... -count=1`, `go build -o api-benchmark.exe .`, manual `health`/`readyz`/`metrics`/`WS`, SSRF block, `429` at 11th, `Stop` → `cancelled`.

---

## Phase 2 — Power + Persistence (next, 3–5 days, medium risk)

### 2.1 Persistence & History

**Why:** compare runs, survive restarts, feed `FUTURE` features.
**Files:** new `internal/store/store.go` (interface + `sqlite` via `modernc.org/sqlite` pure Go or `bbolt`), `internal/server/handlers.go` add `GET /api/tests?limit=50&offset=`, `GET /api/tests/{id}/report.html`, `DELETE /api/tests/{id}`, migration `CREATE TABLE runs (id TEXT PK, config JSON, result JSON, created_at)`.
**API:** list/history, prune (`MAX_HISTORY=1000`), downsample `timeSeries` to 1s for storage.
**UI:** History sidebar, click to load final report, `Export` stays JSON/CSV.
**Test:** store unit + `go test -race` for concurrent writes.
**Effort:** M

### 2.2 Assertions / SLOs

**Why:** CI gate.
**Files:** `models.go` add `Assertions { MaxP95Ms, MaxAvgMs, MaxErrorRate, RequireStatus map[int]bool }`, `engine.go` evaluate after `complete()`, `handlers.go` return `passed bool`.
**CLI:** `api-benchmark run` exits `0`/`1` per assertions, writes `junit.xml`.
**Effort:** S

### 2.3 Multi-step Scenarios

**Why:** real APIs need chains (login → create → fetch).
**Files:** `models.go` `Scenario { Steps []Step { Method, URL, Headers, Body, Weight, Extractor string, Assertions } }`, `internal/loadtest/scenario.go` runner (per-worker step picker weighted), `Body` templating `{{.RandInt}}`/`{{csv.col}}`/`{{prev.json_path}}`.
**UI:** Scenario builder (add step, weight slider, extractor `jq`-like), keep single-step as default.
**Effort:** L

### 2.4 CLI Headless

**Why:** `gh action` without UI.
**Files:** `cmd/bench/main.go` or `cmd/api-benchmark` cobra `run --config scenario.yaml --json out.json --junit out.xml`, reuse `loadtest.NewEngine`, same `rate.Limiter`.
**Example:** `api-benchmark run -f examples/simple.yaml --workers 50 --duration 30s`
**Effort:** M

### 2.5 Optional Distributed

**Why:** 10k+ RPS beyond single box.
**Files:** `internal/cluster/leader.go` (HTTP or gRPC), workers register, leader aggregates `Snapshot`s.
**Decision point:** only if 2.1–2.4 land; mark as stretch.
**Effort:** L, defer to 3.x

---

## Phase 3 — Developer Experience (polish, 2–3 days, low risk)

### 3.1 UI Profiles & Diff

- Save/load named profiles (`localStorage` + `POST /api/profiles`), `?config=base64` shareable link, `Import curl` parser (`curl -X POST -H … -d …` → form), dark mode toggle, toast system, reconnecting WS with `EventSource` fallback.
- Diff view: pick two runs (radio), table `RPS/latency p95/error` delta, chart overlay.

### 3.2 Exports & Integrations

- HTML report download (self-contained), Prometheus `remote_write`, GitHub Action `api-benchmark-action` (`uses: owner/bench@v1` with `config` + `assertions`), `Jenkins` plugin stub, `examples/` (`simple.yaml`, `auth.yaml`, `csv-data/users.csv`).

### 3.3 Packaging

- `compose.yaml` (app + `prometheus` + `grafana` dashboard JSON), `helm/` chart (deployment `0.0.0.0`, `liveness/readiness` to `/readyz`, `HPA`), `systemd` unit, `homebrew` tap, `goreleaser`.

### 3.4 Histogram Accuracy

- Replace sort-downsample with true `hdrhistogram` (`github.com/HdrHistogram/hdrhistogram-go`) for accurate `p99.9` under 1M+ samples, add `responseSize` histogram.

---

## Backlog (icebox, low priority)

- `gRPS`/`WebSocket` targets (not just HTTP)
- `OpenAPI` import → auto steps
- `env` substitution secrets vault
- `mTLS` client certs per step
- `think time` randomization
- `warmup`/`cooldown` periods
- `multiple endpoints` weighted in one run (already via scenario weight, but explicit UI)

---

## Effort & Sequencing

```
Phase 1 [DONE] ──> 2.1 store ──> 2.2 assertions ──> 2.4 CLI ──> 2.3 scenario ──> 3.1 UI ──> 3.2 exports ──> 3.3 packaging
                        └──────── parallelizable after 2.1 ────────┘
```

**Estimates:** 2.1 M, 2.2 S, 2.3 L, 2.4 M, 3.1 M, 3.2 M, 3.3 S. Whole Phase 2–3 ≈ 2 weeks solo, 1 week with pair.

---

## Architecture Sketch (target)

```
┌─ web (embed) ─┐    WS/REST    ┌─ server (mux + middleware) ─┐
│ index.html/js │◄─────────────►│ handlers + rate-limit + CORS│
└───────────────┘                └──────────────┬──────────────┘
                                               │ Start/Stop
                                        ┌──────▼──────┐
                                        │   Engine    │──rate.Limiter──► workers (goroutines)
                                        │  metrics    │◄─── httptrace ─── http.Client ──► target API
                                        │ timeSeries  │
                                        └──────┬──────┘
                                               │ Snapshot
                                        ┌──────▼──────┐   sqlite/bbolt
                                        │   Store     │◄─── persistence
                                        └─────────────┘
```

---

## Risks & Mitigations

| Risk | Likelihood | Mitigation |
|------|------------|------------|
| `sqlite` CGO on Windows | Med | Use `modernc.org/sqlite` pure Go or `bbolt` |
| HDR alloc pressure | Low | Keep 10k downsample as fallback, feature-flag `ENABLE_HDR` |
| Scenario templating injection | Low | `text/template` sandbox, limit funcs, no `os` |
| Distributed complexity | High | Flagged stretch, ship single-node first |
| SSRF bypass via DNS TTL | Low | `LookupIP` + `DialContext` double-check, document `ALLOW_PRIVATE_CIDRS` |

---

## Decisions Needed (before Phase 2 coding)

1. **Store choice:** `modernc.org/sqlite` (SQL, easy query) vs `bbolt` (embedded KV, pure Go, smaller). *Rec: sqlite*.
2. **Histogram:** stay `sort`+downsample vs `hdrhistogram` (adds dep but accurate). *Rec: hdrhistogram behind flag*.
3. **CLI shape:** `api-benchmark run` cobra vs separate `bench` binary. *Rec: single binary with subcommand*.

Reply `approve 2.1` to start store, or `approve all` for full Phase 2 sweep.

---

## Changelog

- 2026-09-21: Phase 1 hardening merged (config, SSRF, limiter, slog, metrics, Makefile/Docker).
- 2026-09-21: Roadmap authored as `FUTURE.md` from prior prompt plan.

