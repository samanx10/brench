# FAQ and troubleshooting

Answers to the questions people ask first, and fixes for the errors they hit first. Every error message, one by one: [Troubleshooting](https://samanx10.github.io/brench/docs/troubleshooting.md).

## "private/internal IP addresses are blocked"

brench refuses loopback, private and link-local targets unless you say they are yours. Blocked are `127.0.0.0/8` and `::1`, `0.0.0.0/8` and `::`, `10/8`, `172.16/12`, `192.168/16`, `100.64/10` (shared/CGNAT, Tailscale), `fc00::/7`, `169.254/16`, `fe80::/10`, `64:ff9b:1::/48` (local NAT64), IPv6 addresses that carry one of these IPv4 addresses (NAT64 `64:ff9b::10.0.0.1`, IPv4-mapped `::ffff:10.0.0.1`, IPv4-compatible `::10.0.0.1`), `localhost` and any name ending in `.localhost`. Host names are resolved before the run and checked again when connecting and on every redirect, so a public name that points at a private address is blocked too.

If the target is yours, add `--allow-private` (or set `ALLOW_PRIVATE=true`):

```bash
brench http://127.0.0.1:3000/ --allow-private -c 10 -d 5s
```

For `brench serve`, start the server with `--allow-private`. For `brench mcp`, start it with `--allow-private` and pass `allowPrivate` in the tool call.

## What do the exit codes mean?

| Code | Meaning |
|---|---|
| 0 | Finished; every assertion passed, or there were none. |
| 1 | Finished, but an assertion failed. For `brench gate`: a regression. |
| 2 | Usage or config error, including a blocked target or an unknown config field. |
| 3 | The run could not start or failed, or an output file could not be written. |
| 130 | Stopped with Ctrl-C. The partial report is still printed and written. |

## "URL has no scheme"

brench needs the full URL: `brench https://example.com`, not `brench example.com`. A first argument without `://` is read as a command name, and brench suggests the fix.

## My config file fails with "field ... not found"

Config files are strict: an unknown field is an error, so typos do not pass silently. Check the spelling against the [config reference](https://samanx10.github.io/brench/docs/config.md#top-level-fields). Field names are camelCase: `durationSeconds`, not `duration_seconds`.

## My CI benchmark is flaky

Shared CI runners are noisy: other jobs share the CPU, and runner hardware varies. One run against a tight threshold will fail some days for no reason.

- Leave headroom in assertions, or assert on things that fail loudly (error rate, `requireStatus`).
- Use [`brench gate`](https://samanx10.github.io/brench/docs/ci.md) in interleaved mode: the base build and the pull request are measured in alternating rounds in the same job and judged with a paired test and a minimum change, so drift that hits both sides does not fail the build. A result that is too noisy is reported as such instead of passing silently.
- Benchmark on loopback inside the job, and keep the baseline from the same runner type.

## Why do my numbers differ from wrk, hey or oha?

Usually because the tools measure different things (flag-by-flag tables: [oha, hey, wrk](https://samanx10.github.io/brench/docs/from-oha-hey-wrk.md), [k6](https://samanx10.github.io/brench/docs/from-k6.md), [vegeta](https://samanx10.github.io/brench/docs/from-vegeta.md), [Locust and Artillery](https://samanx10.github.io/brench/docs/from-locust-artillery.md)):

- **Load model.** `wrk`, `hey` and `oha` (by default) use a closed loop. With `--rate`, brench uses an open model and measures latency from when each request was due. Against a server that ever stalls, brench's p99 will be higher, and closer to what users see. Compare closed with closed: `brench -c 50` against `oha -c 50`.
- **Coordinated omission correction.** `wrk2` and `oha --latency-correction` correct from the schedule too, so they should broadly agree with a brench fixed-rate run.
- **Warmup.** brench leaves `--warmup` out of every number. Other tools may include the cold start.
- **Percentiles.** brench reads them from an HDR histogram of every request, at 3 significant digits. Tools that sample or average per-second percentiles report a different, usually lower, tail.
- **Throughput counting.** brench divides by the measured window only, without warmup or the drain at the end.
- **Transport.** brench ignores `HTTP_PROXY` settings, does not ask for compressed responses, and reads at most `MAX_RESPONSE_BODY_BYTES` (1 MiB) of each response body.
- **The generator.** If the load generator is out of CPU, its numbers are a floor for any tool. Watch CPU on the machine running brench.

Measured side by side ([brench next to other tools](https://samanx10.github.io/brench/docs/case-studies/reference-tools.md): the Sprint 8 engine natively on an M5 Mac, `-c 50` against a trivial local server), brench reached 95 to 97% of oha's closed-loop throughput (median 156k against 164k req/s) with 12% more CPU per request (2.6 against 2.3 CPU-seconds per 100k requests). It was ahead of k6 and vegeta. At a fixed 10,000 req/s it used the least CPU of brench, oha, vegeta and k6. At a low rate through a stalling server it used about twice oha's CPU. In Sprint 7, measured in a Linux container before brench had its own HTTP/1.1 client, oha used less than half brench's CPU per request; most of that gap came from the setup: oha's CPU per request doubled from the Linux container to native macOS, while brench's stayed the same. When the load generator is the bottleneck on Linux, expect oha to go further. In the same study `wrk2`, `vegeta`, k6's arrival-rate executor and `oha --latency-correction` all reported the same stall as a brench `--rate` run; oha without the correction did not (p90 0.4 ms instead of about 300 ms).

## I see "dropped" requests

In a fixed-rate run, a request is dropped when it falls due while `--max-in-flight` requests are already open. The server could not keep up with the rate. Lower the rate, raise `--max-in-flight`, or treat it as the finding: at this rate, the service falls behind. See [Concepts](https://samanx10.github.io/brench/docs/concepts.md#dropped-requests).

## "connection refused" at the start of a fast run, or after a stall

A server can only queue so many connections it has not accepted yet. A Go server on Windows queues 200 and refuses the rest with a reset; Linux and macOS queues are larger and drop the extra connection attempts instead, which the client retries about a second later (a latency spike rather than an error). When the target stalls in a fixed-rate run, every queued request needs its own connection and the pool can grow by hundreds at once; a closed run with `-c 500` opens 500 at its start.

On Windows brench paces new connections by default: a burst of 50, then 500 per second. Keep-alive reuse means a steady run hardly dials, so this only shapes ramp-up and recovery, and the time a request waits for its connection is counted in its latency. In a test where the server accepted nothing for 300 ms at 1,000 req/s on a loaded Windows box, unpaced runs had 92–411 refused connections per run (6 runs) and paced runs 0 in four of six (39 and 1 in the other two, when the whole machine was starved for seconds).

On Linux and macOS there is no pacing unless you ask for it. Re-measured on Linux (a `golang:1.27.5` container, listen queue 4096 and 128, a fresh `scripts/target` per run, 7 interleaved pairs): `-c 1000`, 1,000 req/s and 1,000 req/s through 500 ms stalls had **no** refused or failed request with or without pacing, and no connection waited for a SYN retry. Pacing only cost something there: a closed `-c 1000` run shared 50–120 connections instead of 450–760, so the server saw far less concurrency than the run asked for, and the first second of a 1,000 req/s run had a higher p99 (40 ms against 16 ms). macOS, measured the same way natively on an Apple M5 laptop with its default queue of 128: no refused or failed request in 42 runs and no connect slower than 16 ms, with or without pacing, and pacing again cut a `-c 1000` run to 35–49 connections, so macOS stays unpaced too. Numbers: [Linux](https://samanx10.github.io/brench/docs/reference/performance.md#connection-pacing-on-linux-sprint-5), [macOS](https://samanx10.github.io/brench/docs/reference/performance.md#connection-pacing-on-macos-sprint-7).

`--max-dials-per-sec N` sets the pacing on any OS (`0` = no limit); in a config file or the API it is `maxDialsPerSec` (`0` = the platform default, `-1` = no limit).

If you still see it: add `--warmup 5s` so the pool grows before the measured window, keep `--max-in-flight` near the concurrency you need, lower `--max-dials-per-sec`, and keep the load generator off the machine that runs the server. A refusal that is not at the start or right after a stall is the server's real answer. A request still in flight when the run's drain grace ends is counted as `cut off at end of run`, never dropped silently.

## p99.9 says "not enough requests"

A percentile needs enough requests behind it. Below 1,000 requests the p99.9 is just the slowest request, so brench flags it. Run longer or at a higher rate.

## Windows notes

- `go install` puts `brench.exe` in `%USERPROFILE%\go\bin`. Add it to `PATH` if `brench` is not found.
- Quote URLs that contain `&` in both PowerShell and cmd: `brench "http://127.0.0.1:18090/stall?every=2&for=500" --allow-private --rate 1000`.
- Windows PowerShell 5.1 drops the double quotes inside an argument it passes to a program, so `-b '{"name":"ada"}'` arrives as `{name:ada}` (brench warns that it is not valid JSON). Escape them, `-b '{\"name\":\"ada\"}'`, use `--body-file body.json` or request items (`name=ada`), or PowerShell 7.3 or newer.
- Files saved by Windows PowerShell 5.1 (`>` and `Out-File` write UTF-16) or with a UTF-8 byte order mark (Notepad, `-Encoding utf8`) read fine as configs, reports, baselines and imports. Data files (`--data`) must be UTF-8.
- Ctrl-C works as on other systems: once to stop and still get the report, twice to quit.
- Colours are used only when the output is a terminal; set `NO_COLOR=1` to turn them off.
- Latency is timed with `QueryPerformanceCounter` (0.1 µs steps), because Go's own clock on Windows moves in 0.3-1 ms steps. Timer wake-ups are still about 0.3-0.6 ms late, so fixed-rate runs show a little more generator lateness than on Linux or macOS. Details in [timing.md](https://samanx10.github.io/brench/docs/reference/timing.md).

## macOS and Linux notes

- Every open connection needs a file descriptor. For high concurrency, raise the limit in that shell: `ulimit -n 10240`.
- Many short connections can exhaust local ports. brench reuses connections where it can; the report shows the connection reuse percentage.
- `brench serve` listens on `127.0.0.1` only, so it is not reachable from other machines unless you change `--host`.
- On macOS the clock brench times with moves in 42 ns steps, so sub-millisecond latencies are fine, but timers wake late by about a quarter of the wait (about 0.27 ms for a 1 ms sleep; measured on an Apple M5, macOS 26.6). A fixed-rate run therefore shows some "started late" time when the gaps between requests are around a millisecond. That time is counted in corrected latency and does not lower throughput. Details: [performance](https://samanx10.github.io/brench/docs/reference/performance.md#the-clock-on-macos-sprint-7).
- The live dashboard was checked on macOS in a real pseudo-terminal (BSD `script`) at 80 and 120 columns for `run`, `vs` and `llm`: it redraws in place, never wraps, and the report is printed after Ctrl-C (exit code 130). Captures: `docs/samples/tty/script-macos-*`.

## Is it legal and ethical to load test something?

Only test systems you own or have written permission to test. That includes staging environments run by other teams and third-party APIs: a load test of someone else's service, even a small one, can look like and work like a denial-of-service attack. brench has safety limits on concurrency, rate, duration and body size, blocks private networks unless you opt in, and will never ship stealth features, IP rotation or protection bypasses.

## Does brench send data anywhere?

No. brench runs locally, has no account and no telemetry, and the web UI makes no external requests. Reports record brench and Go versions, OS, architecture and CPU count, never host names, user names or IP addresses, and secret-looking headers and request bodies are redacted in written reports.

## Where do I report a bug?

Open an issue at [github.com/samanx10/brench](https://github.com/samanx10/brench/issues) and attach the `--json` report. It holds the exact config, environment and numbers, without secrets.
