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
export BRENCH_AGENT_TOKEN=$(openssl rand -hex 16)
brench agent --listen 127.0.0.1:7070 --tls-cert ~/.brench/agent.crt --tls-key ~/.brench/agent.key
```

```text
brench agent listening on 127.0.0.1:7070 (TLS)
fingerprint sha256:13c6e306ae572ba51479b4a2a2123a55432b8b4e195fc36e0395e323470bd99f
Controller: brench run URL --agents 127.0.0.1:7070#sha256:13c6…d99f --agent-token "$BRENCH_AGENT_TOKEN"
```

Then, from the controller (for example through `ssh -L 7070:127.0.0.1:7070 load1`):

```bash
brench run https://api.example.com/ --rate 2000 -d 30s \
  --agents 127.0.0.1:7070#sha256:13c6…,127.0.0.1:7071#sha256:9f2a… --agent-token "$TOKEN"
```

- **TLS by default.** Every TCP session is TLS 1.3. The agent presents a self-signed ECDSA P-256 certificate and prints its SHA-256 fingerprint (the same digest as `openssl x509 -noout -fingerprint -sha256`). Without `--tls-cert`/`--tls-key` it makes a new certificate at every start; with them it loads the pair, or creates it (key mode 0600) when both files are missing, so the fingerprint survives restarts.
- **Pinning.** The controller accepts an agent only if its certificate matches a pin: `host:port#sha256:HEX` for one agent, or `--agent-fingerprint sha256:HEX[,sha256:HEX…]` for any TCP agent without its own pin (useful when agents share one certificate). Upper case and openssl-style colons are accepted. With no pin the controller connects, refuses, and tells you the fingerprint it saw so you can compare it with what the agent printed. A mismatch says so and that the token was not sent.
- **The token** (`--token` or `BRENCH_AGENT_TOKEN`) is required and is sent only inside the verified TLS session. The agent compares it in constant time.
- **Plaintext** needs an explicit opt-in on both sides: `brench agent --listen … --insecure` and `brench run … --agent-insecure`. Both print a warning. Use it only on loopback or inside an ssh tunnel. A controller that dials a TLS agent with `--agent-insecure`, or the reverse, gets an error that names the mismatch.
- The agent refuses a non-loopback `--listen` address unless you add `--listen-public`, and then warns: anyone who has the token can make that machine send load. Prefer ssh or an ssh tunnel.
- One controller session at a time; the agent keeps listening for the next one until Ctrl-C.

## Threat model

What an agent is: a process that sends HTTP load wherever an authenticated controller tells it to, within its own limits. The design protects that capability.

| Threat | Mitigation |
|---|---|
| Someone on the network reads the token or the run config | TCP sessions are TLS 1.3; the token is sent only after the handshake. ssh agents use the ssh session. Plaintext exists only with `--insecure` + `--agent-insecure`. |
| Someone impersonates an agent (DNS, ARP, a reused port) to collect the token or fake results | The controller pins the agent's certificate fingerprint and aborts before any protocol message when it does not match. There is no CA and no host name to trust. |
| Someone without the token makes an agent send load | Token required on `--listen`, compared with `subtle.ConstantTimeCompare`. Loopback-only listen unless `--listen-public`. |
| A controller with the token sends load beyond what the agent's owner allows | The agent validates its share with **its own** limits (`MAX_WORKERS`, `MAX_REQUESTS_PER_SECOND`, `MAX_DURATION_SECONDS`, private-address blocking unless `--allow-private` on the agent). A start time more than two minutes ahead is refused. |
| An unauthenticated peer ties up the agent (it serves one session at a time) | Handshakes run side by side (at most 32 at once) and the TLS handshake and then hello/auth must each finish within 10 s; only a controller that sent the token takes the session slot, so a peer without it cannot keep controllers out. A second authenticated controller waits for the first to finish. |
| An unauthenticated peer makes the agent buffer huge messages | Lines are capped at 64 KB before authentication and 16 MB after (a run config); agent → controller messages at 64 MB. |
| Mismatched versions misread each other's messages | Every message carries the protocol version; a peer on another version is refused with an error naming both versions (and the peer's brench version). |
| The report leaks machine details | Agents appear as `agent N`. Host names, addresses and fingerprints are shown in the terminal only, never written to `--json`, `--md`, `--junit` or `--share-dir`. |

