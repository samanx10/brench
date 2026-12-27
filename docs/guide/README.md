# brench guides

Markdown versions of the guides on the brench website. `go run ./scripts/sitegen` renders them, with the case studies, the tutorial and the reference docs, into `site/docs/`; edit the Markdown, never the HTML.

| Guide | What it covers |
|---|---|
| [Getting started](getting-started.md) | Install, `brench quickstart`, `brench init`, reading the report, testing on your own machine. |
| [Recipes](recipes.md) | Task by task, with real output: a login flow, an API behind auth, the max rate, comparing two branches, test data, CI, sharing, WebSocket, gRPC, LLM TTFT. |
| [brench in your project](in-your-project.md) | Makefile, Taskfile, justfile and npm scripts, a git hook, Docker and docker compose, GitHub Actions, GitLab, CircleCI and Jenkins, a perf budget for pull requests. |
| [Glossary](glossary.md) | p50, p99, coordinated omission, open and closed load, req/s and throughput, from zero. |
| [Concepts](concepts.md) | Latency and throughput, percentiles, coordinated omission, open and closed load, warmup, statistical comparison. Written for freshers. |
| [Reading results](reading-results.md) | Every report section and finding, the trust level, live hints, the vs "In short" line, CSV columns. |
| [CLI reference](cli.md) | Every command and flag, exit codes, environment variables. |
| [Import](import.md) | `brench curl`, `brench import har`, `openapi`, `http` (.http / .rest files), `postman`, `bruno` and `mcp` (load test an MCP server's tools): start from what you already have; `${env:NAME}` secrets. |
| [Config files](config.md) | YAML and JSON configs, assertions, weighted and sequence scenarios, extract, templates. |
| [Web UI and API](web-ui.md) | `brench serve`, what each view shows, the HTTP API and WebSocket, safe binding. |
| [Dev loop](dev-loop.md) | The run history every command shares; `brench last`, `again`, `diff`, `history list/show/rm`; `run --watch`; `--exec` to start your server; named benchmarks (`brench run api`, `brench ls`). || [Find the highest rate](find.md) | `brench find URL --slo ...`: the highest fixed rate the target sustains within an SLO, why the next rate failed, a capacity model. |
| [Trends](trends.md) | `brench history trend` and History > Trends: is a target getting slower? Runs of the same load over time, each step tested, the `trend` finding. |
| [Compare two targets](compare.md) | `brench vs A B`: interleaved rounds, reading the verdict, JSON. |
| [CI](ci.md) | The GitHub Action, automatic job summary, outputs and annotations, `run --baseline` regressions, GitLab and Jenkins (JUnit), `brench gate`. |
| [Go library and go test](go-library.md) | `bench.Run` from Go code, `brenchtest.Run` with `AssertP99Below`, `RequireSLO` and `Compare` inside `go test`; the stability promise. |
| [LLM endpoints](llm.md) | `brench llm`: TTFT, inter-token latency, tokens per second, concurrency sweeps. |
| [WebSocket](websocket.md) | `brench ws`: echo round trips, handshakes per second, subscribe feeds (messages/s and gaps). |
| [gRPC](grpc.md) | `brench grpc`: unary calls by reflection or `--protoset`, errors by status code. |
| [MCP and agents](mcp.md) | `brench mcp` for coding agents, client setup, JSON recipes for the CLI. |
| [Metrics export](metrics.md) | `--prometheus`, `--otlp`, `--influx`: watch runs in Prometheus, Grafana, OpenTelemetry or InfluxDB; the Grafana dashboard; node_exporter textfiles. |
| [Traces, Server-Timing and arrivals](tracing.md) | `--trace` and `--trace-url`: trace ids of the slowest requests as links; the target's `Server-Timing` breakdown; `--arrival poisson` and `burst:N`. |
| [Distributed load](distributed.md) | `brench agent` and `--agents`, clock skew, partial results. |
| [Share and badges](share.md) | Posters, social cards, badges, `brench report`, `--share-dir`. |
| [FAQ](faq.md) | Blocked targets, exit codes, noisy CI, differences from other tools. |
| [Troubleshooting](troubleshooting.md) | Every common error and report finding, what it means and the fix. |
| [Coming from k6](from-k6.md) | k6 options, thresholds, checks and data mapped to brench; what brench does not do. |
| [Coming from vegeta](from-vegeta.md) | `attack`, `report`, `plot` and targets files mapped to brench. |
| [Coming from oha, hey, wrk](from-oha-hey-wrk.md) | Flag-for-flag tables, Lua scripts without Lua, why the latency numbers differ. |
| [Coming from Locust, Artillery](from-locust-artillery.md) | Users and arrivals, tasks, flows, captures, payloads and thresholds as a brench scenario. |

The report format is documented in [report-schema.md](../report-schema.md).
