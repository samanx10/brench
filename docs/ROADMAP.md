# Roadmap

brench is young. This is the plan, in order. Items move to the README only when
they exist in the code; until then they live here. Dates are targets, not promises.

## Now: Sprint 1 (weeks 1–2), honest engine and a truthful repo

- **Engine.** HDR histogram over every request (p50 to p99.9, exact max),
  a `constant-rate` executor that measures latency from each request's
  intended send time, dropped-iteration counting, warmup excluded from all
  numbers, per-second windows instead of cumulative averages, httptrace phase
  timings (DNS, connect, TLS, time to first byte, transfer), ordered
  `sequence` scenarios with `extract` and think time, per-step stats, and a
  coordinated-omission report. Recording without a global lock.
- **CLI.** `brench <URL>`, `brench run`, `brench serve`, `brench version`;
  a terminal report built from report schema v2; `--json`, `--junit`, `--md`;
  exit codes for CI; graceful Ctrl-C.
- **UI.** The web UI redesigned around the honest report: live per-second
  charts, percentiles up to p99.9, histogram, request scatter, phase
  breakdown, and the coordinated-omission callout, with a plain-English hint
  next to every number.
- **Repo truth.** README rewritten from what the code does, MIT license,
  working CI, release builds.

## Next: weeks 3–4, compare and share

- **`brench vs A B`.** Benchmark two targets (or two builds) interleaved, so
  drift on the machine hits both equally, and print the difference with the
  raw numbers next to every ratio. Exports one image that compares them.
- **`brench share`.** A self-contained report (one HTML file, no external
  requests), an optional short link, and a README badge.
- Public launch.

## Later

- **PR regression bot.** A GitHub Action that benchmarks a pull request
  against `main`, repeats runs, and decides with a statistical test
  (Mann–Whitney U on per-run p99) instead of one run against one threshold.
- **`brench llm`.** Benchmarks for OpenAI-compatible endpoints: time to first
  token, inter-token latency, tokens per second.
- **More load.** `--agents` to drive several machines over SSH and merge their
  histograms, and `brench cloud` for short-lived spot instances in your own
  AWS account.
- **MCP server** so coding agents can run and read benchmarks directly.
- **Public leaderboard** of reproducible benchmarks, each with its config,
  environment and raw report.

## Not planned

Stealth features, IP rotation, CAPTCHA or WAF bypasses, or anything else meant
for systems you do not own. brench stays a tool for testing your own services.

Ideas and pull requests are welcome; see [AGENTS.md](../AGENTS.md) for how
work is organised.
