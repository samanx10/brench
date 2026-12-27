# brench next to oha, k6, vegeta, wrk2 and ghz

**Same machine, same target, tools taking turns.** Re-measured in Sprint 9 with the Sprint 8 engine (brench's own HTTP/1.1 client), natively on the Mac. In a closed loop brench reached **95 to 97% of oha's throughput (median 156k against 164k req/s) with 12% more CPU per request** (2.58 against 2.28 CPU-seconds per 100k). It was level with wrk and ahead of k6 and vegeta. At the same fixed rate (10,000 req/s) brench used the **least CPU of the five tools**: 3.5 s per 100k requests, against 5.2 s for oha and vegeta. At a low rate through a stalling server it used about twice oha's CPU. Every open-model tool reported the stall, brench included; oha's default mode hid it. For gRPC, brench sent 1.5 times as many calls as ghz with a quarter of the CPU per call.

This page is the evidence behind the comparisons in the README and the launch posts. Where brench loses, it says so. The Sprint 7 measurement (Docker, before Sprint 8) is kept below as history. Its numbers are not directly comparable with Sprint 9's, because the setup changed (see [what changed](#what-changed-since-sprint-7)).

## Sprint 9: the Sprint 8 engine, native macOS

### Setup

- **Machine**: the same MacBook Air (Apple M5, 4 performance + 6 efficiency cores, 24 GB, macOS 26.6). It was on battery (73% to 64%) with Low Power Mode off. Nothing else was running: before the batch the load average was 2.8 and falling (from building the tools), and no process was above 11% CPU. During the runs the load average was 5 to 16. That is the benchmark itself: target plus tool on 10 cores.
- **Native, not Docker**: Docker Desktop was not running and was not started for this. Every tool and the target ran as darwin/arm64 processes on loopback. macOS has no `taskset`, so **target and tool shared all 10 cores**. In Sprint 7 they were pinned to separate vCPUs.
- **brench**: the `sprint8` tree (`f169861`, go1.27.5). It ran in its default mode (its own HTTP/1.1 client for plain `http://` GETs) and with `BRENCH_HTTP_CLIENT=nethttp` (everything through net/http, as before Sprint 8), interleaved with the other tools. A separate Sprint 9 workstream extends the direct path to https and POST. These numbers are for the sprint8 tree, where https and POST still go through net/http, except in the section marked "s9/h1 build".
- **Other tools**: oha 1.17.0 and wrk 4.2.0 (Homebrew); k6 v2.4.0, vegeta v12.13.0 and ghz v0.121.0 (built with `go install` at those tags). **wrk2 was not measured.** It has no macOS package and was not built from source for this batch, so the wrk2 closed-loop and stall reruns that Sprint 7 left open are still open. wrk (without the 2) stands in for the closed loop.
- **Order**: one round runs every tool once, back to back. There were 5 rounds for the closed loops and 3 for the fixed-rate and stall runs. The tables show medians with the range of the rounds.
- **CPU**: user + system CPU seconds of the tool's process tree (bash `time`, target not included), divided by the requests it completed. On macOS most of it is system time (kqueue and socket calls): brench used 10.6 s user against 29.5 s system per closed-loop run.
- **Thermal**: the fanless laptop slowed down through the closed-loop section. Every tool lost about 18% from round 1 to round 5 (brench 169k to 139k, oha 176k to 144k). The tools take turns within a round, so the per-round ratios stayed steady even though the absolute numbers drifted: brench/oha throughput was 0.955 to 0.975 in all 5 rounds.
- **Date**: 2026-12-25, 19:42 to 20:07 IST.

Scripts: [run-s9.sh](https://samanx10.github.io/brench/docs/case-studies/reference-tools/run-s9.sh) (closed loop, stall, gRPC), [run-s9-rate.sh](https://samanx10.github.io/brench/docs/case-studies/reference-tools/run-s9-rate.sh) (fixed rate), [run-s9-h1.sh](https://samanx10.github.io/brench/docs/case-studies/reference-tools/run-s9-h1.sh) (s9/h1 build) and [parse.py](https://samanx10.github.io/brench/docs/case-studies/reference-tools/parse.py). Raw output is in `reference-tools/raw/s9/` ([log](https://samanx10.github.io/brench/docs/case-studies/reference-tools/raw/s9/log.txt), [summary](https://samanx10.github.io/brench/docs/case-studies/reference-tools/raw/s9/summary.txt)).

```bash
cd docs/case-studies/reference-tools
# brench target grpctarget oha wrk k6 vegeta ghz on PATH
OUT=raw/s9 bash run-s9.sh && OUT=raw/s9 bash run-s9-rate.sh
python3 parse.py raw/s9
```

### Closed loop, maximum throughput

50 connections, 10 s, `GET /`, 5 rounds.

| Tool | req/s (median) | range | p50 | p99 | CPU per 100k req |
|---|---:|---|---:|---:|---:|
| oha `-c 50 -z 10s` | **163,690** | 143,570–175,730 | 0.231 ms | 1.40 ms | 2.28 s |
| wrk `-t6 -c50 -d10s` | 161,513 | 145,764–168,883 | 0.198 ms | 0.84 ms | **2.24 s** |
| brench `run -c 50 -d 10s` | 156,414 | 139,106–169,043 | 0.287 ms | 1.13 ms | 2.58 s |
| brench, `BRENCH_HTTP_CLIENT=nethttp` | 145,146 | 127,094–154,655 | 0.298 ms | 1.29 ms | 3.28 s |
| k6 `--vus 50 --duration 10s` | 120,345 | 109,335–135,378 | 0.329 ms | 1.46 ms | 4.49 s |
| vegeta `-rate=0 -workers=50 -max-workers=50` | 97,396 | 86,585–106,514 | 0.256 ms | 1.20 ms | 5.13 s |

- **oha is still ahead, but only a little.** Round by round, brench reached 95.5 to 97.5% of oha's throughput and used 10 to 13% more CPU per request. wrk was level with oha. Sprint 7's "oha needs less than half the CPU" does not hold on this machine. [What changed](#what-changed-since-sprint-7) shows how much of that comes from Sprint 8 and how much from the setup.
- **Sprint 8's own client against net/http, in the same binary**: 8 to 13% more throughput and 21 to 24% less CPU per request in every round (median 2.58 against 3.28 s). That is half the 48% measured on Windows. On macOS most of a request's CPU is system time in the kernel, which a user-space client cannot remove.
- In a closed loop the tail latencies are service times; all tools' p99s were between 0.8 and 1.5 ms. oha's "aborted due to deadline" (40 to 50 per run) are requests still in flight when `-z` ended, not failures.

### Fixed rate: CPU for the same work

10,000 req/s (brench's default `--rate` cap) for 10 s against the plain target, 3 rounds. In a closed loop every tool runs as fast as it can, so CPU per request there also measures how hard it polls. Here every tool does the same work.

| Tool | Sent | CPU per 100k req | p50 | p99 |
|---|---|---:|---:|---:|
| brench `run --rate 10000` | 100,000, 0 dropped | **3.52 s** | 0.046 ms | 0.075 ms |
| brench, `nethttp` | 100,000, 0 dropped | 5.15 s | 0.064 ms | 0.114 ms |
| oha `-q 10000 -c 50` | 99,989–99,990 | 5.18 s | 0.276 ms | 0.499 ms |
| oha `... --latency-correction` | 99,989 | 5.19 s | 0.321 ms | 0.559 ms |
| vegeta `-rate=10000` | 100,000 | 5.21 s | 0.035 ms | 0.060 ms |
| k6 `constant-arrival-rate` | 100,001 | 6.17 s | 0.031 ms | 0.064 ms |

The three rounds of each tool were within 2% of each other.

- **At an equal, moderate rate brench was the cheapest of the five**, with about a third less CPU than oha and vegeta. Its own client used 32% less CPU than net/http here.
- brench measures latency from the intended send time, so its p50 includes its own sending delay. Its service-time p50 was 0.027 ms, and 0.02 to 0.12% of requests started late. vegeta and k6 measure from the actual send. oha's p50 of 0.28 ms, 6 to 9 times the others', comes from oha itself: the target answers in microseconds for every tool.
- A first attempt at 50,000 req/s was refused by brench's `--rate` cap (`MAX_REQUESTS_PER_SECOND` raises it). It was not repeated with the cap raised.

### Constant rate through a stall: who reports it?

This repeats the Sprint 7 test below: `/stall?every=2&for=500` at 2,000 req/s for 20 s. A correct open-model measurement has **p90 ≈ 300 ms, p99 ≈ 480 ms, max ≈ 500 ms**. 3 rounds; the table shows ranges.

| Tool | Sent / measured | p50 | p90 | p99 | max | CPU per 100k | Reports the stall? |
|---|---|---:|---:|---:|---:|---:|---|
| brench `--rate 2000` | 40,000, 0 dropped | 0.21–0.24 ms | 307–308 ms | 488 ms | 511–516 ms | 16.0 s | yes |
| brench, `nethttp` | 40,000, 0 dropped | 0.26–0.29 ms | 309–310 ms | 490 ms | 514–515 ms | 25.6 s | yes |
| oha, default `-q 2000 -c 50` | 39,998 | 0.15 ms | **0.70–0.73 ms** | 482 ms | 502–503 ms | 7.9 s | **no**: p90 is 400x too low |
| oha `--latency-correction` | 39,958–40,000 | 0.17 ms | 306–308 ms | 480–482 ms | 501–503 ms | 8.1 s | yes |
| oha `-c 1000` | 39,880–40,000 | 0.15–0.16 ms | 301–306 ms | 483–486 ms | 508–509 ms | 8.5 s | yes |
| k6 `constant-arrival-rate` | 38,938–39,018, **983–1,062 dropped** | 0.16 ms | 306–313 ms | 488 ms | 511–514 ms | 32.5 s | yes, and says it fell behind |
| vegeta `-rate=2000` | 40,000 | 0.18 ms | 309–311 ms | 489–491 ms | 513–519 ms | 26.8 s | yes |

- The Sprint 7 result holds: every open-model tool reported the stall, and oha's default hid it at p90.
- **brench's send lateness was gone here.** 0.23 to 0.25% of requests started late (Sprint 7 in Docker: 15 to 17%). Latency p50 was 0.21 to 0.24 ms against a service-time p50 of 0.14 ms (Sprint 7: 1.0 against 0.21 ms). net/http mode also had only 0.39 to 0.66% late starts, so most of this change comes from running natively on macOS instead of in a Linux VM, not from Sprint 8.
- **At this low rate, through stalls, brench needed about twice oha's CPU** (16.0 against 7.9 s per 100k), though still less than k6 and vegeta. brench wakes up for every send in the idle time between them, and holds up to 1,000 requests in flight through each stall, where oha keeps a fixed 50 connections.

### gRPC: ghz and `brench grpc`

Same commands as Sprint 7, `--connections 1`, 5 closed rounds and 3 stall rounds. gRPC does not use the HTTP/1.1 client, so there is one brench row.

| Tool | calls/s (median) | range | p50 | p99 | CPU per 100k calls |
|---|---:|---|---:|---:|---:|
| brench `grpc -c 50 -d 10s` | **129,393** | 126,179–141,452 | 0.367 ms | 0.78 ms | **1.98 s** |
| ghz `-c 50 -z 10s` | 84,549 | 81,913–90,699 | 0.362 ms | 1.04 ms | 7.43 s |

brench sent 1.52 to 1.56 times as many calls as ghz in every round, at a quarter of the CPU per call. ghz's 2 to 43 errors per run are calls cut off at its deadline.

At 1,000 calls/s through stalls, brench reported the stall (p90 305–307 ms, p99 485–488 ms). ghz with `-c 50` hid it (p90 **1.31–1.40 ms**); ghz with `-c 1000` reported it (p90 305–307 ms). CPU per 100k calls at this rate: brench 37 s, ghz 44 s (`-c 50`) and 53 s (`-c 1000`).

### s9/h1 build: HTTPS GET and POST

These rows come from a different build: branch `s9/h1` (`a55fc48`), where the direct HTTP/1.1 path also covers https and every method. They are not the sprint8 tree. They ran right after the batch above, in the same way: closed loop, 50 connections, 10 s, 3 rounds, both brench modes interleaved with oha. The target was `scripts/target -tls-h1` (HTTPS with HTTP/1.1 only) and the plain target for POST.

- `brench run` has no flag to trust a self-signed certificate, and Go on macOS ignores `SSL_CERT_FILE`. So the **HTTPS brench rows ran through the engine's `BenchmarkEngineExternal` test binary** (`BRENCH_BENCH_CA`, 50 workers, one 10 s run), not the CLI; oha used `--insecure`.
- POST sent a 13-byte JSON body: `brench run -m POST -b '{"hello":"x"}' -H 'Content-Type: application/json'` and `oha -m POST -d ... -T application/json`.

| Request | Tool | req/s (median) | range | p50 | p99 | CPU per 100k req |
|---|---|---:|---|---:|---:|---:|
| HTTPS GET | oha `--insecure` | **158,381** | 151,105–165,079 | 0.181 ms | 2.81 ms | **2.50 s** |
| HTTPS GET | brench (s9/h1, engine benchmark) | 156,718 | 152,696–165,496 | 0.280 ms | 1.21 ms | 2.56 s |
| HTTPS GET | brench, `nethttp` | 141,673 | 127,399–145,150 | 0.301 ms | 1.34 ms | 3.42 s |
| POST | oha | **130,344** | 128,889–137,437 | 0.313 ms | 1.45 ms | **2.80 s** |
| POST | brench (s9/h1) | 123,861 | 122,930–135,185 | 0.356 ms | 1.44 ms | 3.30 s |
| POST | brench, `nethttp` | 112,043 | 111,218–114,477 | 0.385 ms | 1.63 ms | 4.15 s |

- **HTTPS GET: level with oha.** Round by round, brench had 0.99 to 1.01 times oha's throughput and 1.01 to 1.02 times its CPU per request. Against net/http in the same binary it used 25 to 29% less CPU.
- **POST: oha is ahead.** brench had 0.95 to 0.98 times oha's throughput and used 13 to 18% more CPU per request; against net/http it used 20 to 26% less.
- None of the runs failed a request.

### What changed since Sprint 7

| | Sprint 7 (Docker, pinned) | Sprint 9 (native, shared cores) |
|---|---|---|
| brench closed, req/s | 176k | 156k (own client), 145k (nethttp) |
| oha closed, req/s | 173k | 164k |
| CPU per 100k, brench / oha | 2.53 / 1.14 s = 2.2x | 2.58 / 2.28 s = 1.13x |
| brench own client / nethttp CPU, same binary | (no own client) | 0.77x closed, 0.68x at 10,000/s |

The ratio to oha moved from 2.2x to 1.13x. But **brench's own CPU per request barely moved (2.53 to 2.58 s), while oha's doubled (1.14 to 2.28 s)**, so most of that change comes from the setup. oha, a Rust tool on tokio, is much cheaper in a Linux VM than natively on macOS, where every tool pays macOS's system-call cost. Sprint 8's own share, measured inside one binary on one machine, is 23% less CPU in the closed loop and 32% less at a fixed rate, compared with net/http. Linux bare metal was not measured; expect oha's lead to be larger there than on macOS.

## Sprint 7: before Sprint 8, in Docker

This is the original measurement, with the Sprint 7 engine (every request through net/http). It is kept as history. The setup differs from Sprint 9: a Linux VM in Docker Desktop, with pinned vCPUs.

### Setup

- **Machine**: MacBook Air, Apple M5 (4 performance + 6 efficiency cores), 24 GB, macOS 26.6. Everything ran inside one Linux container in Docker Desktop 29.8.2 (Linux 7.0.14-linuxkit, arm64, 10 vCPUs, 8 GB).
- **Pinning**: the target on vCPUs 0–3 (`taskset -c 0-3`), the load tool on vCPUs 4–9. The VM's vCPUs are not tied to particular host cores, so a tool may land on performance or efficiency cores.
- **Target**: `scripts/target` (Go `net/http`) for HTTP, `scripts/grpctarget` for gRPC, from this repository. A fresh target per section; the stall phase is aligned to its start.
- **Order**: one round runs every tool once, back to back; rounds repeat. Medians of the rounds are shown, with every round in the raw files.
- **CPU**: user + system CPU seconds of the tool's process tree (bash `time`), divided by the requests it completed.
- **Versions** (`raw/versions.txt`): brench at `614eafa` (go1.27.5), oha 1.17.0, k6 v2.4.0, vegeta v12.13.0, ghz v0.121.0, all official release binaries for linux/arm64. wrk2 has no releases: it was built from source at `44a94c1` (the last commit, 2019) with three arm64 patches (below).
- **Date**: 2026-12-25.

Everything is reproducible from this folder: [Dockerfile](https://samanx10.github.io/brench/docs/case-studies/reference-tools/Dockerfile), [run.sh](https://samanx10.github.io/brench/docs/case-studies/reference-tools/run.sh) (all three comparisons), [run-batch2.sh](https://samanx10.github.io/brench/docs/case-studies/reference-tools/run-batch2.sh) (wrk2 after its fix), [parse.py](https://samanx10.github.io/brench/docs/case-studies/reference-tools/parse.py) (the tables), [k6-closed.js](https://samanx10.github.io/brench/docs/case-studies/reference-tools/k6-closed.js), [k6-rate.js](https://samanx10.github.io/brench/docs/case-studies/reference-tools/k6-rate.js), [build-wrk2.sh](https://samanx10.github.io/brench/docs/case-studies/reference-tools/build-wrk2.sh).

```bash
docker build -f docs/case-studies/reference-tools/Dockerfile -t brench-ref .
cd docs/case-studies/reference-tools
docker run --rm -v "$PWD/raw:/out" -v "$PWD:/ref:ro" brench-ref bash /ref/run.sh
python3 parse.py raw
```

### (a) Closed loop, maximum throughput

50 connections, 10 s, `GET /` (a 12-byte body), 3 rounds.

| Tool | Command | req/s (median) | rounds | p50 | p99 | CPU per 100k req |
|---|---|---:|---|---:|---:|---:|
| brench | `brench run URL -c 50 -d 10s` | **176,176** | 179,144 · 176,176 · 166,489 | 0.186 ms | 1.56 ms | 2.53 s |
| oha | `oha -c 50 -z 10s` | 173,023 | 287,907 · 168,325 · 173,023 | 0.177 ms | 1.86 ms | **1.14 s** |
| k6 | `k6 run --vus 50 --duration 10s` (`http.get`) | 139,958 | 139,958 · 148,983 · 116,676 | 0.228 ms | 1.84 ms | 3.64 s |
| vegeta | `vegeta attack -rate=0 -workers=50 -max-workers=50` | 111,638 | 115,380 · 111,638 · 81,305 | 0.166 ms | 1.75 ms | 3.62 s |
| wrk2 | `wrk2 -t6 -c50 -d10s -R1000000` | not measured | see below | | | |

- **brench and oha are tied on throughput at the median, but oha is the faster load generator.** It used 1.14 CPU-seconds per 100k requests against brench's 2.53, and in its first round it reached 288k req/s, which no other tool came near. brench used about 4.4 of its 6 vCPUs; oha about 2 to 3. In rounds 2 and 3 something other than the tool capped every run near 170k (most likely the target's 4 vCPUs, or the laptop throttling: it is fanless and was on battery for this batch). So against a faster target, or with fewer cores for the load tool, expect oha to beat brench by up to about 2x.
- k6 and vegeta are 20 to 40% behind both, at a similar CPU cost per request to each other.
- Tail latencies in a closed loop are service times and all tools agree within noise (p99 1.5 to 1.9 ms).
- oha counts the requests still in flight when `-z` ends as "aborted due to deadline" (47 to 50 per run). They are not failures and are left out here.
- **wrk2 has no closed-loop mode** (`-R` is required). With a huge `-R` it does not act as a throughput test: in the batch where it ran (see [the discarded batch](#what-went-wrong)) it delivered a fraction of the other tools' rate with latencies of seconds, as its own schedule fell behind. Use wrk (without the 2) for that; wrk2 is for fixed rates, which is what (b) tests.

### (b) Constant rate through a stall: who reports it?

`/stall?every=2&for=500`: answers instantly, except that for 500 ms of every 2 s it holds every request until the stall ends. At 2,000 req/s for 20 s, a quarter of the arrivals land in a stall and wait on average 250 ms, so a correct open-model measurement has **p90 ≈ 300 ms, p99 ≈ 480 ms, max ≈ 500 ms**. 2 rounds; both shown where they differ.

| Tool | Command | Sent / measured | p50 | p90 | p99 | max | Reports the stall? |
|---|---|---|---:|---:|---:|---:|---|
| brench | `brench run URL --rate 2000 -d 20s` (default max 1,000 in flight) | 40,000, 0 dropped | 1.0 ms | **305–307 ms** | 486 ms | 512–525 ms | yes |
| oha, default | `oha -q 2000 -c 50 -z 20s` | 39,999 | 0.18 ms | **0.38–0.57 ms** | 482 ms | 503 ms | **no**: p90 is 600x too low |
| oha, corrected | `... --latency-correction` | 39,996–39,998 | 0.26–1.1 ms | 306–320 ms | 482–488 ms | 507 ms | yes |
| oha, 1,000 connections | `oha -q 2000 -c 1000 -z 20s` | 39,974–39,999 | 0.22 / 13.8 ms | 304 / 425 ms | 484 / 968 ms | 508 / 1,339 ms | yes; round 2 inflated (below) |
| k6 | `constant-arrival-rate`, rate 2000, maxVUs 2000 | 38,385 / 37,618, **1,618 / 2,383 dropped** | 0.17–0.34 ms | 309–311 ms | 487–489 ms | 511–523 ms | yes, and says it fell behind |
| vegeta | `vegeta attack -rate=2000 -duration=20s` | 40,000 / 39,998 | 0.18 ms | 305 ms | 484–486 ms | 511–513 ms | yes |
| wrk2 | `wrk2 -t4 -c50 -d20s -R2000` | 39,913 | 13.3 ms | 346 ms | 493 ms | 519 ms | yes (busy-host batch, 1 of 2 runs; the other aborted) |

- **brench is not unique here.** vegeta, k6's arrival-rate executor, wrk2 and oha with `--latency-correction` all reported the same p90 and p99. brench's claim is that it does this by default when you give a rate, puts service time next to it (here service p99 485 ms: the stall is inside the server) and counts drops; not that it is the only tool that can.
- **oha's default hides the stall at p90.** It measures from when a request was actually sent, and with 50 connections all blocked in a stall, the requests due meanwhile wait inside oha and are sent late, so their wait is not counted. Its p99 still catches the 50 requests per stall that were in flight. `--latency-correction` fixes it.
- **k6 dropped 4 to 6% of the iterations** because it could not start VUs fast enough at the stall (it began with 200 pre-allocated). It reports them as `dropped_iterations`, which is the honest way to fail. brench had no drops at the default `--max-in-flight 1000`, which is just enough for 2,000 req/s × 0.5 s.
- brench's p50 (1.0 ms) is higher than vegeta's, k6's and uncorrected oha's (0.2 to 0.3 ms). Its service-time p50 was 0.21 ms, the same as theirs; the other 0.8 ms is brench's own lateness in sending (15–17% of requests started late, by up to 7 to 20 ms right after a stall released 1,000 replies at once). brench measures from the intended send time, so it counts that lateness against itself; vegeta, k6 and uncorrected oha measure from the actual send and would not show theirs. oha's corrected p50 (0.26–1.1 ms) shows the same effect. Still, it is lateness a faster sender would not have.
- **oha with 1,000 connections, round 2** reported p99 968 ms and max 1.34 s, above the 500 ms stall, while round 1 was correct. brench's gRPC round 2 in (c), a few minutes later, was also off. Something on the host disturbed those minutes; we did not find what.

### (c) gRPC: ghz and `brench grpc`

`scripts/grpctarget`, method `brench.target.Target/Echo`, one HTTP/2 connection for both tools (`--connections 1`, brench's default).

**Closed loop, 50 concurrent calls, 10 s, 3 rounds** (`brench grpc ADDR --plaintext --method M --data '{"message":"hi"}' -c 50 -d 10s` against `ghz --insecure --call M -d '...' -c 50 -z 10s --connections 1`):

| Tool | calls/s (median) | rounds | p50 | p99 | CPU per 100k calls |
|---|---:|---|---:|---:|---:|
| brench | **58,483** | 78,680 · 34,136 · 58,483 | 0.78 ms | 2.23 ms | **2.92 s** |
| ghz | 31,963 | 31,963 · 33,417 · 26,038 | 0.80 ms | 4.68 ms | 14.60 s |

brench sent 1.8 times as many calls per second with a fifth of the CPU per call. Part of that is design: brench encodes the request once and does not decode replies; ghz builds and decodes dynamic messages per call and keeps per-call details for its report. The rounds varied 2x for brench, so treat the ratio as rough. ghz's 24 and 5 `Unavailable` errors in rounds 2 and 3 are calls cut off when its deadline closed the connection.

**1,000 calls/s through stalls** (`stallEveryS 2, stallForMs 500`), 10 s, 2 rounds:

| Tool | Command | p50 | p90 | p99 | Reports the stall? |
|---|---|---:|---:|---:|---|
| brench | `brench grpc ... --rate 1000 -d 10s` | 0.83 / 14.2 ms | 303 / 347 ms | 483 / 550 ms | yes |
| ghz, 50 workers | `ghz ... --rps 1000 -c 50` | 0.17 / 0.70 ms | **4.1 / 16.2 ms** | 484 / 480 ms | **no** at p90 |
| ghz, 1,000 workers | `ghz ... --rps 1000 -c 1000` | 1.6 / 2.1 ms | 307 / 273 ms | 487 / 489 ms | yes |

ghz paces with `--rps` but measures from the actual send, so with 50 workers it is a closed loop with a speed limit and hides the stall at p90, like oha's default. With 1,000 workers it never runs out and reports it. brench's round 2 is the disturbed period noted in (b): service-time p50 rose to 6.5 ms and 51% of calls started late, so its generator was being held up. ghz's errors (4 to 429 per run) are the calls in flight when the 10 s ended, which with a 500 ms stall at the end of the run can be hundreds.

### wrk2 on arm64

wrk2 does not build on arm64 as published (`build-wrk2.sh` documents each patch):
1. its bundled LuaJIT 2.0 has no arm64 port, so it links Debian's LuaJIT 2.1, with `-DluaL_reg=luaL_Reg` for the old Lua 5.0 name;
2. `src/hdr_histogram.c` includes `x86intrin.h`, which it does not use;
3. `parse_args` stores `getopt_long`'s result in a `char`. On arm64 `char` is unsigned, so the end marker `-1` never matches and every command line prints the usage. It was changed to `int`.

With these it runs, but in one of the two stall runs it aborted on `hdr_histogram.c:53: counts_index: Assertion 'bucket_index < h->bucket_count' failed`. We did not debug wrk2 further; on amd64 none of the patches are needed.

### What went wrong

- **A second batch was discarded.** It was meant to repeat (a) with 5 rounds and wrk2 after its fix. A video render started on the same laptop during it (load average 170+); from round 2 on, every tool fell from 65k–110k to 1k–7k req/s. Its raw output is kept in `raw/discarded-busy-host/` ([log](https://samanx10.github.io/brench/docs/case-studies/reference-tools/raw/discarded-busy-host/log.txt)) and no number on this page comes from it except wrk2's single stall run, marked as such.
- The first batch ran on battery (13% to 7%, Low Power Mode off), which can throttle a fanless laptop; the 288k oha round and the later ~170k rounds may be that.
- Two rounds of (b) and (c) per tool are enough to see who reports a 500 ms stall, which is a 600x effect. They are not enough for small differences, and none are claimed.
- Raw files: ghz's per-call `details` and brench's `samples` were removed before committing (`parse.py --compact`); every summary field is untouched.

### Caveats

- One machine, one target, loopback. A real network adds latency and changes which tool runs out of what first.
- Each tool has options that may make it faster (oha `--http-version`, k6 `--compatibility-mode`, vegeta `-connections`, more ghz connections). We used each tool's defaults plus the flags needed to match the load, as a user would.
- The target on 4 vCPUs is fast but not infinitely fast; in (a) it is probably the cap for every tool except oha's best round.
