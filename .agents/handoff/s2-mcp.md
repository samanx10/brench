# Sprint 2 handoff: mcp (agents use brench)

Branch `s2/mcp`, worktree `brench-wt/mcp`, cut from `18c5c93`.

## Commits

| Hash | What |
|---|---|
| `0ec7b38` | `feat(mcp)`: `internal/mcp` (protocol.go, server.go, run.go, explain.go, tools.go, server_test.go) |
| `c4eaa36` | `feat(cli)`: `internal/cli/cmd_mcp.go` + `cmd_mcp_test.go`; `app.go` gains a `stdin` field, one `case "mcp"` in Main, one in helpTopic, one help line |
| `f7821f3` | `docs(mcp)`: `docs/agents.md`, `llms.txt` |
| (this) | `docs(mcp)`: this note, board ticks |

## What works

- `brench mcp` = MCP stdio server, hand-written JSON-RPC 2.0, newline-delimited, protocol `2025-06-18` (also echoes `2025-03-26`, `2024-11-05`). `initialize` (capabilities.tools, serverInfo, instructions), `notifications/initialized`, `ping`, `tools/list` (JSON Schema inputSchema + annotations), `tools/call` (content text + structuredContent + isError), `notifications/progress` when a progressToken is sent, `notifications/cancelled` stops a run. Error codes: -32700 parse (id null), -32600 invalid request / batch, -32601 unknown method, -32602 unknown tool / bad params, -32603 panic. Bad tool arguments (unknown fields rejected) and run failures are tool errors (`isError: true`), not protocol errors. tools/call runs in a goroutine so ping/cancel work mid-run; stdin EOF waits for in-flight calls, then exits 0.
- Stdout = protocol only (engine slog default pointed at stderr; test asserts every stdout line parses).
- Tools fully implemented: `run_benchmark` (concise Summary, report JSON written to `--report-dir`, saved to the store, redacted with the CLI's `redactResult`, query strings shown as `?…`), `explain_result` (id | path | inline report → headline, omission verdict, trust good/limited/poor, findings, warnings, next steps), `list_runs` (filter by target), `get_run` (summary or `full`).
- Safety: limits from env as in serve; MCP duration cap `--max-duration` (default 300 s) on top; private targets need `--allow-private` on the server AND `"allowPrivate": true` on the call, with an error that names the missing key.
- Store opened fresh per operation (mutex in-process) so a concurrently running `brench serve` on the same file is seen and not overwritten by stale memory. Default store: `STORE_PATH` or `<UserConfigDir>/brench/runs.json` (serve's default is `data/runs.json` relative to cwd; documented how to share).

## Evidence

- `go test ./internal/mcp -count=1 -v`: TestProtocolBasics, TestPrivateTargetsNeedBothKeys, TestDurationCap, TestRunListGetExplain (200 req at 100 rps for 2 s, progress notifications seen, secret header/query never in result or report file), TestExplainClosedAndShortRuns, TestCancelStopsRun (ping answered mid-run, cancel returns in < 1 s) all PASS.
- `go test ./internal/cli -run MCP -v`: TestMCPBinaryOverPipes builds the binary, spawns `brench mcp --allow-private`, initialize → tools/list (7 tools) → tools/call run_benchmark at 200 rps for 2 s against a target on 127.0.0.1:18140–18149: `400 req`, report file written, clean exit on stdin close, logs on stderr. PASS.
- Manual: the `printf … | brench mcp` recipe from docs/agents.md returns initialize, tools/list and a private-target refusal naming `--allow-private`.
- `go vet ./...` clean; gofmt clean on every file I touched.

## Wiring instructions for the orchestrator

Unwired tools return `"… not available in this build …"`. To wire, add one file in `internal/cli` (e.g. `internal/cli/mcp_backends.go`) once vs/llm/gate are merged:

```go
package cli

import (
	"context"

	"github.com/samanx10/brench/internal/mcp"
	"github.com/samanx10/brench/internal/models"
	// "github.com/samanx10/brench/internal/vs", ".../llm", ".../gate"
)

func init() {
	registerMCPBackend(func(o *mcp.Options) {
		o.Comparer = vsAdapter{}
		o.LLM = llmAdapter{}
		o.RegressionChecker = gateAdapter{}
	})
}

type vsAdapter struct{}
func (vsAdapter) Compare(ctx context.Context, c models.VsConfig, l models.Limits) (models.Comparison, error) { /* vs.Run(ctx, c, l) */ }

type llmAdapter struct{}
func (llmAdapter) BenchmarkLLM(ctx context.Context, c models.LLMConfig, l models.Limits) (models.LLMRun, error) { /* llm.Run(ctx, c, l); API key from env */ }

type gateAdapter struct{}
func (gateAdapter) CheckRegression(ctx context.Context, r mcp.RegressionRequest) (any, bool, error) { /* res := gate.Check(r.Baseline, r.Current, r.MaxRegressionPct); return res, res.Passed, nil */ }
```

Interfaces (in `internal/mcp/server.go`): `Comparer`, `LLMBenchmarker`, `RegressionChecker`. Limits passed in already have the two-key AllowPrivate and the MCP duration cap applied; `compare_targets` checks `2 × rounds × (roundSeconds + warmup)` and `benchmark_llm` checks `levels × duration` against the cap before calling. Each backend must honour ctx cancellation. After wiring, update the three "not available" assertions in `TestProtocolBasics` (they will then try to run against `*.example` hosts — replace with stub backends in the test, or delete that loop). If the vs/llm stores exist, consider saving comparisons/llm runs there too (not done: no store API on this branch).

## Files outside my ownership

- `internal/cli/app.go`: `stdin io.Reader` field (default `os.Stdin`), `case "mcp"` in Main and helpTopic, one line in mainHelp, `mcp` in the "try:" list. Trivial conflict with other `cmd_*` cases.

## Open issues / notes

- README (cli-owned) does not mention `brench mcp` yet; add one line linking `docs/agents.md`.
- `llms.txt` links `docs/report-schema.md`, `docs/ROADMAP.md`, `examples/`; add the vs/llm/gate/dist docs when they land.
- On this Windows box a cold run without warmup shows p99 ~250–480 ms on loopback for both `brench run` and the MCP tool (first connections); with `--warmup 1s` p99 is ~17 ms. Not MCP-specific; explain_result already suggests warmup.
- `internal/loadtest` TestIntervalsShowAStall failed once under the 8-agent CPU load and passed alone; timing-sensitive, not touched by this branch.
- The worktree shows many files as modified that only differ by CRLF line endings (pre-existing, not mine); I committed only my files with LF endings and restored `.agents/board.md` before ticking it.
- `-race` is unavailable here (no cgo on Windows); run `go test -race ./internal/mcp` on the Mac.
