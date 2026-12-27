# Getting started

Install brench, run your first benchmark and read the report. It takes about five minutes, and you need no server of your own for the first run.

The path: [install](#install) → [first run in 10 seconds](#your-first-run-in-10-seconds) → [read the result](#reading-the-report) → [test your own service](#test-your-own-service) → [next steps](#next-steps). Words you do not know are in the [glossary](https://samanx10.github.io/brench/docs/glossary.md); copy-paste commands for common tasks are in the [recipes](https://samanx10.github.io/brench/docs/recipes.md).

## Install

brench is one Go binary. You need Go 1.27.5 or newer.

```bash
go install github.com/samanx10/brench@latest
brench version
```

`go install` puts the binary in `$(go env GOPATH)/bin`. If your shell cannot find `brench`, add that folder to your `PATH`.

**After the first release** (v0.2.0; **not published yet**, so until then use `go install` above) you will not need Go. Pick the line for your system:

```bash
# Linux or macOS: downloads the right build, checks its SHA-256, installs to ~/.local/bin
curl -fsSL https://raw.githubusercontent.com/samanx10/brench/main/scripts/install.sh | sh
```

```powershell
# Windows PowerShell: installs to %LOCALAPPDATA%\Programs\brench and asks before changing PATH
irm https://raw.githubusercontent.com/samanx10/brench/main/scripts/install.ps1 | iex
```

```bash
brew install samanx10/tap/brench                                                         # Homebrew
scoop bucket add samanx10 https://github.com/samanx10/scoop-bucket; scoop install brench # Scoop
docker run --rm ghcr.io/samanx10/brench version                                          # Docker
```

Want to see what a script would do first? Add `--dry-run` (`curl ... | sh -s -- --dry-run`, or `-DryRun` on Windows): it prints the download URL and the install folder and changes nothing.

Other ways to get it:

- **From source.** `git clone https://github.com/samanx10/brench && cd brench && make build` gives you `./brench` with the version stamped in (`go build -o brench .` without make).
- **Docker, from source.** The image runs the web UI. Build it with `docker build -t brench .`, then publish the port on loopback only: `docker run --rm -p 127.0.0.1:8080:8080 -v brench-data:/data brench`.

[Install](https://samanx10.github.io/brench/docs/reference/install.md) has every option, the script flags and uninstall steps. Later, `brench version --check` tells you whether a newer release exists (it asks GitHub only when you run it).

Type `brench` with nothing after it for a short start screen, and `brench help` for every command.

## Your first run in 10 seconds

```bash
brench quickstart
```

brench starts a small demo server inside itself on `127.0.0.1` (only your machine can reach it), sends 200 requests per second at it for 5 seconds, prints the normal report and then explains it in plain English: what p50 and p99 mean, why they differ, what coordinated omission is, and a checklist of whether the result can be trusted. The demo server pauses for 200 ms every 2 seconds, like a garbage-collection pause, so the explanation has something to show.

The end of the output looks like this (numbers from a Windows laptop):

```text
What these numbers mean

  p50          1.49 ms   half of the 1,000 requests finished faster than this: the typical request.
  p99          189 ms    99 in 100 finished faster; 1 in 100 waited longer. This is the
                         slow end users notice: one page load makes dozens of requests.
  ...

  Measured just now on the same server:
    closed loop, 10 connections   p99 4.60 ms
    fixed rate, 200 req/s         p99 189 ms

Can you trust this result?

  [ok] 1,000 requests: enough for p99 (p99.9 wants 10,000 or more).
  [ok] no failed requests.
  [ok] every scheduled request was sent; none were dropped.
  [! ] the server ran on this machine, so it shared CPUs with brench. ...
  [! ] 5 s is short. Real tests run 30 s to a few minutes, with --warmup 5s, and more than once.
```

The two p99 lines come from `brench quickstart --both`, which also runs the same server the way most quick load tools do (each connection waits for its answer before sending again). That run reports a far smaller p99 (41 times smaller in the run above), because it stops sending while the server is paused and so barely sees the pauses. Flags: `-d 10s`, `--rate 500`, `--stall-ms 0` (no pauses), `--json result.json` to keep the report; `brench help quickstart` lists them.

## Test your own service

```bash
brench init
```

`brench init` asks what you want to test, then writes a commented `brench.yaml` and prints the command to run it:

| Choice | What you get |
|---|---|
| Quick check | 10 connections for 10 s: is it up, how fast is a typical request? |
| Find max throughput | 50 connections, ramp-up and warmup: how many requests/s can it serve? |
| Fixed rate | N requests/s on a schedule with a p99 limit: the SLO question |
| Compare two URLs | the shared load for `brench vs A B`: is B faster? |
| Replay a HAR | a browser recording turned into steps (`brench import har`) |
| gRPC / WebSocket | a config with `protocol: grpc` or `protocol: websocket` |

It asks only when stdin is a terminal; Git Bash (mintty) on Windows does not look like one, so add `--ask` there. In a script or CI, give the answers as flags and nothing is asked: `brench init https://api.example.com/items --mode rate --rate 200 -d 1m -y`. It checks the URL (a missing `https://` is pointed out), adds `--allow-private` to the printed command when the target is on your machine or network, refuses to overwrite a file without `--force`, and validates the file with the same rules `brench run -f` uses before writing it. `brench help init` has every flag.

Before a benchmark you care about, run `brench doctor https://your.service/`. It checks this machine for things that quietly distort numbers (open-file limit, outgoing ports, CPUs and `GOMAXPROCS`, the clock brench measures with, the power plan or CPU governor, running on battery, containers and VMs, proxy variables, how the binary was built) and then connects to the target once: DNS, TCP, the TLS handshake and one GET, so a wrong port, a bad certificate or a `401` shows up now instead of as 100% errors. It exits 1 when something would make the benchmark fail. Private and loopback targets are only contacted with `--allow-private`; `--offline` skips the connection. It changes nothing on your machine.

## Benchmark a URL directly

```bash
brench https://example.com -c 50 -d 10s
```

This opens 50 connections and keeps them busy for 10 seconds. Each connection sends its next request as soon as the previous one returns. Replace `https://example.com` with a service you own or have permission to test.

While the run is going, an interactive terminal shows a live dashboard on stderr: progress, the achieved rate, requests in flight, p50, p99 and p99.9 so far, per-second sparklines and errors. Pipes and CI logs get a plain line every 5 seconds instead, and `--no-live` asks for a single progress line. The [CLI reference](https://samanx10.github.io/brench/docs/cli.md#live-dashboard---live) explains each row. Press Ctrl-C once to stop early. brench finishes the requests already in flight and still prints the report. Press Ctrl-C twice to quit at once.

`brench <URL>` is a shortcut for `brench run <URL>`. Flags and the URL can come in any order.

Already have a curl command? Put brench flags before `--` and paste it after: `brench curl -c 20 -d 10s -- curl https://api.example.com/items -H 'Accept: application/json'`. A browser HAR recording or an OpenAPI spec becomes a config file with `brench import har` or `brench import openapi`. See [Import from curl, HAR, OpenAPI and MCP servers](https://samanx10.github.io/brench/docs/import.md).

## Try it on your own machine

brench blocks loopback and private addresses unless you say they are yours. This stops a typo or a copied command from sending load into a network you did not mean to hit. For a service on your own machine, add `--allow-private`:

```bash
brench http://127.0.0.1:3000/health --allow-private -c 20 -d 5s
```

Without the flag, brench exits with code 2 and prints your command again with `--allow-private` added, ready to copy.

Before any load, brench opens one connection to the target. If nothing is listening (the server is not started, or the port is wrong) it says so in about a second and exits 3 instead of running the whole `-d`:

```text
brench: cannot connect to 127.0.0.1:3000: connection refused (nothing is listening on that port)
Is the server running, and on port 3000? Nothing was sent. (--no-preflight skips this check)
```

A run where every request fails (a `401` because the token is missing, `https://` against a plain-HTTP server) finishes, says why in its Verdict line ("every request failed (HTTP 401): check the auth header") and exits 1, so a script never mistakes it for a pass. A typo in a template, such as `{{.Data.nmae}}` for a column called `name`, stops the run before it starts with `did you mean {{.Data.name}}?`.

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

Run both against the stalling route and compare the p99 lines. The first run reports a small p99 because its 10 clients wait out each stall instead of sending. The second keeps sending on schedule, so the queue behind each stall shows up in the numbers. [Concepts](https://samanx10.github.io/brench/docs/concepts.md#coordinated-omission) explains why.

## Reading the report

The report is printed when the run ends. Sections with no data are left out. This one is a real run of the second command above (`scripts/target` on port 20382 here): 1,000 requests per second against a server that stalls for 500 ms every 2 seconds, with `--warmup 2s -d 20s`, on a Windows laptop (abridged: the Distribution, Responses and later sections are left out):

```text
  brench  GET http://127.0.0.1:20382/stall?every=2&for=500
          fixed rate 1,000 req/s (open model) · max 1,000 in flight
          20 s measured · 2 s warmup not counted

  Result    completed
  Requests  20,000 in 20 s  ·  1,000 req/s
  Success   100.00%  ·  no failures
  Verdict   p99 is 489 ms because the target stalled: service time p99 is 1681x
            its p50 (0.290 ms)

  Latency                            from each request's scheduled send time
    p50       0.864 ms   half of requests were faster than this
    p90         308 ms   9 in 10 were faster
    p95         409 ms   19 in 20 were faster
    p99         489 ms   99 in 100 were faster: the slow end people notice
    p99.9       508 ms   999 in 1,000 were faster
    max         521 ms   the single slowest request
    mean       67.5 ms   ± 132 ms · averages hide the slow tail
    service     487 ms   p99 from actual send; the gap above is queueing

  Per second                                           one column per second
    req/s   ████████████████████  min 1,000 · max 1,000
    p99     ▄█▄█▄█▄█▄█▄█▄█▄█▄█▄█  min 189 ms · max 510 ms

  Where the time went        p50 / p99, for requests that paid for the phase
    Connect     1.15 ms / 32.7 ms         ×203  TCP connection setup
    TTFB       0.257 ms / 487 ms       ×20,000  server work + network
    Transfer   0.009 ms / 0.096 ms     ×20,000  reading the response body
    203 new connections; 99.0% of requests reused one
```

Read it top to bottom:

- **Header.** What was tested, the load model, how long was measured, and how much warmup was left out.
- **Requests.** How many requests finished in the measured window, and the achieved throughput.
- **Success.** The share of responses with a 2xx or 3xx status.
- **Verdict.** The one-line reading of the run. When every request failed it names the cause and what to check instead, and the run exits 1.
- **Latency.** Percentiles from every request, measured from the time each request was due. p99 = 489 ms means 99 of 100 requests were faster than 489 ms.
- **service.** p99 measured from the actual send. When it is much lower than p99 above, requests waited in line before they could be sent. Here both are about 490 ms: the stalled requests were already sent, so the server held them, and service time includes the stall.
- **Per second.** Independent one-second windows, not a running average, so a collapse shows when it happens.
- **Where the time went.** DNS, connect, TLS, time to first byte and transfer, and how often a connection was reused.

In the [case study](https://samanx10.github.io/brench/docs/case-studies/p99-hiding.md) the same server measured with 10 closed-loop connections reported p99 = 22.5 ms: those clients wait out each stall instead of sending, so the stall is sampled a few times instead of hundreds. That gap is what [coordinated omission](https://samanx10.github.io/brench/docs/concepts.md#coordinated-omission) means. When the schedule wanted to send while `--max-in-flight` requests were open, a **Dropped** line counts those requests; they are never silently skipped.

The full report also has a latency distribution, a coordinated-omission section, per-step numbers for scenarios, status codes and errors, assertions and the environment. Colours appear only on a terminal. `--no-color` or `NO_COLOR=1` turns them off. Green is used only for assertions that passed.

## Save the report

```bash
brench run http://127.0.0.1:18090/ --allow-private -c 20 -d 5s \
  --json out.json --md summary.md --junit out.xml
```

- `--json` writes the full report, schema v2, field by field in [report-schema.md](https://samanx10.github.io/brench/docs/reference/report-schema.md).
- `--md` writes a Markdown summary for a pull request comment or a CI job summary.
- `--junit` writes JUnit XML with one test case that fails when an assertion fails.

Use `-` as the path to write to stdout. The human report then moves to stderr, so the two never mix: `brench run -f bench.yaml --json - | jq .latency.p99`.

## Next steps

- [Recipes](https://samanx10.github.io/brench/docs/recipes.md): common tasks as copy-paste commands.
- [Glossary](https://samanx10.github.io/brench/docs/glossary.md): p50, p99, coordinated omission, open and closed load, req/s and throughput.
- [Example configs](https://github.com/samanx10/brench/blob/main/examples/README.md): ready-to-run files for every protocol, with measured runs.
- [Your first honest benchmark](https://samanx10.github.io/brench/docs/tutorial.md): a 10-minute tutorial that walks through a run, an SLO check and a comparison.
- [Concepts](https://samanx10.github.io/brench/docs/concepts.md): percentiles, coordinated omission and open versus closed load, explained from zero.
- [CLI reference](https://samanx10.github.io/brench/docs/cli.md): every command and flag.
- [Config files](https://samanx10.github.io/brench/docs/config.md): put a run in YAML, add assertions and multi-step scenarios.
- [Import from curl, HAR, OpenAPI and MCP servers](https://samanx10.github.io/brench/docs/import.md): start from a curl command, a browser recording or an API spec.
- [Web UI](https://samanx10.github.io/brench/docs/web-ui.md): `brench serve` for a local dashboard.
- [Compare two targets](https://samanx10.github.io/brench/docs/compare.md): `brench vs A B` with a statistical verdict.
- [CI and load gates](https://samanx10.github.io/brench/docs/ci.md): fail a pull request on a real regression, not on noise.
- [Case studies](https://samanx10.github.io/brench/docs/case-studies/index.md): real measurements with commands, posters and caveats.
- [Gallery](https://samanx10.github.io/brench/gallery/): real reports produced by brench.
- [FAQ](https://samanx10.github.io/brench/docs/faq.md): blocked targets, exit codes, noisy CI and more.
