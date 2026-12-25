# brench guides

Markdown versions of the guides on the brench website. `go run ./scripts/sitegen` renders them, with the case studies, the tutorial and the reference docs, into `site/docs/`; edit the Markdown, never the HTML.

| Guide | What it covers |
|---|---|
| [Getting started](getting-started.md) | Install, `brench quickstart`, `brench init`, reading the report, testing on your own machine. |
| [Recipes](recipes.md) | Common tasks as copy-paste commands. |
| [Glossary](glossary.md) | p50, p99, coordinated omission, open and closed load, req/s and throughput, from zero. |
| [Concepts](concepts.md) | Latency and throughput, percentiles, coordinated omission, open and closed load, warmup, statistical comparison. Written for freshers. |
| [Reading results](reading-results.md) | Every report section and finding, the trust level, live hints, the vs "In short" line, CSV columns. |
| [CLI reference](cli.md) | Every command and flag, exit codes, environment variables. |
| [Import](import.md) | `brench curl`, `brench import har` and `brench import openapi`: start from what you already have; `${env:NAME}` secrets. |
| [Config files](config.md) | YAML and JSON configs, assertions, weighted and sequence scenarios, extract, templates. |
| [Web UI and API](web-ui.md) | `brench serve`, what each view shows, the HTTP API and WebSocket, safe binding. |
| [Compare two targets](compare.md) | `brench vs A B`: interleaved rounds, reading the verdict, JSON. |
| [CI](ci.md) | The GitHub Action, automatic job summary, outputs and annotations, `run --baseline` regressions, GitLab and Jenkins (JUnit), `brench gate`. |
| [LLM endpoints](llm.md) | `brench llm`: TTFT, inter-token latency, tokens per second, concurrency sweeps. |
| [WebSocket](websocket.md) | `brench ws`: echo round trips, handshakes per second, subscribe feeds (messages/s and gaps). |
| [gRPC](grpc.md) | `brench grpc`: unary calls by reflection or `--protoset`, errors by status code. |
| [MCP and agents](mcp.md) | `brench mcp` for coding agents, client setup, JSON recipes for the CLI. |
| [Metrics export](metrics.md) | `--prometheus`, `--otlp`, `--influx`: watch runs in Prometheus, Grafana, OpenTelemetry or InfluxDB; the Grafana dashboard; node_exporter textfiles. |
| [Distributed load](distributed.md) | `brench agent` and `--agents`, clock skew, partial results. |
| [Share and badges](share.md) | Posters, social cards, badges, `brench report`, `--share-dir`. |
| [FAQ and troubleshooting](faq.md) | Blocked targets, exit codes, noisy CI, differences from other tools. |

The report format is documented in [report-schema.md](../report-schema.md).
