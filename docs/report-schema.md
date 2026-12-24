

**Environment** `{brenchVersion, goVersion, os, arch, cpus, gomaxprocs, agents?}` — the machine that generated the load. `brenchVersion` is the binary's version in results from `run`, `vs`, `llm`, `serve` and `mcp`. In a distributed run the top-level fields describe the controller and `agents` has one **AgentEnv** per agent: `{label, brenchVersion?, os?, arch?, cpus?, clockOffsetMs, rttMs, rate?, workers?, requests, status, error?}`. `label` is `"agent 1"`, `"agent 2"`, … (never a host name; an endpoint name inside `error` is replaced by the label). `clockOffsetMs` = agent clock minus controller clock and `rttMs` = controller to agent round trip, both from the shortest of 5 probes. `rate` and `workers` are that agent's share of the load, `requests` what it measured. `status` is the agent's run status, or `failed` when it did not connect or report (`error` says why, e.g. `did not connect`). `os`, `arch`, `cpus` are empty for an agent that sent no result.

## Comparison (`brench vs`)

Written by `brench vs --json` and the MCP tool `compare_targets`, served at `GET /api/compare/{id}` (live while running, then stored in `compares.json` next to the run history). `GET /api/compare` returns `{comparisons, total, limit, offset}` with each side's `result.histogram` removed.

| Field | Type | Notes |
|---|---|---|
| `schemaVersion` | int | 2 |
| `id`, `name?`, `createdAt` | | `name` = the shared config's name |
| `status` | string | test lifecycle: `running`, `completed`, `cancelled` (finished rounds kept, the interrupted round discarded), `failed` |
| `config` | VsConfig | normalized, secrets redacted |
| `a`, `b` | VsSide | one per target |
| `metrics` | VsMetric[] | `p50`, `p95`, `p99`, `p999`, `throughput`, `errorRate`, in that order |
| `verdict` | string | one plain sentence (rules below) |
| `winner` | string | `"a"`, `"b"` or `""` (no winner) |
| `environment` | Environment? | the machine both sides were measured from |
| `error` | string? | set when `status` is `failed` |

**VsConfig** `{base: TestConfig, targetA, targetB, labelA, labelB, rounds, roundSeconds, alpha, minChange}` — defaults: `rounds` 6, `roundSeconds` 10, `alpha` 0.05, `minChange` 0.05 (5 %), labels `A`/`B`. `base` is the load both sides share; its `url` is empty and its `durationSeconds` = `roundSeconds`. Round 1 runs A then B, round 2 B then A, alternating (A,B,B,A,…). `base.warmupSeconds` runs once per side, before its first round.

**VsSide** `{label, target, result: FinalResult, rounds: RoundResult[]}` — `result` merges every finished round of that side exactly: latency and service-time HDR histograms are added (never averaged), counts, status codes and errors are summed, throughput = total requests / total measured seconds. A merged result **omits `samples`, `intervals`, `phases` and `omission`** rather than approximate them. **RoundResult** `{index, startedAt, throughput, errorRate (percent), latency: LatencyStats}` is one side's round.

**VsMetric** `{name, unit, lowerIsBetter, a, b, ratio, ciLow, ciHigh, p, significant, better, roundsA?, roundsB?}`:

- `a`, `b`: the metric from each side's merged result. `unit` is `ms`, `req/s` or `%`. Only `throughput` has `lowerIsBetter: false`.
- `roundsA`, `roundsB`: per-round values; each round is one observation (requests are never tested individually).
- `ratio` = median(B rounds) / median(A rounds), so **ratio = B/A**; `ciLow`/`ciHigh` is its bootstrap 95 % CI. When both medians are 0 the ratio and CI are 1; when only A's is 0 (typically `errorRate`) they are 0, meaning undefined.
- `p`: two-sided Mann–Whitney U over the rounds (1 when a side has no rounds).
- `significant`: `p < alpha`, the ratio moves by more than `minChange`, and the CI excludes 1. With A's median 0: `p < alpha` and at least 3 rounds per side.
- `better`: the side that is better on this metric, set only when `significant`.

**Verdict and winner rules**, in order:

