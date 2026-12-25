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

- **Sprint 4, distributed and quality.** Live dashboard, `--share-dir` and
  pinned TLS for distributed agents, a Holm-corrected gate over chosen
  metrics, connection pacing, "did you mean" for flags, a docs generator for
  the site, a full release snapshot and a terminal test harness.
- **Sprint 5, import and a green CI.** `brench curl`, `brench import har`
  and `brench import openapi` with `${env:NAME}` secrets, exact per-second
  percentiles across agents, pacing on by default only on Windows, CI green
  on Linux, macOS and Windows.

## Next

1. **Release v0.2.0.** Owner steps first (see [maintainers.md](maintainers.md)):
   enable GitHub Pages (source: GitHub Actions), create `samanx10/homebrew-tap`
   and `samanx10/scoop-bucket` with the `HOMEBREW_TAP_GITHUB_TOKEN` and
   `SCOOP_BUCKET_GITHUB_TOKEN` secrets, optionally a ruleset on `main`. Then:
   check the live dashboards in a macOS terminal, measure pacing on macOS,
   `brew install` from the generated cask, rename the CHANGELOG section, tag
   `v0.2.0`, watch the release workflow and review the draft release.
2. **Launch.** Drafts are in [launch/](launch/): Show HN post, the
   coordinated-omission article, a short thread, a reviewer brief and a
   beginner tutorial; optionally a short launch film. Benchmarks for the
   launch posts rerun on a quiet Linux machine first.
3. **Sprint 6** (integrated on branch `sprint6`, not yet released), ranked by reach:
   - [x] **Share links.** `brench share` publishes a report and returns a URL
     whose preview is the social card; a self-hostable `brench share-server`,
     plus a static export for any host (`brench report --site`).
   - [x] **HAR replay that just works.** Tokens, ids and cookies from one
     response flow into later requests automatically (`extract` from
     headers, cookies and regexes; a cookie jar per virtual user).
   - [x] **WebSocket and gRPC load**, with the same honest latency model
     (`brench ws`, `brench grpc`; unary only, reflection or `--protoset`).
     Not yet: streaming RPCs, `.proto` parsing, web UI fields, distributed
     runs.
   - [x] **Import gaps.** OpenAPI external `$ref`s and Swagger 2.0, curl `-F`
     multipart, URL globbing, `--variable` and `-K`, opt-in `${env:}` in
     `serve` and `mcp` (`--expand-env --env-allow`).
   - [x] **PNG export** of posters and social cards, in pure Go
     (`--png`, `--og-png`, `--share-dir`, share server).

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
