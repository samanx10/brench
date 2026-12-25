# Config files

Put a run in a YAML or JSON file: the request, the load model, pass or fail assertions and multi-step scenarios.

## A first config file

The request and the load model can go in a file as well as on the command line, and files add assertions and scenarios, which have no flags. The TLS and connection flags (`--cacert`, `--cert`, `-k`, `--http2`, `--proxy`, `--resolve`, ...) and `-n`, `--seed` and the output flags are command-line only: they describe this machine, not the test. See the [CLI reference](cli.md).

```yaml
# bench.yaml
name: checkout-api
url: https://staging.example.com/api/checkout
method: POST
headers:
  Content-Type: application/json
body: '{"cart": 42}'
requestsPerSecond: 500        # constant-rate executor
maxInFlight: 500
warmupSeconds: 5
durationSeconds: 60
timeoutSeconds: 5
assertions:
  maxP99Ms: 250
  maxP999Ms: 800
  maxErrorRate: 0.5           # percent
  minRps: 480
```

```bash
brench run -f bench.yaml --json result.json
brench run -f bench.yaml -d 10s     # a flag overrides the file
```

A file ending in `.json` is read as JSON; any other extension as YAML. **Unknown fields are an error**, so a typo such as `worker: 10` fails with exit code 2 instead of being ignored. Flags beat values from the file.

Runnable examples live in [examples/](../../examples/). A test parses and validates every one of them.

## Top-level fields

