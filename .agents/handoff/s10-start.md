# Handoff: Sprint 10, workstream start (beginner experience)

Branch `s10/start` (from `sprint9`), worktree `brench-wt/s10-start`. Not pushed.

## Landed

| Commit | What |
|---|---|
| 19a3442 | `brench doctor`: with a URL, connects once (TCP, TLS version/ALPN/cert expiry, one GET) and reads the status (401/403/404/405/429/5xx/3xx advice). Private/loopback targets only with `--allow-private`; `--offline` skips it. New checks `battery` (Win32_Battery / sysfs / pmset), `machine` (container markers, cgroup v2 `cpu.max` quota, DMI/CIM/`kern.hv_vmm_present` VM), `proxy` (names only, never values). New status `fail` (no DNS, refused, TLS failure, port not speaking HTTP); doctor exits 1 on any fail. DNS failure moved from warn to fail. Network errors have addresses stripped. |
| 4304485 | `brench quickstart` (alias `demo`): built-in demo server (`internal/demotarget`, the scripts/target routes incl. `/ws/*`) on 127.0.0.1, 5 s at 200 req/s on `/stall?every=2&for=200`, normal report, then a plain-English explanation computed from the run (p50/p99, why they differ, CO, trust checklist). `--both` adds a closed-loop run and prints both p99s. Plain `brench` prints a 17-line start; `brench help` unchanged. `brench help glossary`. |
| 33ec8fc, bf6fedd | `brench init`: wizard on a console (Windows: `GetConsoleMode`, so NUL is not a TTY; unix: char device that is not /dev/null), non-interactive with `--yes`, flags or no console; `--ask` forces questions (mintty). Modes quick/max/rate/compare/har/grpc/ws; validates URLs with fixes, polite private/production notes, `--allow-private` on the printed command when needed, refuses overwrite without `--force`, validates the YAML exactly like `run -f` before writing. HAR mode calls `brench import har`. |
| 2b4b52c | `examples/`: ramp-up, compare, grpc-unary, grpc-stream, websocket-echo, ci-thresholds (+ `har/local-session.har`). Each run for real against scripts/target / grpctarget on 19043/19044 (numbers in examples/README.md). `TestBeginnerExamples`. |
| 7bf5fee, last docs commit | `docs/guide/getting-started.md` restructured (install → quickstart → read → init/doctor → next), new `docs/guide/recipes.md` and `docs/guide/glossary.md` (in sitegen nav), README top rewritten for beginners, site regenerated (`-check` passes). |

Files outside the obvious new ones: `internal/cli/app.go` (command table, help topics, `commandNames`, three lines in `mainHelp`, first-run text), `internal/cli/app_test.go` (`TestMainNoArgsPrintsHelp` now checks the short start), `internal/cli/cmd_doctor.go` + test (help text, env fields, flags, exit code, check list), `scripts/sitegen/main.go` (two page rows).

## First-user confusion list (what I hit, what I did)

1. `brench` with no args printed 30 lines of every command. -> short start screen with quickstart/init/one URL; full list stays in `brench help`.
2. No way to try brench without a server; the docs said to clone the repo and `go run ./scripts/target`. -> `brench quickstart` ships its own target.
3. Reading the report: p50/p99/CO explained only in long docs. -> quickstart explanation from the run's own numbers, `brench help glossary`, `docs/guide/glossary.md`.
4. Which flags to pick (-c? --rate? how long?) is unclear for a first run. -> `brench init` modes with defaults and a commented file; recipes page.
5. Config format had to be learned from examples; no generator. -> init writes a commented, validated file.
6. `brench example.com` / missing scheme. Already handled by run; init also points it out.
7. Loopback blocked: long error, beginners do not know they need the flag in advance. -> init/quickstart print commands with `--allow-private` already in place.
8. A wrong port, an untrusted cert or a 401 only shows up as 100% errors after the run. -> doctor connects once and explains; exits 1 on blocking problems.
9. Running on battery / a VM silently moves numbers. -> doctor `battery` and `machine` checks (this laptop really is on battery: WARN).
10. HTTP(S)_PROXY users get connection failures with no hint that brench ignores proxies. -> doctor `proxy` check.
11. Closed-loop terminal report says the same coordinated-omission point twice in a row ("This was a closed-loop run..." then "Closed-loop run: p99 ... is service time only..."). Not changed: `internal/cli/report.go` omission section belongs to reports/audit. Worth merging into one paragraph.
12. No CLI way to list gRPC methods (`brench grpc HOST --list`); the web UI has `/api/grpc/methods`. Not done (cli workstream); init asks for the method by name with an example.
13. Shortening `-d` below a config's `rampUpSeconds` is rejected ("rampUpSeconds must be between 0 and duration"); I hit it running init's max-mode file with `-d 3`. Not changed (validation in flags/loadtest). Suggest clamping the ramp to the duration with a note.
14. Git Bash (mintty) stdin is a pipe, so a wizard cannot detect a terminal. -> `--ask`, and the error explains it.

## Left / notes for others

- `docs/guide/cli.md` (cli workstream) has no sections for `brench init` / `brench quickstart` and its doctor section lists the old checks and "exit 0"; the help texts are the reference until someone ports them. `docs/guide/cli.md#brench-doctor` is linked from getting-started.
- doctor JSON keeps schema `brench.doctor/v1` (additive: new check names and status `fail`, `summary.fail`). Consumers that switched on the four old statuses should accept `fail`.
- `internal/demotarget` duplicates the scripts/target handler (scripts/target is package main). scripts/target could import it later; I did not touch it.
- Windows doctor now runs one PowerShell CIM query (about 1-2 s) for battery and VM.
- The interactive wizard was exercised through tests (injected TTY) and `--ask` with piped answers; not in a real ConPTY session (`scripts/ttycheck` could add one).
- Servers used: scripts/target on 127.0.0.1:19043, grpctarget on 19044, quickstart test on 19042 (all mine, stopped).

## Checks

gofmt clean, `go vet ./...` clean, `go test ./... -count=1` all packages ok, `go run ./scripts/sitegen -check`: 51 pages up to date, links ok.
