# Distributed load

When one machine cannot generate enough load, or you want load from several places, run brench agents on other machines and let one controller merge their results into one report.

## How it works

- **Agents** are brench processes in worker mode (`brench agent`). They wait for work.
- The **controller** is a normal `brench run` with `--agents`. It splits the rate, concurrency, `--max-in-flight` and connection pacing (`--max-dials-per-sec`) across the agents, starts them all at the same moment (a shared start-at timestamp), and collects each agent's serialized HDR histograms, counters and per-second windows.
- The controller **merges the histograms** and counters into one report. Percentiles come from the merged histogram, never from averaging each agent's p99. The report's `environment` describes the controller and lists each agent as `agent 1`, `agent 2`, ... with its version, OS, CPUs, share of the load, clock offset and status; agent host names, addresses and fingerprints are shown in the terminal only, never written into the report.

The result is the same report format as a single-machine run, so everything that reads a report (terminal, JSON, web UI, gate) works unchanged. Per-second and overall percentiles are both exact: agents send each second's histogram and the controller merges them. `--json`, `--junit`, `--md` and `--share-dir` work as for a single run, and at a terminal the live dashboard shows the merged numbers plus one row per agent (status, rate, errors, p99, clock offset).

## Over SSH (preferred)

```bash
brench run https://staging.example.com/ --rate 20000 -d 60s \
  --agents ssh://load@10.0.0.11,ssh://load@10.0.0.12
```

With an `ssh://user@host` agent, the controller runs `brench agent --stdio` on that host over ssh and talks to it over stdin and stdout. Nothing listens on a port, and ssh handles authentication and encryption. Each host needs `brench` on its `PATH` and your usual ssh access (keys, `~/.ssh/config`). If `brench` lives elsewhere, pass `--agent-cmd "/opt/brench/brench agent --stdio"`.

## Over TCP with TLS and a token

```bash
# on each agent machine: prints "fingerprint sha256:..." at start
brench agent --listen 127.0.0.1:7070 --token "$BRENCH_TOKEN" \
  --tls-cert ~/.brench/agent.crt --tls-key ~/.brench/agent.key

# on the controller: pin each agent's fingerprint
brench run https://staging.example.com/ --rate 20000 -d 60s \
  --agents "host1:7070#sha256:<fp1>,host2:7070#sha256:<fp2>" --agent-token "$BRENCH_TOKEN"
```

TCP agents speak TLS 1.3 with a self-signed certificate. The controller checks the certificate against the pinned fingerprint before it sends anything, so the token only travels encrypted and only to the agent you meant. `--tls-cert`/`--tls-key` keep the same certificate (and fingerprint) across restarts; they are created when missing. One `--agent-fingerprint sha256:...` pins every TCP agent that shares a certificate. Every agent and the controller share one token (`--token`/`--agent-token`, or `BRENCH_AGENT_TOKEN`). `127.0.0.1` keeps the agent on loopback; a non-loopback `--listen` address needs `--listen-public`. Plaintext is possible only with `--insecure` on the agent and `--agent-insecure` on the controller, and both warn. Prefer the `ssh://` form when you can: it opens no ports. The threat model is in [docs/distributed.md](../distributed.md#threat-model).

> [!WARNING]
> An agent sends load wherever the controller tells it to. Never expose an agent port to the internet, and keep the token secret.

## Clock skew

All agents start at a shared timestamp. Before the run the controller probes each agent's clock and sends the start time in the agent's own clock, so a wrong clock is corrected rather than trusted. The terminal prints each agent's clock offset and round trip, and warns when an offset or half a round trip is above 50 ms. Keep the machines on NTP, and treat per-second charts from a skewed run with care. Totals and percentiles from the merged histograms are not affected by skew.

## Failures and partial results

If an agent cannot start or drops out during the run, the controller prints which agent failed and why, keeps the results from the agents that finished, starts `test.error` in the report with `partial result: K of N agents reported`, and exits with code 3 so CI does not take it for a full run. A partial result sent less load than you asked for, so its throughput and latency describe a lighter test. Rerun before you rely on it. If no agent reports, the run fails with no report.

## Safety

The usual rules apply on every agent: private targets need `--allow-private` on the controller **and** on each agent, and each agent checks its share against its own limits on workers, rate and duration; a controller cannot raise them. Full details, including the protocol: [docs/distributed.md](../distributed.md). Only test systems you own or have written permission to test, from machines you control.

## Limits

- **WebSocket and gRPC.** `brench ws ... --agents` and `brench grpc ... --agents` work like `run`: rate and connections (`-c`, gRPC `--connections`) are split, the protocol config travels inline (`--proto`/`--protoset` are compiled on the controller and sent as descriptor bytes; agents never read a path they were sent), and the merge is exact, including WebSocket subscribe gaps and gRPC stream totals (first message, gaps, half-close to reply, messages). An agent from before this feature announces no `proto1` capability and is refused for ws/grpc runs with a message naming its version; HTTP runs with it still work.
- **Same version everywhere.** The agent protocol is v2; a controller and an agent of different brench versions refuse each other with a clear "protocol mismatch" message.
- The live dashboard follows the same rules as `run --live`: it is on at a terminal and off when output is piped or in CI.
