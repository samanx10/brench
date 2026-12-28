# MCP and agents

`brench mcp` lets coding agents run benchmarks and read the results through the Model Context Protocol. Agents can also use the CLI directly with JSON output.

## What brench mcp is

`brench mcp` is an MCP server that speaks JSON-RPC 2.0 over stdin and stdout (protocol version 2025-06-18). Your agent's client starts it as a child process; there is no network port. It needs nothing besides the brench binary.

Tools return short, structured JSON: the headline numbers and a path to the full report, not whole histograms, unless the agent asks for them.

To load test **your own** MCP server instead (one that speaks Streamable HTTP), use `brench import mcp https://host/mcp`: it writes a config that opens a session per virtual user and calls the server's tools. See [MCP servers](https://samanx10.github.io/brench/docs/import.md#brench-import-mcp). `brench mcp` is brench's own server; `brench import mcp` measures yours.

## Tools

| Tool | Does |
|---|---|
| `run_benchmark` | Run a benchmark from a config. Returns a summary and the report path. |
| `compare_targets` | Run `brench vs` on two targets. Returns the verdict and per-metric ratios. `untilConfident: true` (with `maxRounds`) stops as soon as p99 is clear, like `brench vs --until-confident`. `rounds` (default 6) must be 3 or more without `untilConfident`, as in `brench vs`; fewer is refused before any load. |
| `find_rate` | Run `brench find`: the highest fixed rate that meets an SLO (`slo` required; `start`, `max`, `stepSeconds`, `warmupSeconds`, `precision`, `maxSteps`, and the request fields of `run_benchmark`). Returns the same JSON as `brench find -o json` and one progress notification per step. |
| `benchmark_llm` | Run `brench llm` against an OpenAI-compatible endpoint. |
| `explain_result` | Read a report JSON and explain it in plain English: the same findings as the terminal, HTML and web reports (`internal/insights`: verdict, trust high/medium/low with why, ranked findings, next steps), the coordinated-omission verdict and the `slo` outcome. |
| `list_runs` | List runs in the history store. |
| `get_run` | Get one run from the store. |
| `check_regression` | The CI gate's check on existing runs: compare a current run with a baseline (history ids or report paths). It does not start new runs. |

One load at a time: `run_benchmark`, `find_rate`, `compare_targets` and `benchmark_llm` share one slot, as runs do in `brench serve`, because two loads on one machine measure each other. A second load tool called while one runs (agents often call tools in parallel) returns a tool error naming the tool that is running; call it again when that one has returned. The other tools never wait.

A call the client cancels (`notifications/cancelled`) stops its load and gets no response, as MCP 2025-06-18 asks of the receiver. What `run_benchmark` measured before the cancel is still saved to history (unless `save` is false, marked cancelled), so `list_runs` and `get_run` show it.

Each tool enforces the same safety limits as the CLI. A private or loopback target needs **both** `brench mcp --allow-private` when the server starts **and** `"allowPrivate": true` in the tool call. Either one alone is refused, so an agent cannot quietly widen what you allowed. `ALLOW_LOOPBACK=true` in the server's environment (this machine only) is a server key too: a loopback target still needs `"allowPrivate": true` in the call, and other private addresses stay refused.

`run_benchmark` also takes the client options brench serve's API takes: `tls` `{insecure, sni, minVersion, caPem}`, `http` `{version: "auto"|"1.1"|"2"}` and `connection` `{resolve, connectTo, connectTimeoutMs, maxConns, disableKeepAlive, proxy}`, with the same meaning as in a [config file](https://samanx10.github.io/brench/docs/config.md#tls-and-connections). `proxy` takes a URL (not `env`); without `allowPrivate` brench resolves each target itself and gives the proxy only checked public IPs, and the proxy must be public. File paths (`caFile`, `certFile`, `keyFile`) are local-only: the call is refused with a message saying so, and a CA goes inline as `caPem` (at most 64 KiB). A `resolve` or `connectTo` entry that points at a private or loopback address needs the same two keys as a private target.

