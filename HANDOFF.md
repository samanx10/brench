# Handoff

The fastest way for a new developer or agent session to pick up brench. Read [AGENTS.md](AGENTS.md) first (rules, ownership, checks), then this file, then `.agents/board.md` for the live sprint.

Last updated: 2026-12-22. Repo: `git@github.com:samanx10/brench.git`. Canonical clone: `~/inCoding/nextgen/brench` on the maintainer's Mac.

## 1. What brench is

An honest, shareable HTTP benchmarking tool in one Go binary: a CLI for terminals and CI, a local web UI with live charts, and a JSON report format (schema v2) that agents can read. Audience: working engineers, freshers learning performance, and coding agents.

The bet: most quick load tools hide queueing (coordinated omission), compute percentiles from samples and print cumulative averages. brench measures from the intended send time, records every request in an HDR histogram, shows per-second windows, and explains each number in plain words. Then it makes results easy to share and compare.

## 2. State

| When | What |
|---|---|
| 2026-09/10 | Original `api-benchmark` code: closed-loop engine, UI, history, assertions, YAML scenarios, JUnit. Several README claims never existed (`cmd/bench`, `helm/`, HDR, LICENSE). |
| 2026-12-22 | Review found: under-reported tail latency (closed loop only), biased non-random sampling, 10k-downsampled percentiles, sampled max, cumulative "RPS" series, finished runs marked `cancelled`, weighted-random scenarios (no ordered flows), a global lock per request, broken CI. Generator itself is fast: 141k req/s vs oha 179k on an M-series Mac. |
| 2026-12-22 | `chore/foundation`: module renamed to `github.com/samanx10/brench`, report contract v2 (`internal/models`, `docs/report-schema.md`), report HTML split into `internal/server/report.go`, this agent workspace. |
| Sprint 1 | Three parallel workstreams (engine, cli, ui). See `.agents/board.md` and `.agents/handoff/*.md`. |

## 3. Roadmap

1. **Weeks 1–2 (Sprint 1):** honest engine, truthful repo and CLI, honest report UI.
2. **Weeks 3–4:** `brench vs A B` (interleaved A/B with a one-image comparison poster) and `brench share` (self-contained report, short link, README badge). Launch.
3. Then: PR regression bot (GitHub Action, baseline from main, Mann–Whitney on repeated runs), `brench llm` (TTFT, inter-token latency, tokens/s for OpenAI-compatible endpoints), `--agents` over SSH and `brench cloud` (ephemeral spot instances in the user's own AWS account), MCP server, and a public reproducible leaderboard.

## 4. Run it

```bash
export PATH=/opt/homebrew/bin:$HOME/go/bin:$PATH
go build -o /tmp/brench . && /tmp/brench help
```
Exact commands change during Sprint 1; the README is the source of truth once the `cli` workstream lands.

## 5. Gotchas

- Loopback and LAN targets are blocked unless `--allow-private` / `ALLOW_PRIVATE=true`.
- Do not expose `brench serve` on `0.0.0.0` with private targets allowed: it is then an open load generator for anyone on the network.
- Go is in `/opt/homebrew/bin`, not on the non-interactive SSH PATH.
