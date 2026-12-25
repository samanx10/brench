# Reading results

Every brench report answers three questions: **what happened**, **can I trust it**, and **what should I do next**. This page walks through each section of the terminal report (the HTML and Markdown reports have the same sections) and lists every finding brench can show, with the exact rule behind it.

## The sections, top to bottom

| Section | What it tells you |
|---|---|
| Header | The target, how load was generated (fixed rate = open model, connections = closed loop), how long was measured and any warmup left out. |
| Result, Requests, Success, Dropped | Did the run finish; how many requests in how long (and the rate); how many failed; how many scheduled requests were never sent because the in-flight cap was full. |
| Verdict | One line: the most important thing about the latency, e.g. "p99 is 482 ms because requests queued". |
| Latency | Percentiles from an HDR histogram over every request. On a fixed-rate run they are measured from when each request was *due*, so queueing counts. `service` is p99 from the actual send. |
| Distribution | How many requests took each amount of time. A second hump on the right is a stall or a slow path. |
| Per second | One column per second, for that second only (not a running average). Look for spikes and trends. |
| Where the time went | DNS, connect, TLS, time to first byte and transfer, for the requests that paid for each phase, plus how many connections were opened. |
| Steps | Per scenario step, when the run used a scenario. |
| Responses | Status codes and errors. `none` means no HTTP response at all (network errors listed below it). |
| Coordinated omission | Whether the latency hides queueing; on a closed-loop run, why it can look too good, and the `--rate` to rerun with (about 70% of the rate reached). |
| Assertions | Your pass/fail limits, if any. |
| **What this means** | The top three findings, the trust level and the most important next step (below). |

`--quiet` prints only the one summary line, unchanged.

## What this means

brench reads the result with a fixed set of rules (package `internal/insights`; the web UI and MCP can show the same findings). Each finding has a severity, a one-line title, the numbers behind it and a concrete next step.

- **critical**: fix this before reading the rest of the report.
- **warning**: the numbers are real, but something limits them or needs a look.
- **info**: context worth knowing.

The terminal shows the top three; the HTML report shows all of them in a **Findings** panel, under a **What this means** card with a one-sentence verdict, the key numbers and the trust level; Markdown (`--md`) lists all of them under the summary table.

### Trust

| Trust | Meaning |
|---|---|
| high | Measured well: read the numbers as they are. |
| medium | Real numbers with a caveat (short run, slow first second counted, target rate not reached, agents missing, load generator jitter). |
| low | Do not quote the latency until the cause is fixed (many failures, timeouts, too few samples, the load generator was the bottleneck, the run failed). |

The trust is the lowest any finding allows; the reason is printed next to it.

### Every finding

Thresholds are named constants in `internal/insights/rules.go`.

