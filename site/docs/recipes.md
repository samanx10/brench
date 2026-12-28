# Recipes

Common tasks as copy-paste commands. Replace `https://api.example.com` with a service you own or may test. For a service on your own machine add `--allow-private`. Words you do not know are in the [glossary](https://samanx10.github.io/brench/docs/glossary.md); ready-made config files are in the [examples cookbook](https://github.com/samanx10/brench/blob/main/examples/README.md).

The sample output below comes from real runs against brench's own test servers on a busy Windows laptop (`go run ./scripts/target`, `scripts/sessionapp`, `scripts/grpctarget` and `scripts/fakellm`), so your numbers will differ; the shape of the output will not.

**Jump to:** [first look](#is-it-up-and-how-fast-is-a-typical-request) · [real traffic](#what-do-users-wait-at-our-real-traffic) · [max rate](#find-the-highest-rate-that-meets-a-budget) · [ramp](#ramp-up-instead-of-starting-at-full-load) · [smoke check](#check-the-request-works-before-sending-load) · [auth](#test-an-api-behind-auth) · [login flow](#load-test-a-login-flow) · [test data](#test-with-realistic-data) · [traffic mix](#mix-reads-and-writes) · [unique bodies](#a-fresh-id-in-every-post) · [curl](#i-already-have-a-curl-command) · [HAR](#replay-what-the-browser-does) · [OpenAPI](#test-every-route-in-an-openapi-spec) · [compare branches](#compare-two-branches) · [regression](#catch-a-regression-against-the-last-good-run) · [CI](#run-in-ci-and-fail-on-p99) · [trend](#is-it-getting-slower-over-time) · [share](#share-a-result) · [read a report](#read-a-report) · [script](#use-the-numbers-in-a-script) · [WebSocket](#websocket-echo) · [gRPC](#grpc-unary) · [LLM](#llm-endpoint-time-to-first-token) · [web UI](#a-web-ui-instead-of-the-terminal) · [distributed](#more-load-than-one-machine-can-make) · [problems](#when-something-looks-wrong)

## Start here

```bash
brench quickstart                 # a 5 s demo on a built-in server, explained in plain English
brench quickstart --both          # the same, plus a closed-loop run: coordinated omission, measured
brench init                       # answer a few questions, get a commented brench.yaml
brench doctor https://api.example.com/health   # check this machine and the target first
```

Moving from another tool? See [k6](https://samanx10.github.io/brench/docs/from-k6.md), [vegeta](https://samanx10.github.io/brench/docs/from-vegeta.md), [oha, hey and wrk](https://samanx10.github.io/brench/docs/from-oha-hey-wrk.md), or [Locust and Artillery](https://samanx10.github.io/brench/docs/from-locust-artillery.md). Wiring brench into a Makefile, a hook, Docker or CI: [brench in your project](https://samanx10.github.io/brench/docs/in-your-project.md).

## Is it up, and how fast is a typical request?

```bash
brench https://api.example.com/health                 # 10 connections for 10 s
brench https://api.example.com/health -c 20 -d 30s    # more connections, longer
brench https://api.example.com/health -q              # one summary line
```

## What do users wait at our real traffic?

A fixed rate (open model) measures from when each request was due, so queueing counts.

```bash
brench https://api.example.com/items --rate 200 -d 1m --warmup 5s
```

## Find the highest rate that meets a budget

`brench find` does the search for you: fixed-rate steps that double until the SLO breaks, then a binary search between the last pass and the first miss, with the reason the next rate failed and a capacity model ([Find the highest rate](https://samanx10.github.io/brench/docs/find.md)):

```bash
brench find https://api.example.com/items --slo 'p99<20ms,error-rate<1%'
```

By hand, step the rate up until the budget breaks. `--slo` makes brench exit 1 on a miss, so the loop stops there:

```bash
for r in 500 1000 2000 4000 8000; do
  brench 'https://api.example.com/items' --rate $r -d 30s --warmup 5s \
    --slo 'p99<20ms,error-rate<1%' -q || { echo "limit: below $r req/s"; break; }
done
```

```text
brench: GET http://127.0.0.1:20480/sleep?ms=2 completed, 1,500 requests in 3 s, 500.0 req/s, p50 4.07 ms, p99 16.8 ms, p99.9 23.6 ms, 100.00% ok, SLO met
brench: GET http://127.0.0.1:20480/sleep?ms=2 completed, 3,000 requests in 3 s, 1,000.0 req/s, p50 3.56 ms, p99 11.3 ms, p99.9 29.5 ms, 100.00% ok, SLO met
brench: GET http://127.0.0.1:20480/sleep?ms=2 completed, 6,000 requests in 3 s, 2,000.0 req/s, p50 3.42 ms, p99 9.22 ms, p99.9 12.4 ms, 100.00% ok, SLO met
brench: GET http://127.0.0.1:20480/sleep?ms=2 completed, 12,000 requests in 3 s, 4,000.0 req/s, p50 3.93 ms, p99 19.4 ms, p99.9 25.7 ms, 100.00% ok, SLO met
brench: GET http://127.0.0.1:20480/sleep?ms=2 completed, 24,000 requests in 3 s, 8,000.0 req/s, p50 4.56 ms, p99 59.8 ms, p99.9 114 ms, 100.00% ok, SLO MISSED (p99 59.77ms (want < 20ms))
limit: below 8000 req/s
```

The last good step (4,000 req/s here) is the answer to "how much can it take within the budget". Run that step again for longer before you quote it. The closed-loop version, "how many requests per second can it push", adds connections until req/s stops growing and p99 jumps:

```bash
for c in 10 20 50 100 200; do brench https://api.example.com/items -c $c -d 20s --warmup 5s -q; done
```

## Ramp up instead of starting at full load

```bash
brench https://api.example.com/items --rate 500 --ramp 30s -d 2m   # rate climbs 0 -> 500 over 30 s
brench https://api.example.com/items -c 100 --ramp 20s -d 1m      # connections start over 20 s
brench https://api.example.com/items --stages 30s:100,1m:100,30s:0 # up, hold, down (rate)
brench https://api.example.com/items --stages 30s:10w,1m:50w      # up to 10, then 50 connections
```

## Check the request works before sending load

One request with checks and an error budget. It exits 1 when the request fails, before you spend a minute of load on a broken URL or token:

```bash
brench https://api.example.com/items -n 1 -c 1 --check status=200 --slo 'error-rate<1%' -q
```

```text
brench: GET http://127.0.0.1:20480/status?code=500 completed, 1 requests in 0.11 s, 8.9 req/s, p50 112 ms, p99 112 ms, p99.9 112 ms, 0.00% ok, SLO MISSED (error-rate 100% (want < 1%))
```

`brench doctor URL` does the same for a plain GET and explains a 401, a wrong port or a TLS problem. To see the exact request first without sending anything, add `--print-curl`: brench prints it as a curl command (one per scenario step), secrets as `$TOKEN` ([CLI reference](https://samanx10.github.io/brench/docs/cli.md)). For the whole exchange (request, response, timings, extracted values, every check) send one request with `brench probe URL` or `brench run -f FILE --once`; `--dry-run` prints the plan without sending.

## Test an API behind auth

Keep the secret in the environment, not in the file or your shell history. In a config, `${env:NAME}` is filled when the file is loaded:

```yaml
# me.yaml
name: me-endpoint
url: https://api.example.com/me
headers:
  Authorization: Bearer ${env:API_TOKEN}
check:
  - status: 200
```

```bash
API_TOKEN=... brench run -f me.yaml -c 5 -d 30s
```

Forget the variable and nothing is sent:

```text
brench: config file me.yaml: headers.Authorization: ${env:API_TOKEN} is used but the environment variable API_TOKEN is not set (or is empty): set it before running (or give a default: ${env:API_TOKEN:-value})
```

From the command line, `--bearer "$TOKEN"`, `-u user:pass` or `-H "X-Api-Key: $KEY"`. Reports never store the value: the JSON has `"Authorization": "[redacted]"`. A 401 or 403 under load gets its own line in the report ("Add the credentials the target expects").

## Load test a login flow

Each iteration logs in as the next user of a CSV file and uses the token and the session cookie for the next steps. `examples/data-login.yaml` is a complete one against `go run ./scripts/sessionapp`:

```bash
go run ./scripts/sessionapp &                       # the demo app on 127.0.0.1:18520
brench run -f examples/data-login.yaml --allow-private
```

The parts that make it a flow:

```yaml
data:
  file: data/users.csv            # username,password,plan
scenario:
  mode: sequence                  # every step, in order, each iteration
  cookies: true                   # one cookie jar per virtual user
  steps:
    - name: login form
      url: http://127.0.0.1:18520/login
      extract:
        csrf: 'regex:name="csrf_token" value="([^"]+)"'
    - name: sign in
      method: POST
      url: http://127.0.0.1:18520/login
      headers: {Content-Type: application/x-www-form-urlencoded}
      body: username={{.Data.username}}&password={{.Data.password}}&csrf_token={{.Vars.csrf}}
      extract:
        token: access_token
      check:
        - json: access_token
    - name: list items
      url: http://127.0.0.1:18520/api/items
      headers: {Authorization: "Bearer {{.Vars.token}}"}
```

The report has a row per step and per check:

```text
  Steps                                                    per scenario step
    step          requests   failed        p50        p99
    login form       1,386        0   0.960 ms    14.2 ms
    sign in          1,386        0   0.998 ms    12.6 ms
    create item      1,386        0   0.989 ms    12.0 ms
    list items       1,386        0    1.01 ms    13.3 ms
    open one         1,386        0   0.906 ms    14.2 ms

  Checks             response checks; a failed check is not a failed request
    check                                            passed   failed      pass
  ✓ login form: status is 2xx                         1,386        0   100.00%
  ✓ sign in: json access_token exists                 1,386        0   100.00%
  ...
```

`--data-mode unique` logs in each user exactly once and ends the run when the rows are used up:

```text
note: all 8 rows of users.csv were used once each (unique): the run ended after 2.5 s of the measured window (not a failure; add rows, use onEnd: wrap, or shorten -d)
```

More: [Scenarios](https://samanx10.github.io/brench/docs/config.md#scenarios), [Test data](https://samanx10.github.io/brench/docs/config.md#test-data), [Checks](https://samanx10.github.io/brench/docs/config.md#checks).

## Test with realistic data

Real traffic does not ask for the same id every time. Feed values from a file: a CSV with a header row (`{{.Data.column}}`), a JSON array, or a text file with one value per line (`{{.Data.line}}`):

```bash
printf '17\n42\n99\n123\n' > ids.txt
brench 'https://api.example.com/items/{{.Data.line}}' --data ids.txt --data-mode random --seed 7 -d 30s
```

`random` picks a row per request (`--seed` repeats the picks), `sequential` walks the file, `unique` uses each row once, `per-worker` pins one row to each connection. Values never appear in reports, only the file name and the row count. A value in a URL is escaped for you (`Ann Lee` becomes `Ann%20Lee`).

## Mix reads and writes

A weighted scenario picks one step per request by weight: 8 reads for every 2 writes here.

```yaml
# mix.yaml
name: read-write-mix
workers: 10
durationSeconds: 30
scenario:
  mode: weighted
  steps:
    - name: list
      url: https://api.example.com/items
      weight: 8
    - name: create
      method: POST
      url: https://api.example.com/items
      headers: {Content-Type: application/json}
      body: '{"name": "item-{{randInt 1 100000}}"}'
      weight: 2
```

```text
  Steps                                                    per scenario step
    step     requests   failed        p50        p99
    list       18,995        0   0.602 ms    12.0 ms
    create      4,691        0   0.646 ms    12.7 ms
```

`brench run -f mix.yaml -o csv:steps` prints the same table as CSV.

## A fresh id in every POST

```bash
brench https://api.example.com/orders -m POST --content-type application/json \
  -b '{"id":"{{uuid}}","qty":{{randInt 1 10}}}' --rate 200 -d 30s
```

Templates: `{{uuid}}`, `{{randInt 1 100}}`, `{{randString 12}}`, `{{randItem "a" "b"}}`, `{{.RandInt}}` ([all of them](https://samanx10.github.io/brench/docs/config.md#templates)).

## I already have a curl command

```bash
brench curl -c 20 -d 30s -- curl https://api.example.com/items -H 'Accept: application/json'
brench curl --print-config -- curl https://api.example.com/me -H "Authorization: Bearer $TOKEN" > me.yaml
```

Brench flags go before `--`, curl's after it. `--print-config` swaps secrets for `${env:...}` placeholders.

## Replay what the browser does

Save a HAR in DevTools (Network tab, right-click, "Save all as HAR with content"):

```bash
brench init session.har -o session.yaml -y      # or: brench import har session.har -o session.yaml
brench run -f session.yaml -c 10 -d 1m
```

## Test every route in an OpenAPI spec

```bash
brench import openapi openapi.yaml -o api.yaml
brench run -f api.yaml --rate 100 -d 1m
```

## Compare two branches

Run the main build on one port and your branch on another, then let `brench vs` measure them in alternating rounds and test the difference. Not two runs eyeballed side by side: the rounds cancel out a machine that gets busier halfway through.

```bash
brench vs http://127.0.0.1:8080/items http://127.0.0.1:8081/items \
  --label-a main --label-b feature -c 10 --rounds 6 --round 10s --allow-private
```

```text
  metric            main     feature     B/A          95% CI         p  better
  p50            2.71 ms     4.81 ms   1.83x      1.47x–2.6x     0.029  main
  p95            6.14 ms     12.4 ms   1.30x      0.78x–4.6x      0.34  -
  p99            12.5 ms     22.9 ms   1.28x      0.56x–4.1x      0.49  -
  throughput     3,092/s     1,721/s   0.59x     0.28x–0.81x     0.029  main
```

With `-q` it is one line:

```text
brench vs: main is 1.60x faster than feature at p50 (95% CI 1.42x–2.1x, p = 0.029). [completed]
```

A `-` in the "better" column means the difference was not significant: run more or longer rounds before you call it. `brench vs` always exits 0; for pass or fail use `brench gate` (next recipe, and [Compare two targets](https://samanx10.github.io/brench/docs/compare.md)).

To gate the branch the way CI would, with a paired test and a 10% limit:

```bash
brench gate --baseline-target http://127.0.0.1:8080/items http://127.0.0.1:8081/items \
  -c 10 -d 5s --rounds 8 --allow-private --md gate.md
```

```text
## brench gate: FAIL (performance regression)

**Regression: p50 +94.3% (1.94x, 95% CI 1.88x-2.22x, adjusted p=0.047); throughput -48.6% (0.51x, 95% CI 0.27x-0.60x, adjusted p=0.047).**
```

It exits 1 on a regression.

## Catch a regression against the last good run

Save a result, change the code, run again against it:

```bash
brench https://api.example.com/items -c 10 -d 30s --save-baseline base.json            # before
brench https://api.example.com/items -c 10 -d 30s --baseline base.json --fail-on-regression p99:10%   # after
```

```text
  Baseline                                   this run against a saved result
    base.json · 1 run · medium confidence · fail on p99:10%
    p50 +97% vs baseline (significant): 7.75 ms, was 3.93 ms
    p95 +82% vs baseline (significant): 12.3 ms, was 6.76 ms
    p99 +114% vs baseline (significant): 18.7 ms, was 8.76 ms, REGRESSION
      (limit +10%)
    rps -49% vs baseline (significant): 1161.7 req/s, was 2283.8 req/s
    ...
    result: REGRESSION, exit code 1
```

Keep the load flags identical between the two runs; brench notes when they differ. Runs under about 5 s are compared without a significance test.

## Run in CI and fail on p99

```bash
brench run -f brench.yaml --allow-private --slo 'p99<250ms,error-rate<1%' \
  --junit brench.xml --md brench.md --json brench.json
```

A miss exits 1, prints `SLO MISSED (...)` and writes a failed JUnit test case:

```xml
<testsuite name="brench" tests="1" failures="1" errors="0" time="2.000">
  <testcase classname="brench" name="GET http://127.0.0.1:20480/" time="2.000">
    <failure message="SLO missed: p99 3.61ms (want &lt; 0.001ms)">p99 3.61ms (want &lt; 0.001ms)</failure>
```

Inside GitHub Actions the summary, step outputs (`p99_ms`, `slo_pass`, ...) and annotations come for free. The GitHub Action, GitLab, CircleCI and Jenkins setups: [brench in your project](https://samanx10.github.io/brench/docs/in-your-project.md#ci) and [CI and load gates](https://samanx10.github.io/brench/docs/ci.md).

## Is it getting slower over time?

Every run is saved to the run history by default ([Dev loop](https://samanx10.github.io/brench/docs/dev-loop.md)), so `brench history trend` reads it with no flags. In CI, or to keep one target's runs apart, add each run to a history file of its own and read that:

```bash
brench https://api.example.com/items -c 5 -d 30s --history bench-history.json
brench history trend --history bench-history.json
```

```text
p99 trend GET http://127.0.0.1:20480/
closed loop, 5 workers, 2s · 3 runs, 3 comparable

    #  when              run                p99     change  test
    1  2026-12-27 17:01  62977800       31.9 ms
    2  2026-12-27 17:01  00160800       31.5 ms      -1.1%  not tested
    3  2026-12-27 17:02  52431400       9.32 ms       -70%  not tested
```

Only runs with the same load are compared, and each step is tested when the runs are 5 s or longer ([Trends](https://samanx10.github.io/brench/docs/trends.md)).

## Share a result

```bash
brench https://api.example.com/ --rate 200 -d 30s --json run.json --share-dir share/
ls share/
# badge.png  badge.svg  og.png  og.svg  poster.png  poster.svg  report.html  result.json  summary.md
brench report run.json --html report.html          # later, from the saved JSON
brench report run.json --md - >> "$GITHUB_STEP_SUMMARY"
```

`report.html` is one self-contained file: attach it to an issue or a PR. Nothing is uploaded unless you run `brench share --server URL` against a share server you host ([Share and badges](https://samanx10.github.io/brench/docs/share.md)).

## Read a report

Read it top down: **Result** (did it finish?), **Success** (if requests failed, fix that first; the latency of errors means little), **Verdict** (one sentence), **Latency** (p50 is typical, p99 is the slow end people notice), then **What this means** for the findings and a **Next** step. A run with problems says so plainly:

```text
  What this means                          trust: low (many requests failed)
    ✗ 100% of requests failed (all HTTP 401)
    ...
    Next: Add the credentials the target expects, e.g. -H "Authorization:
          Bearer $TOKEN", and check them with one request first.
```

Every section is explained in [Reading results](https://samanx10.github.io/brench/docs/reading-results.md); `brench help glossary` explains the words.

## Use the numbers in a script

`-o json` prints the full report on stdout and moves the human report to stderr:

```bash
brench https://api.example.com/ -d 10s -o json | jq '{p99: .latency.p99, rps: .throughput, ok: .successRate}'
brench https://api.example.com/ -d 10s -q          # or one line for a log
brench run -f mix.yaml -o csv:steps > steps.csv    # per-step table
```

Latencies in the JSON are milliseconds. The fields are in the [report schema](https://samanx10.github.io/brench/docs/reference/report-schema.md).

## WebSocket echo

```bash
brench ws wss://api.example.com/socket --message ping --rate 200 -d 30s
```

```text
brench: WebSocket echo ws://127.0.0.1:20480/ws/echo completed, 400 messages in 2 s, 200.0 msg/s, p50 38.5 ms, p99 155 ms, p99.9 180 ms, 100.00% ok
```

Each message is one round trip on an open connection, timed from its scheduled send. Connect-only and subscribe-feed modes: [WebSocket](https://samanx10.github.io/brench/docs/websocket.md).

## gRPC unary

With server reflection, name the method and give the request as JSON:

```bash
brench grpc api.example.com:443 --method shop.Catalog/Get --data '{"id":7}' --rate 300 -d 30s
brench grpc 127.0.0.1:50051 --plaintext --allow-private --method pkg.Svc/Get --data '{}' -c 10
```

```text
brench: gRPC brench.target.Target/Echo 127.0.0.1:20481 completed, 400 calls in 2 s, 200.0 calls/s, p50 8.16 ms, p99 60.2 ms, p99.9 68.3 ms, 100.00% ok
```

Without reflection use `--protoset` or `--proto`; errors are counted by gRPC status code ([gRPC](https://samanx10.github.io/brench/docs/grpc.md)).

## LLM endpoint: time to first token

Any OpenAI-compatible streaming endpoint (Ollama, vLLM, llama.cpp, a hosted API):

```bash
brench llm --base-url http://127.0.0.1:11434/v1 --model llama3.2 --allow-private -c 1,4 -n 20
```

```text
 conc   reqs   fail   TTFT p50  TTFT p99   ITL p50  ITL p99    E2E p50   tok/s all  tok/s 1x
    1      8      0     104 ms    118 ms   10.1 ms  20.6 ms     412 ms       77.0      99.8
    4      8      0     104 ms    108 ms   10.0 ms  15.2 ms     411 ms      310.2     100.9

At concurrency 1: TTFT p50 104 ms, 99.8 tokens/s per stream. Throughput still scales at concurrency 4 (310 tok/s); try higher levels to find the knee. Peak: 310 output tokens/s at concurrency 4.
```

TTFT is what a user waits before text appears; ITL is how smoothly it flows. A hosted API key comes from `--api-key-env NAME`, never a flag value ([LLM endpoints](https://samanx10.github.io/brench/docs/llm.md)).

## A web UI instead of the terminal

```bash
brench serve                     # http://127.0.0.1:8080
brench serve --allow-private     # when the targets are on your machine or network
```

## More load than one machine can make

```bash
brench run https://staging.example.com/api --rate 6000 -d 60s \
  --agents ssh://ubuntu@load1,ssh://ubuntu@load2
```

See [Distributed load](https://samanx10.github.io/brench/docs/distributed.md).

## When something looks wrong

| Symptom | Try |
|---|---|
| "is a private or loopback address" | add `--allow-private` (only for servers you own) |
| 100% errors | `brench doctor URL`: wrong port, TLS, or the server wants auth (401) |
| "connection refused" early in a local run on Windows | add `--warmup 5s` or lower `--max-dials-per-sec` |
| p99 jumps around between runs | longer runs, `--warmup`, `brench doctor` (power plan, battery, VM), and `brench vs` for A/B |
| Dropped requests | the target cannot keep up with `--rate`; lower it, or raise `--max-in-flight` to see the queue |

Every error message, what it means and the fix: [Troubleshooting](https://samanx10.github.io/brench/docs/troubleshooting.md). More questions in the [FAQ](https://samanx10.github.io/brench/docs/faq.md).
