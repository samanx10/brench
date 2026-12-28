# brench for coding agents

brench speaks the [Model Context Protocol](https://modelcontextprotocol.io) so an agent (Claude Code, Claude Desktop, Cursor, Codex and others) can run a benchmark, read history and explain a report without screen-scraping a terminal. Agents that prefer plain commands can use the CLI with JSON output instead; both paths are below.

Only benchmark systems you own or are allowed to test. The safety rules that apply to `brench run` apply to every tool call.

## The MCP server

```bash
brench mcp                      # loopback and private targets blocked
brench mcp --allow-private      # allowed, but each call must also say "allowPrivate": true
```

It is a stdio server: JSON-RPC 2.0, one message per line, protocol revision `2025-06-18` (it also accepts `2025-03-26` and `2024-11-05` clients). Stdout carries protocol messages only; logs go to stderr. Stopping the client (closing stdin) stops the server after any running call has replied.

| Flag | Default | What it does |
|---|---|---|
| `--allow-private` | off (env `ALLOW_PRIVATE`) | First of the two keys for `localhost`, `10.x`, `192.168.x`, link-local and other private targets. The second key is `"allowPrivate": true` on the call. Both are needed, so a model cannot reach your internal network unless you started the server that way. |
| `--store-path P` | env `STORE_PATH`, else the run history `brench run` and `brench serve` share (`<user config dir>/brench/runs.json`, or `data/runs.json` when it exists in the current folder) | Run history. `brench serve` shows it by default. |
| `--report-dir D` | `<dir of store>/reports` | Where `run_benchmark` writes the full JSON report. `--report-dir ""` turns it off. |
| `--max-duration N` | 300 | Longest single benchmark (seconds), on top of `MAX_DURATION_SECONDS`. Keeps one tool call from tying a session up for an hour. |
| `--log-level L` | warn | Logs on stderr. |
| `--expand-env` | off | Fill `${env:NAME}` placeholders in `run_benchmark`'s `url`, `headers` and `body`, so an agent can use a token without seeing it. Needs `--env-allow` and `--env-hosts`. |
| `--env-allow LIST` | | The only variables `--expand-env` may read, such as `TOKEN,API_KEY`. A call naming another variable is refused without reading it; results, history and reports keep the placeholders. `compare_targets` refuses placeholders while this is on. |
| `--env-hosts LIST` | | The only hosts a filled-in call may send requests to, such as `api.example.com,*.staging.example.com`. Needed by `--expand-env`. A call with a request to another host (any step, proxy, resolve, redirect) is refused before any variable is read. |

The worker, rate and body limits come from the same environment variables as `brench serve` (`MAX_WORKERS`, `MAX_REQUESTS_PER_SECOND`, ...).

### Claude Code

```bash
claude mcp add brench -- brench mcp
# targets on your own machine (dev servers, docker compose):
claude mcp add brench -- brench mcp --allow-private
# share the history with the web UI:
claude mcp add brench -- brench mcp --store-path ~/.brench/runs.json
```

Use `--scope project` to write it to `.mcp.json` so the whole team gets it. Then ask: *"benchmark http://localhost:3000/api/health at 200 req/s for 30 s and tell me if p99 is under 50 ms"*.

### Claude Desktop

`claude_desktop_config.json` (Settings → Developer → Edit Config):

```json
{
  "mcpServers": {
    "brench": {
      "command": "brench",
      "args": ["mcp", "--allow-private"]
    }
  }
}
```

Use the absolute path to the binary if `brench` is not on the PATH Claude Desktop sees (for example `/opt/homebrew/bin/brench` or `C:\\Users\\you\\go\\bin\\brench.exe`).

### Cursor

`.cursor/mcp.json` in the project, or `~/.cursor/mcp.json` for every project:

```json
{
  "mcpServers": {
    "brench": { "command": "brench", "args": ["mcp", "--allow-private"] }
  }
}
```

### Codex CLI

`~/.codex/config.toml`:

```toml
[mcp_servers.brench]
command = "brench"
args = ["mcp", "--allow-private"]
```

Or `codex mcp add brench -- brench mcp --allow-private`.

### Any other client

Start `brench mcp` as a stdio server. To check it by hand:

```bash
printf '%s\n' \
  '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"sh","version":"0"}}}' \
  '{"jsonrpc":"2.0","method":"notifications/initialized"}' \
  '{"jsonrpc":"2.0","id":2,"method":"tools/list"}' \
  | brench mcp
```

## Tools

| Tool | Blocks for | Returns |
|---|---|---|
| `run_benchmark` | warmup + duration | Summary: requests, failures, success %, throughput, latency p50/p90/p95/p99/p99.9/max in ms, service time (constant-rate), omission verdict, status codes, top errors, assertion results, `slo` (`{spec, pass, checks[]}`, one "ok: ..." or "miss: ..." line per check) and `aborted` when `abortOnFail` stopped it, findings, `reportPath`, `id`. Histogram and per-second intervals only if `includeHistogram` / `includeIntervals`. |
| `explain_result` | instant | Plain-English reading of one report given by `id`, `path` or inline `report`, from `internal/insights` (the same findings the terminal, HTML and web reports show): headline, `verdict`, omission verdict, `trust` (`high`, `medium`, `low`) with `trustWhy`, `findings` as sentences ("critical: ...") and structured `insights` (`id`, `severity`, `title`, `detail`, `next`), suggested next steps, and `slo` when the run had one. Before Sprint 10 `trust` was `good`/`limited`/`poor` and there was a separate `warnings` list. |
| `list_runs` | instant | Newest runs in history, one compact line each; filter with `target`. |
| `get_run` | instant | The summary of one run, or the full report with `full: true`. `id` is the full id or the short one `brench history list` prints. |
| `compare_targets` | 2 × rounds × roundSeconds | `brench vs`: interleaved A/B rounds, per-metric statistics and a verdict such as "B is 2.9x faster at p99 (95% CI 2.7x–3.1x)". |
| `benchmark_llm` | levels × duration | `brench llm`: TTFT, inter-token latency, end-to-end latency and tokens/s per concurrency level for an OpenAI-compatible endpoint. The API key comes from the brench process environment; never put it in a tool call. |
| `find_rate` | (warmup + step) × steps | `brench find`: the highest fixed rate that meets `slo` (required), from `start` (default 50) up to `max`, within `precision`; `stepSeconds`, `warmupSeconds`, `maxSteps`, `maxInFlight` and run_benchmark's request fields (`method`, `headers`, `body`, `scenario`, `check`, `tls`, `http`, `connection`, ...). Returns the same JSON as `brench find -o json` (`status`, `sustainsRps`, `steps[]`, `verdict`, `caveats`, `capacity`), with one progress notification per step. |
| `check_regression` | instant | `brench gate`: compares a current run with a baseline (ids or report paths) and says whether it regressed. |

`compare_targets`, `find_rate`, `benchmark_llm` and `check_regression` are backed by the same code as `brench vs`, `brench find`, `brench llm` and `brench gate`. Comparisons are saved to `compares.json` and LLM runs to `llm-runs.json` next to the run history, where `brench serve` finds them. `check_regression` compares runs that already exist (history ids or report paths); it does not start new runs.

`run_benchmark` takes the same fields as a brench JSON config (`url`, `method`, `headers`, `body`, `durationSeconds`, `warmupSeconds`, `workers`, `requestsPerSecond`, `maxInFlight`, `maxDialsPerSec`, `rampUpSeconds`, `timeoutSeconds`, `executor`, `assertions`, `scenario`, `slo`, `abortOnFail`), plus `abortAfterSeconds`, `allowPrivate`, `includeHistogram`, `includeIntervals` and `save`. Unknown fields are rejected so typos do not silently fall back to defaults. If the client sends a `progressToken`, the server sends `notifications/progress` once a second; `notifications/cancelled` stops the run and returns the numbers for the part that ran.

`run_benchmark`, `find_rate`, `compare_targets` and `benchmark_llm` run one at a time: a load tool called while another runs returns a tool error ("run_benchmark is running: brench runs one load at a time ...") instead of measuring both loads on one machine. Call them one after another.

Headers such as `Authorization` and request bodies are used for the run but never stored, written to the report or returned. Query strings are shown as `?…` in summaries.

## Recipes for agents using the CLI

Every `brench run` can write the full report as JSON. Send it to stdout with `-` (the human report then moves to stderr):

```bash
brench run https://api.example.com/health --rate 100 -d 30s --warmup 5s --json - > report.json
jq '{p99: .latency.p99, ok: .successRate, rps: .throughput, omission: .omission.verdict}' report.json
```

One summary line, good for logs:

```bash
brench https://api.example.com/health -c 20 -d 10s --quiet
```

A gate in CI or a pre-merge check, using the exit code:

```bash
brench run -f examples/constant-rate.yaml --json report.json --md summary.md
case $? in
  0) echo "ok" ;;
  1) echo "assertions failed" ;;   # see .assertions.failures in report.json
  2) echo "bad flags or blocked target" ;;
  3) echo "run failed to start or aborted" ;;
  130) echo "interrupted" ;;
esac
```

The report format (schema v2) is documented in [report-schema.md](https://samanx10.github.io/brench/docs/reference/report-schema.md).

## How to read a report (for agents and the humans they talk to)

Check these in order before quoting a number:

1. **Did it run?** `test.status` should be `completed`. `failed` means no usable numbers; `cancelled` means partial.
2. **Did requests succeed?** `successRate` below 99 means latency mixes fast errors with real responses. Report the errors (`errors`, `statusCodes`) first.
3. **Which load model?** `test.config.executor` (or `omission.executor`):
   - `constant-rate` (a rate was set): `latency` is measured from each request's scheduled send time, so it includes queueing. `serviceTime` is what the server took once a request was sent. `omission.hiddenP99Ms` is the p99 gap between the two: waiting before a request could be sent. It is not "what a closed-loop tool would report": a closed-loop tool sends less while the server is slow, samples the slow stretch less often, and typically reports a lower p99 than both.
   - `closed` (workers only): `latency` is service time only and hides queueing (coordinated omission). Say so, and suggest a rerun with `requestsPerSecond` at about 70% of the measured throughput.
4. **Enough data for the percentile?** p99 needs at least ~100 requests (`latency.count`), p99.9 ~1000. Under 10 s measured (`durationSec`) misses GC pauses and cache expiry.
5. **Did the target keep up?** For constant-rate: `throughput` well below `targetRps`, or `omission.droppedIterations` above 0, means the target (or `maxInFlight`) was the limit. A high `omission.lateStartsPct` with little queueing can mean the load generator machine was saturated.
6. **Then the numbers**: p50 for typical, p99 for tail. p99 ≥ 10× p50 is a long tail (stalls, GC, locks), not general slowness. `phases.connReusePct` low means connection setup dominates.

`explain_result` applies exactly these checks and returns them as sentences, so an agent can repeat them without misquoting.
