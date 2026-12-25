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
| `stages` | | A rate that changes over time: a list of `{durationSeconds, rate}`, the same as `--stages`. Each stage moves linearly from the previous rate (0 before the first). `durationSeconds` and `requestsPerSecond` can be left out: they become the sum and the peak. Or a worker count that changes over time (closed loop): `{durationSeconds, workers}` with `executor: closed`, the same as `--stages 30s:10w`; `workers` becomes the peak and there is no `requestsPerSecond`. Every stage uses the same unit. |
| `slo` | | Service-level checks as one string, the same as `--slo`: `"p99<200ms,error-rate<1%,rps>1000"`. A missed check exits 1. See [Thresholds](cli.md#thresholds---slo). |
| `scenario` | | Several steps instead of one `url`. See below. |
| `data` | | Rows from a CSV, JSON or text file (or inline) for `{{.Data.<column>}}`. See [Test data](#test-data). |
| `check` | | Response checks on every request, counted per check. See [Checks](#checks). |
| `tls` | | Client TLS: `insecure`, `sni`, `minVersion`, `caFile`, `caPem`, `certFile`, `keyFile`. See [TLS and connections](#tls-and-connections). |
| `http` | | `version`: `auto`, `1.1` or `2`. |
| `connection` | | `proxy`, `resolve`, `connectTo`, `connectTimeoutMs`, `maxConns`, `disableKeepAlive`. |

Limits that apply to every config, from the [environment variables](cli.md#environment-variables): `workers` at most `MAX_WORKERS` (1000), `requestsPerSecond` at most `MAX_REQUESTS_PER_SECOND` (10000), `maxInFlight` at most 10 times `MAX_WORKERS` (10000 by default).

## TLS and connections

The config-file form of the [TLS and connection flags](cli.md#advanced-tls). Flags given on the command line win, field by field: `--http2` beats `http.version: "1.1"`, and a flag that contradicts a file value (`-k` against `tls.caFile`, `--disable-keepalive` against `connection.maxConns`) drops the file value instead of failing. Leave a section out for the defaults.

```yaml
url: https://api.internal:8443/health
tls:
  caFile: ./dev-ca.pem        # --cacert: trust this CA as well as the system roots
  certFile: ./client.pem      # --cert/--key: mutual TLS (a PEM holding both needs no keyFile)
  keyFile: ./client-key.pem
  sni: api.internal           # --sni
  minVersion: "1.3"           # --tls-min: 1.0, 1.1, 1.2 (default) or 1.3
http:
  version: "2"                # auto (default), 1.1 (--http1) or 2 (--http2: h2 over TLS, h2c over http://)
connection:
  resolve: ["api.internal:8443:203.0.113.7"]           # --resolve host:port:address
  connectTo: ["api.internal:8443:edge.example:443"]    # --connect-to host:port:host2:port2
  connectTimeoutMs: 2000      # --connect-timeout (default 10 s, at most 60 s)
  maxConns: 64                # --max-conns, per host, HTTP only
  disableKeepAlive: false     # --disable-keepalive, HTTP only
  # proxy: http://127.0.0.1:3128   # --proxy URL, or "env"; HTTP only
```

| Field | Meaning |
|---|---|
| `tls.insecure` | Skip certificate checks: self-signed test servers only. Not with `caFile`/`caPem`. |
| `tls.sni` | Server name sent in the handshake and checked against the certificate (default: the URL's host). |
| `tls.minVersion` | Lowest TLS version accepted. |
| `tls.caFile` / `tls.caPem` | Extra trusted CA certificates, as a PEM file path or inline PEM text (at most 64 KiB). Reports and history keep only the file's base name, and only the size and a SHA-256 fingerprint of inline PEM (`[redacted: N bytes, sha256 ...]`); a config holding that placeholder is refused with a message asking for the CA. |
| `tls.certFile` / `tls.keyFile` | Client certificate and key for mutual TLS. |
| `http.version` | Force HTTP/1.1 or HTTP/2. |
| `connection.proxy` | Send HTTP requests through this proxy (`http://`, `https://`, `socks5://`); `env` uses `HTTP_PROXY`/`HTTPS_PROXY`/`NO_PROXY` (CLI only). Without it brench never uses a proxy. Reports hide the proxy's user and password. Unless private targets are allowed, brench resolves each target itself (after `resolve`/`connectTo`), refuses private and loopback addresses, and gives the proxy only the checked IP (`CONNECT 203.0.113.7:443` for https, with TLS still checked against the URL's host; `GET http://203.0.113.7/path` with the original `Host` header for http; an IP address over SOCKS5), so a proxy cannot reach an internal name for you. Each target name keeps one checked address (IPv4 first) for 30 s, then is resolved and checked again, so a name that changes to a private address mid-run (DNS rebinding) is refused from then on; if the proxy cannot open a tunnel to that address, the next connection uses the name's next checked address. A name that does not resolve on this machine then fails as a DNS error. The proxy itself must be a public address unless private targets are allowed. |
| `connection.resolve` | Connect to ADDRESS for HOST:PORT. The URL, `Host` header and TLS name keep HOST. |
| `connection.connectTo` | Connect to HOST2:PORT2 for HOST:PORT (an empty HOST2 keeps the host). |
| `connection.connectTimeoutMs` | Per TCP connect. |
| `connection.maxConns` | Cap on connections per host; requests wait for one and the wait counts in latency. Per agent in a distributed run. |
| `connection.disableKeepAlive` | A new connection (and TLS handshake) for every request. Not with `maxConns`. |

Relative file paths in a config file (`tls.caFile`, `tls.certFile`, `tls.keyFile`, `grpc.protoset`, `grpc.protoFiles`, `grpc.importPaths`, `data.file`) are relative to the config file's directory, so `brench run -f conf/bench.yaml` reads `conf/dev-ca.pem` from wherever you run it. Absolute paths are used as written. `grpc.protoFiles` without `importPaths` look for their imports in the config file's directory. Paths given as flags (`--cacert`, `--proto`, `--data`, `--body-file`) stay relative to where you run brench. Reports keep only base names.

`resolve` and `connectTo` follow the private-address rule like a target: a loopback or private destination needs `--allow-private` (`ALLOW_PRIVATE` for `brench serve`). `connectTimeoutMs`, `resolve`, `connectTo` and `tls` also apply to WebSocket and gRPC runs; `http.version`, `proxy`, `maxConns` and `disableKeepAlive` are HTTP only.

**From the API, MCP and agents.** A config that arrives over the network (`brench serve`'s API and compare, `brench mcp`, a controller talking to an agent) may set `tls.insecure`, `tls.sni`, `tls.minVersion`, `tls.caPem`, `http.version`, `connection.resolve`, `connection.connectTo`, `connection.connectTimeoutMs`, `connection.maxConns`, `connection.disableKeepAlive` and `connection.proxy` as a URL. File paths (`tls.caFile`, `certFile`, `keyFile`) and `connection.proxy: env` (that machine's proxy variables) are refused with a message that names the field. A proxy URL is safe to take from the network because of the proxy guard above: the server's own private-address rule (`ALLOW_PRIVATE`, `--allow-private` on an agent) decides, as for a target. `brench run --agents` reads `tls.caFile` on the controller and sends it as `tls.caPem`, and sends a proxy URL to the agents, which each apply the guard; a client certificate or `--proxy env` stops the run before any agent is dialled.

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
| `data` | | The step's own [test data](#test-data): a row is taken every time the step runs. |
| `check` | | [Response checks](#checks) for this step. |
| `extractor` | | Older single dot path, read back as `{{.Prev.<field>}}`. Still works; prefer `extract`. |

Extracted values are visible to **later steps of the same iteration** as `{{.Vars.<name>}}`. In weighted mode a worker keeps its values for the whole run, so a step sees what another step last extracted for that virtual user.

**Weighted steps wait for their values.** In weighted mode a step whose URL, headers or body use `{{.Vars.x}}`, where `x` is extracted by another step, is not sent until that step has run on the same virtual user. When it is picked too early, a step that is ready runs in its place (picked by weight among the ready steps), and the early pick is counted in that step's `skipped` in the report: it is neither a request nor a failure. So a mix of one login and fifty reads logs each user in first, then keeps to the weights. A use inside `or`, `and`, `not`, or the condition of `if`/`with` (``{{(or .Vars.x `default`)}}``) says the step can run without the value, so it does not wait; neither does a step for a value only it extracts. If no step is ready (two steps waiting on each other), the picked step is sent as it is. A step that needs only a cookie names it in `needsCookies: [sid]` (the scenario needs `cookies: true`): it waits the same way until the virtual user's jar holds every named cookie, whichever step set it; a cookie the server deletes stops counting. `import har --weighted` fills `needsCookies` from the recording. Sequence mode always runs the steps in order and never skips.

| Extract value | Reads | Example |
|---|---|---|
| `data.token` (or `json:data.token`) | a JSON path into the body; numeric segments index arrays | `items.0.id`, also written `items[0].id` |
| `header:NAME` | a response header | `header:Location` |
| `cookie:NAME` | a cookie the response sets with `Set-Cookie` | `cookie:XSRF-TOKEN` |
| `regex:PATTERN` | a Go regular expression over the body: the capture group if it has one, else the whole match | `regex:name="csrf" value="([^"]+)"` |
| `items[*].id` (or `items.*.id`) | every match of a JSON path with a `*` segment, as a **list** | `{{index .Vars.ids 0}}`, `{{randItem .Vars.ids}}`, `{{len .Vars.ids}}` |

A list is how a step picks "a random product from the listing": extract `ids: items[*].id` in the listing step, then use `{{randItem .Vars.ids}}` in the next one. `*` over an object takes its values in key order.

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
| `{{.Data.column}}` | The current row of the run's [test data](#test-data). |
| `{{.Prev.field}}` | The value from the older `extractor` field. |
| `{{randInt 1 100}}` | A random integer from the first number up to, but not including, the second. |
| `{{randString 12}}` | 12 random letters and digits (at most 4096). |
| `{{uuid}}` | A random version 4 UUID. |
| `{{randItem "a" "b" "c"}}` | One of the values, picked uniformly. Given one list (`{{randItem .Vars.ids}}`), one of its items. |
| `{{upper .Vars.name}}`, `{{lower .Vars.name}}` | Upper- or lower-case a value. |
| `{{urlquery .Vars.name}}`, `{{queryescape .Vars.name}}` | The value encoded as a query value (a space becomes `+`), for form bodies. URLs do this by themselves (below). |
| `{{pathescape .Vars.name}}` | The value encoded as one path segment (a space becomes `%20`, `/` becomes `%2F`). |
| `{{raw .Vars.name}}` | The value as it is, not escaped, in a URL too: for a value that already is URL text, such as a whole query string `a=1&b=2` or a path `items/42`. |
| `{{slice .Vars.name 1}}` | The value without its first character, for example a Location of `/items/42` after a URL's own `/`. |
| `{{relpath .Vars.name}}` | The path and query of a URL, absolute or not, without the leading `/`: `https://api.example.com/items/42?x=1` and `/items/42?x=1` both give `items/42?x=1`. |
| ``{{(or .Vars.name `fallback`)}}`` | The value, or the fallback text while it is not set. In weighted mode a step that uses a value only through `or` does not wait for it. |

Every random value (`{{.RandInt}}`, `randInt`, `randString`, `uuid`, `randItem`, and the weighted step pick) comes from the worker's own random source: `brench run --seed N` makes each worker repeat its draws (see the [CLI reference](cli.md)).

**URL values are escaped.** A value that a template puts into a URL is text, not URL syntax, so brench escapes it for where it stands: in the path as one segment (`/users/{{.Data.name}}` with `Ann Lee` sends `/users/Ann%20Lee`, and `a/b` sends `a%2Fb`), in the query as a key or value (`?q={{.Data.q}}` with `shoes & socks` sends `?q=shoes+%26+socks`, so the `&` does not start a new parameter). Headers and bodies get the value as it is. An action that already picks an encoding is left alone: `urlquery`, `queryescape`, `pathescape`, `relpath`, `slice` (both give a ready path, as for a `Location`) and `raw`, which inserts the value unescaped (`?{{raw .Data.query}}` for a whole query string, `/{{raw .Data.path}}` for several path segments). Before Sprint 14 values went into URLs unescaped; a config that relied on that (a column holding `a=1&b=2` or `items/42`) needs `raw`. `brench import` writes `raw` where the recording sent a value unescaped.

The scheme and host of a URL cannot come from a template: brench checks the target before the run. Put templates after the host, as in `https://api.example.com/{{slice .Vars.location 1}}`, or `https://api.example.com/{{relpath .Vars.location}}` for a `Location` the server writes as a full URL.

## Test data

Test data feeds rows from a file into your requests: a list of users to log in as, product ids to fetch, payloads to post. Each iteration takes one row, and templates read its columns as `{{.Data.<column>}}`.

```yaml
data:
  file: users.csv          # header row: email,password
  mode: unique             # each user once, then the run ends
url: https://staging.example.com/login
method: POST
body: '{"email": "{{.Data.email}}", "password": "{{.Data.password}}"}'
```

From the command line: `brench run URL --data users.csv` (and `--data-mode unique`). A `--data` path is relative to where you run brench; a `file:` in a config file is relative to the config file.

| Field | Default | Meaning |
|---|---|---|
| `file` | | A CSV file (the first row names the columns), a `.tsv` file, a JSON array of objects (`[{"email": "a@x"}]`; an array of plain values gives the column `value`), or a text file with one row per line (the column `line`; empty lines are skipped). |
| `format` | from the extension | `csv`, `tsv`, `json` or `text`, for a file whose extension says otherwise. |
| `rows` | | Inline rows instead of a file: `rows: [{email: a@x, password: p1}, ...]`. The serve API and MCP take at most 10,000 rows (1 MiB). |
| `mode` | `sequential` | How an iteration picks its row (table below). |
| `onEnd` | `wrap` | Sequential only: `wrap` starts again at the first row, `stop` ends the run. |
| `public` | none | Columns of inline `rows` whose values may stay in saved reports (a region, a plan). |
| `name` | the file name | Label in reports. |

| Mode | Each iteration gets | Runs out? |
|---|---|---|
| `sequential` | the next row in file order, from one cursor shared by every worker | wraps, or ends the run with `onEnd: stop` |
| `random` | a random row from the worker's own random source: `--seed N` repeats the picks | never |
| `unique` | a row no other iteration had, in the whole run (and across all agents of a distributed run) | ends the run when every row was used |
| `per-worker` | worker *i* always gets row *i* (row *i mod rows* when there are more workers than rows): one virtual user, one identity | never |

In a sequence scenario the whole iteration (login, browse, logout) uses the same row. A step may also have its own `data:` (same fields): it takes a row every time it runs, and its columns join the run's row in `{{.Data}}`, its own winning when both have a column. Warmup iterations take rows too.

**When the rows run out** (`unique`, or `onEnd: stop`), workers stop taking new iterations, requests in flight finish, and the measured window ends at that moment: the run is `completed`, throughput is over the time it really ran, and the report says "all 500 rows of users.csv were used once each (unique): the run ended after 12.4 s". It is not a failure. If that happened during warmup, the report says so.

**Privacy.** Row values never appear in a saved, shared or printed report (`--json`, `--share-dir`, history in `brench serve`, MCP results): a report keeps the file name (no directory), the row count, the column names and how many rows were used (`data` in the [report schema](../report-schema.md)). Inline `rows` are dropped from the stored config, except the columns named in `public`.

**Where files are read.** Only `brench run` (and `vs`, `gate`) on your machine reads a data file. The serve API, MCP and agents refuse `data.file` and take inline `rows` only. A distributed run (`--agents`) reads the file on the controller and sends rows: `sequential` and `unique` rows are dealt out (row *i* to agent *i mod agents*, so no row runs on two agents, and `unique` needs at least one row per agent), `random` and `per-worker` data goes to every agent whole (per-worker counts workers across the whole run). Each agent takes at most 12 MiB of rows.

**Memory.** The file is read once before the run's clock starts, streamed row by row into one table: memory is about the file's size plus ~40 bytes a row (a 100 MB CSV of 1M rows needs roughly 150 MB), and a JSON file somewhat more while it is parsed. Files up to 1 GiB are accepted. Taking a row and filling `{{.Data}}` allocates nothing per request. For very large sets prefer CSV or text over JSON.

**Column names** are used as written in `{{.Data.name}}`; a name with spaces or dashes needs `{{index .Data "first name"}}`.

## Checks

Checks look at every response: its status, a header, the body or a JSON field, or its latency. Each check is counted (passes and fails) and shown in every report; a failed check does **not** make the request a failure, so latency and error numbers stay comparable. To make a run fail on its checks, add `--slo 'checks>99%'` (the share of all checks that passed) or the `slo:` field.

```yaml
check:                        # applies to every request (every step)
  - status: 2xx
scenario:
  mode: sequence
  steps:
    - name: login
      method: POST
      url: https://staging.example.com/login
      body: '{"email": "{{.Data.email}}"}'
      check:
        - json: user.email
          equals: "{{.Data.email}}"     # templates work in equals and contains
        - header: Content-Type
          contains: json
        - maxMs: 300
    - name: search
      url: https://staging.example.com/search?q=shoes
      check:
        - json: results.0.price
          gt: 0
        - contains: "results"
        - notContains: "error"
        - name: has a next page
          matches: '"next":\s*"[^"]+"'
```

| Check | Passes when |
|---|---|
| `status: 200` | the status is 200; also `2xx`, `200,201` (any of) and `200-299` |
| `header: NAME` | the header is present; with `contains`, `matches` or `equals`, its value matches; `exists: false` passes when it is absent |
| `json: PATH` | the JSON path (as in `extract`: `data.id`, `items.0.price`) is present; with `equals`, `contains`, `matches`, `lt`, `lte`, `gt` or `gte` (numbers), its value matches; `exists: false` passes when it is absent |
| `contains`, `notContains`, `matches` alone | the body contains the text, does not contain it, or matches the Go regular expression |
| `maxMs: 500` | the request took at most 500 ms, from its intended start (the latency the report shows) |

Each check tests one thing; write several for several. `name:` labels a check in reports (by default it is written from the check, such as `status is 2xx` or `json user.email is "{{.Data.email}}"`). A request that got no response (timeout, connection refused) fails every check. Checks on the body keep the response body (up to `MAX_RESPONSE_BODY_BYTES`), which costs a little throughput, like a JSON `extract`. The run's top-level `check:` applies before each step's own. From the command line: `--check status=200`, `--check contains=welcome`, `--check not-contains=error`, `--check 'matches=^\{'`, `--check header=ETag`, `--check header=Content-Type~json`, `--check json=data.id`, `--check json=status=ok` and `--check max-ms=500`, repeatable.

The terminal, Markdown and HTML reports have a Checks table; the JUnit file has one test case per check (failed when any evaluation failed); the JSON report has `checks` with `passes` and `fails` per check. `assertions` and `slo` still judge the whole run; checks are per response.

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
