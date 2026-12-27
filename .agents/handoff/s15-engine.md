# s15-engine handoff

Branch `s15/engine`, cut from sprint14 `f1ef324`. Windows 11 (8 CPUs, Go 1.27.5, no cgo, so no `-race` here). Not pushed.

## Landed

| Commit | What |
|---|---|
| `44b2473` | fix(engine): per-dial trace recorder. Dial phases and new-connection counts follow the connection (net/http and h1). Includes a reading-results.md row and the site page |
| `4addad1` | fix(install): install.ps1 extracts only brench.exe (ZipFile, not Expand-Archive) and retries a locked copy for up to 5 s |
| `7eaa074` | perf(engine): h1 does I/O on the unwrapped connection; the dial record only goes to GotConn (CPU follow-up below) |
| `9e76c6f` | docs(cli): the 5 grpc and 2 llm help examples wrap at 80 columns with `\`; man pages regenerated |

### 1. Per-dial trace recorder (`phases.go`, `sender.go`, `engine.go`)
- `recordDials` is the outermost wrapper on the run transport's `DialContext`, so net/http and h1 both use it. Each dial gets a `dialRec`:
  - DNS and connect come from a ClientTrace attached to that dial's context alone.
  - TLS comes from the hooks of the tracer the dial was started under. Those hooks name no connection.
- The returned conn is a `dialedConn` that carries the rec. It forwards `SyscallConn`, so h1's `connGone` still works. `Close` releases the rec.
- `gotConn` unwraps `*tls.Conn` (up to 3 levels) to the rec. The first request that gets the connection (CAS on `rec.done`) takes the phases and counts the connection as new. Every later request is a reuse. A conn without a rec falls back to the old tracer marks.
- Tracer pending accounting:
  - `tracer.pending` counts that tracer's dials that are not yet used, failed or closed.
  - `sender.pickTracer` sends a request under a tracer only while its `pending` is 0. It makes another tracer (and context) when needed, at most 8 (`maxTracers`).
  - Requests take the context with `tmpl.WithContext(s.reqCtx())`, which is the same one allocation as the old `*req = *tmpl`.
  - If two dials are ever pending under one tracer (a redirect while an earlier dial runs, or past 8 tracers), both are marked `tlsMixed` and report no TLS time instead of a wrong one.
- **Real bug found:** net/http reports `GotConnInfo.Reused = true` for a connection that an abandoned dial pooled before any request used it. The old code therefore never counted that connection as new and dropped its phases.
  - Server-side counts, `-c 50 -d 3s` https h1-only target, `BRENCH_HTTP_CLIENT=nethttp`:
    - base: server accepted 60/78, brench reported 31/25 new.
    - now: accepted 106/117, reported 100/104 new. The difference is dials that were never used, which are not counted by design.
  - h1: accepted 51 (50 + the TLS probe), reported 50, both before and after.
- Tests in `internal/loadtest/dialrec_test.go`. All are deterministic (gated dialer, channel hand-offs, no wall-clock assertions):
  - `TestAbandonedDialPhasesFollowTheConnection`: a net/http abandoned dial's phases reach the first user of its connection, possibly on another tracer. Counts 2 new and 3 reused, 2 connect and 2 TLS samples, and no pending left. It fails on the old accounting, as shown by the Reused flag above.
  - `TestDialRecReleasedOnFailureAndClose`
  - `TestTwoPendingDialsReportNoTLS` (also covers a second GotConn on one connection counting as a reuse)
  - `TestH1TakesDialPhasesFromTheConnection`
  - The old `TestAbandonedDialEventsDoNotLandInTheNextRequest` (fallback path) still passes.

### 2. h1 wantConn hand-off: not built (write-up)
The brief's metric was fewer wasted dials. I used a probe (not committed): 2000 req/s for 3 s, with the handler stalled 200 ms at 1.5 s, on a server counting accepted connections, 3 rounds.

| | wasted dials (accepted - used) | p99 ms |
|---|---|---|
| h1 (default pacing) | 0 / 0 / 0 | 242 / 371 / 383 |
| net/http (default pacing, has the hand-off) | 128 / 29 / 47 | 576 / 173 / 175 |
| h1, `--max-dials-per-sec 0` | 0 / 0 / 0 | 2191 / 422 / 195 |
| net/http, `--max-dials-per-sec 0` | 0 / 0 / 0 | 3158 / 2210 / 855 |

- h1 dials synchronously, so no dial is ever wasted. A hand-off can only add wasted dials, never remove them.
- The one place it would help is Windows dial pacing. A request that waits in brench's own dial limiter (500/s) while a connection frees up adds that wait to its latency. Max latency in the paced runs was h1 329-474 ms against net/http 204-604 ms (noisy).
- If that is wanted, the better design is narrower than net/http's: a request still waiting for a limiter token (no dial started yet) takes a freed idle connection and gives up its token. That wastes no dial. It needs the limiter moved out of the dial func into h1Pool.
- The per-dial recorder that a hand-off needs now exists.

### 3. install.ps1 on PS 5.1
- I could not reproduce "~1 min". Against a local fake release on 127.0.0.1:20060 with a real 17 MB zip, a whole install takes 2.0-2.5 s, including PowerShell startup of 0.7-0.9 s.
- Per step (`Measure-Command`, two passes):

  | Step | Time |
  |---|---|
  | Invoke-RestMethod (first) | 129-264 ms |
  | Invoke-WebRequest, 17 MB zip | 80-100 ms |
  | Get-FileHash | 176-309 ms |
  | Expand-Archive | 1.6-2.1 s |
  | ZipFile extract | 0.7 s |
  | Copy-Item | 51-57 ms |
  | First run of the new exe | 295-689 ms (Defender) |
  | Later runs of the exe | 39-121 ms |

- `$ProgressPreference` was already `SilentlyContinue`.
- A WM_SETTINGCHANGE broadcast (the real -AddToPath path, simulated without touching the profile) takes 72-489 ms.
- `TestInstallPs1` itself takes 36-39 s for 6 subtests (stub builds plus about 15 powershell.exe spawns). That is the likely source of the "minute".
- Fix:
  - ZipFile reads only `brench.exe`. A/B over 4 pairs: old 2.2-2.5 s, new 1.7-2.2 s.
  - Copy-Item retries for 5 s. Reinstalling within the same session once failed with "being used by another process" right after a first run. I could not reproduce it in 16 later attempts, including with never-seen binaries.
- PSScriptAnalyzer 1.25.0 (nupkg unpacked into the scratchpad, nothing installed into the profile): **0 findings** before and after, default rules (75).

### 4. Help examples
`brench grpc --help` and `brench llm --help`: every example line is now 80 columns or less. TestHelpExamplesParse passes, `mangen -check` and `sitegen -check` are clean. The doc copies (cli.md, recipes.md) stay on one line; they are code blocks on the web. Other flag-description lines over 80 columns in grpc/llm/ws help were not touched (not examples).

## Benchmarks (A/B interleaved, base = `f1ef324` test binary, same loaded machine)

| | base | s15 |
|---|---|---|
| RecorderRecord ns/op (r1/r2/r3) | 111.5 / 116.6 / 125.4 | 101.5 / 105.7 / 136.1 (0 allocs both) |
| NewRequest/static ns/op (7 runs) | 389 452 374 420 382 379 342 | 584 484 560 396 360 358 356; 384 B, 3 allocs both |
| EngineLoopback req/s (10 runs) | 54.2k 43.2k 47.3k 49.4k 53.2k 46.3k 71.5k 60.5k 44.2k 51.2k | 46.3k 34.3k 34.2k 49.4k 48.1k 41.1k 63.7k 37.5k 51.6k 58.1k |
| EngineLoopback allocs/request | 34.1 | 34.1 (the same in every run) |

- Allocations per request are unchanged.
- The machine was shared with other agents: EngineLoopback swings 37-71k within each binary. The means are base 52.1k and s15 46.4k, but the pairs cross in both directions.
### Follow-up: CPU per request (settles the req/s drop)

req/s on this machine says nothing either way, so I measured process CPU (user+sys) divided by requests, with a fixed `-n` against `scripts/target` in its own process, `-c 16`. Base is `f1ef324`.

- **pprof, EngineLoopback, s15 as committed in `44b2473`:**
  - `(*dialedConn).Read` and `Write` were 0.04 s + 0.03 s of 35.6 s, about 0.2% of CPU, all on h1's reuse path.
  - pickTracer, gotConn and dialRecOf did not show up at all (under the 10 ms sample).
- **Removed anyway (`7eaa074`, perf(engine)):** h1 now reads and writes the unwrapped connection. The dialedConn only travels to GotConn, and h1 releases the record itself on a TLS failure, an h2 answer or an abort. After that, dialedConn no longer appears in the profile. net/http keeps the wrapper: it needs Close to release a dial nobody used, and it costs nothing measurable there (below).
- **Windows** (8 CPUs, loaded; final code; base first in each pair, 8 pairs), CPU µs per request:

  | Path | base | s15 |
  |---|---|---|
  | h1, n=100k | 57.5 59.7 55.3 56.1 55.9 61.7 63.0 55.3; median 56.8, mean 58.1 | 58.9 55.3 59.4 49.5 55.6 54.8 60.9 52.0; median 55.5, mean 55.8 |
  | net/http (`BRENCH_HTTP_CLIENT=nethttp`), n=60k | median 99.5, mean 98.7 | median 96.9, mean 97.3 |

- **Linux container** (`alpine:3.21`, `--cpuset-cpus=0-3 --cpus=4`, static linux/amd64 builds, target in the same container, n=60k), µs per request:

  | Run | Order | base | s15 |
  |---|---|---|---|
  | 1, wrapper still in h1 | base first, 8 pairs | median 95.5 | median 102.5 |
  | 2, final code | base first, 8 pairs | median 42.2 | median 46.0 |
  | 3, final code | order alternated, 10 pairs | median 41.6, mean 41.9 | median 35.9, mean 44.1 (one outlier of 102) |

  - Run 1 was very noisy (49-111).
  - In run 3, s15 was lower in 6 of 10 pairs.
  - Run 2's gap followed the run order, not the build: always running base first biased it. Run 3 alternates.
- **Verdict:** no measurable CPU cost per request on Windows or Linux. The EngineLoopback mean drop (52.1k to 46.4k req/s) was machine noise; within-binary spread there was 37-71k.

## Tests
- Package runs: loadtest (twice, plus the new tests at `-count=3`), cli help, root install/action tests.
- golangci-lint 0 issues. `go vet` clean for windows, linux and darwin. js/wasm builds.
- Full `go test ./... -count=1` on `9e76c6f` (Windows): **29 packages ok, 0 failures**, exit 0; again on `7eaa074`: **29 ok, 0 failures**, exit 0.

## Left / for the integrator
- Run `-race` on loadtest (Mac or Linux): the new atomics and tracer hand-over between goroutines.
- EngineLoopback on a quiet machine, and `oha` (not installed here).
- net/http new-connection counts now come out about 2-4x higher than in Sprint 14 for the same run. That is a fix (they now match the server), but a baseline comparison across the change will show it. Worth a CHANGELOG "Fixed" line: "net/http path undercounted new connections and dropped their DNS/connect/TLS samples".
- Optional: the limiter-aware hand-off in h1 (item 2).
