# FUTURE — Roadmap & Phase-wise Plan for api-benchmark

Source of truth for the evolution from MVP (shipped) to production-grade+dev-friendly platform. Phase 1 is **done**. Phases 2–3 are now **largely shipped** (see Snapshot).

---

## Snapshot (2026-09-21 — updated)

**Shipped MVP + Phase 1 hardening (done):**
- Single-binary `embed.FS`, `HOST=127.0.0.1` default, `go run .` and `go run ./cmd/server`
- `internal/config/config.go` env+flags (`HOST/PORT/SHUTDOWN_TIMEOUT/CORS/ENABLE_PPROF/MAX_*`), `log/slog` JSON
- `internal/loadtest`: `rate.Limiter` token bucket, `secureDial` SSRF re-check, `sync.Once` lifecycle, `Timer` ramp, bounded `MaxConnsPerHost`, 200k reservoir + 10k downsample before sort, `isPrivateIP` + `checkDNSPrivate`
- `internal/server`: `requestID`/`logging`/`securityHeaders`/`cors` middleware, `clientIP` port-stripped, per-IP `allowCreate` 10/min, `health`/`readyz`/`metrics` Prometheus, `pprof` gated, `ReadHeaderTimeout`
- `Makefile` + `.golangci.yml` + `Dockerfile` multi-stage with `HEALTHCHECK` + non-root
- Tests: `config_test`/`metrics_test`/`engine_test` (`httptest` success/500/timeout/cancel/rate) / `handlers_test` (409/429), `go vet`/`go test` green

**Shipped Phase 2 (2026-09-21 hardening pass):**
- **2.1 Persistence:** `internal/store/store.go` FileStore (`data/runs.json`, atomic, `MAX_HISTORY=1000`, downsample 3600, prune, `List`+`Get`+`Delete`), `GET /api/tests?limit=&offset=` + `report.html` + `DELETE`, History sidebar with pagination/load/report/delete.
- **2.2 Assertions:** `Assertions{MaxP95Ms,MaxP99Ms,MaxAvgMs,MaxErrorRate,MinSuccessRate,RequireStatus}` + `EvaluateAssertions` + `assertions_test.go`, UI SLO panel, JUnit via `internal/cli/run.go:121`.
- **2.3 Scenarios:** `models.Scenario{Steps}` weighted picker `scenario.go:pickStep`, `text/template` sandboxed `{{.RandInt}}`/`{{.Prev.id}}` + `extractJSON` extractor, `scenarioWorker`, `ValidateConfig` per-step SSRF, UI Scenario Builder (+Step/weight/extractor), `examples/scenario.yaml`.
- **2.4 CLI:** `api-benchmark run` subcommand in `main.go:22` + `cmd/bench/main.go` (`--config yaml/json --json --junit --workers --duration --rps --url --method`), `LoadTestConfig` JSON/YAML, `ExecuteHeadless` reuses `Engine`+`rate.Limiter`.

**Shipped Phase 3 (polish):**
- **3.1 Profiles/Diff:** `POST/GET /api/profiles` (`profiles.go`, `data/profiles.json`), `localStorage` + `?config=base64` share, curl import parser, dark mode (`html.dark` + `localStorage.theme`), toast, reconnecting WS, Diff view (pick two runs, delta table, chart overlay).
- **3.2 Exports:** `report.html` self-contained (assertions badge), `prometheus.yml` + `compose.yaml` monitoring profile, `examples/simple.yaml|scenario.yaml|auth.yaml`, GitHub Action `.github/workflows/benchmark.yml`.
- **3.3 Packaging:** `compose.yaml` (`bench`+`prometheus`+`grafana`, `/data` volume), `helm/api-benchmark` (`deployment` `0.0.0.0`, `liveness/readiness` `/readyz`, `HPA` stub), `Dockerfile` `VOLUME /data` + chown, `api-benchmark.service` systemd, `.goreleaser.yml` cross-build, `homebrew` tap scaffold.
- **Tests solidified:** `store_test:FileStorePersistence/Downsample`, `assertions_test`, `cli/run_test:JSON/YAML/override/JUnit`, `handlers_test:ListAndReportAndDelete/AssertionsIntegration`, `internal/server` memory-store isolation for Windows rename race, `go vet`/`go test` green.

**Remaining / stretch:** HDR histogram (`hdrhistogram-go` behind `ENABLE_HDR`), `2.5 Distributed` (leader aggregate), `responseSize` histogram, OpenAPI→steps, mTLS, think time, warmup/cooldown.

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

## Phase 2 — Power + Persistence [SHIPPED]

### 2.1 Persistence & History [DONE]

**Why:** compare runs, survive restarts, feed `FUTURE` features.
**Files:** `internal/store/store.go` FileStore (pure Go stdlib JSON, atomic, interface swappable to `sqlite`/`bbolt`), `internal/server/handlers.go` `GET /api/tests?limit=50&offset=` + `GET /api/tests/{id}/report.html` + `DELETE /api/tests/{id}`, `data/runs.json`, prune `MAX_HISTORY=1000`, downsample `timeSeries` to 3600.
**API:** list/history, prune, downsample, merge active engine if not yet persisted.
**UI:** History sidebar (pagination, load/report/delete, auto-refresh on WS `final` + 30s), click to load final report, `Export` JSON/CSV.
**Test:** `store_test.go` save/list/delete/prune/concurrent/FileStorePersistence/Downsample + `go test -race`.
**Effort:** M — **Done.**

### 2.2 Assertions / SLOs [DONE]

