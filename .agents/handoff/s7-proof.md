# Handoff: s7/proof (branch `s7/proof`)

Status: done

Date: 2026-12-25. Base `614eafa`. Measurements on the maintainer's Mac (Apple M5 MacBook Air, 4P+6E cores, 24 GB, macOS 26.6) over ssh, in a temp export `/tmp/brench-proof` (Go 1.27.5 toolchain, GOPATH/GOCACHE inside it), removed at the end along with the `brench-ref:s7` image. Ports 18660–18674 on 127.0.0.1 (in the container for the Docker parts). Nothing was committed or pushed from the Mac. No AI trailers.

## Commits

| Hash | Commit |
|---|---|
| c5dd999 | docs(perf): macOS benchmarks, clock, connection pacing and live-view checks |
| 8ed2f91 | docs(case-studies): brench next to oha, k6, vegeta, wrk2 and ghz |
| (this) | docs(agents): s7-proof handoff |

## 1. macOS checks

- **Live view** (BSD `script -q`, Ctrl-C typed into the pty, `ttycheck analyze`): run, vs, llm at 80 and 120 columns, **6/6 PASS**. Dashboard mode, 0 lines scrolled, widest column 79/119, 0 wraps, report after Ctrl-C, exit 130. Frames: `docs/samples/tty/script-macos-*`; script: `s7-proof-evidence/tty-macos.sh`.
- **Pacing** (s5 method, native, `kern.ipc.somaxconn` 128, 7 interleaved pairs, cold target): **0 failed in 42 runs**, worst connect 15.9 ms (no SYN retry). Paced closed `-c 1000` shared 35–49 connections instead of 333–444 and lost 10% throughput; open runs no meaningful difference. **Decision: macOS stays unpaced** (no code change). Table in docs/performance.md and the FAQ.
- **Clock**: monotonic step 41.7 ns (24 MHz counter), wall 1 µs; `time.Sleep` overshoot 18 µs at 50 µs, 57 µs at 200 µs, 267 µs at 1 ms (p50), about a quarter of the wait. No QPC-style fix needed; documented in performance.md and the FAQ.

## 2. Benchmarks on the Mac (`-count=10`, benchstat)

RecorderRecord 23.9 ns ±3%, Record 16.5 ns ±3%, HistogramRecord 1.91 ns, ScheduleAt 1.62 ns, HistogramMerge 4.2 µs, EncodeDecode 15.5 µs, Stats 4.2 µs, RequestTiming 145 ns, clock.Now 25.8 ns; EngineLoopback **96.7k req/s ±3%** (95.6k–100.3k), 76 allocs, 6.5 KB per request. CIs 0–6% (vs 10–84% on Windows/WSL2). Caveats in the doc: on battery (15→13%), load average 1.2–1.6 from the desktop and an idle Docker VM.

## 3. Reference comparisons (docs/case-studies/reference-tools.md)

Docker on the Mac (linux/arm64, 10 vCPUs), target on vCPUs 0–3, tool on 4–9. oha 1.17.0, k6 v2.4.0, vegeta v12.13.0, ghz v0.121.0 (release binaries), wrk2 `44a94c1` built with three arm64 patches (bundled LuaJIT, unused x86intrin.h, **`char c` from getopt never equals -1 on arm64**).
- Closed `-c 50`, 3 rounds: brench 176k, oha 173k (one round 288k), k6 140k, vegeta 112k req/s. **CPU per 100k requests: oha 1.14 s, brench 2.53 s**, k6/vegeta 3.6 s. brench loses to oha on efficiency; said plainly.
- 2,000/s through 500 ms stalls (truth p90 ≈ 300, p99 ≈ 480 ms): brench, vegeta, k6 (with 4–6% dropped_iterations), wrk2 and oha `--latency-correction` all report it; **oha default p90 0.38–0.57 ms** hides it. brench service p50 0.21 ms but latency p50 1.0 ms: 0.8 ms of its own send lateness (15–17% late starts), stated.
- gRPC `-c 50`: brench 58.5k calls/s (34k–79k) vs ghz 32k, CPU 2.9 s vs 14.6 s per 100k. At 1,000/s through stalls, ghz `-c 50` hides it at p90 (4–16 ms), ghz `-c 1000` and brench report it.

## 4. Claims fixed

- show-hn and reviewer brief said "no WebSocket or gRPC"; README table said brench protocols HTTP/1.1, HTTP/2: updated.
- FAQ "within roughly 25% of oha's throughput": replaced with the measured result (tied throughput, oha half the CPU).
- README "wrk2 for very high rates": changed to "fixed-rate load" (not verified; wrk2 at `-R 1e6` is not a throughput test).
- FAQ "macOS was not measured" (pacing): replaced with the macOS result. Show HN gained "Is it fast?" with the measured numbers.

## 5. Site

`reference-tools.md` registered in `scripts/sitegen/main.go`; `go run ./scripts/sitegen -check`: 44 pages and files up to date, links ok; `go test ./scripts/sitegen` ok.

## Leftovers

- **Second batch discarded**: a Remotion/ffmpeg render (brench-vid) started on the Mac mid-run (load average 170–250). The planned 5-round closed-loop repeat including wrk2, and wrk2's second stall run, need a rerun on a quiet host: `run-batch2.sh` is ready (raw of the discarded batch in `raw/discarded-busy-host/`). Until then wrk2 appears only with one busy-host stall run and no throughput number.
- One round each of oha `-c 1000` and brench grpc stall was disturbed (p99 above the stall); not explained.
- wrk2 aborted once on an hdr_histogram assertion on arm64; not debugged.
- brench's open-model send lateness (~0.8 ms p50 at 2,000/s in a container) and 2.2x oha's CPU per request are real costs, candidates for engine work.
- Docker Desktop build cache on the Mac still holds layers from the image build (golang:1.27.5 base, apt, tool downloads); the image itself was removed. `docker builder prune` was not run because it would also clear the user's cache.
- faq.md in c5dd999 already links reference-tools.md, which lands in 8ed2f91; merge both together.
- Board (`.agents/board.md`) not updated (orchestrator-owned).
