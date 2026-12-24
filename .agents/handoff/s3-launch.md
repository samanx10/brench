# Handoff: s3-launch

Branch `s3/launch`, worktree `C:\Users\Admin\dev\brench-wt\s3-launch`, cut from `8f86f80`. Docs, examples and README only; **no Go code changed**. Commits are listed in `git log 8f86f80..s3/launch`.

## What landed

- **examples/**: `README.md` cookbook (10 recipes) and new files `rest-smoke.yaml`, `slo-check.yaml`, `vs/two-versions.sh`, `ci/gate-local.sh`, `ci/perf.yml`, `llm/sweep.sh`, `mcp/mcp.json`, `mcp/smoke.sh`. The scripts build their own target/fakellm/brench into a temp dir, wait for the port, and kill them on exit; `BRENCH`, `PORT*`, `OUT`, `ROUNDS`, `LEVELS`, `OLLAMA_MODEL` override. Every top-level config was run against `scripts/target` (with the port rewritten 18090 to 18230) and `TestExamples` passes with the two new configs. Every script was run end to end on Windows Git Bash.
- **docs/case-studies/**: three studies with commands, machine info, caveats, plus `result.json`, `report.html`, `summary.md`, posters and badges from `--share-dir`:
  - p99 hiding: closed `-c 10` p99 **22.5 ms** (p99.9 503 ms, 63,941 req, 3,197 req/s) vs open `--rate 1000` p99 **511 ms** (p90 345, p99.9 599, 20,000 req).
  - vs: identical servers, 6 and 12 rounds: no significant difference (p99 1.21x, p = 0.818; 1.01x, p = 0.885). 10 ms vs 11 ms: 4 rounds not detected; 6 rounds p50 1.11x, CI 1.03–1.15, p = 0.045; 12 rounds p50 1.11x, CI 1.06–1.29, p = 0.002; p99 never significant. A second 6-round run at a busier moment was not detected. Two real gate runs, one with a false result (see below).
  - LLM knee: fakellm 4 slots, throughput 43.6 / 87.0 / 173.1 / 174.9 / 175.1 tok/s at c = 1/2/4/8/16, TTFT p50 207 ms to 1,670 ms to 4,588 ms; the verdict names concurrency 4. Without a slot limit: 695 tok/s at c = 16, with no knee claimed.
- **docs/launch/**: `show-hn.md`, `coordinated-omission.md` (blog post with ASCII diagrams), `thread.md` (X and LinkedIn), `reviewer-brief.md` (claims, how to check, known limitations), `tutorial-first-benchmark.md`. The tutorial SLO config, the dropped-count recipe (250 sent + 2,250 dropped = 500 × 5) and the exit 2 on a private target were run to check them.
- **README**: new top section (hero line, real card image `docs/samples/stall-open/og.svg`, 30-second quickstart, "why it is different" with the comparison table moved up plus an A/B row, links to case studies, cookbook, tutorial and reviewer brief). "Reading the report" now shows real output instead of the fixture, which showed a service-time p99 of 3.20 ms against the stall route; a real run gives 507 ms. Corrected the sentence that called the latency/service gap "the queueing the server caused".
- **docs/samples/stall-open/**: copy of the case-study open-run card, poster, badge and summary, with a row in `docs/samples/README.md`.

## Bugs and surprises found (not fixed, no Go changes)

1. **The in-run coordinated-omission text is misleading for server-side stalls.** In an open run the stalled requests are already sent, so service time includes the stall. The report then says "A closed-loop tool would report p99 = 507 ms (service time)" and "No hidden queueing", while a real closed-loop run reports 22.5 ms. The latency numbers are right; the "would report" sentence (`internal/loadtest/omission.go` and the terminal/markdown renderers) needs rewording, for example "p99 from actual send was X; Y ms of p99 was waiting to be sent". It is documented in the case study and the reviewer brief.
2. **`brench gate` is sequential, and it gave a false result on a busy laptop.** In the first version of `gate-local.sh` (closed loop, `-c 4 -d 3s`) the no-change PR failed (p50 1.54x, p = 0.008, throughput 0.61x) and a 5 to 7 ms slowdown passed. Evidence: `docs/case-studies/is-it-faster/gate/sequential-run-1.txt`. The script now uses `--rate 100` and a 4x slowdown, and it behaved correctly (`sequential-run-2.txt`). This supports roadmap item 1 (interleaved gate).
3. **`--json PATH` does not create missing parent directories** (`--share-dir` does). The run completes, then exits 3. Seen in `brench vs`.
4. **`brench llm` has no `--no-color`** (run and vs do). Use `NO_COLOR=1`.
5. **The distributed phase breakdown does not add up.** In a 2-agent loopback TCP rehearsal (`--rate 200`, `/sleep?ms=5`), TTFB p99 was 40 ms but service p99 was 318 ms, and one second spiked to 388 ms. It may be connection-pool wait or scheduler stalls on a busy box. Not investigated.
6. **A one-off cold run.** The first constant-rate run (1,000 req/s against `/stall`, `-d 3s`, just after the target started) measured 62.7 req/s, 10% errors and p50 3.91 s. Two retries, one against a freshly started target, were normal.
7. **Overriding `-d` below `rampUpSeconds` fails.** `brench run -f examples/auth.yaml -d 3s` exits 2 with "rampUpSeconds must be between 0 and duration". That is correct but surprising; it is documented in the cookbook.

## Environment notes

- The machine was busy with other agents' builds and tests (CPU near 100% at times; Defender scanning new binaries). The case studies say so. Absolute fast-path latencies are mostly the laptop: a 10 ms sleep measured p50 10.9 to 21 ms.
- Something on the machine killed or broke one `brench vs` mid-run (exit 127 at round 8, with the targets still alive). After that I ran a renamed copy of the binary (`brench-s3l.exe`) and had no further problems. Other agents share the scratchpad directory.
- No Ollama on this machine, so the Ollama branch of `examples/llm/sweep.sh` is untested.
- The ssh distributed recipe is documented only. The TCP loopback rehearsal was run.
- All processes I started (targets, fakellm, agents) were stopped by PID. Ports used: 18230 to 18239.

## Left for others

- Reword the CO sentence (engine/cli owner).
- `--json` mkdir, `llm --no-color` (cli).
- Consider ignoring `vs-out/`, `gate-out/` and `llm-out/` in `.gitignore`, which the example scripts write by default (cli owns `.gitignore`).
- The site (`site/`) could link the case studies and use the `stall-open` card. Not touched here.
