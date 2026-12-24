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

Regenerate after a renderer change: `go test ./internal/render -update`, then rerun the commands above.
