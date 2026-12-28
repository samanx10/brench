# Coming from vegeta

vegeta is a constant-rate HTTP load tool built around Unix pipes: `attack` writes binary results, `report`, `plot` and `encode` read them. brench does the same job in one command and writes its reports at the end of the run.

vegeta facts below are from the [vegeta README](https://github.com/tsenart/vegeta), checked in December 2026. brench commands were run against `scripts/target` with this commit.

## The same test, side by side

```bash
# vegeta
echo "GET https://api.example.com/items" | vegeta attack -rate=200 -duration=30s | tee results.bin | vegeta report
vegeta report -type=json results.bin > report.json
vegeta plot results.bin > plot.html

# brench
brench https://api.example.com/items --rate 200 -d 30s --json report.json --html report.html
```

## Flags and commands

| vegeta | brench | Notes |
|---|---|---|
| `attack -rate=200` (default `50/1s`) | `--rate 200` | Requests per second on a fixed schedule. brench has no `/1m` units; use a per-second rate. |
| `-rate=0 -max-workers=50` | `-c 50` | Closed loop: each worker waits for its answer. This is brench's default (`-c 10`). |
| `-duration=30s` (default: forever) | `-d 30s` (default 10s) | |
| `-workers`, `-max-workers` | `--max-in-flight N` | brench starts what the schedule needs up to the cap, then counts arrivals as dropped. |
| `-timeout=30s` | `--timeout 30s` (default 10s, 1 to 60 s) | |
| `-header 'K: V'` | `-H 'K: V'` | |
| `-body file.json` | `-b @file.json` or `--body-file file.json` | |
| `-insecure` | `-k` | |
| `-http2` (default on) | `--http2` to force it; HTTP/1.1 by default for `http://`, h2 is offered over TLS | |
| `-keepalive=false` | `--disable-keepalive` | |
| `-connections` (idle connections per host) | `--max-conns N` | Not the same knob: brench caps open and idle connections per host, and a request that waits for one counts the wait in its latency. Usually leave it unset. |
| `-targets file` (many requests) | a weighted scenario in a config file | See below. |
| `-lazy` | none | Targets are fixed in the config; `--data` streams values from a file into templates instead. |
| `report` (text) | the terminal report | Printed at the end of every run. |
| `report -type=json` | `--json out.json` or `-o json` | The full report ([schema](https://samanx10.github.io/brench/docs/reference/report-schema.md)). |
| `report -type='hist[0,10ms,50ms]'` | the "Distribution" section | Buckets are chosen for you. |
| `report -type=hdrplot` | none | The JSON report has the percentiles and histogram. |
| `report -every=1s` | the live dashboard, `--csv` per-second windows | |
| `plot` | `--html report.html` | Latency over time and more, in one self-contained file. |
| `encode` to CSV | `--csv out.csv` (per-second), `-o csv:steps` (per step) | brench does not keep one row per request. |
| `vegeta/lib` (Go library) | `github.com/samanx10/brench/bench` | `bench.Run` from any Go program, `brenchtest` inside `go test` ([Go library](https://samanx10.github.io/brench/docs/go-library.md)). |

### A targets file becomes a scenario

```text
# vegeta targets.txt
GET https://api.example.com/items
POST https://api.example.com/items
Content-Type: application/json
@body.json
```

```yaml
# brench.yaml
requestsPerSecond: 200
durationSeconds: 30
scenario:
  mode: weighted             # each request picks one step; equal weights by default
  steps:
    - url: https://api.example.com/items
    - method: POST
      url: https://api.example.com/items
      headers:
        Content-Type: application/json
      body: '{"name": "item-{{randInt 1 100000}}"}'
```

```bash
brench run -f brench.yaml
```

vegeta round-robins its targets; a weighted scenario picks by weight at random, and the report has latency, errors and status codes per step. `brench curl` turns one curl command into a run, and `brench import har` / `import openapi` write a scenario for you ([Import](https://samanx10.github.io/brench/docs/import.md)).

## What brench does differently

- **Latency from the schedule, measured.** vegeta's README says it "avoids nasty Coordinated Omission"; brench's fixed-rate runs measure each request from when it was due and print the service time next to it, so the report shows how much of the tail was queueing ("Coordinated omission" section, `omission` in the JSON).
- **Dropped, not late.** When `--max-in-flight` requests are already open, a new arrival is counted as dropped and the report says so, rather than silently sending fewer requests.
- **Warmup excluded:** `--warmup 10s`.
- **A plain-English reading** at the end of each report, a versus test (`brench vs A B`) and a CI gate (`brench gate`) with statistics.
- **Safety.** Private and loopback targets need `--allow-private`.

## What brench does not do

- **No pipes of per-request results.** There is no binary results stream to `tee`, merge or re-encode; brench writes a summary report (JSON, CSV per second, HTML, Markdown, JUnit).
- **No arbitrary rate units** (`-rate=10/1m`) and no `hdrplot` output.
- **No dynamic targets from stdin** (`-lazy`). Use `--data` with templates for per-request values.

## Next

- [Recipes](https://samanx10.github.io/brench/docs/recipes.md), [Config files](https://samanx10.github.io/brench/docs/config.md), [Reading results](https://samanx10.github.io/brench/docs/reading-results.md).