Not covered: a controller is trusted completely once it has the token (it chooses targets and headers within the agent's limits); the token is a shared secret with no expiry or per-controller identity, so rotate it by restarting agents with a new one; the agent's certificate key sits unencrypted in `--tls-key` (mode 0600), so protect that machine like any ssh key; there is no rate limit on failed token attempts beyond one session at a time and the handshake timeout; and nothing stops a token holder from pointing the agent at systems the agent's owner may load but the controller's owner may not. Only load systems you own or are allowed to test.

## Flags

| Command | Flag | Meaning |
|---|---|---|
| `brench run` | `--agents LIST` | comma-separated `ssh://[user@]host[:port]` and/or `host:port[#sha256:FINGERPRINT]` |
| | `--agent-token T` | token for TCP agents (or `BRENCH_AGENT_TOKEN`) |
| | `--agent-fingerprint FP` | pinned agent certificate fingerprints, comma-separated (`host:port#sha256:…` pins one agent) |
| | `--agent-insecure` | plaintext TCP to agents started with `--insecure` (warns) |
| | `--agent-cmd CMD` | remote command for ssh agents (default `brench agent --stdio`) |
| `brench agent` | `--stdio` | serve one session on stdin/stdout |
| | `--listen ADDR` | serve controllers on TCP `ADDR`, over TLS 1.3 |
| | `--token T` | required with `--listen` (or `BRENCH_AGENT_TOKEN`) |
| | `--tls-cert F`, `--tls-key K` | certificate and key to present; created when both files are missing |
| | `--insecure` | plaintext TCP instead of TLS (warns) |
| | `--listen-public` | allow a non-loopback listen address |
| | `--allow-private` | let this agent load private/loopback targets |

Every other `run` flag works as usual (`--rate`, `-c`, `-d`, `--warmup`, `-f config.yaml`, `--json`, `--junit`, `--md`, `--share-dir`, `--live`/`--no-live`, `--quiet`, assertions). `--share-dir` writes the same files as a single-process run (`report.html`, `poster.svg`, `og.svg`, `badge.svg`, `summary.md`, `result.json`), from the merged result.

## Live dashboard

At a terminal, a distributed run draws the same live dashboard as `brench run --live`, with the same rules for when it is on (`--live`, `--no-live`, `NO_COLOR`, machine output on stdout). The top half is the merged view: summed rate against the target, in flight, backlog, requests and errors, and corrected and service-time p50/p99/p99.9. A table then shows one row per agent: status (connecting, ready, warmup, measure, done, or failed with the reason), its rate against its share, errors, its own p99 and its clock offset (yellow above 50 ms). Addresses appear only when the terminal is wide enough to show them whole. A gRPC streaming run adds the same stream rows as a single-machine run (streams, messages, msg/s, first message, gaps, half-close to reply), summed over the agents; agents from before this change send no stream counters, so their runs show no stream rows. Without a dashboard the one-line progress is printed as before.

Agents send a progress message about once a second with their counters, what their latency and service-time histograms gained since the last message, and newly published per-second windows. The controller adds the increments per agent and merges agents bucket by bucket, so the live percentiles are exact over every request recorded so far, not an average of agent percentiles. Each agent sends one last progress message before its result, so the final frame agrees with the report. Agents with the `livechecks1` capability (Sprint 14) also send their cumulative response check counts and test-data reports (`checks`, `data`, the same entries as the result's); the controller merges them like the final result (checks by step and name, data source by source) into the live view, the dashboard and the metrics exporters. An agent without the capability is run as before; its counts join when its result arrives, and until then the live view is flagged partial. Each newly published window also carries that second's latency histogram, so the live per-second sparklines follow the report's rule: counts add up and the percentiles come from the agents' histograms of that second merged bucket by bucket.

## How the load is split

- `--rate R` is split as evenly as possible: 1001 req/s on 3 agents is 334 + 334 + 333. The rate must be at least the number of agents.
- `-c N` (workers) and `--max-in-flight` are split the same way; `N` must be at least the number of agents.
- Connection pacing (`--max-dials-per-sec`, `maxDialsPerSec`) protects the target's accept queue, which all agents share, so a total you set is split too: `--max-dials-per-sec 500` with two agents gives each at most 250 new connections per second after its burst. Every agent gets at least 1/s; `0` (no limit) stays unlimited on every agent. Unset, each agent uses its own platform's default (500/s on a Windows agent, no limit on Linux and macOS).
- Duration, warmup, timeout, headers, body and scenarios are the same on every agent.
- `--stages` (rate or worker stages) are not divided into smaller stages: every agent gets the whole stages and runs an interleaved share. With n agents, agent i sends the schedule's slots i, i+n, i+2n, ... (rate stages) or runs workers i, i+n, ... (worker stages), so the agents' requests together are exactly the single-machine schedule, second by second (`2s:500,1s:0` on two agents is 125/375/250 per second, as on one machine), and the merged `targetRps` is the scheduled average. The per-agent lines say which share each ran (`share 1/2 of stages 2s:500,1s:0 (slot 1 of every 2)`), as does `environment.agents[].schedule`. Worker stages need a peak of at least one worker per agent. An agent from before this change announces no `stages1` capability and is refused for a staged run with a message naming its version (it would have run the whole schedule).
- Agents that cannot be reached are left out of the split; the run continues with the others and is labelled partial (below).

### WebSocket and gRPC

`brench ws` and `brench grpc` take `--agents` like `run`. Each agent gets its share of `-c` (WebSocket connections, gRPC senders), of `--rate`, and of gRPC `--connections` (at least one each). The protocol config is sent inline: messages and request data as text, and for gRPC the message types either by server reflection on each agent or as an inline FileDescriptorSet (`grpc.descriptorSet`) that the controller compiled from `--proto` or read from `--protoset`. Agents refuse any config naming a local path (`grpc.protoset`, `grpc.protoFiles`, `grpc.importPaths`). A bidi `--stream-rate` is resolved by each agent once it knows the method kind; each agent reports the schedule it ran and the merged report shows their sum. Stream totals (`Partial.stream`) merge bucket by bucket like the latency histograms, so first-message and gap percentiles are exact over every stream.

Agents announce capabilities in `hello` (`caps: ["proto1"]`). A controller refuses a WebSocket or gRPC run on an agent without `proto1` (an older brench) with "agent runs brench X, which cannot run distributed grpc benchmarks: install the same brench version...". These are additive fields, so the protocol stays v2 and HTTP runs between versions are unchanged.

## Starting together: clock skew

Before the run the controller sends five NTP-style probes to each agent and keeps the one with the shortest round trip: `offset = agent_clock − (sent + received) / 2`. It then picks a start time about one second ahead (at least 4× the slowest round trip) and sends each agent that time **in the agent's own clock**, so a wrong clock is corrected rather than trusted.

The terminal prints each agent's clock offset and round trip. It warns when an offset is above 50 ms (fix NTP on that machine) or when half a round trip is above 50 ms (agents may start up to that far apart). Each agent measures its per-second windows from its own start, so the windows line up to within that uncertainty.

## How results are merged (exact)

Each agent runs the normal engine and, at the end, sends its totals with every HDR histogram serialised losslessly (non-empty buckets plus exact count, min, max, sum and sum of squares). The controller adds the histograms bucket by bucket. So:

- **Exact:** request counts, successes, failures, status codes, errors, the latency histogram and every percentile, min, max, mean and standard deviation, service time and coordinated-omission numbers for constant-rate runs, httptrace phases, connection reuse, per-step stats, dropped iterations. Percentiles are never averaged across agents.
- **Throughput** is total requests divided by the longest agent's measured window (agents run at the same time).
- **Per-second intervals** add up requests, ok, failed, in-flight and dropped. Their p50/p95/p99/max are **exact**: every agent ships each window's latency histogram, and the controller merges the same second (counted from the synchronized start; an agent that started a second or more late says so with `windowOffset` and its windows are shifted to match) bucket by bucket. Only a second for which some agent sent no histogram falls back to the worst agent's value, an upper bound. The run's overall percentiles are exact too.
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

Line-delimited JSON, one message per line, every message carries `"v": 2` (version 2 added the live histograms in `progress` and TLS for TCP). The same code runs over ssh stdio, TLS or plaintext TCP and in-process pipes (tests). The agent speaks first (`hello`).

| Message | Direction | Content |
|---|---|---|
| `hello` | agent → controller | agent version, whether a token is required |
| `auth` | controller → agent | token (TCP only) |
| `ready` / `error` | agent → controller | handshake accepted or refused |
| `ping` / `pong` | both | clock probe; pong carries the agent clock in Unix ns |
| `run` | controller → agent | run id, this agent's config share, start time in agent clock |
| `progress` | agent → controller | about once a second: phase, elapsed, requests, failed, req/s, in flight, backlog, target rate, errors, status codes; latency and service histogram increments (`reset` = full histograms); newly published per-second windows with their latency histograms (`windowLatency`, `windowOffset`; optional, added within v2). One last one before `result` |
| `result` | agent → controller | `loadtest.Partial`: counters and encoded histograms, plus `windowLatency` (one histogram per second) and `windowOffset` |
| `stop` | controller → agent | stop early, still send the result |

A version mismatch is refused on both sides with `protocol mismatch: peer speaks agent protocol vN (brench X), this brench speaks v2: install the same brench version on the controller and every agent`. Lines are capped at 64 KB before authentication, 16 MB for controller messages and 64 MB for agent messages (results).

## Testing it locally

```bash
go run ./scripts/target -addr 127.0.0.1:18155 &
BRENCH_AGENT_TOKEN=t brench agent --listen 127.0.0.1:18153 --allow-private &   # prints fingerprint sha256:AAA…
BRENCH_AGENT_TOKEN=t brench agent --listen 127.0.0.1:18154 --allow-private &   # prints fingerprint sha256:BBB…
brench run "http://127.0.0.1:18155/sleep?ms=2" --rate 1000 -d 5s --allow-private \
  --agents "127.0.0.1:18153#sha256:AAA…,127.0.0.1:18154#sha256:BBB…" --agent-token t --share-dir share/
```

`go test ./internal/dist` runs in-process agents over `net.Pipe`, TLS agents on 127.0.0.1:18300–18316 (good pin, wrong pin, no pin, plaintext on either side, handshake timeout, oversized pre-auth line), a protocol version mismatch in both directions, the merged live view, failure and skew cases, and two real `brench agent --stdio` subprocesses built from the repo. `go test ./internal/cli -run DistRun` checks `--share-dir` against a single-process run and the dashboard with two TLS agents.

## Service time is measured in the agent, not in the server

Service time runs from the moment an agent's sender calls the HTTP client to the moment it has read the whole response. It therefore also holds connection setup, writing the request and any time the agent process was not running. Time to first byte (TTFB, request written to first response byte) is the closest number to "the server's time". When the service-time tail is far above the TTFB tail, the delay was in the load generator.

We saw exactly this on a loaded Windows machine with two TCP agents, the controller and `scripts/target` on loopback (`--rate 200`, `/sleep?ms=5`, 10 s): TTFB p99 124 ms, service p99 1.10 s, and the transfer phase (first byte to end of a 12-byte body) p99 308 ms, max 1.21 s. 61% of requests started late, and two seconds of the run show about 100 requests in flight at once, against 1 to 4 otherwise. A 12-byte body cannot take a second to read on loopback; the agents were not getting CPU. A single-process run at the same moment showed the same pattern, smaller (TTFB p99 47 ms, service p99 239 ms), and the same distributed run repeated a few minutes later, when the machine was quieter, gave TTFB p99 29 ms and service p99 31 ms. So this is not a merge error: merged counts match the agents' sums and the histograms are added exactly (see `go test ./internal/loadtest -run MergePartials`). Distributed runs on one machine just add processes competing for the same CPU. The omission verdict now says so when it sees a slow service-time tail with a fast TTFB tail, instead of blaming the target.

Agents on one machine are for testing brench. For real numbers, give each agent its own machine and keep an eye on its CPU.
