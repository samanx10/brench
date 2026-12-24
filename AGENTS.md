# AGENTS.md — how to work on brench

brench is an honest, shareable HTTP benchmarking tool: one Go binary with a CLI, a local web UI and machine-readable reports. Humans and coding agents both use it and both build it. Read this file first, then [HANDOFF.md](HANDOFF.md) for the current state.

<!-- banger-ui:v2 -->
For UI work or when asked to use Banger, read .agents/skills/banger-ui/SKILL.md and follow its instructions. Resolve kit resources relative to that file. Respect project rules.
<!-- /banger-ui -->

## Principles (non-negotiable)

1. **Honest numbers first.** Never ship a number we cannot defend. Percentiles come from an HDR histogram over every request, constant-rate runs measure from the intended send time, warmup is excluded, and anything we could not measure is labelled as such. Read [.agents/skills/benchmark-methodology/SKILL.md](.agents/skills/benchmark-methodology/SKILL.md) before touching the engine, the report or any number shown to a user.
2. **One binary, local-first.** Pure Go plus a tiny set of dependencies, no CGO, frontend embedded with `go:embed`, vanilla JS (no build step). Nothing leaves the machine unless the user explicitly asks.
3. **Safe by default.** Private and internal addresses are blocked unless `--allow-private`/`ALLOW_PRIVATE=true`. Limits on workers, rate, duration and body sizes stay. No stealth features, no IP rotation, no bypasses. brench is for systems you own or are allowed to test.
4. **Readable for beginners, credible for staff engineers.** Every number in the UI and terminal has a one-line plain-English explanation nearby. Every claim in docs is true of the code at that commit.
5. **Never record personal data** in reports: no hostnames, usernames, local IPs, auth headers or bodies. Sensitive headers are stripped before storage.

## Layout

| Path | What | Owner during a sprint |
|---|---|---|
| `main.go` | Binary entry: subcommands `run`, `serve`, `version` | cli |
| `internal/cli/` | Headless runs, config loading, terminal report, JSON/JUnit/Markdown output | cli |
| `internal/config/` | Env + flags for the server | cli |
| `internal/loadtest/` | Engine: executors, workers, metrics, HDR histograms, httptrace phases, scenarios, validation/SSRF | engine |
| `internal/models/` | **The data contract.** Report schema v2, documented in `docs/report-schema.md` | orchestrator only |
| `internal/server/` (except `report.go`) | HTTP API, WebSocket, store wiring, Prometheus | engine (type fixes), otherwise orchestrator |
| `internal/server/report.go` | Self-contained HTML report | ui |
| `internal/store/` | JSON file history | engine |
| `web/` | Embedded UI (index.html, app.js, style.css) | ui |
| `docs/` | User docs, schema, roadmap | cli (README, docs/), orchestrator (report-schema.md) |
| `.github/`, `Makefile`, `Dockerfile`, `.goreleaser.yaml`, `compose.yaml` | Build, CI, release | cli |
| `examples/` | Runnable configs | cli (engine adds scenario examples) |
| `.agents/` | Agent skills, sprint board, handoff notes | orchestrator |

## Multi-agent protocol

brench is built by one **orchestrator** session plus up to three **workstream** agents running in parallel.

**Worktrees and branches.** Each workstream gets its own git worktree under `../brench-wt/<workstream>` on its own branch, cut from the current integration branch. Never work in another workstream's worktree. Never touch `main` directly.

**File ownership.** Edit only files your workstream owns (table above). If you must change a file you do not own (for example a compile fix after a type change), keep it to the minimum and list it in your handoff note. The orchestrator resolves conflicts when merging; workstreams never merge each other.

**Contract changes.** `internal/models/` and `docs/report-schema.md` belong to the orchestrator. If you need a new field, add a request to `.agents/board.md` under "Contract requests" and continue with a local workaround. Additive fields only within a schema version.

**Commits.** One commit per feature or fix, Conventional Commits (`feat(engine): …`, `fix(ui): …`, `docs: …`, `chore(ci): …`). Messages read as the maintainer's own: no AI co-author trailers or "generated with" lines. Commit locally; **never push**, never force-push, never rewrite another branch.

**Done means checked.** Before each commit run the checks below. A workstream is done when its acceptance list in `.agents/board.md` is ticked with evidence (command output, numbers, screenshots) and its handoff note is written.

**Handoff notes.** When you stop, write `.agents/handoff/<workstream>.md`: what landed (commit hashes), what is left, surprises, and anything the next agent must know. Keep it short and factual.

## Checks

```bash
export PATH=/opt/homebrew/bin:$HOME/go/bin:$PATH   # macOS over SSH
gofmt -l . | grep -v '^.agents/' && echo "gofmt: fix the files above"
go vet ./...
go test ./... -count=1
go test -race ./internal/... -count=1            # engine and metrics changes
go build -o /tmp/brench . && /tmp/brench version
```

Engine changes also need a real run against a local target (see `.agents/skills/verify-brench/SKILL.md`), compared with `oha` as a reference. UI changes need a browser pass at 1440 and 375 px before the final commit (Banger: build in Lean mode, one Verified pass before commit).

## Skills

| Skill | Use it when |
|---|---|
| `.agents/skills/benchmark-methodology/` | Anything that produces, stores or shows a number |
| `.agents/skills/go-hot-path/` | Code that runs once per request (workers, metrics, tracing) |
| `.agents/skills/verify-brench/` | Proving a change works: local target, reference tool, expected numbers |
| `.agents/skills/banger-ui/` | Any UI work (installed Banger kit) |

## Environment notes

- The canonical clone is on the maintainer's Mac at `~/inCoding/nextgen/brench`. Agents on another machine reach it with `ssh mymac`; use single-quoted remote commands, the remote shell is zsh.
- Go and `oha` live in `/opt/homebrew/bin`, which is not on the non-interactive SSH PATH: export it first.
- Never read or print `.env` files or secrets from any project.
