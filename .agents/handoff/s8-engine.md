# s8-engine handoff

Branch `s8/engine` (from `sprint7`). Goal: cut CPU per request and open-model send lateness without changing what is measured.

## What landed

| Commit | What |
|---|---|
| 4b6771e | `perf(engine)`: direct HTTP/1.1 path (`internal/loadtest/h1.go`). The sender writes the request and reads the response on its own goroutine. Before, net/http used 3 goroutines with channel hand-offs per request, plus a deadline context and timer for Client.Timeout. Adds `BenchmarkEngineExternal` (env-gated, for profiling against a target in another process). |
| 695295d | `perf(engine)`: steps with nothing templated and no cookie jar copy a prepared `*http.Request` (no URL parse per request). `BenchmarkNewRequest`: 6 to 3 allocs/op. |
| 77a3e3d | `perf(engine)`: direct connections go in one shared idle pool per run (MRU, capped at MaxIdleConnsPerHost, 90 s idle timeout), as in net/http. The first version had one connection per sender, which made `-r 2000` (max in flight 1000) dial 1000 connections: p99 1.2 s. That was caught by measurement and is pinned by `TestH1EnginePoolsAcrossSenders`. The pool uses the shared transport's dialer (SSRF guard, dial pacing), so `transport.go` is unchanged. |
| 479169d | `test(engine)`: `BenchmarkSendLateness` (wake lateness of 100 senders at 2000 slots/s, p50/p99/max µs). |
| 0b8fa12 | `perf(engine)`: a prepared request's wire bytes are formatted once (with `Request.Write`) and resent as they are. |

What the direct path takes: `http://` with a method net/http would replay after a stale keep-alive connection (GET/HEAD/OPTIONS/TRACE, or `Idempotency-Key`/`X-Idempotency-Key`), and a body that is absent or rewindable. Everything else goes through the shared net/http transport: https (ALPN/HTTP/2), POST without a key, `Expect`, CONNECT, WebSocket/gRPC. Fallback requests get the same whole-request deadline on their context. `BRENCH_HTTP_CLIENT=nethttp` sends everything through net/http, for A/B and diagnosis. It is worth a line in docs (cli owns docs).

## Why the numbers mean the same

- start/end timestamps are unchanged: before `Client.Do`, and after the body read.
- The same httptrace hooks fire at the same points. `WroteRequest` comes from `Request.Write`, before the flush, as under net/http's writeLoop. GotFirstResponseByte fires after Peek(1). DNS/connect come from the same dialer. `TestH1TraceHooks` checks that the event sequence is identical to net/http's.
- The wire bytes are identical: `TestH1WireBytesMatchNetHTTP` captures raw requests through net/http and through h1.
- `TestH1EngineMatchesNetHTTP`: on a 20 ms target, p50 latency and TTFB both read about 20 ms, with 4 connections for 4 workers, in both modes.
- Timeouts are still reported as "timeout", covering head and body (`TestH1Deadline`). Stop/drain cut closes connections in flight (`TestH1Abort`).
- net/http's behaviour is kept: one retry of a replayable request on a stale reused connection, 1xx responses skipped, Connection: close honoured, a part-read body closes its connection, 10 MB header limit. Redirects (and the s8/import redirect-cookie change) still run through `http.Client` with the same CheckRedirect.
- HDR, CO correction, service vs corrected latency and the report schema are untouched.

## Numbers (Windows 11, i5-1135G7 8 threads, shared with 3 other agents, so noisy)

Target: `scripts/target` on 127.0.0.1:18800. Runs interleaved base (sprint7 build) and new. CPU is the process's user+sys time.

Closed, `-c 50 -d 5s`, 5 rounds:
- CPU per 100k req: base 8.56 / 8.66 / 9.00 / 9.24 / 9.97 s (median 9.00); new 4.49 / 4.60 / 4.64 / 4.98 / 5.00 s (median 4.64). That is **-48%**.
- req/s: base median 27.7k; new median 35.9k (+30%). It varies 19-56k across rounds because of the machine load.
- Allocations: about 61 to about 12.6 per request, and 5.3 KB to 1.2 KB per request (memprofile, `BenchmarkEngineExternal`).

Constant rate, `-r 2000 -d 10s`, 3 rounds:
- Process CPU: base 5.84 / 6.58 / 7.28 s; new 3.77 / 4.66 / 4.67 s (**-29%**).
- Corrected p50: base 0.372 / 0.386 / 0.412 ms; new 0.327 / 0.330 / 0.359 ms.
- Late starts: base 4.2 / 4.8 / 13.1%; new 2.0 / 2.7 / 4.6%.
- New connections: base 22-37; new 25-41 (same range).

Send lateness from the wake-up alone (`BenchmarkSendLateness`): p50 is about 320-380 µs and p99 1.1-1.8 ms on this box, and it is unchanged. It is the Go runtime's timer quantum when the process idles between sends. A bare `time.NewTimer` here overshoots by p50 250-590 µs. On Linux, netpoll rounds sleeps to whole milliseconds, which likely explains the ~0.8 ms on the Mac/Docker run.

**Tried and reverted:** waking early by 300/600 µs and yielding until the slot. With 100 senders the spinners starve each other: p50 swung from 1 µs to 4.7 ms and p99 got 10-100x worse. It also costs roughly a core at 2000/s. The only lateness gain that landed comes indirectly from less work per request (fewer late starts).

## Tests

- `go test ./... -count=1`: all ok, and `go vet ./...` and gofmt are clean.
- Race: there is no cgo on this Windows box, so I ran it in the `golang:1.27.5` container (host module cache read-only, `GOPROXY=off`). `go test -race -run "TestH1|TestEngine|TestConstant|Redirect|Cookie|Scenario|Stall|Drain" ./internal/loadtest` is ok. I did not run the full `-race ./...`.
- s8/import compatibility: I cherry-picked 85bd733 and 1c373e2 onto this branch without committing, and the loadtest Cookie/Redirect/H1/Scenario tests passed. Then I reset. `git merge-tree` of `s8/engine` and `s8/import` shows no conflicts.

## Left / notes

- Not measured on the Mac or Linux bare metal, and no oha comparison was run here. Those are needed to restate the "2.2x oha CPU" line in `docs/case-studies/reference-tools.md` and `docs/performance.md`. Plain-HTTP closed runs should land near oha; https and POST still go through net/http, so they are unchanged.
- WSASend is now about 36% of the profile (kernel loopback send, one per request) and is not reducible from Go. What brench itself still controls: `ReadResponse` header parsing (~9%) and the QPC clock reads (~2%).
- Possible next steps: the direct path for https with HTTP/1.1-only ALPN, and for POST, which needs a stale-connection check net/http gets from its background reader.
