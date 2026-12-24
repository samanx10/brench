# Getting started

Install brench, run your first benchmark and read the report. It takes about five minutes.

## Install

brench is one Go binary. You need Go 1.27.5 or newer.

```bash
go install github.com/samanx10/brench@latest
brench version
```

`go install` puts the binary in `$(go env GOPATH)/bin`. If your shell cannot find `brench`, add that folder to your `PATH`.

Other ways to get it:

- **Release binaries.** Tagged versions are built for Linux, macOS and Windows on amd64 and arm64 and attached to the GitHub release with checksums.
- **From source.** `git clone https://github.com/samanx10/brench && cd brench && make build` gives you `./brench` with the version stamped in.
- **Docker.** The image runs the web UI. Publish the port on loopback only: `docker run --rm -p 127.0.0.1:8080:8080 -v brench-data:/data brench` after `docker build -t brench .`.

## Your first run

```bash
brench https://example.com -c 50 -d 10s
```

This opens 50 connections and keeps them busy for 10 seconds. Each connection sends its next request as soon as the previous one returns. Replace `https://example.com` with a service you own or have permission to test.

While the run is going you see one live line: requests per second and p99 for the last second, errors, and requests in flight. Press Ctrl-C once to stop early. brench finishes the requests already in flight and still prints the report. Press Ctrl-C twice to quit at once.

`brench <URL>` is a shortcut for `brench run <URL>`. Flags and the URL can come in any order.

## Try it on your own machine

brench blocks loopback and private addresses unless you say they are yours. This stops a typo or a copied command from sending load into a network you did not mean to hit. For a service on your own machine, add `--allow-private`:

```bash
brench http://127.0.0.1:3000/health --allow-private -c 20 -d 5s
```

Without the flag, brench exits with code 2 and tells you which flag to add.

The repository has a small test server you can practise on. It listens on `127.0.0.1:18090`:

```bash
git clone https://github.com/samanx10/brench && cd brench
go run ./scripts/target &
brench http://127.0.0.1:18090/ --allow-private -c 20 -d 5s
```

| Route | What it does |
|---|---|
| `/` | Answers at once with a 12-byte body. |
| `/sleep?ms=N` | Waits N ms, then answers. |
| `/stall?every=S&for=MS` | Answers at once, except for MS ms every S seconds, when every request stalls. Like a garbage-collection pause or a database lock. |
| `/status?code=N` | Answers with status N. |
| `/json` | Returns `{"id": n, "token": "t-n"}`, for scenario tests. |
| `/big?kb=N` | Returns an N KB body. |

## Fixed concurrency or fixed rate

brench has two ways to send load. Pick the one that matches your question.

- **Fixed concurrency** (`-c 50`, the default). 50 clients, each waiting for its answer before asking again. Answers "how fast can 50 clients go?".
- **Fixed rate** (`--rate 200`). 200 requests every second on a fixed schedule, whether or not earlier ones came back. Answers "what do users wait at 200 requests per second?".

```bash
brench "http://127.0.0.1:18090/stall?every=2&for=500" --allow-private -c 10 -d 10s
brench "http://127.0.0.1:18090/stall?every=2&for=500" --allow-private --rate 1000 -d 10s
```

Run both against the stalling route and compare the p99 lines. The first run reports a small p99 because its 10 clients wait out each stall instead of sending. The second keeps sending on schedule, so the queue behind each stall shows up in the numbers. [Concepts](concepts.md#coordinated-omission) explains why.

## Reading the report

The report is printed when the run ends. Sections with no data are left out. This one is from a fixed-rate run against a server that stalls for 500 ms every 2 seconds (abridged):

```text
  brench  checkout API  GET http://127.0.0.1:18090/stall?every=2&for=500
          fixed rate 1,000 req/s (open model) · max 1,000 in flight
          10 s measured · 2 s warmup not counted

  Result    completed
  Requests  10,000 in 10 s  ·  999.6 req/s
  Success   99.85%  ·  15 failed
  Dropped   4  scheduled requests not sent: max in flight was full

  Latency                            from each request's scheduled send time
    p50        1.12 ms   half of requests were faster than this
    p90        2.31 ms   9 in 10 were faster
    p95        3.90 ms   19 in 20 were faster
    p99         471 ms   99 in 100 were faster: the slow end people notice
    p99.9       508 ms   999 in 1,000 were faster
    max         512 ms   the single slowest request
    mean       24.3 ms   ± 88.1 ms · averages hide the slow tail
    service    3.20 ms   p99 from actual send; the gap above is queueing

  Coordinated omission                            queueing the server caused
    Service time p99 (send to response) = 3.20 ms. Measured from when each
    request was due, people waited p99 = 471 ms.
    468 ms of that p99 was waiting in line behind slow requests.
```

Read it top to bottom:

- **Header.** What was tested, the load model, how long was measured, and how much warmup was left out.
- **Requests.** How many requests finished in the measured window, and the achieved throughput.
- **Success.** The share of responses with a 2xx or 3xx status.
- **Dropped.** Requests the schedule wanted to send while the in-flight limit was full. They are counted, never silently skipped.
- **Latency.** Percentiles from every request. p99 = 471 ms means 99 of 100 requests were faster than 471 ms.
- **service.** p99 measured from the actual send. The gap between it and p99 above is time spent waiting in line.
- **Coordinated omission.** The same story in one paragraph: service time (send to response) next to what people waited from when each request was due. A tool that waits for each answer before sending the next would send less during the stall, sample it less often and typically show an even lower p99 than the service time.

The full report also has a latency histogram, per-second sparklines, a breakdown of where the time went (DNS, connect, TLS, time to first byte, transfer), per-step numbers for scenarios, status codes and errors, assertions and the environment. Colours appear only on a terminal. `--no-color` or `NO_COLOR=1` turns them off. Green is used only for assertions that passed.

## Save the report

```bash
brench run http://127.0.0.1:18090/ --allow-private -c 20 -d 5s \
  --json out.json --md summary.md --junit out.xml
```

- `--json` writes the full report, schema v2, field by field in [report-schema.md](../report-schema.md).
- `--md` writes a Markdown summary for a pull request comment or a CI job summary.
- `--junit` writes JUnit XML with one test case that fails when an assertion fails.

Use `-` as the path to write to stdout. The human report then moves to stderr, so the two never mix: `brench run -f bench.yaml --json - | jq .latency.p99`.

## Next steps

- [Concepts](concepts.md): percentiles, coordinated omission and open versus closed load, explained from zero.
- [CLI reference](cli.md): every command and flag.
- [Config files](config.md): put a run in YAML, add assertions and multi-step scenarios.
- [Web UI](web-ui.md): `brench serve` for a local dashboard.
- [Compare two targets](compare.md): `brench vs A B` with a statistical verdict.
- [CI gate](ci.md): fail a pull request on a real regression, not on noise.
- [Gallery](../../site/gallery/index.html): real reports produced by brench.
- [FAQ](faq.md): blocked targets, exit codes, noisy CI and more.
