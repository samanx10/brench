# Coming from oha, hey, wrk or wrk2

These four tools take one URL and a few flags, like brench. Most commands translate flag for flag. The difference that matters is what the latency numbers mean, so read [the section on it](#what-the-numbers-mean) before you compare results.

Facts about the other tools are from their READMEs, checked in December 2026: [oha](https://github.com/hatoo/oha), [hey](https://github.com/rakyll/hey), [wrk](https://github.com/wg/wrk), [wrk2](https://github.com/giltene/wrk2). brench commands were run against `scripts/target` with this commit.

## Side by side

```bash
oha  -n 1000 -c 50 https://api.example.com/        # 1,000 requests, 50 connections
hey  -n 1000 -c 50 https://api.example.com/
brench https://api.example.com/ -n 1000 -c 50

oha  -z 30s -c 50 https://api.example.com/          # 30 seconds
wrk  -t4 -c50 -d30s https://api.example.com/
brench https://api.example.com/ -c 50 -d 30s

oha  -z 30s -q 500 --latency-correction https://api.example.com/   # fixed rate, corrected
wrk2 -t4 -c50 -d30s -R500 https://api.example.com/
brench https://api.example.com/ --rate 500 -d 30s                  # always corrected

hey  -m POST -T application/json -d '{"a":1}' https://api.example.com/items
brench https://api.example.com/items -m POST --content-type application/json -b '{"a":1}'
```

## oha

| oha | brench | Notes |
|---|---|---|
| `-n 200` (default) | `-n 200` | brench's default is a 10 s run instead. |
| `-c 50` | `-c 50` | brench's default is 10. |
| `-z 30s` | `-d 30s` | |
| `-q 500` (QPS for all) | `--rate 500` | brench always measures a fixed-rate run from the schedule. |
| `--latency-correction` | default with `--rate` | oha ignores it without `-q` or `--burst-delay`. |
| `--burst-delay`, `--burst-rate` | none | `--stages` shapes the rate over time instead. |
| `-m`, `-H`, `-d`, `-D`, `-T` | `-m`, `-H`, `-b`, `--body-file` (or `-b @file`), `--content-type` | |
| `-t 5s` (default: none) | `--timeout 5s` (default 10s) | |
| `--insecure` | `-k` | |
| `--http2` | `--http2` | |
| `--disable-keepalive` | `--disable-keepalive` | |
| `--no-tui` | `--no-live` | The live dashboard is on only at a terminal anyway. |
| `--output-format json` | `-o json` or `--json FILE` | Different schema ([brench's](https://samanx10.github.io/brench/docs/reference/report-schema.md)). |
| `--output-format quiet` | `-q` | brench `-q` prints one summary line. |
| `--unix-socket`, HTTP/3, `--db-url` | none | |

## hey

| hey | brench | Notes |
|---|---|---|
| `-n 200` (default), `-c 50` (default) | `-n 200 -c 50` | |
| `-z 30s` (then `-n` is ignored) | `-d 30s` | With both, brench stops at whichever comes first. |
| `-q 10` (**per worker**) | `--max-rate 500` for `-q 10 -c 50` | hey's limit is per worker, so the total is q × c. `--max-rate` is a total cap on a closed loop, the same kind of throttle. For an honest fixed schedule use `--rate 500`. |
| `-m`, `-H`, `-d`, `-D` | `-m`, `-H`, `-b`, `--body-file` | |
| `-T` (default `text/html`) | `--content-type` | Set it whenever you send a body; brench's default differs from hey's. |
| `-a user:pass` | `-u user:pass` | `--bearer TOKEN` for tokens. |
| `-t 20` (seconds, default 20) | `--timeout 20s` (default 10s) | |
| `-disable-keepalive` | `--disable-keepalive` | |
| `-h2` | `--http2` | |

## wrk and wrk2

| wrk / wrk2 | brench | Notes |
|---|---|---|
| `-c 50` | `-c 50` | |
| `-d 30s` | `-d 30s` | |
| `-t 4` (threads) | none | Go schedules the workers on every CPU. |
| `--latency` | always on | Percentiles from an HDR histogram of every request. |
| `--timeout 2s` | `--timeout 2s` | |
| `-H` | `-H` | |
| `-s script.lua` | config file: scenarios, templates, `--data`, `--check` | No scripting language; see below. |
| wrk2 `-R 500` (required) | `--rate 500` | |
| wrk2 `-U` (uncorrected latency) | the "service time" lines of the report | Shown next to the corrected numbers in every fixed-rate run. |

What a Lua script usually did, without Lua:

| In Lua | In brench |
|---|---|
| a random id in the path | `'https://api.example.com/items/{{randInt 1 10000}}'` |
| a value per request from a file | `--data ids.txt` and `{{.Data.line}}` |
| a POST body with a fresh id | `-b '{"id":"{{uuid}}"}'` |
| several endpoints in a mix | a weighted scenario ([Config files](https://samanx10.github.io/brench/docs/config.md#weighted-mix)) |
| log in, then call with the token | a sequence scenario with `extract` |
| count responses with a field | `--check json=data.id` |

## What the numbers mean

Most differences between brench and these tools are on purpose:

- **Closed loop (default) vs a schedule.** `-c 50` in every tool, brench included, is a closed loop: a connection sends again only after its answer. When the server stalls, all of them send less, so the stall barely shows in the percentiles. wrk2's README says plain wrk "exhibits a strong Coordinated Omission effect" for this reason. brench's report says so under "Coordinated omission" and suggests a rate.
- **With a rate, brench counts the wait.** `--rate N` measures each request from when it was due (like wrk2 and `oha --latency-correction`), so the tail includes the time requests waited behind a slow one. oha measures from the actual send unless you pass `--latency-correction`; hey's `-q` is only a throttle. Expect brench's p99 at a fixed rate to be higher than hey's or plain oha's. It is closer to what users wait.
- **Warmup is left out** of every number with `--warmup`.
- **Throughput is over the measured window**, without warmup or the drain at the end.
- **Reads at most 1 MiB of each response body** (`MAX_RESPONSE_BODY_BYTES`) and never asks for compression.

Compare closed with closed (`oha -c 50` and `brench -c 50`), or a rate with a rate (`wrk2 -R 500`, `oha -q 500 --latency-correction`, `brench --rate 500`). A measured comparison of brench, oha, k6, vegeta and wrk2 on the same server is in [the reference-tools case study](https://samanx10.github.io/brench/docs/case-studies/reference-tools.md).

## What brench adds

- A plain-English "What this means" section and a verdict line in every report.
- `brench vs A B`: two targets in alternating rounds with a significance test, instead of two runs compared by eye.
- `--slo 'p99<250ms'` to fail a run, `brench gate` for CI, JSON/Markdown/JUnit/HTML reports.
- Scenarios, test data and checks for multi-step flows, WebSocket (`brench ws`), gRPC (`brench grpc`) and LLM streaming (`brench llm`).

## What brench does not do

- No Lua or other scripting (wrk's `request`/`response` hooks).
- No per-request result rows (oha `--db-url`), no Unix sockets, no HTTP/3.
- No thread count: brench sizes itself to the machine. If the load generator runs out of CPU, its numbers are a floor for any tool; the report prints brench's own CPU use.
- Private and loopback targets need `--allow-private`, which oha, hey and wrk do not ask for.

## Next

- [Recipes](https://samanx10.github.io/brench/docs/recipes.md), [Concepts](https://samanx10.github.io/brench/docs/concepts.md) (coordinated omission from zero), [Reading results](https://samanx10.github.io/brench/docs/reading-results.md).