`run_benchmark` judges a run like `brench run --slo` and `--abort-on-fail`: `slo` is the same list (`"p99<200ms,error-rate<1%"`, with `{step=...}` and `{status=...}` filters; see `brench help slo`), the result's `slo` says met or missed with one line per check, and a missed check is listed in the findings. `abortOnFail: true` stops the run as soon as a check has clearly failed, from `abortAfterSeconds` (default 10, 0 judges from the first second, and setting it implies `abortOnFail`) into the measured window; the result's `aborted` says when and why, and its numbers cover the part that ran. `abortOnFail` without `slo` is refused. The tool result is not an error when the SLO is missed: read `slo.pass`.

```json
{"url": "https://staging.example.com/health", "durationSeconds": 30, "requestsPerSecond": 50,
 "tls": {"sni": "staging.example.com", "minVersion": "1.3"}, "http": {"version": "2"},
 "connection": {"connectTimeoutMs": 2000, "maxConns": 32}}
```

To let an agent use a token without seeing it, start the server with `brench mcp --expand-env --env-allow TOKEN --env-hosts api.example.com` and have it send `"headers": {"Authorization": "Bearer ${env:TOKEN}"}` to `run_benchmark` (or `find_rate`). Only the listed variables are filled, and only into calls whose every request goes to a listed host: a call naming another variable, or sending to another host (also through a scenario step, a proxy, `connection.resolve`/`connectTo` or a redirect), is refused without the value being read or sent. Results keep the placeholder. The agent never sees the value, but a listed host does: list only hosts you would give the token to yourself. Without `--expand-env` the text is sent as written. Details: [Import](https://samanx10.github.io/brench/docs/import.md#brench-serve-and-brench-mcp).

## Setup

Make sure `brench` is on your `PATH` (`brench version` works in a new terminal). Then add it to your client.

### Claude Code

```bash
claude mcp add brench -- brench mcp
# allow targets on your own machine:
claude mcp add brench -- brench mcp --allow-private
```

### Claude Desktop

Add an entry to `claude_desktop_config.json` (Settings, Developer, Edit Config) and restart the app:

```json
{
  "mcpServers": {
    "brench": {
      "command": "brench",
      "args": ["mcp"]
    }
  }
}
```

If the app cannot find `brench`, use the full path from `which brench` (macOS, Linux) or `where brench` (Windows) as `command`.

### Cursor

Create `.cursor/mcp.json` in your project (or `~/.cursor/mcp.json` for all projects):

```json
{
  "mcpServers": {
    "brench": {
      "command": "brench",
      "args": ["mcp"]
    }
  }
}
```

### Codex

Add to `~/.codex/config.toml`:

```toml
[mcp_servers.brench]
command = "brench"
args = ["mcp"]
```

## Prompts that work

- "Benchmark http://127.0.0.1:3000/health at 200 requests per second for 20 seconds and explain the result." (needs `--allow-private` and the agent passing `allowPrivate`)
- "Compare the old and new endpoints with brench and tell me if the p99 difference is real."
- "Check whether this branch regressed against the baseline in base.json."

Ask the agent to quote the verdict sentence and the confidence interval, not only the ratio.

## Using the CLI from an agent

Agents without MCP can call the CLI. Use JSON on stdout and read the exit code.

```bash
# Run and keep only the headline numbers. The human report goes to stderr.
brench run "$URL" --rate 200 -d 20s --json - 2>/dev/null \
  | jq '{p50: .latency.p50, p99: .latency.p99, rps: .throughput, success: .successRate, dropped: .metrics.droppedIterations, verdict: .omission.verdict}'

# Did assertions pass? Exit code 1 means an assertion failed.
brench run -f bench.yaml --json result.json -q; echo "exit=$?"
jq '.assertions' result.json

# Compare two targets and read the verdict.
brench vs "$A" "$B" --json - 2>/dev/null | jq '{winner, verdict}'
```

Rules worth giving an agent:

- Exit codes: 0 passed, 1 assertion failed (or regression for `gate`), 2 usage or blocked target, 3 run failed, 130 interrupted.
- `latency` is the number users felt. In a constant-rate run it is measured from the schedule; `serviceTime` is from the actual send.
- Never average percentiles from several reports. Use `brench vs` or `brench gate` to compare.
- A blocked private target is exit code 2 with a message naming `--allow-private`. Ask the user before adding it.

The report fields are documented in [report-schema.md](https://samanx10.github.io/brench/docs/reference/report-schema.md). The repository also has an `llms.txt` describing brench for language models.
