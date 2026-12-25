# Handoff

The fastest way for a new developer or agent session to pick up brench. Read [AGENTS.md](AGENTS.md) first (rules, ownership, checks), then this file, then `.agents/board.md` for the live sprint.

Last updated: 2026-12-25. Repo: `git@github.com:samanx10/brench.git`. Canonical clone: `~/inCoding/nextgen/brench` on the maintainer's Mac.

## 1. What brench is

An honest, shareable HTTP benchmarking tool in one Go binary: a CLI for terminals and CI, a local web UI with live charts, and a JSON report format (schema v2) that agents can read. Audience: working engineers, freshers learning performance, and coding agents.

The bet: most quick load tools hide queueing (coordinated omission), compute percentiles from samples and print cumulative averages. brench measures from the intended send time, records every request in an HDR histogram, shows per-second windows, and explains each number in plain words. Then it makes results easy to share and compare.

## 2. State

| When | What |
|---|---|
| 2026-09/10 | Original `api-benchmark` code: closed-loop engine, UI, history, assertions, YAML scenarios, JUnit. |
| 2026-12-22 | Review found under-reported tail latency, sampled percentiles, cumulative "RPS", broken CI. `chore/foundation`: module `github.com/samanx10/brench`, report schema v2, this agent workspace. |
| Sprint 1 | Honest engine (HDR, constant-rate, dropped, warmup, per-second windows, phases, sequence scenarios), CLI (`run`, `serve`, `version`, JSON/JUnit/Markdown, exit codes), honest report UI. |
| Sprint 2: vs | `brench vs URL_A URL_B`: interleaved rounds, Mann–Whitney U + bootstrap CI, `/api/compare` + `/ws/compare/{id}`, `compares.json`. |
| Sprint 2: share | `brench report` (HTML, poster, OG card, badge, Markdown, `--share-dir`), `run --share-dir`, `/api/{tests,compare,llm}/{id}/{poster,og,badge}.svg`. |
| Sprint 2: gate | `brench gate` (baseline files, `--runs`, `--max-regression`), composite GitHub Action in `action.yml`, docs/ci.md. |
| Sprint 2: llm | `brench llm --base-url URL --model NAME`: TTFT, ITL, E2E, tokens/s over a concurrency sweep, `/api/llm`, `llm-runs.json`. |
| Sprint 2: mcp | `brench mcp`: 7 tools over stdio, two-key private targets, docs/agents.md. |
| Sprint 2: dist | `brench agent --stdio/--listen`, `run --agents`, clock-offset start, exact histogram merge, partial = exit 3. |
| Sprint 2: site | `site/`: landing, 12 docs pages (generated from `docs/guide/*.md`), gallery, Pages workflow with link check. |
| Sprint 2: web app v2 | Compare view, LLM view, unified history (tests, comparisons, LLM runs), share bar, keyboard shortcuts and command palette, collapsible edit panel, HTML report matching the web report. Merged 2026-12-24; Sprint 2 is done. |
| Sprint 3 (branch `sprint3`, local) | `brench doctor`; live terminal dashboards (`--live`); interleaved `brench gate` (paired rounds, Wilcoxon, noise guard); honest coordinated-omission wording; QueryPerformanceCounter measurement clock on Windows (`docs/timing.md`); version stamping, goreleaser, install scripts, distroless image, CI on three OSes; fuzzing and error-message work; examples cookbook, case studies, launch drafts. Go 1.27.5 minimum. Not pushed or tagged. Status and remaining work: `.agents/board.md`. |
| Sprint 4 (branch `sprint4`, local) | Holm-corrected gate with gated metrics (`--metrics`, default p50/throughput/errorRate; 8 interleaved rounds); connection pacing (`--max-dials-per-sec`, `TestConfig.maxDialsPerSec` through serve, vs, gate, mcp and agents); "did you mean" for flags and commands; drain cut-off counted (`cut off at end of run`); distributed live dashboard, `--share-dir` and TLS-pinned TCP agents (protocol v2); `scripts/sitegen` (site generated from `docs/`, checked in CI); `-race` in a Linux container (one race fixed), goreleaser snapshot, ConPTY tty harness (`scripts/ttycheck`), benchmark reruns; load-proof tests. Merged to `main` (d2457da) and pushed; the first CI run failed (lint, two load tests, Pages off). |
| Sprint 5 (branch `sprint5`, local) | CI fixed after that run (lint, `-short` blocking matrix + non-blocking `timing` job, Node 24 actions, Pages skip, `docs/maintainers.md`); exact per-second percentiles for distributed runs; default dial pacing Windows-only; web UI `maxDialsPerSec`; ttycheck vs/llm markers and 40-column fixes; `brench curl`, `brench import har|openapi`, `${env:NAME}` in config files; partial-round/n/a honesty for interrupted `vs`; engine live-reader race fixed. Not pushed or tagged. |

