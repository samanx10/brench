# Report schema v2

Every run produces one `FinalResult` (Go: `internal/models`). It is what `--json` writes, what `GET /api/tests/{id}/results` returns, what the history store keeps and what the UI and HTML report render. All times are milliseconds unless the name ends in `Sec`/`Seconds` or the field is `t`.

`schemaVersion: 2`. Runs saved by older builds have no `schemaVersion` (treat as 1): they have a cumulative `timeSeries` and sampled percentiles, and none of the v2 sections below.

## Top level

| Field | Type | Meaning |
|---|---|---|
| `schemaVersion` | int | 2 |
| `test` | Test | `{id, config: TestConfig (as run, defaults filled in), status, createdAt, startedAt?, endedAt?, error?}`; `status` is `completed`, `cancelled` or `failed` |
| `metrics` | MetricsSnapshot | final cumulative snapshot (same shape as the live WebSocket message) |
| `durationSec` | number | measured window only; warmup excluded |
| `warmupSec` | number? | warmup that ran but is not counted (omitted when 0) |
| `successRate` | number | % of requests that got a 2xx/3xx response and no error |
| `throughput` | number | achieved requests/s over the measured window |
| `targetRps` | number | constant-rate target, if any: the rate, or the scheduled average over the measured window for stages or a ramp that reaches into it |
| `latency` | LatencyStats | **the number users felt.** Constant-rate: from intended send time (corrected). Closed: service time |
| `serviceTime` | LatencyStats? | constant-rate only: actual send → response |
| `omission` | OmissionReport? | coordinated-omission explanation |
| `phases` | PhaseStats? | httptrace breakdown |
| `histogram` | HistogramBucket[] | log-spaced latency distribution of `latency` |
| `samples` | Sample[] | ≤ 5000 requests, uniform reservoir, for scatter plots |
| `steps` | StepStats[] | per scenario step |
| `statusCodes` | {code: count} | 0 = no HTTP response (network error) |
| `errors` | {category: count} | failed requests without a usable response, by [category](#error-categories). A 4xx/5xx response is a failure counted in `statusCodes`, not here |
| `intervals` | IntervalStat[] | one per second of the measured window, **not cumulative** |
| `timeSeries` | MetricsSnapshot[] | schema 1 only (kept so old history loads) |
| `environment` | Environment? | brench/Go version, OS, arch, CPUs, GOMAXPROCS. Never hostnames or IPs |
| `assertions` | AssertionResult? | `passed` + human `failures[]` |
| `slo` | SLOResult? | CLI runs with `--slo` or `test.config.slo` only (additive, schema 2): `{pass, spec, checks[]}`; each check `{metric, op, threshold, unit, actual, measured, pass}`. `metric` is one of `p50 p90 p95 p99 p999 avg min max` (unit `ms`, from `latency`), `error-rate success-rate` (`%` of `metrics.totalRequests`), `rps` (unit `rps`, = `throughput`), `requests failed dropped` (unit `""`, counts), `checks` (unit `%`: the share of all response-check evaluations in `checks[]` that passed; not measured, so failing, when the run has no checks; Sprint 12). `op` is `<`, `<=`, `>` or `>=`. `measured` is false when the run had no requests (`actual` is then 0 and the check fails). `spec` is the canonical form, e.g. `p99<200ms,error-rate<1%`. The API and web UI do not evaluate it yet. Sprint 16 (additive): a check may carry `step` (a scenario step name: its values come from that `steps[]` row) and `status` (`"503"` or a class `"5xx"`: for `error-rate` the share of requests with that status, for `requests`/`failed` their count); `spec` then writes them in braces, `p99{step=login}<200ms`, `error-rate{status=5xx}<0.1%`. `reason` (optional) says why a check was not measured when it is not "no requests", e.g. `no step named "logout" (steps: login, browse)` or `step "x" sent no request` |
| `aborted` | AbortInfo? | Sprint 16 (additive): set when `test.config.abortOnFail` (`--abort-on-fail`) stopped the run because an SLO check had clearly failed: `{check, actual, unit, atSeconds, requests, reason}`: the canonical check, its value then, seconds into the measured window, requests in the check's scope, and the sentence reports print. `test.status` is then `cancelled` and every number covers the part that ran; the CLI exits 1 |
| `checks` | CheckStat[]? | response checks (`test.config.check`, `scenario.steps[].check`; additive, Sprint 12), one per check in config order (the run's checks first in every step): `{step?, name, passes, fails, cut?, templateErrors?}` over the measured window. `cut` (additive, Sprint 17) counts the fails on a response whose body was longer than `MAX_RESPONSE_BODY_BYTES`, of which the check read only the first part (body and json checks); `templateErrors` (additive, Sprint 17) counts the fails where the check's own template failed while it ran (an index past the end of a list): such a check fails, it never compares its raw text. Both are part of `fails`. `step` is the step's name (absent for a single-URL run), `name` the check's label (`status is 2xx`, `json data.id exists`, or the check's own `name`). A request with no response fails every check. Checks never change `metrics`: a failed check is not a failed request. Distributed runs add the agents' counts check by check |
| `data` | DataReport[]? | the run's test-data sources (`test.config.data` first, then steps' own; additive, Sprint 12): `{step?, source, mode, rows, columns[], used?, exhausted?, note?}`. Never row values. `source` is the file name without its directory, the source's `name`, or `inline`; `used` counts rows taken (sequential and unique, warmup included; a wrapping source can exceed `rows`); `exhausted` is true when a unique or `onEnd: stop` source ran out, which ends the run early (status `completed`, the measured window ends then) and `note` says when. Distributed: `rows` and `used` add up over agents for dealt-out (sequential, unique) data |
| `baseline` | BaselineComparison? | CLI runs with `--baseline FILE` only (additive, schema 2); see [Baseline comparison](#baseline-comparison-baseline-in-a-run-result) |
| `controls` | ControlEvent[]? | live changes of the load while the run went (keys in `brench run`, `POST /api/tests/{id}/control`; additive, Sprint 16), in order: `{atSec, action, rate?, workers?, source?}`. `atSec` is seconds from the start of the measured window; `action` is `rate`, `workers`, `pause`, `resume` or `stop`; `rate` (constant-rate) or `workers` (closed loop) is the load from then on (absent for `pause` and `stop`; a `rate` or `workers` event while paused is the load the `resume` returns to, recorded when it was set); `source` is `keys` or `api`. Absent when the load was never changed |
| `segments` | LoadSegment[]? | the measured window split at those changes (additive, Sprint 16): `{index, fromSec, toSec, label, rate?, workers?, paused?, windows, requests, failed, dropped?, throughput, errorRate, latency?}`. Each segment is the whole 1 s windows between two changes; the window a change happened in mixes two loads and belongs to no segment (it still counts in every whole-run number). `label` is `rate N/s`, `workers N` or `paused`; `windows` is 0 for a load that lasted less than a window (nothing measured). `requests`, `failed` and `dropped` add up the segment's windows, `throughput` is requests over their length, `errorRate` a percentage, `latency` (LatencyStats; absent with no requests) comes from the merged per-window histograms. Absent without a `rate`, `workers`, `pause` or `resume` control; a run with segments mixes loads in its whole-run numbers (`targetRps` is then the average the live schedule asked for) |
| `exemplars` | Exemplar[]? | runs with `--trace` only (additive, Sprint 16): the trace ids of the slowest and the failed requests; see [Exemplars](#exemplars-exemplars-in-a-run-result) |
| `serverTiming` | ServerTimingReport? | present when the target sent `Server-Timing` headers (additive, Sprint 16); see [Server-Timing](#server-timing-servertiming-in-a-run-result) |
| `partial` | bool? | distributed runs only: true when one or more agents did not report; totals, throughput and percentiles cover only the agents that did |

## Findings (insights)

The plain-English reading of a run is not stored in the result: it is worked out from it, the same way, by the terminal report, the HTML report, the web UI (`insights` in `/api/tests/{id}/results`, `POST /api/insights`), `--md` and MCP `explain_result`. Each finding is `{id, severity, title, detail?, next?, trust?}`. `id` is a stable rule name, safe to match on: `no-requests`, `run-failed`, `errors`, `timeouts`, `assertions`, `slo`, `baseline`, `trend`, `partial`, `rate-missed`, `queueing`, `timer-jitter`, `client-bottleneck`, `littles-law`, `stall`, `tail`, `tail-cause`, `saturation`, `workers`, `capacity`, `connection-churn`, `server-timing`, `traces`, `few-samples`, `warm-up`, `short-run`, `cancelled`, `closed-loop`, `insecure-tls`, `healthy`. New ids are added within a schema version (Sprint 16 added `tail-cause`, `littles-law`, `capacity`, `timer-jitter`, `server-timing` and `traces`); what each one means and when it fires: [Reading results](https://samanx10.github.io/brench/docs/reading-results.md).

## TestConfig (`test.config`)

The run's configuration. The same object is a brench JSON/YAML config file, the body of `POST /api/tests`, `base` in a comparison and what each agent of a distributed run receives (with its share of the load). `test.config` holds it as run, after defaults were filled in. Files the CLI writes (`--json`, `--md`, `--share-dir`, `brench report`) and stored comparisons replace secret-looking header values (`Authorization`, `Cookie`, names containing `token`, `key`, `secret`, `auth`, `session`, `password`) with `[redacted]` and request bodies with `[redacted: N bytes]`. In URLs, userinfo becomes `redacted@` and secret-looking query values become `redacted` (`key`, `sig`, `pwd`, `pass`, `auth`, `code`, and names containing `token`, `secret`, `password`, `apikey`/`api_key`, `signature`, `credential`, `session`); a `code` that is a number of at most three digits (`/status?code=503`) is kept, since an OAuth or one-time code never is.

| Field | Default | Meaning |
|---|---|---|
| `name` | "" | free label shown in history and reports |
| `url` | required | target URL (ignored when `scenario.steps` is set) |
| `method` | `GET` | HTTP method |
| `headers` | {} | request headers |
| `body` | "" | request body |
| `durationSeconds` | 10 (CLI and API) | measured window, after warmup |
| `requests` | — | the run's `-n` count (additive, Sprint 17): the run ended after that many measured requests (iterations of a sequence scenario) and `durationSeconds` was only a cap (3600 for a closed-loop `-n` run). History and trends group runs by it ("closed loop, 10 workers, 500 requests"), not by the cap. A JSON config that carries it (a stored run sent again to the API) runs that many again; it is not a YAML config key (use `-n`). Runs stored before Sprint 17 do not have it |
| `workers` | 10 (CLI and API) | closed: concurrent workers; constant-rate: the default `maxInFlight` |
| `requestsPerSecond` | 0 | constant-rate: the arrival rate; closed: a throttle (0 = unlimited) |
| `rampUpSeconds` | 0 | closed: workers start gradually; constant-rate: the rate ramps from 0 |
| `timeoutSeconds` | 10 | per-request timeout |
| `executor` | rate > 0 ? `constant-rate` : `closed` | load model |
| `maxInFlight` | `workers` when given, else 1000 | constant-rate concurrency cap; arrivals beyond it are dropped iterations |
| `warmupSeconds` | 0 | load applied first and excluded from every number |
| `maxDialsPerSec` | 0 | new connections per second: 0 = the platform default (on Windows a burst of 50, then 500/s; elsewhere no limit), -1 = no limit, N = N/s. The wait counts in latency. A distributed run splits a set value across agents like the rate; unset, each agent uses its own platform default. CLI: `--max-dials-per-sec`, where 0 means no limit |
| `assertions` | — | SLO checks, below |
| `stages` | — | `[{durationSeconds, rate}]`: a staged constant-rate schedule, each stage moving linearly from the previous rate (0 first) to `rate` (additive, schema 2). `durationSeconds` must be their sum, `requestsPerSecond` the highest rate; no ramp-up or warmup. The result's `targetRps` is then the scheduled average over the measured window. CLI: `--stages 30s:100,1m:100`. Worker stages (additive, Sprint 11): `[{durationSeconds, workers}]` with `executor: closed`, `workers` the highest stage's workers and no `requestsPerSecond`; worker g runs while the linearly staged count is above g. All stages use one unit (rate or workers). CLI: `--stages 30s:10w,1m:50w,30s:0w` |
| `slo` | "" | service-level checks the CLI evaluates after the run, e.g. `p99<200ms,error-rate<1%,rps>1000` (same syntax as `--slo`, stored in canonical form); the outcome is the result's `slo`. The engine ignores it |
| `abortOnFail` | false | Sprint 16 (additive): stop the run once an `slo` check has clearly failed (`--abort-on-fail`); the result then has `aborted` |
| `abortAfterSeconds` | 0 (= 10) | Sprint 16 (additive): seconds of the measured window before `abortOnFail` may stop the run (`--abort-after`) |
| `tls` | — | client TLS (additive, schema 2): `{insecure, sni, minVersion, caFile, caPem, certFile, keyFile}`. `minVersion` is `1.0`, `1.1`, `1.2` (default) or `1.3`; `caPem` is inline PEM (at most 64 KiB). Stored results keep only the base name of `caFile`/`certFile`/`keyFile`, and `caPem` as `[redacted: N bytes, sha256 <16 hex>]` (Sprint 13; older stored runs are redacted on read); a config that sends this placeholder back is refused. In a config file the three file paths are relative to the file. The serve API, MCP and agents refuse the three file fields. CLI: `--cacert`, `--cert`, `--key`, `-k`, `--sni`, `--tls-min` (flags win over these) |
| `http` | — | `{version}`: `auto`/`""`, `1.1` or `2` (additive, schema 2). CLI: `--http1`, `--http2` |
| `connection` | — | `{proxy, resolve[], connectTo[], connectTimeoutMs, maxConns, disableKeepAlive}` (additive, schema 2). `resolve` entries are `host:port:address`, `connectTo` entries `host:port:host2:port2`; their destinations follow the private-address rule. `proxy` is a URL or `env`; stored results show its userinfo as `redacted@`. The API, MCP and agents accept a proxy URL (Sprint 13; before, they refused any proxy) and refuse `env`. Without `--allow-private` brench resolves targets itself and refuses private addresses before asking the proxy. `proxy`, `maxConns` and `disableKeepAlive` are HTTP only. CLI: `--proxy`, `--resolve`, `--connect-to`, `--connect-timeout`, `--max-conns`, `--disable-keepalive` |
| `scenario` | — | several steps, below (HTTP only) |
| `data` | — | test data (additive, Sprint 12): `{file?, format?, rows?, mode?, onEnd?, public?, name?, rowCount?, columns?}`. `mode` is `sequential` (default), `random`, `unique` or `per-worker`; `onEnd` (sequential) `wrap` (default) or `stop`; `format` `csv`, `tsv`, `json` or `text`. Templates read the row as `{{.Data.<column>}}`. Stored and shared configs keep only the file's base name, `rowCount` and `columns`: `rows` are dropped except the columns listed in `public`. The serve API, MCP and agents refuse `file` and take at most 10,000 inline `rows` (1 MiB; agents 12 MiB, from a controller that deals sequential and unique rows out per agent). HTTP only. CLI: `--data FILE`, `--data-mode` |
| `check` | — | response checks on every request (additive, Sprint 12): a list of `{name?, status?, header?, json?, contains?, notContains?, matches?, notMatches?, equals?, exists?, lt?, lte?, gt?, gte?, maxMs?}`, each naming one subject (`status`, `header`, `json`, the body, or `maxMs`). `status` takes `200`, `2xx`, `200,201` or `200-299` (a JSON number or list works too); `contains`, `notContains` and `equals` may hold templates; `equals: ""` wants the empty string (absent `equals` is no condition). The outcome is the result's `checks`. CLI: `--check KEY=VALUE` |
| `trace` | false | add a W3C `traceparent` header (random trace and span ids, sampled flag) to every HTTP request and gRPC call, and keep exemplars (additive, Sprint 16). CLI: `--trace` |
| `traceUrl` | "" | link template for exemplar trace ids, `{trace_id}` replaced by the id, e.g. `https://tempo.example/trace/{trace_id}`; implies `trace` (additive, Sprint 16). CLI: `--trace-url` |
| `arrival` | `uniform` | constant-rate arrival process (additive, Sprint 16): `uniform` (evenly spaced), `poisson` (exponential gaps at the same average rate) or `burst:N` (`burst` = `burst:10`: N arrivals at the same instant, every N/rate seconds). Follows ramps and stages. Latency counts from each arrival's intended time either way. CLI: `--arrival` |
| `arrivalSeed` | 0 | seed of a `poisson` process: the same seed and rate give the same arrivals. 0 = from `--seed`, else random; the CLI fills it in, so `test.config` records the seed used (additive, Sprint 16) |
| `protocol` | "" | `""`/`http`, `websocket` (`url` is `ws://` or `wss://`) or `grpc` (`url` is `host:port`) |
| `websocket` | — | WebSocket options, below |
| `grpc` | — | gRPC options, below |

Distributed runs split `requestsPerSecond`, `workers`, `maxInFlight` and `maxDialsPerSec` across agents (the first agents get the remainder).

**Assertions** `{maxP95Ms, maxP99Ms, maxP999Ms, maxAvgMs, maxErrorRate, minSuccessRate, minRps, requireStatus}`, all optional (0 = no check). Rates are percentages 0–100; latency limits apply to `latency` (corrected for constant-rate runs); `minRps` checks achieved throughput; `requireStatus` `{code: true}` fails the run when any response has another code or a network error happened. The result is `assertions` `{passed, failures[]}` with one plain sentence per failure.

**Scenario** `{name?, mode, cookies?, steps[]}`: `cookies: true` gives each virtual user a cookie jar (emptied every sequence iteration); `mode` is `weighted` (default: each iteration picks one step at random by `weight`; a step using `{{.Vars.x}}` that another step extracts waits until that step has run for the virtual user, see `skipped` in StepStats) or `sequence` (each iteration runs every step in order). At most 20 steps. **Step** `{name?, method, url, headers?, body?, weight?, extract?, extractor?, thinkTimeMs?, needsCookies?, data?, check?}`:

| Field | Default | Meaning |
|---|---|---|
| `name` | "METHOD path" | per-step label in `steps[]` |
| `weight` | 1 | weighted mode: relative weight |
| `extract` | {} | `{var: "data.token"}`: a JSON path (`items.0.id`), `header:NAME`, `cookie:NAME` or `regex:PATTERN`, available to later steps of the same iteration as `{{.Vars.var}}`. A path with a `*` segment (`items[*].id`, Sprint 12) gives a list of every match (`{{index .Vars.ids 0}}`, `{{randItem .Vars.ids}}`) |
| `data` | — | the step's own test data (TestConfig `data` fields): a row per execution of the step, joined to the run's row in `{{.Data}}` (the step's columns win) |
| `check` | — | response checks for this step, after the run's `check` |
| `extractor` | "" | legacy single dot path, stored as `{{.Prev.<path>}}` |
| `thinkTimeMs` | 0 | pause after the step (sequence mode) |
| `needsCookies` | none | weighted mode with `cookies: true`: cookie names the jar must hold before the step runs (additive, Sprint 10) |
| `once` | false | run the step once per virtual user, before its other steps (a login, an MCP `initialize`); weighted mode leaves it out of the pick, sequence mode runs it on the first iteration only. Measured under its own name (additive, Sprint 16) |

**WebSocket** `{mode?, message?, binary?, expect?}`: `mode` is `echo` (default: one connection per sender, each iteration sends `message` and waits for the next message), `connect` (each iteration is a full handshake, then close; `statusCodes` counts `101`) or `subscribe` (each of `workers` connections receives; one record per received message, from the previous message on that connection to this one, so `throughput` is messages per second and `latency` is the gap between messages; the first message on a connection is not counted). `expect` is text every reply must contain. `binary` sends binary frames.

**GRPC** `{method, data?, plaintext?, insecure?, protoset?, protoFiles?, importPaths?, descriptorSet?, connections?, streamMessages?, streamRate?}`: `method` is `package.Service/Method` (unary or streaming; the kind comes from the descriptor), `data` the request as protobuf JSON, `plaintext` h2c, `insecure` skips certificate checks, `protoset` a FileDescriptorSet file used instead of server reflection, `protoFiles`/`importPaths` `.proto` sources compiled in-process, `descriptorSet` an inline binary FileDescriptorSet (base64 in JSON; what a controller sends agents; dropped from stored reports, which also reduce `protoFiles` to file names and drop `importPaths`), `connections` HTTP/2 connections shared by the senders (default 1, max 64), `streamMessages` (client streaming: messages per call, default 10; server streaming: stop after N; bidi: reopen the stream after N round trips) and `streamRate` (client streaming: messages/s inside a call; bidi: round trips/s per stream, which turns the run into a constant-rate schedule of `streamRate` x workers). `headers` are sent as metadata.

**StreamStats** (`FinalResult.stream`, gRPC streaming runs only) `{kind, streams, messages, messagesPerSecond, firstMessage?, gap?, afterClose?}`: `kind` is `server-streaming`, `client-streaming` or `bidi-streaming`; `streams` measured calls (bidi: streams opened); `messages` received (server), sent (client) or round trips (bidi); `firstMessage` LatencyStats from the intended start to the first message and `gap` between consecutive messages of one stream (server streaming); `afterClose` half-close to the reply (client streaming). The main `latency` is the whole call for server and client streaming and one round trip for bidi. Added in Sprint 7, additive (schema stays v2).

**Where protocol configs are accepted.** `brench run -f`, `brench ws` and `brench grpc` take every field above. Configs that arrive over the network never name a local file: `POST /api/tests`, `POST /api/compare` (`base`) and a distributed run's agents refuse a config with `grpc.protoset` (400 / "agent refused the config"), so a remote caller cannot make brench read a file on the machine that runs the load; they accept WebSocket and gRPC with inline data (`websocket.message`, `grpc.data`, types by server reflection). The web UI has no WebSocket or gRPC fields yet. The MCP tools take HTTP configs only: `protocol`, `websocket` and `grpc` are unknown arguments there.

**Contract changes in Sprint 6** (all additive, schema stays v2; old reports and configs read the same): `Scenario.cookies`, the `header:`/`cookie:`/`regex:` extract sources and array indexes in JSON paths; `TestConfig.protocol`, `websocket`, `grpc`; `Environment.protocol`; new error categories for WebSocket and gRPC below.

For WebSocket and gRPC runs `statusCodes` is empty (except `connect` mode's `101` and the HTTP status of a refused upgrade), `phases` is absent, success means "no error", and `environment.protocol` names the protocol and mode (`websocket echo`, `websocket connect`, `websocket subscribe`, `grpc unary`).

## Error categories

`errors` (in a result, a step and a snapshot) counts failed requests by a short, stable category. Categories never contain addresses, ports or host names.

| Category | Meaning |
|---|---|
| `timeout` | no full response within `timeoutSeconds` |
| `connection refused` | the target refused the connection (on Windows also an overflowing accept queue; see `maxDialsPerSec`) |
| `connection reset` | the connection was reset during the request |
| `DNS failure` | the host name did not resolve |
| `TLS failure` | certificate verification or the TLS handshake failed |
| `blocked: private address` | the target resolved to a private address and private targets are not allowed |
| `network error: connection closed by server` | the server closed the connection before a full response (EOF) |
| `network error: <cause>` | any other transport error, the root cause only (at most 120 characters) |
| `cut off at end of run` | the request was still in flight when the drain grace after the measured window ran out; it was sent (late, its slot was backlogged) and is counted as a failure instead of vanishing |
| `grpc <Code>` | a gRPC call ended with that status code name, e.g. `grpc Unavailable`, `grpc DeadlineExceeded`, `grpc ResourceExhausted` |
| `websocket upgrade refused` | the server answered the upgrade with a non-101 status (counted in `statusCodes`) |
| `connection closed by server (close code N)` | the WebSocket peer sent a close frame |
| `message over the size limit` | a WebSocket reply was larger than the response size limit (1 MB by default) |
| `unexpected response` | a WebSocket reply did not contain `websocket.expect` |
| `invalid request` | the request could not be built (for example a template in a scenario step that did not render to a valid URL) |

A request that got a response is never in `errors`, whatever its status code: 4xx and 5xx are failures counted under `statusCodes` (code `0` there counts the requests listed here).

## Sections

**LatencyStats** `{count?, min, avg, stdDev?, p50, p90, p95, p99, p999?, max}` — from an HDR histogram over every request (3 significant digits). `max` is exact. `count`, `stdDev` and `p999` are omitted when 0.

**IntervalStat** `{t, requests, rps, ok, failed, p50Ms, p95Ms, p99Ms, maxMs, inFlight, dropped, workers?, heatBand0?, heat?}` — `t` is the window end in seconds since the measured window began. The last window can be shorter than a second (a run ended by `-n`): `t` is then its real end and `rps` is over its real length. `workers` (additive, Sprint 11) is the average number of closed-loop workers scheduled to run in the window, for worker stages only (summed across agents). In a distributed run counts add up across agents and the percentiles come from the agents' window histograms of that second merged (exact); only when an agent sent no window histograms is a second's percentile the worst agent's. `heat` (additive, Sprint 17) counts the window's requests by latency band from its histogram, every request: `heat[i]` is band `k = heatBand0 + i` (`heatBand0` absent means 0), which holds latencies in [10^(k/4), 10^((k+1)/4)) ms, 4 bands per decade (under 1 µs counts as 1 µs); the counts add up to `requests`. The web and HTML reports draw their latency heatmap from it. Absent for a window with no requests, in older reports and for a distributed second that could not be merged exactly.

**HistogramBucket** `{leMs, count}` — upper bound inclusive.

**Sample** `{t, latencyMs, status, step, ok?, error?}` — `t` = intended start, seconds into the measured window. `status` is the HTTP status, `0` when no response arrived and `-1` when the protocol has none (a WebSocket message or a gRPC call; `connect` mode keeps `101`). WebSocket and gRPC samples carry their outcome: `ok` (`true` succeeded, `false` failed) and, on a failure, `error` (the error category, as in `errors`, e.g. `grpc Unavailable`). HTTP samples have neither (read the outcome from `status`), and nor do WebSocket/gRPC samples saved before Sprint 8 (then the outcome is unknown). Added in Sprint 8, additive (schema stays v2).

**PhaseStats** `{dns, connect, tls, ttfb, transfer: LatencyStats, connReusePct, newConns}` — `ttfb` is request written → first response byte, `transfer` first byte → body read. DNS/connect/TLS are counted only for requests that opened a connection, so each phase's `count` says how many requests paid for it. Optional `tail` (TailCause, Sprint 16): `{fromMs, tail, typical}` where `tail` is the slowest ~1% (every request at or above `fromMs`; whole latency buckets about 9% wide, so `requests` may be a little over 1%) and `typical` the requests around the median (p40-p60), over requests that got a connection, at least 1,000 of them. Each is a PhaseShare `{requests, failed, newConns, latencyMs, queueMs, dnsMs, connectMs, tlsMs, ttfbMs, transferMs, otherMs}`: the group's mean time per part in ms (DNS, connect and TLS averaged over every request of the group), adding up to `latencyMs`; `queueMs` is intended → actual send (fixed rate only), `otherMs` the rest (waiting for a pooled connection, writing the request, a failure before any response). Absent when the two groups share a bucket. Distributed runs carry it only when every agent sent its buckets.

**OmissionReport**: the coordinated-omission explanation; fields and verdict rules are [below](#omission-omission-in-a-run-result).

**StepStats** `{name, requests, failed, latency, statusCodes, errors, skipped?, sessionRenewals?, extractMisses?}`. `extractMisses` (additive, Sprint 17) maps each of the step's extract variables that found nothing in some responses to how many: the variable then stayed unset (a later `{{.Vars.x}}` sent `<no value>`) or kept an earlier value (weighted scenarios); the dependent requests are still sent and counted. `sessionRenewals` (omitted when 0, additive) counts the times the step got `404` for the `Mcp-Session-Id` it sent, in a scenario with once steps: the MCP session had expired and that virtual user ran its once steps again. The 404s are counted as failed requests as usual; measured window only. `skipped` (weighted scenarios, omitted when 0) counts the times the step was picked before a value it uses (`{{.Vars.x}}` that another step extracts) was set for that virtual user; a ready step was sent instead. Skipped picks are not requests and not failures, and are counted in the measured window only. Additive in schema v2.

**MetricsSnapshot** (live over `WS /ws/tests/{id}` every ~500 ms, and `metrics` in a result) `{testId, status, phase?, elapsedSeconds, totalRequests, successfulRequests, failedRequests, requestsPerSecond, avgLatencyMs, p50LatencyMs, p90LatencyMs, p95LatencyMs, p99LatencyMs, p999LatencyMs, minLatencyMs, maxLatencyMs, activeWorkers, inFlight, droppedIterations, statusCodes, errors, interval?, timestamp}`. Totals and percentiles are cumulative since the measured window began; `requestsPerSecond` is the cumulative average (plot `interval.rps` instead); `phase` is `warmup` or `measure`; `interval` is the last closed 1 s window.

**Environment** `{brenchVersion, goVersion, os, arch, cpus, gomaxprocs, protocol?, agents?, insecureTls?, seed?, clientCpuPct?}` — the machine that generated the load. `brenchVersion` is the binary's version in results from `run`, `vs`, `llm`, `serve` and `mcp`. In a distributed run the top-level fields describe the controller and `agents` has one **AgentEnv** per agent: `{label, brenchVersion?, os?, arch?, cpus?, clockOffsetMs, rttMs, rate?, workers?, schedule?, requests, status, error?, clientCpuPct?}`. `schedule` (additive, Sprint 11) describes a staged share, e.g. `1/2 of stages 2s:500,1s:0 (slot 1 of every 2)` or `2 of 4 workers of stages ... (worker 1 of every 2)`; `rate` is then omitted and `workers` is the agent's own worker count. `label` is `"agent 1"`, `"agent 2"`, … (never a host name; an endpoint name inside `error` is replaced by the label). `clockOffsetMs` = agent clock minus controller clock and `rttMs` = controller to agent round trip, both from the shortest of 5 probes. `rate` and `workers` are that agent's share of the load, `requests` what it measured. `status` is the agent's run status, or `failed` when it did not connect or report (`error` says why, e.g. `did not connect`). `os`, `arch`, `cpus` are empty for an agent that sent no result. `insecureTls` (additive, Sprint 10) is `true` when `brench run -k/--insecure` turned certificate checks off for an `https://` or `wss://` target. `seed` (additive, Sprint 11) is the `--seed` the run used (a whole number up to 2^64-1); every worker's random choices repeat from it and the worker index. Absent for an unseeded run. `clientCpuPct` (additive, Sprint 13) is how busy brench's own process was during the measured window, 0-100: its CPU time (user + system) over the window's wall time times the CPUs it may use (`min(gomaxprocs, cpus)`; GOMAXPROCS follows a container's CPU limit). The whole process counts (runs sharing one `brench serve` add up). Absent when not measured: a failed run, a window under 0.5 s, a platform without process times, a value that rounds to 0, and the top level of a distributed run (the controller sends no load); each agent's own value is `agents[].clientCpuPct` (absent for older agents).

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
| `sequential` | VsSequential? | `--until-confident` only (additive, schema 2): the looks and why the comparison stopped |

**VsConfig** `{base: TestConfig, targetA, targetB, labelA, labelB, rounds, roundSeconds, alpha, minChange, untilConfident?, maxRounds?}` — defaults: `rounds` 6, `roundSeconds` 10, `alpha` 0.05, `minChange` 0.05 (5 %), labels `A`/`B`; with `untilConfident` true, `rounds` is the batch between looks and `maxRounds` (default 30, or `rounds` when larger; `rounds`–100) the most rounds per side. `maxRounds` without `untilConfident` is refused. `base` is the load both sides share; its `url` is empty and its `durationSeconds` = `roundSeconds`. Round 1 runs A then B, round 2 B then A, alternating (A,B,B,A,…). `base.warmupSeconds` runs once per side, before its first round.

**VsSide** `{label, target, result: FinalResult, rounds: RoundResult[]}` — `result` merges every finished round of that side exactly: latency and service-time HDR histograms are added (never averaged), counts, status codes and errors are summed, throughput = total requests / total measured seconds. A merged result **omits `samples`, `intervals`, `phases` and `omission`** rather than approximate them. **RoundResult** `{index, startedAt, throughput, errorRate (percent), latency: LatencyStats}` is one side's round.

**VsMetric** `{name, unit, lowerIsBetter, a, b, ratio, ciLow, ciHigh, p, significant, better, roundsA?, roundsB?}`:

- `a`, `b`: the metric from each side's merged result. `unit` is `ms`, `req/s` or `%`. Only `throughput` has `lowerIsBetter: false`.
- `roundsA`, `roundsB`: per-round values; each round is one observation (requests are never tested individually).
- `ratio` = median(B rounds) / median(A rounds), so **ratio = B/A**; `ciLow`/`ciHigh` is its bootstrap 95 % CI. When both medians are 0 the ratio and CI are 1; when only A's is 0 (typically `errorRate`) they are 0, meaning undefined.
- `p`: two-sided Mann–Whitney U over the rounds (1 when a side has no rounds).
- `significant`: `p < alpha`, the ratio moves by more than `minChange`, and the CI excludes 1. With A's median 0: `p < alpha` and at least 3 rounds per side.
- `better`: the side that is better on this metric, set only when `significant`.

**Verdict and winner rules**, in order:

1. No round finished on both sides: no winner, "No finished rounds yet.", or, when one side finished a round before an interruption, "No round finished on both sides yet: fast (A) finished 1, slow (B) none, so nothing is compared." A side with no requests keeps its numeric fields in the JSON (its `errorRate` is 100, as for any round with no requests), but the terminal, Markdown and web reports show its metrics as n/a, and a round only one side finished is marked "partial".
2. Either side's merged error rate is above 5 %, or `errorRate` differs significantly: no winner, e.g. "No winner: slow failed 100% of requests (fast 0%); latency of failed requests is not comparable."
3. Fewer than 3 rounds per side: no winner, "Not enough rounds to compare: …".
4. The headline metric is `p99`; if it is not significant, `throughput`, then `p50`. If none is significant: no winner, "No significant difference between A and B at p99 (…)", plus a note when the round count cannot reach `p < alpha` (with 3 rounds the smallest possible p is 0.1).
5. If significant headline metrics disagree: no winner, "Mixed result: …".
6. Otherwise `winner` = that metric's `better`, e.g. "fast is 2.9x faster than slow at p99 (95% CI 1.32x–7.1x, p = 0.015)."
7. `status` `failed`: no winner, "The comparison failed: …".

**Sequential comparisons** (`untilConfident`). **VsSequential** `{batch, maxRounds, roundsUsed, looks, looksPlanned, spending, nominalAlpha, stopped, reason, schedule: VsLook[], ciLow?, ciHigh?}`; **VsLook** `{rounds, alpha}`. A look is taken after every `batch` rounds per side, the last at `maxRounds`. Look k tests p99 (the decision metric) at `schedule[k].alpha` = alpha(t_k) − alpha(t_k−1) with alpha(t) = `alpha` × ln(1 + (e − 1) t) and t = rounds / `maxRounds` (`spending` `"pocock"`); the looks' alphas add up to `alpha`, so the chance of naming a difference when there is none stays at most `alpha` however many looks are taken. `stopped`: `difference` (p99 `significant` at the look's alpha), `equivalent` (the bootstrap CI of the p99 median ratio at level 1 − 2 × `nominalAlpha`, `ciLow`–`ciHigh`, lies inside [1/(1 + `minChange`), 1 + `minChange`]), `max-rounds` (the last look did neither) or `interrupted`. `nominalAlpha` is the alpha of the last look taken; an interrupted comparison is analysed as the next planned look (which then never happens). Every `metrics[].significant` is computed at `nominalAlpha`, and `winner` comes from p99 alone (rules 1–3 and 7 below still apply); the verdict ends with `reason`, e.g. "Stopped after 12 rounds per side (look 2 of 5): the p99 difference was clear (p = 0.0020, below this look's alpha 0.011)."

**WebSocket** `WS /ws/compare/{id}` sends `{"type":"progress","progress":{id, status, round, rounds, side, label?, step, steps, look?, looks?, snapshot?}}` every 500 ms while running (`round` is 1-based, 0 before the first; `side` is `"a"`, `"b"` or `""` between runs; `step` = side-rounds finished out of `steps` = 2 × rounds; `snapshot` = the running round's MetricsSnapshot; with `untilConfident`, `rounds` is `maxRounds`, `look` the next look and `looks` how many are planned), then one `{"type":"result","comparison":{…}}` with the full Comparison, then closes. For a finished comparison only the `result` frame is sent.

## LLMRun (`brench llm`)

Written by `brench llm --json` and the MCP tool `benchmark_llm`, served at `GET /api/llm/{id}` (`status` `running` while in progress); `GET /api/llm` returns `{runs, total}`, newest first. Stored in `llm-runs.json` next to the run history. API keys are never stored.

| Field | Type | Notes |
|---|---|---|
| `schemaVersion`, `id`, `name?`, `createdAt`, `status` | | `completed`, `cancelled` (finished levels kept), `failed`, `running` |
| `config` | LLMConfig | `{baseUrl, model, prompt?, promptSet?, maxTokens, concurrency[], durationSeconds, requestsPerLevel?, timeoutSeconds, temperature, slo?, sloAttainment?}` (`slo`: per-request goodput checks in canonical form, e.g. `ttft<500ms,itl<50ms`; `sloAttainment`: percent of good requests a level needs, default 99 with `slo`); defaults: concurrency `[1]`, 30 s per level unless `requestsPerLevel` is set, `maxTokens` 256, `timeoutSeconds` 120, prompt set `medium` |
| `levels` | LLMLevel[] | one per concurrency level, in sweep order |
| `goodput` | LLMGoodput? | with `config.slo` only: `{spec, attainment, bestConcurrency, bestGoodPerSec?, peakGoodPerSec?, peakConcurrency?}`; `bestConcurrency` is the highest level that met the SLO (0: none), `peak*` the level with the most good requests per second, met or not |
| `verdict` | string | one sentence; names the knee (the last level before the first one that gains less than 10 % tok/s) |
| `environment` | Environment? | |
| `error` | string? | |

**LLMLevel** `{concurrency, requests, failed, ttft, itl, e2e, outputTokensPerSec, perStreamTokensPerSec, promptTokens, outputTokens, tokensEstimated, chunks, wallSeconds, statusCodes, errors?, good?, goodPct?, goodPerSec?, goodTokensPerSec?, meetsSlo?}`:

- `ttft`: request sent to the first chunk with content (role-only chunks do not count). `itl`: gap between consecutive content chunks. `e2e`: request sent to the end of the stream. LatencyStats in ms over successful requests.
- `perStreamTokensPerSec`: LatencyStats of (tokens − 1) / (e2e − ttft) per request: the tokens after the first one over the time they took (tok/s, not ms).
- `outputTokensPerSec` = `outputTokens` / `wallSeconds`; `wallSeconds` is the level's wall time from its start to the last stream finished, in seconds with microsecond precision.
- `outputTokens`, `promptTokens`: from the server's usage field; without it content chunks are counted (prompt ≈ characters / 4) and `tokensEstimated` is true.
- `chunks`: content chunks of successful requests. When `chunks` < `outputTokens` the server sends several tokens per chunk and `itl` is a per-chunk gap.
- With `config.slo`: `good` (requests that succeeded and met every check: `ttft` per request, `itl` as the request's mean gap between chunks, `e2e`), `goodPct` (of `requests`), `goodPerSec` and `goodTokensPerSec` (over `wallSeconds`), `meetsSlo` (`goodPct` ≥ `sloAttainment`).
- `errors`: failures by kind: `http NNN`, `stream cut`, `stream error`, `bad chunk`, `timeout`, `connection refused`, `private address blocked`, `no tokens`. Failed requests are excluded from latency and token figures; a user stop is not a failure.

## Baseline comparison (`baseline` in a run result)

Written by `brench run --baseline FILE` (and `run --agents`); produced by `internal/baseline`. A file saved with `--save-baseline` is a [gate baseline file](#gate-report-brench-gate---json) with one run and no `baseline` block of its own.

**BaselineComparison** `{source, ref?, runs, method, confidence, alpha, failOn?, metrics[], regressed, notes[]?}`. `source` is the baseline file's base name (never a full path). `runs` is how many baseline runs were compared (their values are medians, their per-second windows pooled). `method` is `windows` when every metric was tested over per-second windows (at least 5 with requests on each side), else `percentiles` (deltas only). `confidence` is `medium` for `windows` (the runs were measured at different times, so drift is not excluded) and `low` for `percentiles`. `alpha` is 0.05. `failOn` is the normalised `--fail-on-regression` value, e.g. `p99:10%,rps:-5%,errorRate:1pp`. `regressed` is true when a metric in `failOn` has status `regression`; the run then exits 1. `notes` are plain sentences (method caveat, load differences, several baseline runs).

**BaselineMetric** `{name, unit, lowerIsBetter, baseline, current, change, p?, pAdjusted?, ciLow?, ciHigh?, significant, threshold?, status}`, one each for `p50`, `p95`, `p99` (unit `ms`, from `latency`), `rps` (`req/s`, = `throughput`) and `errorRate` (`%` of `metrics.totalRequests`). `change` is `current/baseline − 1` (0.12 = 12% higher; 0 when the baseline is 0), and for `errorRate` the difference in percentage points. `p` is a two-sided Mann–Whitney U p-value over the per-second values of both sides, `pAdjusted` its Holm–Bonferroni adjustment over the tested metrics; both absent when the metric was not tested. `ciLow`/`ciHigh` bound the median per-second ratio current/baseline (bootstrap 95%; not for `errorRate`). `significant` is `pAdjusted < alpha`. `threshold` is the tolerated worsening from `failOn` (a fraction, or points for `errorRate`). `status`: `regression` (worse than `threshold`, and significant or not tested), `worse` / `better` (significant), `unchanged` (tested, not significant) or `untested`.

## Trend (`brench history trend`)

Written by `brench history trend -o json` and `GET /api/trends?target=...`; produced by `internal/trend`. A separate document, not part of a run result; additive like the rest.

**Trend** `{kind: "brench.trend", version: 1, target, name?, metric, unit, lowerIsBetter, shape, points[], comparable, otherShapes[]?, streak, streakDirection?, since?, sinceId?, sinceChange?, reading, notes[]?}`. `target` is the group key: method and URL (with `websocket ` or `grpc ` in front for those protocols, a gRPC method after the address, ` (scenario, N steps)` after a scenario's first step URL), with a login and secret query values replaced by `redacted`. `name` is the latest run's name. `metric` is `p50`, `p95`, `p99` (unit `ms`), `rps` (`req/s`) or `errors` (`%` of requests that failed); `lowerIsBetter` is false only for `rps`. `shape` is the latest run's load shape in words (`closed loop, 4 workers, 6s`, `constant rate 200/s, 10 workers, 30s, 3 stages`); only points with this shape are compared, and `comparable` counts them. `otherShapes` names the shapes of the other listed points. `streak` is how many steps in a row, ending at the latest point, went in `streakDirection` (`worse` or `better`; 0 and absent when the last step was flat); `since`/`sinceId` are the time and id of the run the streak started from and `sinceChange` the change from it to the latest run. `reading` is one plain-English sentence; `notes` are caveats (other shapes, the test's confidence).

**Point** `{id, name?, createdAt, value, shape, comparable, change?, direction?, status?, p?}`, oldest first, one per completed run of the target (at most `last`). `value` is the whole-run value of the metric (`latency.p50`/`p95`/`p99`, `throughput`, or `100 × failedRequests / totalRequests`). `change` is against the previous comparable point: `value/previous − 1` (0 when the previous is 0), or the difference in percentage points for `errors`; absent on the first comparable point and on other shapes. `direction` is `worse`, `better` or `flat` (a change under 1%, or 0.01 points for errors). `status` and `p` come from a [baseline comparison](#baseline-comparison-baseline-in-a-run-result) of the run against the previous comparable one: `worse` / `better` (significant), `unchanged` (tested, not significant) or `untested` (fewer than 5 per-second windows with requests on a side); `p` is the Holm-adjusted p-value, absent when untested.

**Targets** (`GET /api/trends`, `brench history trend -o json` without a target) `{kind: "brench.trend.targets", version: 1, targets: [{target, name?, runs, shapes, latest, latestId}]}`: one entry per target with completed runs, the most recently run first; `shapes` counts its distinct load shapes.

## Exemplars (`exemplars` in a run result)

Written when `test.config.trace` is on (additive, Sprint 16). Each request carried `traceparent: 00-<traceId>-<spanId>-01`; brench keeps the 10 slowest requests (by `latency`, from the intended start) and up to 10 failed ones (a 4xx/5xx response or no response), slowest first. **Exemplar** `{traceId, spanId, kind, t, latencyMs, status, error?, step?}`: `traceId` 32 hex digits, `spanId` 16 (brench's own client span, the parent of the server's spans); `kind` is `slowest` or `failed` (a failed request that is also among the slowest is listed once, as `slowest`); `t` seconds into the measured window; `status` the HTTP status (0: no response; -1 for gRPC); `error` the error category. A distributed run keeps the slowest and failed of all agents. The ids are random and say nothing about the machine or the user.

## Server-Timing (`serverTiming` in a run result)

Present when at least one measured response carried a `Server-Timing` header (additive, Sprint 16; [W3C Server Timing](https://www.w3.org/TR/server-timing/)). brench reads at most 2 KiB and 16 entries of the header per response, and at most 16 metric names per run (`dropped` counts entries of later names). **ServerTimingReport** `{responses, total, totalFrom, metrics[], dropped?}`: `responses` is how many responses carried the header; `total` (LatencyStats, ms) is the server's own time per response, from its `total` metric when it sends one (`totalFrom: "total"`), else the sum of the response's `dur` values (`totalFrom: "sum"`). **ServerTimingMetric** `{name, count, dur, sharePct, p99SharePct?, desc?}`, sorted by `sharePct`: `count` entries seen, `dur` (LatencyStats, ms) over the entries that had a `dur` (`dur.count` of them), `sharePct` the metric's summed `dur` over the summed `total` (0–100), `p99SharePct` its p99 over the total's p99 (a comparison of two percentiles, not a breakdown of one request), `desc` counts of `desc` values (at most 8 per metric; a value longer than 32 characters or one with `.`, `:`, `/` or `@`, which may name a host or a path, counts as `other`).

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
| `options` | object | `{alpha, maxRegression, maxErrorIncrease, maxNoise, gatedMetrics}` actually used. The CLI default for `maxRegression` is 0.10 interleaved and 0.25 sequential; `gatedMetrics` defaults to `["p50", "throughput", "errorRate"]` (`--metrics`). |
| `mode` | string | `interleaved` (baseline and current measured side by side in paired rounds) or `sequential` (baseline files or runs measured at another time) |
| `baselineRuns`, `currentRuns` | int | runs per side (paired rounds in interleaved mode) |
| `target`, `baselineTarget` | string | current URL; baseline URL (interleaved only) |
| `metrics` | Metric[] | `p50`, `p95`, `p99`, `throughput`, `errorRate` |
| `regressed` | bool | any gated metric has status `regression` |
| `noise` | number | coefficient of variation of p50: of the per-round ratios current/baseline (interleaved), or the larger of the two sides' per-run values (sequential) |
| `noisy` | bool | nothing regressed but `noise` > `maxNoise` |
| `status` | string | `pass`, `fail` or `noisy` (exit 0, or 1 with `--fail-on-noise`) |
| `verdict` | string | one sentence; starts "Too noisy to judge" when `noisy` |
| `warnings` | string[] | e.g. different load settings on the two sides; every sequential report carries the drift warning |

**Metric** `{name, unit, lowerIsBetter, baseline, current, ratio, ciLow, ciHigh, delta, p, adjustedP, gated, significant, status, baselineRuns, currentRuns}`. `gated` says whether the metric can fail the gate (in `options.gatedMetrics`). `adjustedP` is the Holm–Bonferroni adjusted p across the gated metrics (equal to `p` for a metric that is not gated); `significant` is `adjustedP < alpha`. `baseline`/`current` are medians of the per-run values listed in `baselineRuns`/`currentRuns`. Interleaved: `ratio` is the median of the per-round ratios current/baseline, `ciLow`/`ciHigh` its bootstrap 95 % CI, `p` the exact two-sided Wilcoxon signed-rank test on the log ratios (n pairs give the smallest p of 2/2^n; after the Holm correction over k gated metrics the smallest must beat alpha/k, so the default three need at least 7 rounds). Sequential: `ratio` = current/baseline medians and `p` is Mann–Whitney U. `errorRate` is judged on percentage points (`delta`) against `maxErrorIncrease`. `status` is `regression`, `improvement`, `unchanged`, `too-few-runs` or `not-gated` (measured and reported, cannot fail the gate; a warning says when it would have failed on its own); a regression needs `adjustedP < alpha` and a change beyond the threshold in the worse direction.
