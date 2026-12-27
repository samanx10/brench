# Coming from k6

k6 runs a JavaScript file; brench runs one command or a YAML file. Most k6 tests that hit HTTP endpoints with a load profile, thresholds, checks and CSV data move over without code. Tests that need real scripting logic do not, and this page says which.

k6 facts below are from the [k6 docs](https://grafana.com/docs/k6/latest/), checked in December 2026. brench commands were run against `scripts/target` with this commit.

## The same test, side by side

A ramp to 200 requests per second, held for a minute, with a p95 budget and a status check:

```javascript
// k6: script.js
import http from 'k6/http';
import { check } from 'k6';

export const options = {
  scenarios: {
    api: {
      executor: 'ramping-arrival-rate',
      startRate: 0, timeUnit: '1s', preAllocatedVUs: 50, maxVUs: 200,
      stages: [{ duration: '30s', target: 200 }, { duration: '1m', target: 200 }],
    },
  },
  thresholds: { http_req_duration: ['p(95)<200'], http_req_failed: ['rate<0.01'] },
};

export default function () {
  const res = http.get('https://api.example.com/items');
  check(res, { 'status is 200': (r) => r.status === 200 });
}
```

```bash
# brench: one command
brench https://api.example.com/items --stages 30s:200,1m:200 --max-in-flight 200 \
  --slo 'p95<200ms,error-rate<1%' --check status=200
```

Or as a file you keep in the repository:

```yaml
# brench.yaml
url: https://api.example.com/items
stages:
  - {durationSeconds: 30, rate: 200}
  - {durationSeconds: 60, rate: 200}
workers: 200                # the in-flight cap for a fixed-rate run (k6 maxVUs)
slo: "p95<200ms, error-rate<1%"
check:
  - status: 200
```

## Options and flags

| k6 | brench | Notes |
|---|---|---|
| `--vus 50` / `vus: 50` | `-c 50` | Closed loop: 50 connections, each waits for its answer. |
| `--duration 30s` | `-d 30s` | |
| `--iterations 1000` | `-n 1000` | |
| `--stage 30s:50` (VU stages) | `--stages 30s:50w` | Worker stages: the `w` suffix means connections, not a rate. |
| `constant-arrival-rate`, `rate: 200` | `--rate 200` | Open model, a fixed schedule. |
| `ramping-arrival-rate` stages | `--stages 30s:200,1m:200` | Rate stages: each stage moves linearly from the previous rate, like k6. |
| `preAllocatedVUs` / `maxVUs` | `--max-in-flight N` (or `-c N` with `--rate`) | Most requests open at once. Without it brench allows 1,000. |
| `dropped_iterations` | "dropped" in the report | Same idea: an arrival with no free slot is counted, not sent late. |
| `thresholds: {http_req_duration: ['p(95)<200']}` | `--slo 'p95<200ms'` | Also `p50`, `p90`, `p99`, `p999`, `avg`, `max`, `rps`, `error-rate`, `checks`. |
| `http_req_failed: ['rate<0.01']` | `--slo 'error-rate<1%'` | |
| `checks: ['rate>0.99']` | `--slo 'checks>99%'` | |
| `check(res, {...})` | `--check status=200`, `--check json=data.id`, `check:` in a file | A failed check is counted, not a failed request, as in k6. |
| `-e TOKEN=...` + `__ENV.TOKEN` | `${env:TOKEN}` in the config file | An unset variable stops the run before it starts. |
| `SharedArray` + papaparse over a CSV | `--data users.csv`, `{{.Data.email}}` | Modes: `sequential`, `random`, `unique`, `per-worker`. |
| `sleep(1)` between requests | `thinkTimeMs: 1000` on a scenario step | |
| `group()` / several requests per iteration | `scenario: {mode: sequence, steps: [...]}` | Per-step latency and errors in the report. |
| Response values reused (`res.json('token')`) | `extract: {token: token}`, then `{{.Vars.token}}` | JSON path, header, cookie or regex. |
| `--insecure-skip-tls-verify` | `-k` | |
| `--summary-export out.json` | `--json out.json` | brench's JSON is the full report ([schema](https://samanx10.github.io/brench/docs/reference/report-schema.md)). |
| `--out` (Prometheus, InfluxDB, ...) | `--prometheus`, `--otlp`, `--influx` | [Metrics export](https://samanx10.github.io/brench/docs/metrics.md). |
| `K6_WEB_DASHBOARD=true` | `brench serve` for a web UI, `--html` for a report file | |
| Exit code 99 when a threshold fails | Exit code 1 | 2 is a usage error, 3 a failed run. |
| `k6/ws`, `k6/websockets` | `brench ws` | [WebSocket](https://samanx10.github.io/brench/docs/websocket.md). |
| gRPC module | `brench grpc` | [gRPC](https://samanx10.github.io/brench/docs/grpc.md). |

## What brench does differently

- **Latency from the schedule.** With `--rate` or rate stages, brench measures each request from when it was due, not from when it was sent, so time spent waiting behind a slow request counts (coordinated omission). The report shows service time next to it, so you can see how much of the tail is queueing. k6's `http_req_duration` is sending + waiting + receiving of the request that was sent ([metrics reference](https://grafana.com/docs/k6/latest/using-k6/metrics/reference/)); its arrival-rate executors drop iterations instead of sending them late ([dropped iterations](https://grafana.com/docs/k6/latest/using-k6/scenarios/concepts/dropped-iterations/)).
- **Every request in the percentiles.** brench keeps an HDR histogram of every measured request, so p99.9 is real when there are enough requests, and the report says when there are not.
- **Warmup is excluded.** `--warmup 10s` sends load first and leaves it out of every number.
- **A versus test.** `brench vs A B` measures two targets in alternating rounds and tells you whether the difference is real (p-value and confidence interval). `brench gate` does the same as a CI check. In k6 you compare two summaries by eye.
- **A plain-English reading.** Every report ends with "What this means": failures, queueing, stalls, too few requests, and a next step.

## What brench does not do

Be honest with yourself before moving a test:

- **No scripting.** There is no JavaScript (or any language). Templates (`{{uuid}}`, `{{randInt 1 100}}`, `{{.Data.col}}`, `{{.Vars.x}}`), extract and checks cover data-driven HTTP flows; branching, loops and computed signatures do not exist.
- **No `setup()` / `teardown()` for the whole test.** Per virtual user there is one: a step with `once: true` (a login, an `initialize`) runs once for each user before its other steps and keeps its extracted values and cookies ([Config files](https://samanx10.github.io/brench/docs/config.md#step-fields)). There is no teardown.
- **One scenario per run.** k6 runs several named scenarios in parallel, each with its own executor. brench runs one load model per run (a weighted mix shares it).
- **Per-step thresholds look different.** k6 tags thresholds; brench filters an SLO check by step or status: `--slo 'p99{step=login}<300ms,error-rate{status=5xx}<1%'` ([Thresholds](https://samanx10.github.io/brench/docs/cli.md)). Per-step numbers are also in the report and in `-o csv:steps`.
- **`abortOnFail` is `--abort-on-fail`** (and `--abort-after D` for k6's `delayAbortEval`): the run stops once an SLO check has clearly failed, the report covers the part that ran, and the exit code is 1.
- **No browser testing, no extensions, no hosted cloud.**
- **The request debug dump** (`--http-debug`) is `brench probe URL` or `brench run --once`: one request (or one pass through the steps) with the request, the response, the timings, the extracted values and every check, secrets hidden ([CLI reference](https://samanx10.github.io/brench/docs/cli.md#brench-probe)). `--dry-run` prints the resolved plan without sending anything, and `--print-curl` prints each request as a curl command.

## Next

- [Recipes](https://samanx10.github.io/brench/docs/recipes.md) for the common tasks.
- [Config files](https://samanx10.github.io/brench/docs/config.md) for scenarios, extract, data and checks.
- [CI and load gates](https://samanx10.github.io/brench/docs/ci.md) to replace a k6 job in CI.
