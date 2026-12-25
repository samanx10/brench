# Recipes

Common tasks as copy-paste commands. Replace `https://api.example.com` with a service you own or may test. For a service on your own machine add `--allow-private`. Words you do not know are in the [glossary](glossary.md); ready-made config files are in the [examples cookbook](../../examples/README.md).

## Start here

```bash
brench quickstart                 # a 5 s demo on a built-in server, explained in plain English
brench quickstart --both          # the same, plus a closed-loop run: coordinated omission, measured
brench init                       # answer a few questions, get a commented brench.yaml
brench doctor https://api.example.com/health   # check this machine and the target first
```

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

## How many requests per second can it take?

Closed model, more connections each time; stop when req/s stops growing and p99 jumps.

```bash
for c in 10 20 50 100 200; do brench https://api.example.com/items -c $c -d 20s --warmup 5s -q; done
```

## Ramp up instead of starting at full load

```bash
brench https://api.example.com/items --rate 500 --ramp 30s -d 2m   # rate climbs 0 -> 500 over 30 s
brench https://api.example.com/items -c 100 --ramp 20s -d 1m      # connections start over 20 s
```

## POST JSON with a token

Keep the secret in the environment, not in the command history or a file.

```bash
brench https://api.example.com/items -m POST \
  -H "Content-Type: application/json" -H "Authorization: Bearer $TOKEN" \
  -b '{"name":"x"}' --rate 50 -d 30s
brench https://api.example.com/upload -m POST --body-file payload.json -H "Content-Type: application/json"
```

In a config file write `Authorization: ${env:TOKEN}`; brench fills it in when it loads the file, and reports never store it.

## Log in as many users from a CSV file

Put the users in a CSV with a header row and read the columns as `{{.Data.<column>}}`. `unique` gives each user to exactly one iteration and ends the run when they are used up; `per-worker` keeps one user per worker for the whole run.

```bash
brench https://api.example.com/login -m POST --content-type application/json \
  -b '{"email": "{{.Data.email}}", "password": "{{.Data.password}}"}' \
  --data users.csv --data-mode unique --check status=200 --check json=token --slo 'checks>99%'
```

For a whole journey (log in, browse, pick a random item from a listing) see [examples/data-login.yaml](../../examples/data-login.yaml), which runs against `go run ./scripts/sessionapp`. Row values never appear in reports, only the file name and the row count. More in [Test data](config.md#test-data) and [Checks](config.md#checks).

## I already have a curl command

```bash
brench curl -c 20 -d 30s -- curl https://api.example.com/items -H 'Accept: application/json'
brench curl --print-config -- curl https://api.example.com/me -H "Authorization: Bearer $TOKEN" > me.yaml
```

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

## Is the new version faster?

Interleaved rounds and a significance test, not two runs eyeballed side by side.

```bash
brench vs https://old.example.com/api https://new.example.com/api --rate 200 --label-a v1 --label-b v2
brench vs http://127.0.0.1:3000/ http://127.0.0.1:3001/ --allow-private -c 20 --rounds 10 --md -
```

## Fail CI when it gets slower

```bash
# thresholds: exit 1 when p99 or the error rate is over the limit
brench run -f examples/ci-thresholds.yaml --junit brench.xml --md "$GITHUB_STEP_SUMMARY"

# regression gate: the PR build against the base build, interleaved
brench gate --baseline-target http://127.0.0.1:3000/ http://127.0.0.1:3001/ --allow-private -c 4 -d 5s
```

The GitHub Action and baseline files: [CI and load gates](ci.md).

## Share a result

```bash
brench https://api.example.com/ --rate 100 -d 30s --json run.json --share-dir share/   # HTML, posters, badge
brench report run.json --html report.html
brench report run.json --md - >> "$GITHUB_STEP_SUMMARY"
```

## Use the numbers in a script

```bash
brench https://api.example.com/ -d 10s --json - | jq '.latency.p99'
```

The JSON fields are in the [report schema](../report-schema.md).

## WebSocket and gRPC

```bash
brench ws wss://api.example.com/socket --message ping --rate 200 -d 30s
brench grpc api.example.com:443 --method shop.Catalog/Get --data '{"id":7}' --rate 300 -d 30s
brench grpc 127.0.0.1:50051 --plaintext --allow-private --method pkg.Svc/Get --data '{}' -c 10
```

## An LLM endpoint

```bash
brench llm --base-url http://127.0.0.1:11434/v1 --model llama3.2 --allow-private -c 1,2,4 -n 20
```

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

See [Distributed load](distributed.md).

## When something looks wrong

| Symptom | Try |
|---|---|
| "is a private or loopback address" | add `--allow-private` (only for servers you own) |
| 100% errors | `brench doctor URL`: wrong port, TLS, or the server wants auth (401) |
| "connection refused" early in a local run on Windows | add `--warmup 5s` or lower `--max-dials-per-sec` |
| p99 jumps around between runs | longer runs, `--warmup`, `brench doctor` (power plan, battery, VM), and `brench vs` for A/B |
| Dropped requests | the target cannot keep up with `--rate`; lower it, or raise `--max-in-flight` to see the queue |

More in the [FAQ](faq.md).
