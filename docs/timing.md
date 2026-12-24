# Timing: which clock brench measures with

Every latency brench reports is the difference of two clock readings: intended send time, actual send, the httptrace phase events (DNS, connect, TLS, request written, first response byte), completion, and for `brench llm` the time to first token and each inter-token gap. All of them come from one function, `clock.Now` in `internal/clock`.

## Linux and macOS

`clock.Now` is `time.Now`. Go's monotonic reading there comes from a nanosecond clock (`CLOCK_MONOTONIC`, `mach_absolute_time`), so differences are exact to well below the histogram's 1 µs unit. Nothing changed on these systems and there is no extra cost.

## Windows

Go's `time.Now` on Windows takes its monotonic reading from the kernel's interrupt time, which only moves when the system timer ticks. Measured on a Windows 11 Pro desktop (Go 1.27.3, amd64, 8 CPUs, December 2026):

| Source | Observed step (min / median / p90) |
|---|---|
| `time.Since` (monotonic) | 0.30 / 0.55 / 1.06 ms |
| `time.Now().UnixNano()` (wall) | 0.30 / 0.56 / 1.4 ms |
| `QueryPerformanceCounter` (10 MHz) | 0.1 / 0.1 / 0.2 µs |

Both the monotonic and the wall clock are coarse; the step is whatever the system timer currently ticks at (0.5 ms when some program has asked for it, 15.6 ms on an idle machine). With that clock a 200 µs request measures as 0 or as one whole step: before this change a local run at 2000 req/s reported a service-time p50 of **0 ms** and TTFB p50 of 0 ms, and a test server that holds every request for 200 µs measured min 0, p50 0.000, p90 1.02 ms.

So on Windows `clock.Now` checks the runtime clock's step once at start-up. If it is coarser than 10 µs it builds each reading from `QueryPerformanceCounter` instead: a `time.Time` anchored at start-up plus the QPC ticks elapsed since, so `Sub`, `Before` and `Add` keep working and differences have the counter's 100 ns resolution. With it the same 200 µs test server measures min 0.25, p50 0.31, p90 0.37 ms, and the 2000 req/s run reports a service-time p50 of about 0.2 ms and TTFB p50 of about 0.13 ms.

Cost: a QPC reading goes through a Windows system call, about 75-90 ns on an idle machine versus about 7 ns for `time.Now` (and 175-265 ns versus 13 ns while the box was busy with other work). A keep-alive request reads the clock about five times, so this adds well under a microsecond per request: under 1% of the CPU a request costs at the throughput a Windows box reaches. It allocates nothing.

Override, for diagnosis or before/after comparisons: `BRENCH_CLOCK=runtime` forces `time.Now`, `BRENCH_CLOCK=qpc` forces QPC.

### Timers and constant-rate pacing

Timers still run on the runtime clock. Two consequences:

- **A timer can fire slightly early** relative to the precise clock (measured: about 1 in 100 waits of 0.2-1 ms, by up to 0.8 ms). The constant-rate sender therefore keeps waiting, by yielding, until the precise clock has passed the slot. A request is never sent before its intended time.
- **A timer usually fires late**: Go's sleeps on Windows overshoot by about 0.35 ms at the median and 0.6 ms at p90 (QPC-measured), whatever the requested duration. That lateness is real and shows up in corrected latency and in late starts, exactly as on other systems (where it is smaller). Throughput still holds the target rate because slots are computed from the run start, not by adding sleeps.

`timeBeginPeriod(1)` was tested and is not used: Go already uses high-resolution waitable timers, and with the period raised to 1 ms the sleep overshoot (p50 about 1.0 ms for a 500 µs sleep, both ways) and the runtime clock step (about 0.3-0.6 ms) did not change. At 2000 req/s, a build with `timeBeginPeriod(1)` showed no difference in late starts outside run-to-run noise.

## What stays on the wall clock

Report timestamps (`createdAt`, `startedAt`, snapshot `timestamp`) and the distributed start-at time use `time.Now`: they must agree with other machines, not be fine-grained. Distributed agents send histograms of durations, so a controller on Linux and an agent on Windows merge correctly whatever clock each one measured with.

## Rules for contributors

- Use `clock.Now`, `clock.Since` and `clock.Until` for anything that becomes a latency, a phase, or a comparison against the run's start, measured window or a slot.
- Do not mix: subtracting a `time.Now` value from a `clock.Now` value reintroduces the coarse clock (and its offset) on Windows.
- `go test ./internal/clock -run Resolution -v` prints the source in use and the observed step. Set `BRENCH_SKIP_CLOCK_RESOLUTION=1` to skip the resolution and sub-millisecond tests on a noisy runner.
