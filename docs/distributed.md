# Distributed runs: load from many machines

One machine runs out of CPU, sockets or network long before a big service does. `brench run --agents` splits one benchmark across several machines and merges their results into **one** report, with percentiles computed over every request from every machine.

Only load systems you own or have permission to test. Each agent applies its own safety limits.

## Quick start (ssh, recommended)

Install `brench` on each load machine (same version as the controller is best). Then, from your laptop:

```bash
brench run https://api.example.com/health --rate 6000 -d 60s \
  --agents ssh://ubuntu@load1,ssh://ubuntu@load2,ssh://ubuntu@load3
```

The controller runs `ssh -T -o BatchMode=yes [user@]host brench agent --stdio` for every `ssh://` agent and talks to it over the ssh session's stdin and stdout. No ports are opened and no token is needed: ssh already authenticated you. Use your ssh config (`~/.ssh/config`) for keys, jump hosts and ports, or put the port in the URL: `ssh://user@host:2222`.

If `brench` is not on the remote PATH, pass the command: `--agent-cmd "/opt/brench/brench agent --stdio"`.

## TCP agents (when ssh is not an option)

On each load machine:

```bash
BRENCH_AGENT_TOKEN=$(openssl rand -hex 16) brench agent --listen 127.0.0.1:7070
```

Then, from the controller (for example through `ssh -L 7070:127.0.0.1:7070 load1`):

```bash
brench run https://api.example.com/ --rate 2000 -d 30s \
  --agents 127.0.0.1:7070,127.0.0.1:7071 --agent-token "$TOKEN"
```

- `--token` (or `BRENCH_AGENT_TOKEN`) is required. The token is compared in constant time.
- The agent refuses a non-loopback `--listen` address unless you add `--listen-public`, and then prints a warning: **the protocol is not encrypted**, so the token travels in clear text and anyone who has it can make that machine send load. Prefer ssh or an ssh tunnel.
- One controller session at a time; the agent keeps listening for the next one until Ctrl-C.

## Flags

| Command | Flag | Meaning |
|---|---|---|
| `brench run` | `--agents LIST` | comma-separated `ssh://[user@]host[:port]` and/or `host:port` |
| | `--agent-token T` | token for TCP agents (or `BRENCH_AGENT_TOKEN`) |
| | `--agent-cmd CMD` | remote command for ssh agents (default `brench agent --stdio`) |
| `brench agent` | `--stdio` | serve one session on stdin/stdout |
| | `--listen ADDR` | serve controllers on TCP `ADDR` |
| | `--token T` | required with `--listen` (or `BRENCH_AGENT_TOKEN`) |
| | `--listen-public` | allow a non-loopback listen address |
| | `--allow-private` | let this agent load private/loopback targets |

Every other `run` flag works as usual (`--rate`, `-c`, `-d`, `--warmup`, `-f config.yaml`, `--json`, `--junit`, `--md`, assertions). `--share-dir` is not written for distributed runs yet: save `--json` and run `brench report result.json --share-dir DIR`.

## How the load is split

- `--rate R` is split as evenly as possible: 1001 req/s on 3 agents is 334 + 334 + 333. The rate must be at least the number of agents.
- `-c N` (workers) and `--max-in-flight` are split the same way; `N` must be at least the number of agents.
- Duration, warmup, timeout, headers, body and scenarios are the same on every agent.
- Agents that cannot be reached are left out of the split; the run continues with the others and is labelled partial (below).

## Starting together: clock skew

Before the run the controller sends five NTP-style probes to each agent and keeps the one with the shortest round trip: `offset = agent_clock − (sent + received) / 2`. It then picks a start time about one second ahead (at least 4× the slowest round trip) and sends each agent that time **in the agent's own clock**, so a wrong clock is corrected rather than trusted.

The terminal prints each agent's clock offset and round trip. It warns when an offset is above 50 ms (fix NTP on that machine) or when half a round trip is above 50 ms (agents may start up to that far apart). Each agent measures its per-second windows from its own start, so the windows line up to within that uncertainty.

## How results are merged (exact)

Each agent runs the normal engine and, at the end, sends its totals with every HDR histogram serialised losslessly (non-empty buckets plus exact count, min, max, sum and sum of squares). The controller adds the histograms bucket by bucket. So:

