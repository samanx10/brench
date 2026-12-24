# Changelog

All notable changes to brench are recorded here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and the project uses
[Semantic Versioning](https://semver.org/). Before 1.0, minor versions may
change flags and the report format; the report carries `schemaVersion` so old
files stay readable.

## [Unreleased]

Nothing has been tagged yet. Everything below is planned to ship as **v0.2.0**,
the first release of brench under this name.

### Added

- **Honest engine.** Every request is recorded in an HDR histogram (p50 to
  p99.9 plus the exact max, no sampling). Two load models, clearly labelled:
  fixed concurrency (closed loop) and fixed rate (`--rate`, open model) that
  measures latency from each request's intended send time, so coordinated
  omission is corrected. Warmup is run and excluded. Dropped requests, per-second
  windows and httptrace phases (DNS, connect, TLS, first byte) are reported.
  Sequence scenarios with extraction between steps.
- **CLI.** `brench run` (and the `brench <URL>` shortcut) with config files
  (YAML/JSON), assertions on p95/p99/p99.9/error rate/throughput, exit codes,
  `--json`, `--junit`, `--md` and a live one-line progress display.
- **Report schema v2**, documented in `docs/report-schema.md`. Schema 1 files
  from the original `api-benchmark` builds are still read.
- **`brench vs A B`.** Interleaved rounds, merged histograms per side,
  Mann–Whitney U test and bootstrap confidence interval, a one-sentence verdict;
  terminal, `--json` and `--md` output; `/api/compare` and `/ws/compare/{id}`.
- **`brench gate`.** Fails CI only on a statistically significant regression
  larger than `--max-regression` (default 10%); baseline files
  (`--save-baseline`); a composite GitHub Action (`action.yml`) with a cached
  baseline and one updated PR comment. Guide in `docs/ci.md`.
- **Interleaved gate.** `brench gate --baseline-target URL [--current-target URL]`
  measures the base and the PR build side by side in paired rounds
  (`--rounds`, default 6) and judges each metric on the per-round ratios with an
  exact Wilcoxon signed-rank test, so machine drift cancels out. A noise guard
  (`--max-noise`, default 20% CV of p50) reports "too noisy to judge" instead of
  passing (`--fail-on-noise` makes that exit 1). Sequential gates now warn about
  drift and default to a 25% threshold (10% interleaved). The GitHub Action
  gains `baseline-target`, `rounds`, `max-noise` and `fail-on-noise` inputs and
  `noisy`/`status` outputs; the example workflow builds and gates base and PR
  side by side. The `--json` report is documented in `docs/report-schema.md`.
- **`brench report` and `--share-dir`.** HTML report, SVG posters, OG cards,
  shields-style badges and Markdown from any saved run, comparison or LLM run;
  the same images from `/api/{tests,compare,llm}/{id}/{poster,og,badge}.svg`.
- **`brench llm`.** Streaming OpenAI-compatible chat completions: TTFT,
  inter-token latency, end-to-end latency and tokens/s over a concurrency sweep,
  knee detection, `/api/llm`. API keys are read from an environment variable and
  never stored or printed. A fake streaming server lives in `scripts/fakellm`.
- **`brench mcp`.** An MCP server over stdio with seven tools (run, compare,
  LLM benchmark, explain, list/get runs, regression check) for coding agents.
  Private targets need both the server flag and a per-call argument. Guide in
  `docs/agents.md`, project summary in `llms.txt`.
- **`brench agent` and `run --agents`.** Load from several machines over SSH
  stdio or TCP with a token, synchronized start with a clock-offset check, exact
  histogram merge, partial results labelled (exit code 3). Guide in
  `docs/distributed.md`.
- **Web UI** (`brench serve`, embedded, no build step): live per-second charts,
  honest final report with a coordinated-omission callout, printable HTML report
  laid out like the web report. Prometheus metrics at `/metrics`.
- **Web app v2.** A Compare view for `brench vs` results (side-by-side
  percentiles, ratio bars with confidence-interval whiskers, per-round dots,
  verdict), an LLM view (TTFT, inter-token latency and tokens/s against
  concurrency), one history for tests, comparisons and LLM runs, a share bar
  (download poster, OG card and badge, copy Markdown), keyboard shortcuts with a
  help dialog (`?`) and a command palette (Ctrl/Cmd+K), first-run hints and a
  collapsible run editor on narrow screens.
- **Live terminal dashboards** for `run`, `vs` and `llm` (`--live`, on by
  default when stdout and stderr are terminals; `--no-live` turns it off;
  monochrome with `NO_COLOR` or `--no-color`). Plain progress lines when the
  output is not a terminal. Not shown for distributed runs (`--agents`).
- **Verdict line** in the terminal report: one sentence on why p99 is what it
  is (queueing, generator lateness, falling behind the schedule, failures).
- **`brench doctor [URL] [--json]`.** Checks the machine before you trust a
  benchmark: build flags and version, CPUs and GOMAXPROCS, open-file limit,
  ephemeral ports, TIME_WAIT sockets, the measurement clock, power plan, and
  whether the target resolves and shares this machine or network. JSON schema `brench.doctor/v1`.
- **Docs for users and reviewers.** An examples cookbook (`examples/README.md`
  with runnable REST, SLO, vs, gate, LLM and MCP recipes), three case studies
  with real runs (`docs/case-studies/`), a first-benchmark tutorial and launch
  notes (`docs/launch/`), `docs/install.md`, `docs/performance.md` (the engine's
  own per-request cost), CONTRIBUTING, SECURITY and a code of conduct.
- **Website** in `site/` (landing page, docs, example gallery) with a GitHub
  Pages workflow.
- **Release tooling.** `brench version` and `/health` report version, commit,
  build date and Go version (stamped by `-ldflags`, with a fallback to the Go
  toolchain's build info for `go install`). goreleaser builds for
  Linux/macOS/Windows on amd64 and arm64 with checksums and SBOMs, a multi-arch
  image at `ghcr.io/samanx10/brench`, and Homebrew/Scoop manifests (published
  once the tap and bucket repositories exist). Install scripts
  `scripts/install.sh` and `scripts/install.ps1` verify the SHA-256 checksum.
  CI tests on Linux, macOS and Windows, runs the race detector, golangci-lint
  and govulncheck.

### Changed

- Renamed from `api-benchmark` to `brench` (module `github.com/samanx10/brench`).
  `/health` reports service `brench`; Prometheus metrics are `brench_*`
  (previously `api_benchmark_*`, update old dashboards). Requests now carry
  `User-Agent: brench/<version>` unless you set one.
- Throughput is reported per second window instead of a cumulative average.
- On Windows, latency, phases, pacing and LLM token timing use a
  `QueryPerformanceCounter` clock (0.1 µs steps) instead of Go's runtime clock,
  which moves in 0.3 to 1 ms steps there and read sub-millisecond latencies as
  0 ms. `BRENCH_CLOCK=runtime|qpc` forces a source; `brench doctor` reports the
  one in use. Explained in `docs/timing.md`.
- Building brench needs Go 1.27.5 or newer (`go.mod`, the Dockerfile and the
  CI floor job). Go 1.27.5 fixes standard-library vulnerabilities in net/http,
  HTTP/2, mime/multipart and encoding/json that govulncheck reported for 1.27.3.
- The container image is now distroless (`static-debian12:nonroot`) and has no
  shell; it no longer declares a Docker `HEALTHCHECK` (probe `GET /readyz`).

- Error messages name the value, the flag, the config field, any server cap
  and the fix. Config file errors give the line, the expected kind of value and
  a "did you mean" for misspelt fields. `brench serve` binds before it prints the
  URL and explains busy, reserved and invalid ports.

### Fixed

- The coordinated-omission section no longer claims what a closed-loop tool
  "would report": service time is labelled "send to response", and a closed-loop
  tool typically reports less than both numbers. "No hidden queueing" now needs
  the two p99s within 10%, no request waiting for a sender, nothing dropped and
  no stall. A stall is blamed on the target only when time to first byte carries
  the tail; otherwise the report says the time went to the load generator
  (connection setup or CPU). Same wording in the terminal, Markdown, HTML and
  web reports and `brench mcp`'s explain tool.
- Tail latency was under-reported at fixed rates (coordinated omission) and
  percentiles were computed from samples; both are fixed by the new engine.
- Config files holding a second JSON object or YAML document are refused
  instead of silently ignoring the rest.
- `--json`, `--junit` and `--md` create missing parent directories.
- `brench llm` and `brench doctor` accept `--no-color` like the other commands.
- `brench gate`: a change of exactly `--max-regression` is no longer counted as
  a regression (floating-point edge), and the same fix applies to `vs`
  `--min-change`.
- `run --agents` refuses a `--max-in-flight` smaller than the number of agents
  (the cap used to be exceeded).
- Histogram decoding rejects bucket-count overflow and min > max (found by
  fuzzing); the MCP server's oversized-line marker can no longer be forged by a
  client.

### Security

- Private, loopback and link-local targets are blocked unless
  `--allow-private` / `ALLOW_PRIVATE=true`. Sensitive headers are stripped from
  stored reports. See [SECURITY.md](SECURITY.md).

### Known limitations

- On Windows, timer wake-ups run about 0.3 to 0.6 ms late, so fixed-rate runs
  show a little more generator lateness than on Linux or macOS. Latency itself
  is timed with `QueryPerformanceCounter` (see `docs/timing.md`).
- Sequential `brench gate` (baseline files measured earlier) is still exposed to
  drift between the two measurements; prefer the interleaved mode in CI.
- With 6 paired rounds each metric reaches significance only when all six
  rounds move the same way, but four metrics are tested without a
  multiple-comparison correction, so on a noisy machine an unchanged build can
  occasionally fail at the 10% threshold on a tail percentile.

[Unreleased]: https://github.com/samanx10/brench/commits/main