| Sprint 6 (branch `sprint6`, local) | `brench share` + self-hosted `brench share-server`, `report --site/--png/--og-png` (pure-Go PNG); HAR correlation (`extract` from headers/cookies/regex, per-user cookie jar, `--no-correlate`); `brench ws` and `brench grpc` on the same honest executors; OpenAPI external `$ref`s + Swagger 2.0 + generated examples, curl `-F`/globbing/`--variable`/`-K`, opt-in `${env:}` for serve/mcp. API/MCP/agents refuse `grpc.protoset` paths; ws messages and grpc data redacted like bodies. Not pushed or tagged. Status and remaining work: `.agents/board.md`. |

Known gaps at this commit: `-race` runs only in a Linux container on Windows (no gcc): `go test -short -race ./...` is clean on the final `sprint5` tree. The sprint5 CI changes have not run on GitHub yet (not pushed); owner setup (Pages, tap/bucket tokens, GHCR visibility, ruleset) is in `docs/maintainers.md`. Connection pacing is on by default only on Windows; macOS is unmeasured. `${env:NAME}` placeholders are filled by the CLI, and by `serve`/`mcp` only with `--expand-env --env-allow NAMES`. WebSocket/gRPC runs have no web UI fields (the API takes them with inline data; `grpc.protoset` is refused there) and are refused for `--agents`. `site/docs/` is generated: edit `docs/` and run `go run ./scripts/sitegen` (`TestSiteUpToDate` fails otherwise). `/health` reports service `brench` and Prometheus metrics are `brench_*` (renamed from `api_benchmark_*`; update old dashboards).

## 3. Roadmap

1. First release v0.2.0: owner setup from `docs/maintainers.md`, push sprint5, confirm ci.yml/pages.yml green, tag, then `brew install`/`scoop install` from the published cask and manifest.
2. (Done in Sprint 6: PNG export, share links, HAR correlation, WebSocket/gRPC, import gaps.) Next: web UI fields for WebSocket/gRPC, streaming gRPC, the Sprint 6 remaining list in `.agents/board.md`.
3. (Done in Sprint 5: per-window histograms from agents, exact per-second percentiles.) (TLS for TCP agents, the distributed live dashboard and `--share-dir` landed in Sprint 4 `s4/dist`.)
4. `brench cloud` (ephemeral spot agents in the user's own AWS account) and a public reproducible leaderboard.

Details: [docs/ROADMAP.md](docs/ROADMAP.md).

## 4. Run it

Same commands on Windows (Git Bash or PowerShell, add `.exe`) and macOS (`export PATH=/opt/homebrew/bin:$HOME/go/bin:$PATH` over SSH):

```bash
go build -o brench . && ./brench help
go run ./scripts/target &                                  # test target on 127.0.0.1:18090
./brench http://127.0.0.1:18090/ --allow-private -c 20 -d 5s
./brench "http://127.0.0.1:18090/stall?every=2&for=500" --allow-private --rate 1000 -d 10s --json run.json
./brench report run.json --share-dir share/
./brench vs http://127.0.0.1:18090/ "http://127.0.0.1:18090/sleep?ms=2" --allow-private --rate 200 --round 5s --rounds 4
./brench gate --baseline-target http://127.0.0.1:18090/ "http://127.0.0.1:18090/sleep?ms=2" --allow-private -c 4 -d 2s
./brench doctor http://127.0.0.1:18090/
./brench curl -c 10 -d 5s --allow-private -- "curl 'http://127.0.0.1:18090/json' -H 'accept: application/json'"
./brench import har recording.har -o rec.yaml && TOKEN=... ./brench run -f rec.yaml   # secrets become ${env:NAME}
./brench ws "ws://127.0.0.1:18090/ws/echo?delay_ms=10" --message ping --rate 200 --allow-private
go run ./scripts/grpctarget &                              # gRPC target on 127.0.0.1:18550 (plaintext, reflection)
./brench grpc 127.0.0.1:18550 --method brench.target.Target/Echo --data '{"message":"hi"}' --plaintext --rate 300 --allow-private
./brench share-server --data shares/ &                     # then: ./brench share run.json --server http://127.0.0.1:8090
./brench serve --allow-private                             # http://127.0.0.1:8080
go test ./... -count=1
```

Stop the target afterwards (`kill %1`, or `Stop-Process` by PID on Windows). User docs: [docs/guide/](docs/guide/README.md); site pages in `site/docs/` mirror them.

## 5. Gotchas

- Loopback and LAN targets are blocked unless `--allow-private` / `ALLOW_PRIVATE=true`.
- Do not expose `brench serve` on `0.0.0.0` with private targets allowed: it is then an open load generator for anyone on the network.
- Go is in `/opt/homebrew/bin`, not on the non-interactive SSH PATH.
- Controller and agents must run the same brench version (agent protocol v2). TCP agents are TLS by default: pin the fingerprint the agent prints (`host:port#sha256:...`).
- Timing tests are written to hold on a starved machine (they assert sent + dropped = scheduled, brackets, and skip verdict checks when rounds were starved). Keep new tests that way: `go test ./... -count=3` with a CPU burner running is the bar.