- **Exact:** request counts, successes, failures, status codes, errors, the latency histogram and every percentile, min, max, mean and standard deviation, service time and coordinated-omission numbers for constant-rate runs, httptrace phases, connection reuse, per-step stats, dropped iterations. Percentiles are never averaged across agents.
- **Throughput** is total requests divided by the longest agent's measured window (agents run at the same time).
- **Per-second intervals** add up requests, ok, failed, in-flight and dropped. Their p50/p95/p99/max are the **worst agent's value** for that second, an upper bound, because agents do not ship per-second histograms. The run's overall percentiles are exact.
- **Samples** for the scatter plot keep each agent's share of the 5000-sample cap, in proportion to the requests it measured.
- **Environment** in the report is the controller's. Agent host names and addresses are never written into the report; the terminal shows them for you only. Agents appear as `agent 1`, `agent 2`, … in any message stored with the run.

## When an agent fails

If an agent cannot be reached, rejects the token, refuses the config (for example a private target without `--allow-private` on that agent, or limits lower than its share), or drops the connection, the run still finishes with the agents that reported. Then:

- `test.error` in the JSON report starts with `partial result: K of N agents reported (agent 2: …)` and says that totals, throughput and percentiles cover only those agents;
- the terminal prints a warning per failed agent;
- `brench run` exits with code 3 so CI does not mistake it for a full run.

If no agent reports, the run fails (exit 3) with no report.

Ctrl-C on the controller sends `stop` to every agent; they finish in-flight requests and send what they measured, which is merged and labelled `cancelled` (exit 130). A second Ctrl-C exits at once.

## Safety

- An agent validates its share with **its own** limits (`MAX_WORKERS`, `MAX_REQUESTS_PER_SECOND`, `MAX_DURATION_SECONDS`, `ALLOW_PRIVATE`/`--allow-private`). The controller cannot raise them.
- The controller also validates the whole config with its own limits before contacting any agent.
- Private and loopback targets need `--allow-private` on the controller **and** on each agent.
- A start time more than two minutes in the future is refused (usually a broken clock).

## Protocol

Line-delimited JSON, one message per line, every message carries `"v": 1`. The same code runs over ssh stdio, TCP and in-process pipes (tests).

| Message | Direction | Content |
|---|---|---|
| `hello` | agent → controller | agent version, whether a token is required |
| `auth` | controller → agent | token (TCP only) |
| `ready` / `error` | agent → controller | handshake accepted or refused |
| `ping` / `pong` | both | clock probe; pong carries the agent clock in Unix ns |
| `run` | controller → agent | run id, this agent's config share, start time in agent clock |
| `progress` | agent → controller | about once a second: phase, elapsed, requests, failed, req/s, in flight |
| `result` | agent → controller | `loadtest.Partial`: counters and encoded histograms |
| `stop` | controller → agent | stop early, still send the result |

A version mismatch is refused with a clear error. Lines are capped at 64 MB.

## Testing it locally

```bash
go run ./scripts/target -addr 127.0.0.1:18155 &
brench agent --listen 127.0.0.1:18153 --token t --allow-private &
brench agent --listen 127.0.0.1:18154 --token t --allow-private &
brench run "http://127.0.0.1:18155/sleep?ms=2" --rate 1000 -d 5s --allow-private \
  --agents 127.0.0.1:18153,127.0.0.1:18154 --agent-token t
```

`go test ./internal/dist` runs two in-process agents over `net.Pipe`, a TCP agent on 127.0.0.1:18150, failure and skew cases, and two real `brench agent --stdio` subprocesses built from the repo.

## Service time is measured in the agent, not in the server

Service time runs from the moment an agent's sender calls the HTTP client to the moment it has read the whole response. It therefore also holds connection setup, writing the request and any time the agent process was not running. Time to first byte (TTFB, request written to first response byte) is the closest number to "the server's time". When the service-time tail is far above the TTFB tail, the delay was in the load generator.

We saw exactly this on a loaded Windows machine with two TCP agents, the controller and `scripts/target` on loopback (`--rate 200`, `/sleep?ms=5`, 10 s): TTFB p99 124 ms, service p99 1.10 s, and the transfer phase (first byte to end of a 12-byte body) p99 308 ms, max 1.21 s. 61% of requests started late, and two seconds of the run show about 100 requests in flight at once, against 1 to 4 otherwise. A 12-byte body cannot take a second to read on loopback; the agents were not getting CPU. A single-process run at the same moment showed the same pattern, smaller (TTFB p99 47 ms, service p99 239 ms), and the same distributed run repeated a few minutes later, when the machine was quieter, gave TTFB p99 29 ms and service p99 31 ms. So this is not a merge error: merged counts match the agents' sums and the histograms are added exactly (see `go test ./internal/loadtest -run MergePartials`). Distributed runs on one machine just add processes competing for the same CPU. The omission verdict now says so when it sees a slow service-time tail with a fast TTFB tail, instead of blaming the target.

Agents on one machine are for testing brench. For real numbers, give each agent its own machine and keep an eye on its CPU.
