# Share samples

Made with `brench report <file> --og og.svg --svg poster.svg --badge badge.svg --md summary.md` (plus `--theme light --og og.light.svg`) from the JSON in `internal/render/testdata/`. PNGs are browser renders of the SVGs.

| Folder | Source |
|---|---|
| `run-closed/` | real run: `brench run http://127.0.0.1:18110/ --allow-private -c 32 -d 8s` against `scripts/target` (Windows dev box) |
| `run-constant/` | real run: `/sleep?ms=2`, `--rate 500 -d 10s --warmup 2s` on the same busy box (its p99 is the box, not the target) |
| `vs-node-rust/` | hand-built comparison fixture using the medians of the Node.js vs Rust reverse-proxy benchmark on an EC2 t3.micro (per-round values are synthetic) |
| `vs-no-difference/` | hand-built fixture: two equal servers, no significant difference |
| `llm-ollama/` | hand-built LLM sweep fixture |

Regenerate after a renderer change: `go test ./internal/render -update`, then rerun the commands above.
