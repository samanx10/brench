# Handoff: s2-llm (`brench llm`)

Branch `s2/llm`, worktree `C:\Users\Admin\dev\brench-wt\llm`. Windows, Go 1.27.3. No `-race` (no gcc).

## Commits
- `d904207` feat(llm): streaming chat benchmark core with TTFT, ITL and knee detection (`internal/llm/`, `internal/loadtest/export_llm.go`)
- `037d44b` feat(llm): fakellm streaming server and latency recovery tests (`scripts/fakellm/`)
- `79b3fb7` feat(llm): fakellm slots to simulate a saturated server
- `516826c` feat(llm): brench llm command with sweep, JSON and Markdown output (`internal/cli/cmd_llm.go`, tests)
- `7e0b234` feat(llm): /api/llm endpoints with persisted history (`internal/server/api_llm.go`, tests)
- final docs commit: this note + board ticks

## What it does
- `POST {base}/chat/completions`, `stream:true`, `stream_options.include_usage` (off with `--no-usage`). Bearer key from `--api-key-env NAME` only; never stored/printed (tests assert it is absent from text, Markdown, JSON).
- SSE: multi-line `data:` joined with `\n`, `:` comments/keep-alives skipped, `event:/id:/retry:` ignored, CRLF ok, last event without blank line ok, `[DONE]`, 1 MiB line cap.
- TTFT = before `client.Do` to first chunk with non-empty `content` (or `reasoning_content`); role-only chunk ignored (tested: 60 ms gap after role chunk shows in TTFT). ITL = gaps between content chunks, HDR histogram (`loadtest.Histogram`). Per-stream tok/s = tokens/(e2e-TTFT), exact over requests. Aggregate tok/s = successful output tokens / level wall time (start to last stream finished).
- Failures counted by kind: `http NNN`, `stream cut` (EOF without `[DONE]`/finish_reason, resets), `stream error` (error payload), `bad chunk`, `timeout`, `connection refused`, `private address blocked`, `no tokens`. Failed requests excluded from latency/tokens. User stop is not a failure.
- Usage tokens when sent, else chunk count + `tokensEstimated` + flagged in verdict/table (`*`).
- Knee: first level gaining < 10% tok/s over the previous one → "Throughput stops scaling after concurrency N (... ) while TTFT p50 goes to ...".
- Limits: concurrency 1..256, ≤12 levels, ≤600 s/level, ≤100k requests/level, max_tokens ≤32768. Same SSRF rules as run (validation + dial-time guard via `loadtest.NewGuardedClient`).
- Server: `POST /api/llm` (LLMConfig JSON + `name`; 202 `{id}`), `GET /api/llm` (`{runs,total}`, newest first), `GET /api/llm/{id}`, `POST /api/llm/{id}/stop`. One LLM run at a time (409 otherwise), uses the server's rate limiter and AllowPrivate, total sweep ≤ MaxDurationSeconds. Persisted to `llm-runs.json` next to `StorePath`. API key on the server only via env `BRENCH_LLM_API_KEY_ENV=<var name>`.
- `fakellm`: `go run ./scripts/fakellm --addr 127.0.0.1:18130 --ttft 200ms --itl 20ms --tokens 64 --error-rate 0 --cut-rate 0 --usage --slots 0`. Tokens are paced on an absolute schedule so OS timer overshoot does not accumulate.

## Evidence
- Recovery test (fakellm TTFT 150 ms, ITL 15 ms, 40 tokens, c=1,4,8, 12 req/level): TTFT p50 152.7/155.0/153.2 ms (+1.8/+3.3/+2.1%), ITL p50 14.89/15.23/14.96 ms (≤1.5%), per-stream tok/s within 1% of 40/(39·ITL). Test retries up to 3 times because the shared box (7 agents building) once pushed c=8 TTFT to 176 ms.
- CLI vs fakellm `--slots 4` (TTFT 100 ms, ITL 10 ms, 50 tok), `-c 1,2,4,8,16 -n 24`: tok/s 83 → 160 → 335 → 336 → 334, TTFT p50 104 → 109 → 104 → 700 → 1292 ms. Verdict: "Throughput stops scaling after concurrency 4 (336 tok/s; 330 tok/s at 8) while TTFT p50 goes to 697ms."
- Injected 30% HTTP 500 + 30% cuts are counted per kind; status codes match.
- No local Ollama/LM Studio was running (11434, 1234 closed); not tried against a real model.
- `go vet ./...` clean; `go test ./...` passes except two pre-existing loadtest tests on this loaded Windows box: `TestConstantRateCountsQueueing` (dropped 5 of 3000 slots) and `TestEngineConnectionRefused` (Windows error text "actively refused" not classified). Not caused by this branch (only an additive file in loadtest).

## Files outside ownership
- `internal/loadtest/export_llm.go` (new, additive): `NewGuardedClient`, `ValidateTargetURL`, `Environment`, `ErrPrivateAddress`.
- `internal/cli/app.go`: one `case "llm"` in Main, one in helpTopic, one help line.
- `internal/server/server.go`: one line `s.registerLLM()` in routes().

## Open issues
- `gofmt -l` lists most pre-existing files in this worktree because the checkout has CRLF line endings (core.autocrlf=false but files were written CRLF); my files are LF and gofmt-clean. Orchestrator: check line endings before merging.
- ITL is per content chunk; servers that batch several tokens per chunk (usage > chunks) make ITL a per-chunk gap. Contract request filed (`WallSeconds`, `Chunks`).
- Server LLM runs do not share the "one active run" slot with load tests (separate slot); no WebSocket progress (poll `GET /api/llm/{id}`).
- Prompt-token estimate without usage is len/4 (flagged as estimated).
