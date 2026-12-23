---
name: verify-brench
description: How to prove a brench change works with real runs. Local target servers, the oha reference, the honesty test that must show coordinated omission, and expected numbers.
---

# Verify brench

Unit tests are necessary, not sufficient. Every engine or report change needs real runs.

## Setup (macOS over SSH)

```bash
export PATH=/opt/homebrew/bin:$HOME/go/bin:$PATH
cd ~/inCoding/nextgen/brench          # or your worktree
go build -o /tmp/brench .
go run ./scripts/target &            # see below; listens on 127.0.0.1:18090
```

`scripts/target` is a tiny Go server with these routes (add it if missing; keep it in the repo, it is part of the test kit):

| Route | Behaviour |
|---|---|
| `/` | 200, 12-byte body, no delay |
| `/sleep?ms=N` | sleeps N ms then 200 |
| `/stall?every=S&for=MS` | normally instant, but for `MS` ms every `S` seconds it stalls every request (simulates a GC pause or DB lock) |
| `/status?code=N` | returns status N |
| `/json` | `{"id": <n>, "token": "t-<n>"}` for extractor tests |
| `/big?kb=N` | N KB body |

Targets on loopback are private addresses: pass `--allow-private` (or `ALLOW_PRIVATE=true`).

## The checks

1. **Throughput reference.** `oha --no-tui -z 10s -c 50 http://127.0.0.1:18090/` vs `brench run http://127.0.0.1:18090/ -c 50 -d 10s --allow-private`. brench within ~25% of oha.
2. **Rate accuracy.** `brench run … --rate 2000 -d 10s`: achieved RPS within 1% of 2000, dropped = 0, per-second intervals flat.
3. **The honesty test (must pass, it is the product).** Target `/stall?every=2&for=500` at `--rate 1000 -d 10s`.
   - Closed mode (`-c 10`, no rate) shows a small p99 and a dip in RPS.
   - Constant-rate shows p99 ≥ ~400 ms, `omission.hiddenP99Ms` large, `lateStartsPct` > 0, and the per-second series shows the stall windows.
   - `oha -q 1000 --latency-correction` on the same route should broadly agree with brench's corrected p99.
4. **Percentile accuracy.** `/sleep?ms=20` at `--rate 500`: p50 ≈ 20–21 ms, p99 close to p50. Compare max with the slowest request oha reports.
5. **Status and errors.** `/status?code=503` counts as failed with code 503; a closed port gives `connection refused`; Ctrl-C mid-run gives status `cancelled`; a run that reaches its duration gives `completed`.
6. **Scenario sequence.** `/json` extract `id` then call `/sleep?ms=1&id={{.Vars.id}}`: per-step stats show both steps, same request count each.
7. **Phases.** Over HTTPS to a public site you own or that allows it (or a local TLS target), DNS/connect/TLS counts equal new connections, connReusePct high with keep-alive.

Write the numbers you got into your handoff note. If a check fails, say so; do not tune the check to pass.