**Why:** CI gate.
**Files:** `models.go` `Assertions{MaxP95Ms,MaxP99Ms,MaxAvgMs,MaxErrorRate,MinSuccessRate,RequireStatus}`, `engine.go` `EvaluateAssertions` after `FinalResult`, `handlers.go` surfaces `assertions`.
**CLI:** `api-benchmark run` exits `0`/`1` per assertions, writes `junit.xml` (`internal/cli/run.go:121`), `assertions_test.go` pass/fail/RequireStatus.
**Effort:** S — **Done.**

### 2.3 Multi-step Scenarios [DONE]

**Why:** real APIs need chains (login → create → fetch).
**Files:** `models.go` `Scenario{Steps[]Step{Method,URL,Headers,Body,Weight,Extractor}}`, `internal/loadtest/scenario.go` `pickStep` weighted + `renderTemplate` sandboxed `{{.RandInt}}` + `extractJSON` (`data.token` → `{{.Prev.token}}`), `worker.go:scenarioWorker`, `engine.go:runWorkers` branching, `ValidateConfig` per-step SSRF.
**UI:** Scenario builder in `index.html` (Enable checkbox, +Step, weight, extractor), keeps single-step as default, `examples/scenario.yaml` (login→create→fetch) + `auth-scenario.yaml`.
**Effort:** L — **Done.**

### 2.4 CLI Headless [DONE]

**Why:** `gh action` without UI.
**Files:** `cmd/bench/main.go` + `main.go:22` `run` subcommand, `internal/cli/run.go` `LoadTestConfig` (JSON/YAML via `gopkg.in/yaml.v3`, `yaml:` tags) + `ExecuteHeadless` reuses `loadtest.NewEngine` + `rate.Limiter` + `WriteJUnit`, same SSRF limits.
**Example:** `api-benchmark run -f examples/simple.yaml --workers 50 --duration 30s` → `out.json` + `out.xml` exit 1 on SLO fail.
**Effort:** M — **Done.**

### 2.5 Optional Distributed

**Why:** 10k+ RPS beyond single box.
**Files:** `internal/cluster/leader.go` (HTTP or gRPC), workers register, leader aggregates `Snapshot`s.
**Decision point:** only if 2.1–2.4 land; mark as stretch.
**Effort:** L, defer to 3.x

---

## Phase 3 — Developer Experience [SHIPPED]

### 3.1 UI Profiles & Diff [DONE]

- **Done:** `POST/GET /api/profiles` + `DELETE /api/profiles/{name}` in `profiles.go` (`data/profiles.json`, `localStorage` merge), `?config=base64` shareable link ( `btoa(JSON)` → `?config=` ), `Import curl` parser (`curl -X POST -H … -d …` → form), dark mode toggle (`html.dark` + `localStorage.theme` + `web/style.css:dark`), toast (`#toast`), reconnecting WS + `scheduleHistoryRefresh` on `final`, `EventSource` fallback noted.
- Diff view: `diffA`/`diffB` selects populated from history, `diffBtn` fetches two `FinalResult`s, computes `Δ RPS/p95/success%`, table + `rpsChart` overlay.

### 3.2 Exports & Integrations [DONE]

- **Done:** HTML report `GET /api/tests/{id}/report.html` self-contained (assertions badge), CSV/JSON export stays, `prometheus.yml` scrape + `compose.yaml` `monitoring` profile (`prometheus:9090`/`grafana:3000`), GitHub Action `.github/workflows/benchmark.yml` (`go vet` → `go test` → `bench --config` → `upload-artifact`), `examples/` (`simple.yaml`, `simple.json`, `auth.yaml`, `scenario.yaml`, `auth-scenario.yaml`), Jenkins stub noted. `remote_write` noted as next (stub).

### 3.3 Packaging [DONE]

- **Done:** `compose.yaml` (app + `prometheus` + `grafana`, `HEALTHCHECK`, `/data` volume), `helm/api-benchmark` chart (`Chart.yaml`, `values.yaml`, `templates/deployment.yaml|service.yaml`, `0.0.0.0`, `liveness/readiness` `/readyz`), `Dockerfile` `VOLUME /data` + non-root + `STORE_PATH`, `api-benchmark.service` systemd, `.goreleaser.yml` (cross `linux/darwin/windows` `amd64/arm64`, `bench` binary, `brew` tap).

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
- 2026-09-21: Phase 2.1 shipped (FileStore `data/runs.json`, `GET /api/tests?limit=&offset=` + `report.html` + `DELETE`, History sidebar, store tests).
- 2026-09-21: Phase 2.2 shipped (Assertions `EvaluateAssertions`, JUnit, CLI exit 1, UI SLO panel).
- 2026-09-21: Phase 2.4 shipped (CLI `api-benchmark run` + `cmd/bench`, JSON/YAML, `--json --junit`).
- 2026-09-21: Solidified (memory-store isolation for Windows, downsample fix, RPS override fix, yaml tags, assertions HTML, compose volume fix, go vet/test green).
- 2026-09-21: README rewritten (Setup/Working/First-Use, profiles/history/assertions/CLI docs).
- 2026-09-21: Phase 2.3 shipped (Scenario `Steps` weighted + templating `{{.RandInt}}`/`{{.Prev}}` + extractor, `scenarioWorker`, UI Builder, examples/scenario.yaml).
- 2026-09-21: Phase 3.1/3.2/3.3 shipped (profiles `POST /api/profiles` + share `?config=base64` + curl import + dark mode + Diff overlay, HTML report, `prometheus.yml`+`compose` monitoring, `helm/` chart, `api-benchmark.service`, `.goreleaser.yml`, `.github/workflows/benchmark.yml`).

