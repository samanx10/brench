# Reading results

Every brench report answers three questions: **what happened**, **can I trust it**, and **what should I do next**. This page walks through each section of the terminal report (the HTML and Markdown reports have the same sections) and lists every finding brench can show, with the exact rule behind it.

## The sections, top to bottom

| Section | What it tells you |
|---|---|
| Header | The target, how load was generated (fixed rate = open model, connections = closed loop), how long was measured and any warmup left out. |
| Result, Requests, Success, Dropped | Did the run finish; how many requests in how long (and the rate); how many failed; how many scheduled requests were never sent because the in-flight cap was full. |
| Verdict | One line: the most important thing about the latency, e.g. "p99 is 482 ms because requests queued". On a closed loop it names the rate to rerun with, as the Coordinated omission section does ("--rate 46 shows it"). |
| Latency | Percentiles from an HDR histogram over every request. On a fixed-rate run they are measured from when each request was *due*, so queueing counts. `service` is p99 from the actual send. |
| Distribution | How many requests took each amount of time. A second hump on the right is a stall or a slow path. |
| Per second | One column per second, for that second only (not a running average). Look for spikes and trends. |
| Where the time went | DNS, connect, TLS, time to first byte and transfer, for the requests that paid for each phase, plus how many connections were opened. A connection's DNS, connect and TLS times go to the first request that used it, even when another request started the dial (net/http hands a waiting request whichever connection is ready first); a connection that was dialled but never used is not counted. **Slowest 1%** (when the run has at least 1,000 requests that got a connection and the slowest are at least 1.5x and 0.5 ms slower than typical ones) splits the mean time of the slowest ~1% and of typical requests (p40-p60) into server wait, queueing before the send, new connections, reading the body and the rest, and names what the slowest paid extra for: "where did the p99 go". The HTML report and the web UI draw it as two bars on one scale. |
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
| `check-cut` | warning | Response checks failed on a body longer than `MAX_RESPONSE_BODY_BYTES` (1 MiB by default): checks and `extract` read only the first part of it, so a `json` check cannot parse it (`checks[].cut` counts them). | Raise `MAX_RESPONSE_BODY_BYTES` above the body size, or check a smaller endpoint. |
| `extract-missed` | warning | An `extract` rule found nothing in some responses (`steps[].extractMisses`): requests that use the value sent `<no value>` (sequence) or an earlier value (weighted). They are still sent and counted. | Check the path against a real response (`brench run --once`), or add a `json: PATH` check on that step. |
| `check-template` | warning | A check's template failed while it ran (`{{index .Vars.ids 5}}` on a shorter list): the check fails rather than compare its raw text (`checks[].templateErrors` counts them). | Fix the template so it works for every response. |
| `assertions` | critical | An assertion failed. | Fix the cause, or the limit if it was set wrong. |
| `slo` | critical | A check in `--slo` (or `slo:` in a config) missed, or could not be measured because no request completed. The run exits 1. | Read the other findings for why, or fix the objective if it was set wrong. |
| `baseline` | critical, warning or info | `--baseline FILE` was given. Critical: a metric got worse than its `--fail-on-regression` limit (significant, or not testable); the run exits 1. Warning: significantly worse within the limits. Info: no significant change, better, or low confidence. | Find the change that slowed it down, or confirm with `brench gate --baseline-target`; set `--fail-on-regression` to gate on it. |
| `trend` | warning or info | Only where the run history is read (`brench serve`: the web and HTML reports and `GET /api/tests/{id}/results`; MCP `run_benchmark`, `get_run`, `explain_result`; `brench run --history FILE`): this run and the one before it each got worse than the run before them, past a 1% floor (0.01 points for errors), among the target's last 10 completed runs (`TrendWindow`) with the same load shape; `TrendMinSteps` is 2. p99, p50, throughput and the error rate are checked in that order and the first with such a streak is named, except that one whose last step is significant wins over one whose last step is not. Warning when this run's own step is significant (the baseline test over per-second windows, medium confidence); info when it is within noise or not tested, and the detail says so. Thresholds in `internal/insights/trend.go` and `internal/trend`. | `brench history trend URL --metric M` shows every run ([Trends](https://samanx10.github.io/brench/docs/trends.md)); confirm with `brench gate --baseline-target` in alternating rounds. |
| `partial` | warning, trust medium | A distributed run where agents did not report. | Fix the agent named in the setup section. |
| `rate-missed` | warning, critical under 50% (`RateMissCritical`), trust medium | A fixed-rate run achieved under 95% (`RateMissRatio`) of its target (a ramp lowers the expected average). A sequence scenario's `--rate` counts iterations, so its throughput is read in iterations per second (each iteration's first step; once steps' set-ups take no slot), here and in every `--rate` a finding suggests. With drops, brench estimates what the in-flight cap allows: cap ÷ average latency. | Raise `--max-in-flight` to the size needed, or lower `--rate`; without drops, brench itself could not send (CPU, or `--agents`). |
| `queueing` | warning | Fixed rate: p99 from the due time is over 1 ms (`OmissionGapMinMs`) and over 10% (`OmissionGapRatio`) above service-time p99, and requests waited for a free sender or were dropped. "Waited" means the engine saw a backlog, and the longest wait is at least half the gap and more than jitter: over 2 ms (`QueueDelayMinMs`) and over a tenth of the interval between requests (5 ms at 20 req/s). | Lower `--rate` until the two p99s meet: that is what the target sustains at this latency. |
| `timer-jitter` | info | The same gap, under 5 ms (`JitterGapMs`), with no request waiting for a sender: brench's timers and scheduler started requests a little late. It does not change what the target did. | Nothing at the target; read service time. Close busy programs for tighter timing. |
| `client-bottleneck` | warning, trust medium or low | The same gap, 5 ms or more, with no request waiting for a sender (timers and scheduling in brench); or service time stalled while time to first byte p99 is under half of it (the slow time was connection setup or brench without CPU; trust low); or brench's own process above 85% of the CPU it may use (`environment.clientCpuPct`, GOMAXPROCS CPUs; in a distributed run the busiest agent's `agents[].clientCpuPct`; `ClientCPUWarnPct`). | Rerun with fewer workers (`-c`) or a lower `--rate` and compare (if the numbers hold, they are the target's); close busy programs, spread the load with `--agents`; `--warmup` opens connections before measuring. |
| `stall` | warning | Fixed rate, with no queue growing through the run (else `target-queue`): service-time p99 is at least 10x (`TailRatioWarning`) its p50 (and over 1 ms apart), and at least 20 ms (`StallMinMs`; a quicker tail stays the info `tail` finding). Regular spikes in the per-second p99 are named ("about every 5 s"). | Profile or trace the target and line its logs up with the per-second p99 (GC, cron, cache refresh, a stalled dependency). |
| `target-queue` | warning | What would be a `stall`, but the queue grew through the run: over at least 4 windows (`QueueMinIntervals`), the last third's median per-second p50 is at least 1.5x the first third's (and 1 ms more), with the requests in flight rising as much (and by at least 2). Requests waited inside the target for a free worker: overload at this rate, not a pause. | Lower `--rate`, or find the highest rate that meets your objective with `brench find`. |
| `tail` | info, warning at ≥ 10x | p99 at least 5x p50 (the engine's stall test) with at least 100 samples; on a closed loop it is never called a stall, because latency there also holds the client's own scheduling. | As for `stall`; on a closed loop, `--rate` shows the users queued behind the slow requests. |
| `saturation` | warning | At least 6 seconds (`SaturationMinIntervals`): the last third's median p50 is at least 1.5x (`SaturationLatencyRise`) the first third's (and 1 ms more) while the median rate did not rise more than 5% (`SaturationRPSFlat`). | Find the knee: rerun at 50% and 75% of the rate reached and compare p99; watch the target's CPU, memory and pools. |
| `workers` | warning or info | A run with worker stages (`--stages 30s:10w,...`) whose most scheduled workers are at least 2x (`WorkersMinRatio`) its fewest: the seconds near each end are compared. p50 rose 1.5x (and 1 ms) while throughput grew less than 80% (`WorkersScaleShare`) of the worker ratio is a warning (the extra requests queue); p50 rose but throughput kept up is info; throughput kept up and p50 held is info. | Rerun at a fixed rate at 80% of the throughput reached, or add a stage above the peak to find where throughput stops growing. |
| `tail-cause` | info | "Where did the p99 go": `phases.tail` holds the mean time per part of the slowest ~1% of requests (whole latency buckets about 9% wide from the top until they hold 1%) and of typical ones (the buckets holding p40-p60), over requests that got a connection (HTTP only), with at least 1,000 of them. Shown when the slowest average at least 1.5x (`TailCauseMinRatio`) and 0.5 ms (`TailCauseMinMs`) more than typical requests. The title names the part with the largest difference and its share; the detail lists every part over 5% of the difference, how many of the slowest opened a new connection and how many failed, and, when brench used 70% or more of its CPU (`TailCauseClientCPU`) and the top part is server wait or the body, that part may be brench reading late. Parts: server wait (time to first byte), queued before sending (intended to actual send, fixed rate only), new connections (DNS + connect + TLS, averaged over the group), reading the body, and the rest (waiting for a pooled connection, writing the request, a failure before any response). | Depends on the part: profile the target (server wait); lower `--rate` or `brench find` (queueing); keep-alive and `--warmup` (connections); body size or brench CPU (body); `--max-conns` or brench CPU (the rest). |
| `littles-law` | warning, trust medium (closed loop); info (fixed rate) | Little's law: requests in flight = throughput x mean latency. Closed loop (no `--max-rate`, no think time, no worker stages, at least 100 requests and 1 s): in flight under 75% (`LittleBusyMin`) of the workers (with `--ramp`, the workers running on average over the measured window; skipped when live controls changed the workers) means each worker spent the rest of its time inside brench, so the throughput is the client's limit; brench's CPU is named when known. Fixed rate, no drops: throughput x mean service time at or above 80% (`LittleCapShare`) of the in-flight cap. | Measure the target at a fixed rate below the throughput reached, or use `--agents` (closed loop); raise `--max-in-flight` before a higher rate (fixed rate). |
| `capacity` | info | A run whose load changed (`--stages`, or a ramp with `--ramp`): one point per second (concurrency = scheduled workers on closed-loop stages, requests in flight at the end of the second on a fixed rate and on a closed-loop `--ramp`, where every running worker waits on its request; throughput = that second's req/s), points at the same concurrency (to 0.1) averaged. A Universal Scalability Law fit X(N) = λN / (1 + σ(N-1) + κN(N-1)) by least squares needs at least 6 distinct levels spanning at least 2x (`stats.USLMinPoints`) and is shown only when R² is at least 0.95 (`CapacityMinR2`) and it predicts something: a peak (κ > 0) within 4x (`CapacityMaxExtrapolation`) of the highest concurrency measured, else contention σ of at least 0.01 (`CapacityMinSigma`), read as a ceiling of λ/σ. A peak is named only from measured data: a fall-off (at least 2 levels with more in flight than the best-throughput level, each at least 5% under it: `CapacityFallLevels`, `CapacityFallShare`) is called a peak ("throughput peaks near N in flight"); a plateau (at least 3 levels within 5% of the best, spanning at least 1.5x in concurrency: `CapacityPlateauLevels`, `CapacityPlateauSpan`) is called a ceiling ("throughput stops growing near N in flight, at about X req/s measured"); a peak the curve projects without either (one noisy level, such as a queue hiccup in an open-loop sweep) is not claimed. `brench find` fits its steps the same way. | Keep concurrency below the predicted peak; confirm with a run near it; `brench find` measures the highest rate that meets an SLO. |
| `server-timing` | info | The target sent `Server-Timing` headers (`serverTiming` in the report). When one metric is at least 40% (`ServerTimingShareMin`) of the server's summed time, the title names it ("The server says db is 83% of its time"); otherwise it says the time is spread and names the largest part. The detail compares the server's own p50 with the service time brench measured: the difference is the network, anything in front of the app and the client. | Start with the named metric; add `--trace` to keep the trace ids of the slowest requests. |
| `traces` | info | A `--trace` run kept exemplars: the title names the slowest request's latency and trace id; the detail counts the slowest and failed requests kept. | Open the trace in your tracing UI (`--trace-url` makes it a link). |
| `connection-churn` | warning | At least 50 (`ChurnMinConns`) new connections and at least 4 (`ChurnFactor`) per concurrent sender (closed loop: connections; fixed rate: the peak in flight). | Check the target keeps connections alive (no `Connection: close`, idle timeout longer than the gap between requests). |
| `warm-up` | info, trust medium | No warmup, at least 5 seconds (`WarmupMinIntervals`), the first second's p50 or p99 at least 2x (`WarmupRatio`) the later seconds' median, and no later second reaching 80% (`WarmupRecurRatio`) of the first second's p99 (so a periodic stall is not mistaken for warm-up). | `--warmup 5s`. |
| `few-samples` | warning under 100 (trust low), info under 1,000 | p99 needs 100+ samples to differ from the max (`MinSamplesP99`), p99.9 needs 1,000+ (`MinSamplesP999`). | Run longer or faster. |
| `short-run` | info, trust medium | Under 10 s measured (`ShortRunSec`). | `-d 30s` for numbers to act on. |
| `cancelled` | info, trust medium | Stopped early. | |
| `closed-loop` | info | A closed-loop run: latency is service time only and queueing is hidden. | Rerun at a fixed rate around 70% of the rate reached (`--rate N`). |
| `insecure-tls` | info | The run used `-k/--insecure` against `https://` or `wss://`: certificate checks were off, so the result is not comparable with a verified run. | Trust the CA with `--cacert FILE` instead. |
| `resent` | info, warning at ≥ 1% (`ErrorPctWarning`) | Requests sent a second time after their kept-alive connection failed with the request written and no response byte (`resent` in the result; see below). | Check the target's keep-alive timeout, connection limits and resets. |
| `healthy` | info | No warning or critical finding. | |

All wording follows the run's protocol: requests, messages, handshakes, calls or round trips.

### Requests sent twice (resent)

Like Go's net/http (and most HTTP clients), brench sends a request again, once, when the kept-alive connection it was written on fails (closed or reset by the server) before any byte of the answer arrived, and the method may be replayed: `GET`, `HEAD`, `OPTIONS`, `TRACE`, or a request with an `Idempotency-Key`. A `POST` is never resent once its bytes may have reached the server. The second answer is the one counted, so the first failure is not in the error counts: a server that resets 4% of requests on kept-alive connections showed 0.18% "connection reset" in a measured run, the rest resent. brench's own HTTP/1.1 client counts these requests in the result's `resent` and the `resent` finding names them, so a server-side request count that is higher by that much is explained. Requests sent through net/http (HTTP/2, a proxy, `--max-conns`, `--no-keepalive`, `BRENCH_HTTP_CLIENT=nethttp`) are resent the same way but not counted. A retry on a connection the server had closed before the request was written (nothing reached it) is not counted either.

### -n with set-up steps

`-n N` counts iterations: N requests of a single-URL run, N passes of a sequence scenario, N picks of a weighted one. A virtual user's set-up (its `once: true` steps, such as a login) is not one of the N, in a closed loop as at a fixed rate (where set-ups run beside the schedule's slots): `-n 40` on a scenario with a login step and 4 workers sends 40 iterations plus 4 logins.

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
