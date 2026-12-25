# Handoff: s9/proof (branch `s9/proof`, from `sprint8`)

Status: done (wrk2 not measured, see below)

Date: 2026-12-25, measurements 19:42 to 20:07 IST on the maintainer's Mac (Apple M5 MacBook Air, macOS 26.6, on battery 73% to 64%) over ssh. Everything there ran under `~/.brench-s9/`. Nothing was committed or pushed from the Mac. No AI trailers.

## Commits

| Hash | Commit |
|---|---|
| f0f677d | docs(case-studies): re-measure against oha, wrk, k6, vegeta and ghz with the Sprint 8 engine |
| (this) | docs(agents): s9-proof handoff |

## Method

- **Native, not Docker.** Docker Desktop was not running, and starting it would have written outside `~/.brench-s9`, so everything ran as darwin/arm64 processes on 127.0.0.1 (ports 18690 to 18697). macOS has no `taskset`, so target and tool shared all 10 cores (Sprint 7 pinned them). For that reason the numbers are compared within this batch, not with Sprint 7's.
- Tools: oha 1.17.0 (Homebrew, already installed). wrk 4.2.0 was installed with `brew install wrk` for this batch and is still in Homebrew. k6 v2.4.0, vegeta v12.13.0 and ghz v0.121.0 were built with `go install` into `~/.brench-s9/gopath` and have since been removed.
- **wrk2 was not built.** Building it from source (with LuaJIT) was blocked by the permission classifier, and the brief allows only `go install` or brew, which have no wrk2. So Sprint 7's discarded wrk2 batch (closed loop and second stall run) is **still pending**. wrk stands in for the closed loop.
- brench: the `sprint8` tree (`f169861`) in both modes, default (h1) and `BRENCH_HTTP_CLIENT=nethttp`, interleaved with the tools. Rounds: 5 for the closed loops, 3 for the fixed-rate and stall runs. CPU is bash `time` user+sys of the tool's process tree, as in S7.
- Quiet host: before the batch the load average was 2.8 and falling (tool builds), with no process above 11% CPU. During the batch it was 5 to 16, which is the benchmark's own load. Thermal: every tool lost about 18% of its throughput from round 1 to round 5 (fanless laptop), but the per-round ratios stayed steady.
- Scripts: `docs/case-studies/reference-tools/run-s9.sh`, `run-s9-rate.sh` and `run-s9-h1.sh`. `parse.py` now also reads `brenchnet`, `wrk` and the test-binary output. Raw output (compacted, 1.1 MB) is in `reference-tools/raw/s9/`, the same layout S7 used.

## Numbers (medians, sprint8 tree)

| Test | brench (h1) | brench nethttp | oha | others |
|---|---|---|---|---|
| Closed -c 50, req/s | 156k | 145k | 164k | wrk 162k, k6 120k, vegeta 97k |
| Closed, CPU s / 100k | 2.58 | 3.28 | 2.28 | wrk 2.24, k6 4.49, vegeta 5.13 |
| 10,000 req/s, CPU s / 100k | **3.52** | 5.15 | 5.18 | vegeta 5.21, k6 6.17 |
| 2,000/s stall, p90 | 307–308 ms | 309–310 ms | default 0.70 ms (hides), corrected 307 ms | k6 306–313 (2.6% dropped), vegeta 309–311 |
| 2,000/s stall, CPU s / 100k | 16.0 | 25.6 | 7.9 | k6 32.5, vegeta 26.8 |
| gRPC closed, calls/s / CPU | 129k / 1.98 s | n/a | | ghz 85k / 7.43 s |

- brench/oha per round: throughput 0.955 to 0.975, CPU 1.10 to 1.13. h1 against nethttp per round: CPU -21 to -24% closed, -32% at 10k/s. Windows measured -48%; on macOS most of the CPU is system time.
- The S7 "2.2x oha CPU" is now 1.13x, but brench's own CPU per request barely moved (2.53 to 2.58 s) while oha's doubled (1.14 to 2.28 s). That is mostly the setup (Docker Linux against native macOS), and the docs say so.
- brench's open-model send lateness (S7: 15–17% late starts, p50 1.0 ms) is now 0.23–0.25% late with p50 0.21–0.24 ms. nethttp mode is also low (0.4–0.7%), so this is mostly native against VM, not Sprint 8.
- **s9/h1 build (`a55fc48`), per the lead's request.** HTTPS GET (`target -tls-h1`) was level with oha: 157k against 158k req/s, 2.56 against 2.50 s CPU, and h1 used 25–29% less CPU than nethttp. POST: 124k against 130k req/s, 3.30 against 2.80 s CPU (oha is ahead by 13–18%), and h1 used 20–26% less CPU than nethttp. The HTTPS brench rows ran through `BenchmarkEngineExternal` (test binary), because `brench run` cannot trust a self-signed certificate on macOS. Labelled as such in the doc.

## Docs changed

- `docs/case-studies/reference-tools.md`: new Sprint 9 section on top (setup, 6 tables, "what changed since Sprint 7"). The S7 sections are kept below as history, with their headings demoted a level. The "re-measure pending" note is gone.
- `docs/performance.md`: the Sprint 8 note now carries the Mac numbers in place of "re-measure pending".
- Outside docs ownership, to keep claims true (principle 4), with minimal one-line edits: the `README.md` case-study line, the `docs/guide/faq.md` "Is it fast?" paragraph and the `docs/case-studies/README.md` row. All three said oha needs less than half the CPU.
- Site regenerated: `go run ./scripts/sitegen -check` reports 49 pages and files up to date, links ok (the new scripts, log and summary are linked and copied). `go test ./scripts/sitegen` ok.

## Leftovers

- wrk2 (closed loop + second stall run) is still unmeasured on a quiet host. It needs wrk2 built from source (build-wrk2.sh in Docker, or a native build with LuaJIT 2.1) and the user's OK for that.
- Linux bare metal was not measured; oha's lead is probably larger there than on macOS.
- The first fixed-rate attempt at 50,000 req/s was refused by brench's `--rate` cap of 10,000. That run's oha/vegeta/k6 output is kept on the Mac only (`~/.brench-s9/results/out/d50k/`), not in the repo. In it, vegeta failed 4,599 and 46,540 requests in rounds 2 and 3.
- brench's CPU at low rates through stalls (2x oha) is an engine candidate: per-send wake-ups, and up to 1,000 in flight.
- Mac state: `~/.brench-s9/` now holds only `env.sh` and `results/` (1.6 MB). The go module and build caches and all binaries were removed. `wrk` stays installed in Homebrew (`brew uninstall wrk` to remove it).
- Board, CHANGELOG, HANDOFF and ROADMAP not touched (ROADMAP line 94, "Open: re-measure against oha/k6/vegeta/wrk2/ghz", can be ticked except for wrk2).