| Finding | Severity | Rule | Typical next step |
|---|---|---|---|
| `run-failed` | critical, trust low | The run status is failed. | Fix the error; `brench doctor URL` checks the target. |
| `no-requests` | critical, trust low | Nothing completed in the measured window. | `brench doctor URL`. |
| `errors` | critical at ≥ 5% (`ErrorPctCritical`, trust low), warning at ≥ 1% (`ErrorPctWarning`, trust medium), info below | Failed requests other than timeouts: 4xx/5xx responses and network errors, largest class first, with the time of the first failure from the samples. | Depends on the class: 429 lower the rate; 401/403 add credentials; 404 check the path; 5xx read the target's logs at the first failure; connection refused check the address or pace connections with `--max-dials-per-sec`; reset/closed check keep-alive limits; TLS, DNS, private address, cut off at end of run and gRPC statuses each have their own. |
| `timeouts` | critical at ≥ 5% (`TimeoutPctCritical`, trust low), else warning (trust medium) | Requests that got no full response within `--timeout`. | Raise `--timeout` if the target is only slow; otherwise the per-second chart shows when it stopped answering. |
| `assertions` | critical | An assertion failed. | Fix the cause, or the limit if it was set wrong. |
| `slo` | critical | A check in `--slo` (or `slo:` in a config) missed, or could not be measured because no request completed. The run exits 1. | Read the other findings for why, or fix the objective if it was set wrong. |
| `baseline` | critical, warning or info | `--baseline FILE` was given. Critical: a metric got worse than its `--fail-on-regression` limit (significant, or not testable); the run exits 1. Warning: significantly worse within the limits. Info: no significant change, better, or low confidence. | Find the change that slowed it down, or confirm with `brench gate --baseline-target`; set `--fail-on-regression` to gate on it. |
| `partial` | warning, trust medium | A distributed run where agents did not report. | Fix the agent named in the setup section. |
| `rate-missed` | warning, critical under 50% (`RateMissCritical`), trust medium | A fixed-rate run achieved under 95% (`RateMissRatio`) of its target (a ramp lowers the expected average). With drops, brench estimates what the in-flight cap allows: cap ÷ average latency. | Raise `--max-in-flight` to the size needed, or lower `--rate`; without drops, brench itself could not send (CPU, or `--agents`). |
| `queueing` | warning | Fixed rate: p99 from the due time is over 1 ms (`OmissionGapMinMs`) and over 10% (`OmissionGapRatio`) above service-time p99, and requests waited for a free sender (longest wait at least half the gap) or were dropped. | Lower `--rate` until the two p99s meet: that is what the target sustains at this latency. |
| `client-bottleneck` | warning, trust medium or low | The same gap with no request waiting for a sender (timers and scheduling in brench); or service time stalled while time to first byte p99 is under half of it (the slow time was connection setup or brench without CPU; trust low); or brench's own process above 85% of the CPU it may use (`environment.clientCpuPct`, GOMAXPROCS CPUs; in a distributed run the busiest agent's `agents[].clientCpuPct`; `ClientCPUWarnPct`). | Rerun with fewer workers (`-c`) or a lower `--rate` and compare (if the numbers hold, they are the target's); close busy programs, spread the load with `--agents`; `--warmup` opens connections before measuring. |
| `stall` | warning | Fixed rate: service-time p99 is at least 10x (`TailRatioWarning`) its p50 (and over 1 ms apart). Regular spikes in the per-second p99 are named ("about every 5 s"). | Profile or trace the target and line its logs up with the per-second p99 (GC, cron, cache refresh, a stalled dependency). |
| `tail` | info, warning at ≥ 10x | p99 at least 5x p50 (the engine's stall test) with at least 100 samples; on a closed loop it is never called a stall, because latency there also holds the client's own scheduling. | As for `stall`; on a closed loop, `--rate` shows the users queued behind the slow requests. |
| `saturation` | warning | At least 6 seconds (`SaturationMinIntervals`): the last third's median p50 is at least 1.5x (`SaturationLatencyRise`) the first third's (and 1 ms more) while the median rate did not rise more than 5% (`SaturationRPSFlat`). | Find the knee: rerun at 50% and 75% of the rate reached and compare p99; watch the target's CPU, memory and pools. |
| `workers` | warning or info | A run with worker stages (`--stages 30s:10w,...`) whose most scheduled workers are at least 2x (`WorkersMinRatio`) its fewest: the seconds near each end are compared. p50 rose 1.5x (and 1 ms) while throughput grew less than 80% (`WorkersScaleShare`) of the worker ratio is a warning (the extra requests queue); p50 rose but throughput kept up is info; throughput kept up and p50 held is info. | Rerun at a fixed rate at 80% of the throughput reached, or add a stage above the peak to find where throughput stops growing. |
| `connection-churn` | warning | At least 50 (`ChurnMinConns`) new connections and at least 4 (`ChurnFactor`) per concurrent sender (closed loop: connections; fixed rate: the peak in flight). | Check the target keeps connections alive (no `Connection: close`, idle timeout longer than the gap between requests). |
| `warm-up` | info, trust medium | No warmup, at least 5 seconds (`WarmupMinIntervals`), the first second's p50 or p99 at least 2x (`WarmupRatio`) the later seconds' median, and no later second reaching 80% (`WarmupRecurRatio`) of the first second's p99 (so a periodic stall is not mistaken for warm-up). | `--warmup 5s`. |
| `few-samples` | warning under 100 (trust low), info under 1,000 | p99 needs 100+ samples to differ from the max (`MinSamplesP99`), p99.9 needs 1,000+ (`MinSamplesP999`). | Run longer or faster. |
| `short-run` | info, trust medium | Under 10 s measured (`ShortRunSec`). | `-d 30s` for numbers to act on. |
| `cancelled` | info, trust medium | Stopped early. | |
| `closed-loop` | info | A closed-loop run: latency is service time only and queueing is hidden. | Rerun at a fixed rate around 70% of the rate reached (`--rate N`). |
| `insecure-tls` | info | The run used `-k/--insecure` against `https://` or `wss://`: certificate checks were off, so the result is not comparable with a verified run. | Trust the CA with `--cacert FILE` instead. |
| `healthy` | info | No warning or critical finding. | |

All wording follows the run's protocol: requests, messages, handshakes, calls or round trips.

## The live view

While a run is going, the dashboard's last line turns into a hint when something is clearly wrong. It reads only closed one-second windows, so it changes at most once a second:

- **errors rising / failing**: each of the last 2 seconds failed at least 5% (`LiveErrorPct`).
- **below target**: a fixed-rate run completed under 90% (`LiveRateShort`) of its target in each of the last 2 seconds without climbing (a ramp climbs).
- **latency climbing**: p50 rose in each of the last 3 seconds to at least 2x (`LiveLatencyRise`) where it started, and 1 ms more.

## Comparisons

Under the `brench vs` verdict, an **In short** line gives the practical size of the difference: the headline metric's gap in its own unit and in percent, and how sure brench is:

- "Rust is 14.5 ms faster at p99 (62% lower), very confident": significant, p < 0.01 (`VeryConfidentP`) and a 95% CI clear of the minimum change.
- "..., confident": significant by the verdict's rules (p < alpha, change above the minimum, CI excludes 1). A difference under 0.1 ms (`TinyDiffMs`) adds "real, but small in absolute terms".
- "No clear winner at p99: A and B are 0.47 ms (2%) apart, within the noise of 6 rounds."

A **Noise** line appears when the headline metric's per-round values vary by more than 20% (coefficient of variation, `NoisyCV`) on either side: quiet the machine or add `--rounds`. Nothing is shown when the verdict refuses to compare (too few rounds, a side failing over 5%).

## Exporting the numbers

Per-second windows and per-step stats can be written as CSV: `brench run ... -o csv` (or `--csv PATH`, `-o FILE.csv`) writes the windows, `-o csv:steps` (or `-o FILE.steps.csv`) the per-step table of a scenario run (one writer, `render.WindowsCSV` / `render.StepsCSV`): `t_s, requests, throughput_per_s, ok, failed, p50_ms, p95_ms, p99_ms, max_ms, in_flight, dropped` for windows (a run with worker stages adds `workers`, the average scheduled workers in the second) and `step, requests, failed, skipped, min_ms, avg_ms, p50_ms, p90_ms, p95_ms, p99_ms, p999_ms, max_ms` for steps. Times are milliseconds; `throughput_per_s` is in the run's unit.
