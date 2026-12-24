# Roadmap

brench is young. This is the plan, in order. Items move to the README only when
they exist in the code; until then they live here. Dates are targets, not promises.

## Done

- **Sprint 1, honest engine and a truthful repo.** HDR histogram over every
  request, a `constant-rate` executor that measures from the intended send
  time, dropped-iteration counting, warmup excluded, per-second windows,
  httptrace phases, ordered scenarios, a coordinated-omission report; the CLI
  (`run`, `serve`, `version`, `--json`, `--junit`, `--md`, exit codes); the
  web UI built around the honest report.
- **Sprint 2, compare, share and reach.** `brench vs` (interleaved A/B rounds,
  Mann–Whitney U and a bootstrap CI), `brench report` and `--share-dir`
  (HTML report, poster, social card, badge, Markdown), `brench gate` and a
  GitHub Action, `brench llm` (TTFT, inter-token latency, tokens/s),
  `brench mcp` for coding agents, distributed runs with `brench agent` and
  `brench run --agents`, web UI views for comparisons and LLM runs, and a
  static site with docs and a gallery.

- **Sprint 3, hardening and release prep.** `brench doctor`, live terminal
  dashboards, an interleaved `brench gate` (paired rounds, Wilcoxon signed-rank,
  noise guard), honest coordinated-omission wording, a QueryPerformanceCounter
  measurement clock on Windows, version stamping, goreleaser, install scripts,
  CI on three OSes, fuzzing, case studies and an examples cookbook.

## Next

- **First release (v0.2.0)** once the release snapshot, the Homebrew tap and
  Scoop bucket and a run of the workflows on GitHub are checked.
- **PNG export.** Posters and social cards as PNG without an external
  converter, for sites that do not accept SVG previews.
- **TLS for TCP agents**, so `brench agent --listen` is safe off loopback
  without an ssh tunnel.
- **Per-window histograms from agents**, so per-second percentiles of a
  distributed run are exact instead of the worst agent's value.
- **`--share-dir` for distributed runs** (`run`, `vs`, `llm` and `report` have it).

## Later

- **`brench cloud`.** Short-lived spot instances in your own AWS account as
  agents, torn down after the run.
- **Public leaderboard** of reproducible benchmarks, each with its config,
  environment and raw report.

## Not planned

Stealth features, IP rotation, CAPTCHA or WAF bypasses, or anything else meant
for systems you do not own. brench stays a tool for testing your own services.

Ideas and pull requests are welcome; see [AGENTS.md](../AGENTS.md) for how
work is organised.
