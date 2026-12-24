# Share samples

Made with `brench report <file> --og og.svg --svg poster.svg --badge badge.svg --md summary.md` (plus `--theme light --og og.light.svg`) from the JSON in `internal/render/testdata/`. PNGs are browser renders of the SVGs.

| Folder | Source |
|---|---|
| `stall-open/` | real run, copied from [docs/case-studies/p99-hiding/open](../case-studies/p99-hiding/open): `brench run "http://127.0.0.1:18230/stall?every=2&for=500" --allow-private --rate 1000 -d 20s --warmup 2s --share-dir ...` against `scripts/target` (Windows dev box, commit 8f86f80) |
| `run-closed/` | real run: `brench run http://127.0.0.1:18110/ --allow-private -c 32 -d 8s` against `scripts/target` (Windows dev box) |
| `run-constant/` | real run: `/sleep?ms=2`, `--rate 500 -d 10s --warmup 2s` on the same busy box (its p99 is the box, not the target) |
| `vs-node-rust/` | hand-built comparison fixture using the medians of the Node.js vs Rust reverse-proxy benchmark on an EC2 t3.micro (per-round values are synthetic) |
| `vs-no-difference/` | hand-built fixture: two equal servers, no significant difference |
| `llm-ollama/` | hand-built LLM sweep fixture |
| `terminal-live.txt`, `terminal-live.ansi` | one frame of the `brench run --live` dashboard (80 columns, plain and with colours), captured from a real run: `--rate 1000 --max-in-flight 10 -d 10s --warmup 2s` against `scripts/target` `/stall?every=2&for=500` on 127.0.0.1:18220 (Windows dev box), at the frame with the largest backlog |
| `tty/conpty-{run,vs,llm,dist}-{40,80,120}.*` | the live views inside a Windows ConPTY pseudo-console (what Windows Terminal hosts), driven by `scripts/ttycheck`, all PASS (2026-12-24): `run --rate 500 -d 30s` on `scripts/target` `/`; `vs / /sleep?ms=2 --rate 200 --round 2s --rounds 6`; `llm` against `scripts/fakellm` (`--ttft 50ms --itl 10ms --tokens 32`, `-c 1,2,4`); `run --agents` with two plaintext loopback agents, `--rate 400 /sleep?ms=2`. Ctrl-C after 4-6 s. At 40 columns there is no dashboard: run, llm and dist redraw one progress line cut to the width, vs prints one wrapped line per finished round. `.ansi` is the VT stream conhost rendered, `-live.txt` the emulated screen when Ctrl-C was sent, `-final.txt` the whole transcript (report included; reports are static text and may wrap at 40) |
| `tty/script-linux-{80,120}.*` | the same run in a Linux container (golang:1.27.5) under util-linux `script`, Ctrl-C typed into the pty after 5 s; `.ansi` is brench's raw output, `-live.txt` the last frame before the dashboard cleared ("stopping") |

Check the dashboard in a pseudo-terminal: `cd scripts/ttycheck && go run . run -cols 40,80,120 -out ../../docs/samples/tty -name conpty-run -- <brench.exe> run URL --allow-private --rate 500 -d 30s --live` on Windows (the same for `vs`, `llm` and `run --agents`; `-kind` picks the report markers, auto reads them from the command); on Linux capture with `script -qfec "stty cols 80 rows 32; brench run ... --live" cap.typescript` (pipe `(sleep 5; printf '\003')` into it) and replay with `go run . analyze -cols 80 -exit 130 cap.typescript`.

Regenerate after a renderer change: `go test ./internal/render -update`, then rerun the commands above.