1. No finished rounds: no winner, "No finished rounds yet."
2. Either side's merged error rate is above 5 %, or `errorRate` differs significantly: no winner, e.g. "No winner: slow failed 100% of requests (fast 0%); latency of failed requests is not comparable."
3. Fewer than 3 rounds per side: no winner, "Not enough rounds to compare: …".
4. The headline metric is `p99`; if it is not significant, `throughput`, then `p50`. If none is significant: no winner, "No significant difference between A and B at p99 (…)", plus a note when the round count cannot reach `p < alpha` (with 3 rounds the smallest possible p is 0.1).
5. If significant headline metrics disagree: no winner, "Mixed result: …".
6. Otherwise `winner` = that metric's `better`, e.g. "fast is 2.9x faster than slow at p99 (95% CI 1.32x–7.1x, p = 0.015)."
7. `status` `failed`: no winner, "The comparison failed: …".

**WebSocket** `WS /ws/compare/{id}` sends `{"type":"progress","progress":{id, status, round, rounds, side, label?, step, steps, snapshot?}}` every 500 ms while running (`round` is 1-based, 0 before the first; `side` is `"a"`, `"b"` or `""` between runs; `step` = side-rounds finished out of `steps` = 2 × rounds; `snapshot` = the running round's MetricsSnapshot), then one `{"type":"result","comparison":{…}}` with the full Comparison, then closes. For a finished comparison only the `result` frame is sent.

## LLMRun (`brench llm`)

Written by `brench llm --json` and the MCP tool `benchmark_llm`, served at `GET /api/llm/{id}` (`status` `running` while in progress); `GET /api/llm` returns `{runs, total}`, newest first. Stored in `llm-runs.json` next to the run history. API keys are never stored.

| Field | Type | Notes |
|---|---|---|
| `schemaVersion`, `id`, `name?`, `createdAt`, `status` | | `completed`, `cancelled` (finished levels kept), `failed`, `running` |
| `config` | LLMConfig | `{baseUrl, model, prompt?, promptSet?, maxTokens, concurrency[], durationSeconds, requestsPerLevel?, timeoutSeconds, temperature}`; defaults: concurrency `[1]`, 30 s per level unless `requestsPerLevel` is set, `maxTokens` 256, `timeoutSeconds` 120, prompt set `medium` |
| `levels` | LLMLevel[] | one per concurrency level, in sweep order |
| `verdict` | string | one sentence; names the knee (the last level before the first one that gains less than 10 % tok/s) |
| `environment` | Environment? | |
| `error` | string? | |

**LLMLevel** `{concurrency, requests, failed, ttft, itl, e2e, outputTokensPerSec, perStreamTokensPerSec, promptTokens, outputTokens, tokensEstimated, chunks, wallSeconds, statusCodes, errors?}`:

- `ttft`: request sent to the first chunk with content (role-only chunks do not count). `itl`: gap between consecutive content chunks. `e2e`: request sent to the end of the stream. LatencyStats in ms over successful requests.
- `perStreamTokensPerSec`: LatencyStats of tokens / (e2e − ttft) per request (tok/s, not ms).
- `outputTokensPerSec` = `outputTokens` / `wallSeconds`; `wallSeconds` is the level's wall time from its start to the last stream finished.
- `outputTokens`, `promptTokens`: from the server's usage field; without it content chunks are counted (prompt ≈ characters / 4) and `tokensEstimated` is true.
- `chunks`: content chunks of successful requests. When `chunks` < `outputTokens` the server sends several tokens per chunk and `itl` is a per-chunk gap.
- `errors`: failures by kind: `http NNN`, `stream cut`, `stream error`, `bad chunk`, `timeout`, `connection refused`, `private address blocked`, `no tokens`. Failed requests are excluded from latency and token figures; a user stop is not a failure.

## Omission (`omission` in a run result)

**OmissionReport** `{executor, corrected, serviceP99Ms, correctedP99Ms, hiddenP99Ms, maxQueueDelayMs, lateStartsPct, droppedIterations, verdict}`. `corrected` is true for constant-rate runs, where latency is measured from each request's intended send time. `serviceP99Ms` is service time p99, from the actual send to the full response (measured in the client, so it also holds connection setup and any time the load generator was not scheduled). It is **not** an estimate of what a closed-loop tool would report: a closed-loop tool sends fewer requests while the target is slow and typically reports a lower p99 than both numbers. `hiddenP99Ms` = `correctedP99Ms` − `serviceP99Ms`. `lateStartsPct` counts requests that started more than 1 ms after their slot.

**Verdict rules**, in order (the first that matches wins; "the gap" is `correctedP99Ms − serviceP99Ms`, significant when it is over 1 ms and over 10 % of service p99):

1. No completed requests: "nothing to judge".
2. Closed-loop run (`corrected` false): latency is service time only and queueing is hidden; suggests setting a rate.
3. Significant gap, but no request waited for a free sender: the gap is the load generator starting requests late (timer and scheduler jitter), not queueing at the target.
4. Significant gap with requests waiting for a sender: users waited N× the service-time p99 because requests queued before they could be sent.
5. Gap within 10 %, service p99 ≥ 5× service p50 (and more than 1 ms apart), and time-to-first-byte p99 under half of service p99: the slow requests' time was spent in the load generator (connection setup, or no CPU), not at the target.
6. Gap within 10 % and service p99 ≥ 5× service p50 (time to first byte carries the tail): the target stalled, and requests likely queued inside it.
7. Gap within 10 %, but requests waited for a free sender or some were dropped: "though some requests had to wait for a free sender".
8. Otherwise: **"No hidden queueing"**: the gap is within 10 %, no request waited for a free sender, nothing was dropped and the target did not stall.

When `droppedIterations` > 0 a sentence with the count is appended. The terminal, Markdown, HTML and web reports show the "No hidden queueing" headline only when the verdict starts with it; otherwise they show service time ("send to response") next to the corrected p99 and print the verdict.

## Gate report (`brench gate --json`)

Not part of the run schema and not versioned with it; produced by `internal/gate`.

| Field | Type | Meaning |
|---|---|---|
| `options` | object | `{alpha, maxRegression, maxErrorIncrease, maxNoise}` actually used. The CLI default for `maxRegression` is 0.10 interleaved and 0.25 sequential. |
| `mode` | string | `interleaved` (baseline and current measured side by side in paired rounds) or `sequential` (baseline files or runs measured at another time) |
| `baselineRuns`, `currentRuns` | int | runs per side (paired rounds in interleaved mode) |
| `target`, `baselineTarget` | string | current URL; baseline URL (interleaved only) |
| `metrics` | Metric[] | `p50`, `p95`, `p99`, `throughput`, `errorRate` |
| `regressed` | bool | any metric has status `regression` |
| `noise` | number | coefficient of variation of p50: of the per-round ratios current/baseline (interleaved), or the larger of the two sides' per-run values (sequential) |
| `noisy` | bool | nothing regressed but `noise` > `maxNoise` |
| `status` | string | `pass`, `fail` or `noisy` (exit 0, or 1 with `--fail-on-noise`) |
| `verdict` | string | one sentence; starts "Too noisy to judge" when `noisy` |
| `warnings` | string[] | e.g. different load settings on the two sides; every sequential report carries the drift warning |

**Metric** `{name, unit, lowerIsBetter, baseline, current, ratio, ciLow, ciHigh, delta, p, significant, status, baselineRuns, currentRuns}`. `baseline`/`current` are medians of the per-run values listed in `baselineRuns`/`currentRuns`. Interleaved: `ratio` is the median of the per-round ratios current/baseline, `ciLow`/`ciHigh` its bootstrap 95 % CI, `p` the exact two-sided Wilcoxon signed-rank test on the log ratios (6 pairs give the smallest p of 0.031, so fewer than 6 rounds can never be significant). Sequential: `ratio` = current/baseline medians and `p` is Mann–Whitney U. `errorRate` is judged on percentage points (`delta`) against `maxErrorIncrease`. `status` is `regression`, `improvement`, `unchanged` or `too-few-runs`; a regression needs `p < alpha` and a change beyond the threshold in the worse direction.
