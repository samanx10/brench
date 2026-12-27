# Your first honest benchmark in 10 minutes

You will load test a small server on your own machine, read the numbers, see how a common mistake hides slow requests, and save a report you can share. No prior performance-testing experience needed. You need Go 1.27.5 or newer and a terminal.

Only load test servers you own or have permission to test. In this tutorial that is a test server running on your own laptop.

## 1. Install brench (1 minute)

```bash
go install github.com/samanx10/brench@latest
brench version
```

If `brench` is not found, add Go's bin folder to your PATH (`$(go env GOPATH)/bin`). Or build from a clone, which you need anyway for the test server:

```bash
git clone https://github.com/samanx10/brench && cd brench
go build -o brench .        # brench.exe on Windows
```

The commands below assume you are in the `brench` folder and `brench` is on your PATH (use `./brench` otherwise).

## 2. Start a test server (30 seconds)

```bash
go run ./scripts/target &
```

It listens on `http://127.0.0.1:18090` and has routes with known behaviour:

- `/` answers immediately.
- `/sleep?ms=N` waits N milliseconds, then answers.
- `/stall?every=2&for=500` answers immediately, except that for 500 ms out of every 2 seconds it holds every request. Think of a garbage-collection pause or a database lock.

On Windows PowerShell, run `go run ./scripts/target` in a second window instead of using `&`.

## 3. Your first run (1 minute)

```bash
brench http://127.0.0.1:18090/ --allow-private -c 10 -d 10s
```

- `--allow-private`: brench refuses to load your own machine or private network unless you say so. This protects you from typos that point load at the wrong place.
- `-c 10`: ten connections. Each sends a request, waits for the answer, then sends the next. This is called a **closed loop**.
- `-d 10s`: measure for ten seconds.

## 4. Read the numbers (2 minutes)

The report has one line of explanation next to each number. The important ones:

- **Requests and req/s**: how many requests finished and how many per second.
- **p50**: half of the requests were faster than this. The typical experience.
- **p99**: 99 out of 100 were faster than this. The slow end that people notice. If a page makes 20 requests, many page loads will hit at least one p99-slow request.
- **p99.9**: 999 out of 1,000 were faster.
- **max**: the single slowest request.
- **mean**: the average. Shown, but averages hide the slow tail. Do not report it alone.
- **Success**: share of 2xx and 3xx answers. Check this first: fast errors make any benchmark look good.

## 5. See what a closed loop hides (3 minutes)

Run the stalling route twice. First as before, with ten connections:

```bash
brench "http://127.0.0.1:18090/stall?every=2&for=500" --allow-private -c 10 -d 20s --warmup 2s
```

Then at a fixed rate of 1,000 requests per second:

```bash
brench "http://127.0.0.1:18090/stall?every=2&for=500" --allow-private --rate 1000 -d 20s --warmup 2s
```

`--warmup 2s` runs load for two seconds first and leaves it out of every number, so connection setup does not count.

When we ran this on a laptop, the first run reported **p99 = 22.5 ms** and the second **p99 = 511 ms**. Your numbers will differ; the gap should not.

Why? In the closed loop, when the server stalls, all ten connections are stuck waiting, so brench stops sending. During each half-second stall only ten slow requests are recorded, while the rest of the time produces thousands of fast ones. The slow moments almost vanish from the statistics. This is called **coordinated omission**: the load tool slows down together with the server and leaves out the bad moments.

Real users do not wait for each other. They keep arriving. With `--rate`, brench works like that: it plans when each request is due and measures latency **from that planned time**. Requests that arrive during a stall are measured with their full wait.

The rate run also shows **service time**: time from the actual send to the answer. The report explains the gap between the two.

Rule of thumb: to know what users wait, give a rate. Use `-c` when you want to know how fast N clients can go.

## 6. Save and share the result (1 minute)

```bash
brench "http://127.0.0.1:18090/stall?every=2&for=500" --allow-private --rate 1000 -d 20s \
  --json run.json --share-dir share/
```

- `run.json` is the full report in a documented format (schema v2) that scripts and agents can read.
- `share/` gets `report.html` (open it in a browser), `poster.svg` and `og.svg` (images for a post or a slide), `badge.svg` (for a README), `summary.md` (for a pull request) and a copy of the JSON.

You can make the same files later from the JSON: `brench report run.json --share-dir share/`.

## 7. Turn it into a pass or fail check (1 minute)

Save this as `slo.yaml`:

```yaml
name: my-first-slo
url: http://127.0.0.1:18090/sleep?ms=5
requestsPerSecond: 200
warmupSeconds: 3
durationSeconds: 20
assertions:
  maxP99Ms: 100
  maxErrorRate: 0.1     # percent
  minRps: 195
```

```bash
brench run -f slo.yaml --allow-private
echo $?
```

Exit code 0 means every assertion passed, 1 means one failed. A CI job can use that directly. Change `maxP99Ms` to `5` and run again to watch it fail.

## 8. Stop the test server

```bash
kill %1          # if you started it with & in this shell
```

On Windows, close the window running it or press Ctrl-C there.

## Next steps

- [examples/](https://github.com/samanx10/brench/blob/main/examples/README.md): ready-to-run configs for smoke tests, login flows, SLO checks, A/B comparisons, CI gates and LLM servers.
- `brench vs URL_A URL_B`: is B really faster than A? See [Is it actually faster?](https://samanx10.github.io/brench/docs/case-studies/is-it-faster.md).
- [The p99 your load tester is hiding](https://samanx10.github.io/brench/docs/case-studies/p99-hiding.md): the experiment from step 5, written up in detail.
- [Concepts guide](https://samanx10.github.io/brench/docs/concepts.md): percentiles, open vs closed load, warmup and per-second windows.
- `brench serve --allow-private` opens a local web UI on http://127.0.0.1:8080.
