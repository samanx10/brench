# brench cookbook

Ready-to-run configs and scripts. Each one targets the test servers in this repository, so you can run it before pointing it at your own service. Every config and script here was run against `scripts/target` or `scripts/fakellm` before it was committed, and `go test ./internal/cli` parses and validates every top-level config.

Run everything from the repository root. The configs expect the test server on its default port:

```bash
go run ./scripts/target &      # http://127.0.0.1:18090, loopback only
go build -o brench .           # or: go install github.com/samanx10/brench@latest
```

New to brench? `brench quickstart` needs no server at all (it starts one inside brench), and `brench init` writes a commented config like these for your own service.

Loopback is blocked by default, so local runs need `--allow-private`. The scripts build their own copies of `brench`, `target` and `fakellm` into a temp directory and stop them on exit; set `BRENCH=/path/to/brench` to use one you already have. They need bash (Git Bash works on Windows) and curl.

| Recipe | Files | Time |
|---|---|---|
| [REST API smoke test](#rest-api-smoke-test) | `rest-smoke.yaml` | 5 s |
| [Login, extract a token, use it](#login-extract-a-token-use-it) | `sequence-scenario.yaml` | 20 s |
| [SLO check at a fixed rate](#slo-check-at-a-fixed-rate) | `slo-check.yaml`, `constant-rate.yaml` | 25 s |
| [Traffic mix](#traffic-mix) | `scenario.yaml` | 30 s |
| [Authenticated POST](#authenticated-post) | `auth.yaml` | 15 s |
| [Ramp up the rate](#ramp-up-the-rate) | `ramp-up.yaml` | 20 s |
| [Replay a browser recording (HAR)](#replay-a-browser-recording-har) | `har/local-session.har` | 30 s |
| [Log in as CSV users, with checks](#log-in-as-csv-users-with-checks) | `data-login.yaml`, `data/users.csv` | 10 s |
| [gRPC unary and streaming](#grpc-unary-and-streaming) | `grpc-unary.yaml`, `grpc-stream.yaml` | 10 s each |
| [WebSocket echo](#websocket-echo) | `websocket-echo.yaml` | 10 s |
| [HTTPS with a private CA](#https-with-a-private-ca) | `tls-connection.yaml` | 10 s |
| [CI thresholds](#ci-thresholds) | `ci-thresholds.yaml` | 18 s |
| [Is v2 slower than v1?](#is-v2-slower-than-v1) | `vs/two-versions.sh`, `compare.yaml` | about 1 min |
| [CI regression gate](#ci-regression-gate) | `ci/gate-local.sh`, `ci/perf.yml` | about 1.5 min |
| [LLM sweep (fakellm or Ollama)](#llm-sweep-fakellm-or-ollama) | `llm/sweep.sh` | about 1 min |
| [Load from several machines over ssh](#load-from-several-machines-over-ssh) | (commands below) | |
| [brench in Claude Code (MCP)](#brench-in-claude-code-mcp) | `mcp/mcp.json`, `mcp/smoke.sh` | 10 s |
| [Load test an MCP server](#load-test-an-mcp-server) | `mcp-load.yaml`, `mcp-load/args.yaml` | 10 s |
| [Watch a run in Grafana](#watch-a-run-in-grafana) | `grafana/compose.yaml`, `grafana/brench-dashboard.json` | 1 min |
| [Load tests in go test](#load-tests-in-go-test) | `go-test/items.go`, `go-test/items_test.go` | 3 s |

The simplest configs, `simple.yaml` and `simple.json`, are the same 20-connection closed-loop run in two formats.

## REST API smoke test

A few endpoints, five connections, five seconds. Run it after a deploy to catch a route that is up but slow, or returning errors. Each iteration picks one step by weight; the report has a per-step table.

```bash
brench run -f examples/rest-smoke.yaml --allow-private
```

Passes when p99 is under 100 ms, no request fails and every response is 200 (`requireStatus`). On the dev laptop used to check it: 13,499 requests, p99 14.2 ms, all three steps listed separately, exit 0.

## Login, extract a token, use it

`mode: sequence` runs every step in order per iteration, like one user. `extract` pulls `id` and `token` out of the first JSON response; the next step uses them as `{{.Vars.id}}` and `{{.Vars.token}}`. `thinkTimeMs` pauses like a person would.

```bash
brench run -f examples/sequence-scenario.yaml --allow-private
```

Checked: 3,254 requests (1,627 per step), 0 failures, assertions passed.

## SLO check at a fixed rate

The question for an SLO is not "how fast can it go?" but "at the traffic we expect, is p99 under the limit?". `slo-check.yaml` sends 200 req/s on a fixed schedule (open model), so latency is measured from when each request was due and queueing counts. Warmup is run first and left out.

```bash
brench run -f examples/slo-check.yaml --allow-private --junit slo.xml
echo $?    # 0 = SLO met, 1 = an assertion failed
```

Checked twice on a busy Windows laptop: once p99 77.7 ms (exit 1 against an earlier 50 ms limit), once p99 67.5 ms (exit 0 against the 100 ms limit it has now). The limits are loose on purpose so the example passes on a laptop; set yours from your real SLO.

`constant-rate.yaml` is the opposite: 1,000 req/s against a route that stalls 500 ms every 2 s, with a p99 limit it is **expected to fail** (measured p99 523 ms). Run it next to a closed-loop run of the same URL to see coordinated omission for yourself; the [case study](../docs/case-studies/p99-your-load-tester-is-hiding.md) explains the numbers.

## Traffic mix

`scenario.yaml` is a weighted mix: 3 reads, 1 slow read, 1 write per 5 iterations, at 200 req/s.

```bash
brench run -f examples/scenario.yaml --allow-private
```

## Authenticated POST

`auth.yaml` sends a JSON POST with an `Authorization` header and ramps up over 5 s. Pass the real secret on the command line rather than in the file. Written reports replace it with `[redacted]` (checked in the JSON output).

```bash
brench run -f examples/auth.yaml -H "Authorization: Bearer $TOKEN" --allow-private
```

Overriding `-d` below its `rampUpSeconds` (5) is rejected with "rampUpSeconds must be between 0 and duration"; add `--ramp 0` if you shorten it.

## Ramp up the rate

`ramp-up.yaml` climbs from 0 to 500 req/s over 10 s, then holds. The per-second rows of the report show where latency starts to rise as the load grows. brench has one ramp per run (`rampUpSeconds`), not multi-stage profiles; for steps, run the file once per rate (the loop is in the file's comments).

```bash
brench run -f examples/ramp-up.yaml --allow-private
```

Checked with `-d 12`: 3,500 requests (10 s of ramp, 2 s at 500 req/s), p99 4.67 ms, exit 0.

## Log in as CSV users, with checks

Each iteration takes the next user of `data/users.csv` (`{{.Data.username}}`, `{{.Data.password}}`), signs in through a CSRF-protected form, creates an item, lists the user's items and opens a random one (`extract: ids: items[*].id`, then `{{randItem .Vars.ids}}`). Checks on every step are counted in the report; `--slo 'checks>99%'` fails the run on them. It runs against `scripts/sessionapp`, and `go test ./scripts/sessionapp` runs it with `--data-mode unique` and proves every user signed in exactly once.

```bash
go run ./scripts/sessionapp &      # http://127.0.0.1:18520
brench run -f examples/data-login.yaml --allow-private --slo 'checks>99%'
brench run -f examples/data-login.yaml --allow-private --data-mode unique   # each user once, then stop
```

User names and passwords never appear in the report: it keeps `users.csv`, 8 rows and the column names.

## Replay a browser recording (HAR)

`har/local-session.har` is a hand-written recording of three requests to the test server: a page, a JSON call and a POST. Record your own in the browser (DevTools > Network > right-click > "Save all as HAR with content"), then turn it into a config:

```bash
brench init examples/har/local-session.har -o session.yaml -y     # same as: brench import har ... -o session.yaml
brench run -f session.yaml --allow-private -d 10s
```

Each request becomes a step, run in order per virtual user, with the browser's pause as `thinkTimeMs`. Secrets become `${env:NAME}` placeholders. `go test ./internal/cli` imports this file and validates the result. More options: [import guide](../docs/guide/import.md).

## gRPC unary and streaming

`grpc-unary.yaml` calls `Echo` at 300 calls/s; `grpc-stream.yaml` opens 20 server streams per second of 20 messages each. Both use server reflection on `scripts/grpctarget`.

```bash
go run ./scripts/grpctarget &      # 127.0.0.1:18550
brench run -f examples/grpc-unary.yaml --allow-private
brench run -f examples/grpc-stream.yaml --allow-private
```

Checked with `-d 4`: unary 1,200 calls, p99 34.3 ms on a busy laptop; streaming 80 calls, p50 105 ms (20 messages 5 ms apart), both exit 0.

## WebSocket echo

`websocket-echo.yaml` keeps 20 sockets open and sends 200 round trips per second on a schedule, each timed from when it was due.

```bash
brench run -f examples/websocket-echo.yaml --allow-private
```

Checked with `-d 4`: 800 messages, p99 7.04 ms, exit 0.

## HTTPS with a private CA

`tls-connection.yaml` sets the `tls`, `http` and `connection` sections: TLS 1.3 at least, HTTP/1.1 only, a 2 s connect timeout and 20 connections per host. The local target writes its self-signed CA to a file, which `--cacert` trusts (in the file it is `tls.caFile`; through the API, MCP and agents it is inline `tls.caPem`):

```bash
go run ./scripts/target -tls-addr 127.0.0.1:18443 -tls-cert ca.pem &
brench run -f examples/tls-connection.yaml --cacert ca.pem --allow-private
```

Without `--cacert` every request fails with a TLS error and the report says how to trust the server. `-k` works too, but the report then notes that certificate checks were off.

## CI thresholds

`ci-thresholds.yaml` is the job to run after a deploy to staging: 100 req/s with a warmup, and limits on p95, p99, errors, throughput and status codes. Exit code 1 fails the job.

```bash
brench run -f examples/ci-thresholds.yaml --allow-private --junit brench.xml --md summary.md
```

Checked with `-d 4`: 400 requests, p99 6.96 ms, assertions passed. Thresholds catch a slow service; for "did this pull request make it slower?" use the gate below.

## Is v2 slower than v1?

Two copies of the test server stand in for two builds: v1 answers in 10 ms, v2 in 11 ms. `brench vs` runs them in interleaved rounds and says whether the difference is real.

```bash
bash examples/vs/two-versions.sh             # 6 rounds of 5 s per side
ROUNDS=12 bash examples/vs/two-versions.sh   # more rounds, tighter verdict
```

It writes `vs-out/vs.json` and a poster, card, badge and Markdown summary in `vs-out/share/`. On a busy laptop, 6 rounds sometimes detect the 10% change at p50 and sometimes do not; 12 rounds did. The [case study](../docs/case-studies/is-it-actually-faster.md) has the numbers. For your own service, start both versions and run only the `brench vs` line with your URLs. `compare.yaml` holds the shared load (a fixed 200 req/s) so the command stays short: `brench vs URL_A URL_B -f examples/compare.yaml`.

## CI regression gate

`ci/gate-local.sh` is the gate on your laptop: it saves a baseline from 5 runs of the "main" build, then gates a pull request that changed nothing (expect exit 0) and one that made the route 4x slower (expect exit 1). PR comments land in `gate-out/pr1.md` and `gate-out/pr2.md`.

```bash
bash examples/ci/gate-local.sh
```

Checked: no-change PR passed (p50 1.13x, p = 0.690), slower PR failed (p50 2.01x, CI 1.29x–9.51x, p = 0.008). The baseline and current runs are measured one after the other, not interleaved, so a machine that gets busier halfway through can fail a no-change PR; an earlier version of this script did exactly that ([details](../docs/case-studies/is-it-actually-faster.md#why-interleaving-matters-two-gate-runs)). Use a quiet or dedicated runner for real gates.

`ci/perf.yml` is a GitHub Actions workflow to copy into `.github/workflows/` of your repository. It uses the composite action at the root of this repository: pushes to the default branch save a baseline in the Actions cache, pull requests are gated against it and get one PR comment that is kept up to date. Change the "Start the app" step and the `command`. All inputs: [docs/ci.md](../docs/ci.md). It was not run from this directory; the same workflow, pointed at `scripts/target`, is `.github/workflows/brench-gate-example.yml`.

## LLM sweep (fakellm or Ollama)

Finds the concurrency where an LLM server stops scaling. By default it starts `scripts/fakellm` with 4 generation slots, so brench should report that throughput stops scaling after concurrency 4.

```bash
bash examples/llm/sweep.sh                          # fakellm, levels 1,2,4,8,16
LEVELS=1,4,8 bash examples/llm/sweep.sh             # fewer levels
OLLAMA_MODEL=llama3.2 bash examples/llm/sweep.sh    # your local Ollama instead
```

Checked against fakellm: "Throughput stops scaling after concurrency 4 (173 tok/s; 175 tok/s at 8) while TTFT p50 goes to 1667ms". The Ollama branch runs `brench llm --base-url http://127.0.0.1:11434/v1 --model $OLLAMA_MODEL --allow-private -c $LEVELS -n 20 --max-tokens 128`; it was not run here (no Ollama on the test machine). Hosted APIs take `--api-key-env NAME`, the name of an environment variable; the key is never stored or printed. Full walkthrough: [docs/case-studies/llm-streaming-knee.md](../docs/case-studies/llm-streaming-knee.md).

## Load from several machines over ssh

When one machine runs out of CPU or sockets, split the load across machines you can ssh into. Each needs `brench` on its PATH (or pass `--agent-cmd "/path/to/brench agent --stdio"`). The controller starts `brench agent --stdio` over ssh, so no ports are opened and no token is needed.

```bash
brench run https://staging.example.com/api/health --rate 6000 -d 60s --warmup 5s \
  --agents ssh://ubuntu@load1,ssh://ubuntu@load2,ssh://ubuntu@load3 \
  --json dist.json --share-dir dist-share/
```

The rate (or `-c`) is split evenly, the agents start at one clock-corrected time, and their exact HDR histograms are merged. If an agent fails, the report is labelled partial and the exit code is 3. Each agent applies its own safety limits; to load private addresses the agent itself must run with `--allow-private` (`--agent-cmd "brench agent --stdio --allow-private"`).

This recipe is documented, not run in CI here. To rehearse the protocol on one machine, use TCP agents on loopback:

```bash
brench agent --listen 127.0.0.1:7070 --token demo --allow-private &   # prints fingerprint sha256:AAA...
brench agent --listen 127.0.0.1:7071 --token demo --allow-private &   # prints fingerprint sha256:BBB...
brench run "http://127.0.0.1:18090/sleep?ms=5" --rate 200 -d 5s --allow-private \
  --agents "127.0.0.1:7070#sha256:AAA...,127.0.0.1:7071#sha256:BBB..." --agent-token demo
```

Paste the fingerprints each agent printed. A run of this shape (two TLS agents on loopback, `--rate 1000 -d 5s`, other ports) completed 2,500 requests per agent. TCP agents use TLS with pinned certificates; ssh is still simpler between machines. Details: [docs/distributed.md](../docs/distributed.md).

## brench in Claude Code (MCP)

`brench mcp` is a Model Context Protocol server over stdio. Add it to Claude Code:

```bash
claude mcp add brench -- brench mcp --allow-private                   # just you
claude mcp add --scope project brench -- brench mcp --allow-private   # whole team, writes .mcp.json
```

`mcp/mcp.json` shows the project file; copy it to your repository root as `.mcp.json` if you prefer to write it by hand. Private targets need both the server flag `--allow-private` and `"allowPrivate": true` on each tool call, so an agent cannot reach your network unless you started the server that way. Drop `--allow-private` if you only test public hosts.

To check the server by hand, the way a client talks to it:

```bash
bash examples/mcp/smoke.sh
```

It sends `initialize`, `tools/list` and one `run_benchmark` call (100 req/s for 5 s against the test server) over stdin, with a throwaway history file. Checked: it lists the eight tools (`run_benchmark`, `explain_result`, `compare_targets`, `find_rate`, `benchmark_llm`, `check_regression`, `list_runs`, `get_run`) and returns a summary with p50/p99, the omission verdict and assertion results. Then ask your agent something like *"benchmark http://localhost:3000/health at 200 req/s for 30 s and tell me if p99 is under 50 ms"*. Setup for Claude Desktop, Cursor and Codex: [docs/agents.md](../docs/agents.md).

## Load test an MCP server

`brench import mcp` connects to an MCP server on the Streamable HTTP transport, lists its tools and writes a scenario: each virtual user opens its own session (`initialize` and `notifications/initialized` as once steps), then calls the tools by weight. `mcp-load.yaml` was imported from the fake server in this repository with the arguments in `mcp-load/args.yaml`:

```bash
go run ./scripts/fakemcp &          # http://127.0.0.1:20475/mcp, loopback only
brench import mcp http://127.0.0.1:20475/mcp --allow-private --args examples/mcp-load/args.yaml --weight echo=3 -o mcp.yaml
brench run -f examples/mcp-load.yaml --allow-private
```

The report has one row per tool plus `initialize` (5 requests: one per virtual user). The fake's `fail` tool reports `isError: true` on every call, so its `no isError: true` check fails while its requests succeed; `delete_all` is marked destructive and was left out at import. Guide: [docs/guide/import.md](../docs/guide/import.md#brench-import-mcp).

## Watch a run in Grafana

`grafana/` holds Prometheus and Grafana in one compose file, a scrape config and a ready dashboard. Docker is not needed by brench; this is only for watching.

```bash
docker compose -f examples/grafana/compose.yaml up -d
go run ./scripts/target &
brench http://127.0.0.1:18090/ --allow-private --rate 300 -d 1m --name demo \
  --prometheus 0.0.0.0:9464 --prometheus-public --metrics-linger 30s
# http://127.0.0.1:3000 (admin / admin), dashboard "brench run"
```

The containers reach brench on the host through `host.docker.internal`, hence `0.0.0.0` and `--prometheus-public`; keep the port firewalled. Without Docker, `--prometheus 127.0.0.1:9464` and `curl -s http://127.0.0.1:9464/metrics` show the same numbers. Every metric and the OTLP and InfluxDB pushes: [docs/guide/metrics.md](../docs/guide/metrics.md).

## Load tests in go test

`go-test/` is a small in-memory items service with two load tests written with `brenchtest`: an open-loop GET at 200 req/s with a deliberately generous p99 bound (1 s: it runs inside `go test ./...` on shared CI runners) and response checks, and a closed-loop POST of 500 requests gated with `RequireSLO`. No server to start and no `--allow-private`: each test serves the handler on an `httptest` server.

```bash
go test ./examples/go-test -v          # about 3 s
go test ./examples/go-test -short -v   # each run cut to 1 s
```

The library, every option and assertion, `-short`/`-race` behaviour and `BRENCH_REPORT_DIR`: [docs/guide/go-library.md](../docs/guide/go-library.md).