| Field | Default | Meaning |
|---|---|---|
| `name` | | Label for history and reports. |
| `url` | | The target. Not needed when `scenario` is set. Must be `http` or `https`. |
| `method` | `GET` | GET, POST, PUT, PATCH, DELETE, HEAD or OPTIONS. |
| `headers` | | Map of header name to value. |
| `body` | | Request body, at most `MAX_BODY_BYTES` (1 MiB by default). |
| `workers` | 10 | Closed: connections. Constant rate: the default `maxInFlight`. |
| `requestsPerSecond` | 0 | Target rate. Above 0 selects constant-rate unless `executor` says otherwise. |
| `executor` | auto | `closed` or `constant-rate`. Auto: constant-rate when `requestsPerSecond` is above 0. |
| `maxInFlight` | `workers`, else 1000 | Constant rate: most requests open at once. Overflow is counted as dropped. |
| `maxDialsPerSec` | 0 (Windows: a burst of 50, then 500/s; elsewhere no limit) | New connections per second; `-1` = no limit. Same as `--max-dials-per-sec` (where `0` means no limit). |
| `durationSeconds` | 10 | Measured window, 1 to `MAX_DURATION_SECONDS` (3600). |
| `warmupSeconds` | 0 | Runs first and is excluded from every number. |
| `rampUpSeconds` | 0 | Closed: start workers gradually. Constant rate: ramp the rate up from 0. At most `durationSeconds`. |
| `timeoutSeconds` | 10 | Per request, 1 to 60. |
| `assertions` | | Pass or fail gates. See below. |
| `stages` | | A rate that changes over time: a list of `{durationSeconds, rate}`, the same as `--stages`. Each stage moves linearly from the previous rate (0 before the first). `durationSeconds` and `requestsPerSecond` can be left out: they become the sum and the peak. |
| `slo` | | Service-level checks as one string, the same as `--slo`: `"p99<200ms,error-rate<1%,rps>1000"`. A missed check exits 1. See [Thresholds](cli.md#thresholds---slo). |
| `scenario` | | Several steps instead of one `url`. See below. |

Limits that apply to every config, from the [environment variables](cli.md#environment-variables): `workers` at most `MAX_WORKERS` (1000), `requestsPerSecond` at most `MAX_REQUESTS_PER_SECOND` (10000), `maxInFlight` at most 10 times `MAX_WORKERS` (10000 by default).

## Choosing the load model

```yaml
# Closed loop: 20 connections, each waits for its answer before sending again.
url: https://staging.example.com/
workers: 20
durationSeconds: 10
```

```yaml
# Open model: 1,000 requests per second on a fixed schedule.
url: https://staging.example.com/
requestsPerSecond: 1000
maxInFlight: 1000
warmupSeconds: 2
durationSeconds: 10
```

```yaml
# Closed loop, throttled: 20 connections that together send at most 200 req/s.
url: https://staging.example.com/
executor: closed
workers: 20
requestsPerSecond: 200
```

[Concepts](concepts.md#open-and-closed-load) explains when to pick which.

## Assertions

Assertions turn a run into a pass or a fail. When one fails, brench exits with code 1 and the JUnit test case fails. Latencies are in milliseconds, rates in percent. Leave a field out to skip it.

| Field | Fails when |
|---|---|
| `maxP95Ms` | p95 latency is above the value. |
| `maxP99Ms` | p99 latency is above the value. |
| `maxP999Ms` | p99.9 latency is above the value. |
| `maxAvgMs` | mean latency is above the value. |
| `maxErrorRate` | failed requests are above this percentage (0 to 100). |
| `minSuccessRate` | successful (2xx and 3xx) requests are below this percentage (0 to 100). |
| `minRps` | achieved throughput is below this. |
| `requireStatus` | any response has a status not in this set. |

```yaml
assertions:
  maxP99Ms: 250
  maxErrorRate: 1
  requireStatus:
    200: true
    201: true
```

The same gates read shorter as an `slo` string, which also covers p50/p90, max, `rps` floors and counts:

```yaml
slo: "p99<250ms, error-rate<1%, rps>=900"
```

For a constant-rate run the latency assertions check latency from the schedule, the number users feel. CI machines are noisy: leave headroom, or use [`brench gate`](ci.md) to compare against a baseline with statistics.

## Scenarios

A scenario replaces the single `url` with up to 20 steps. It has a `mode`, an optional `name` and the `steps`.

- `mode: weighted` (the default). Each iteration picks **one** step at random by `weight`. Use it for a traffic mix, such as three reads for every write.
- `mode: sequence`. Each iteration runs **every** step in order, like one user logging in and then using the token.

The report shows latency, failures and status codes per step.

### Weighted mix

```yaml
name: weighted-mix
workers: 20
durationSeconds: 30
requestsPerSecond: 200
scenario:
  mode: weighted
  steps:
    - name: read
      url: https://staging.example.com/
      weight: 3
    - name: write
      method: POST
      url: https://staging.example.com/
      headers:
        Content-Type: application/json
      body: '{"value": {{.RandInt}}}'
      weight: 1
```

### Sequence with extract

```yaml
name: login-then-fetch
workers: 10
durationSeconds: 20
scenario:
  mode: sequence
  steps:
    - name: login
      method: POST
      url: https://staging.example.com/login
      body: '{"user": "load-{{.RandInt}}"}'
      extract:
        token: data.token          # dot path into the JSON response
    - name: profile
      url: https://staging.example.com/me
      headers:
        Authorization: "Bearer {{.Vars.token}}"
      thinkTimeMs: 100
```

### Step fields

| Field | Default | Meaning |
|---|---|---|
| `name` | `METHOD path` | Label in per-step stats. |
| `method` | `GET` | HTTP method. |
| `url` | | Required for every step. |
| `headers`, `body` | | As at the top level. |
| `weight` | 1 | Weighted mode: relative weight. |
| `extract` | | Map of variable name to where the value comes from in the response (table below). Names are plain identifiers (letters, digits, `_`). |
| `thinkTimeMs` | 0 | Sequence mode: pause after this step, 0 to 60000 ms. |
| `needsCookies` | none | Weighted mode with `cookies: true`: cookie names this step waits for (see below). |
| `extractor` | | Older single dot path, read back as `{{.Prev.<field>}}`. Still works; prefer `extract`. |

Extracted values are visible to **later steps of the same iteration** as `{{.Vars.<name>}}`. In weighted mode a worker keeps its values for the whole run, so a step sees what another step last extracted for that virtual user.

**Weighted steps wait for their values.** In weighted mode a step whose URL, headers or body use `{{.Vars.x}}`, where `x` is extracted by another step, is not sent until that step has run on the same virtual user. When it is picked too early, a step that is ready runs in its place (picked by weight among the ready steps), and the early pick is counted in that step's `skipped` in the report: it is neither a request nor a failure. So a mix of one login and fifty reads logs each user in first, then keeps to the weights. A use inside `or`, `and`, `not`, or the condition of `if`/`with` (``{{(or .Vars.x `default`)}}``) says the step can run without the value, so it does not wait; neither does a step for a value only it extracts. If no step is ready (two steps waiting on each other), the picked step is sent as it is. A step that needs only a cookie names it in `needsCookies: [sid]` (the scenario needs `cookies: true`): it waits the same way until the virtual user's jar holds every named cookie, whichever step set it; a cookie the server deletes stops counting. `import har --weighted` fills `needsCookies` from the recording. Sequence mode always runs the steps in order and never skips.

| Extract value | Reads | Example |
|---|---|---|
| `data.token` (or `json:data.token`) | a JSON path into the body; numeric segments index arrays | `items.0.id`, also written `items[0].id` |
| `header:NAME` | a response header | `header:Location` |
| `cookie:NAME` | a cookie the response sets with `Set-Cookie` | `cookie:XSRF-TOKEN` |
| `regex:PATTERN` | a Go regular expression over the body: the capture group if it has one, else the whole match | `regex:name="csrf" value="([^"]+)"` |

A rule that finds nothing leaves the variable unset, and a template that uses it renders `<no value>`, so the dependent request fails visibly instead of reusing an old value. A pattern may have at most one capture group; use `(?:...)` for grouping. Only steps with a JSON or regex rule keep the response body; header and cookie rules do not read it.

### Cookies

```yaml
scenario:
  mode: sequence
  cookies: true
```

`cookies: true` gives every virtual user (worker) its own cookie jar: cookies a response sets with `Set-Cookie` are stored and sent back on later requests that match their domain and path, as a browser does. In sequence mode the jar is emptied at the start of every iteration, so each iteration is a fresh session and no cookie passes between users or iterations. In weighted mode a worker keeps its jar for the whole run. A `Cookie` header you set yourself is sent as well. Cookies set by a redirect response that brench follows (a login that answers `303` with `Set-Cookie`) are stored too, and the followed request carries the jar's cookies for its own URL. Off by default; `brench import har` turns it on when the recording has `Set-Cookie` responses.

## Templates

URLs, headers and bodies are Go templates. They are filled in for every request.

| Template | Gives |
|---|---|
| `{{.RandInt}}` | A random integer from 0 to 999,999, new for each request. |
| `{{.Vars.name}}` | A value pulled out by `extract` in an earlier step. |
| `{{.Prev.field}}` | The value from the older `extractor` field. |
| `{{randInt 1 100}}` | A random integer from the first number up to, but not including, the second. |
| `{{upper .Vars.name}}`, `{{lower .Vars.name}}` | Upper- or lower-case a value. |
| `{{urlquery .Vars.name}}` | The value URL-encoded, for query strings and form bodies. |
| `{{slice .Vars.name 1}}` | The value without its first character, for example a Location of `/items/42` after a URL's own `/`. |
| `{{relpath .Vars.name}}` | The path and query of a URL, absolute or not, without the leading `/`: `https://api.example.com/items/42?x=1` and `/items/42?x=1` both give `items/42?x=1`. |
| ``{{(or .Vars.name `fallback`)}}`` | The value, or the fallback text while it is not set. In weighted mode a step that uses a value only through `or` does not wait for it. |

The scheme and host of a URL cannot come from a template: brench checks the target before the run. Put templates after the host, as in `https://api.example.com/{{slice .Vars.location 1}}`, or `https://api.example.com/{{relpath .Vars.location}}` for a `Location` the server writes as a full URL.

## The same config in JSON

```json
{
  "name": "simple-json",
  "url": "https://staging.example.com/",
  "method": "GET",
  "workers": 20,
  "durationSeconds": 10,
  "timeoutSeconds": 10,
  "assertions": { "maxP95Ms": 50, "maxErrorRate": 1 }
}
```

The JSON form is also the body of `POST /api/tests` in the [web API](web-ui.md#http-api), and the `config` object stored in every report.

## Secrets in configs

Written reports never hold secret-looking header values or request bodies; they are replaced with `[redacted]`. That also means a config copied out of a report cannot be replayed exactly. Keep tokens out of the file: pass them as flags, or put an `${env:NAME}` placeholder in the file.

```bash
brench run -f examples/auth.yaml -H "Authorization: Bearer $TOKEN"
```

```yaml
url: https://staging.example.com/me?api_key=${env:API_KEY}
headers:
  Authorization: Bearer ${env:TOKEN}
```

When brench loads a file it replaces `${env:NAME}` in `url`, `headers` and `body`, at the top level and in every scenario step, and in `websocket.message` and `grpc.data`, with the environment variable `NAME`. Reports keep only the size of a WebSocket message or gRPC request, so a filled payload does not leave the machine. An unset or empty variable is an error (exit code 2) before any request is sent. Write `$${env:NAME}` for the literal text `${env:NAME}`. Shell-style `$NAME` and `${NAME}` are left alone. Configs sent to `brench serve` or `brench mcp` are used as they are, unless the operator starts them with `--expand-env --env-allow NAME,...`; then only the listed variables are filled and results keep the placeholders ([details](import.md#brench-serve-and-brench-mcp)). [`brench curl --print-config` and `brench import`](import.md) write these placeholders for you.
