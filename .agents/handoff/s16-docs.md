# s16-docs handoff

Branch `s16/docs` from `sprint15` 9cc6310. Windows 11, Git Bash, Go 1.27.5. Nothing pushed.
Docs only, plus one small sitegen fix. Written against brench as it is on sprint15: no
feature from another Sprint 16 workstream is documented.

## What landed

- c227af4 fix(sitegen): drop HTML comments instead of printing them on the page
- 40426be docs: troubleshooting page with every common error and the fix
- ec04b8c docs: brench in your project (task runners, hooks, compose, CI)
- e8b41f0 docs: migration guides from k6, vegeta, oha/hey/wrk and Locust/Artillery
- 4bfdf70 docs(recipes): task recipes with real output
- 9f03b36 docs: link the new guides from the index, llms.txt, the FAQ, CI and the site nav
- (this note) docs: s16-docs handoff

| File | What |
|---|---|
| `docs/guide/in-your-project.md` (new) | Makefile, Taskfile, justfile, npm scripts, a pre-push hook and a pre-commit-framework local hook, docker compose one-shot `bench` service, `docker run --network <project>_default`, `--network host`, `host.docker.internal`, GitHub Actions perf budget (action `config` + `slo` + `comment-on-pr`), GitLab, CircleCI, Jenkins, "anything else", a 4-step perf-budget workflow for PRs, local `brench gate`. |
| `docs/guide/from-k6.md`, `from-vegeta.md`, `from-oha-hey-wrk.md`, `from-locust-artillery.md` (new) | Side-by-side commands, flag/option mapping tables, what brench does differently (CO correction, every request in HDR, warmup, vs/gate statistics), what it does not do. Competitor facts cite their official docs. |
| `docs/guide/recipes.md` | Rewritten and extended: 26 sections with a jump list; new task recipes with real output: find the highest rate within a budget, check the request before load, API behind auth (`${env:}` + the unset-variable error), login flow (sessionapp, steps + checks tables, `unique`), realistic data, read/write mix, fresh id per POST, compare two branches (`vs` + `gate`), regression against the last good run, CI fail on p99 (JUnit), trend, share, read a report, script, WebSocket echo, gRPC unary, LLM TTFT. All old recipes kept. |
| `docs/guide/troubleshooting.md` (new) | Exit codes, then every common message, copied from real runs: blocked private target, scheme/host errors, template-in-host, unknown flag/command, bad values, safety limits, conflicting flags, output flags, unreadable files, config unknown field / bad YAML / step without scheme / unset `${env:}`, init overwrite, a table of report findings (refused, DNS, HTTPS-to-HTTP, TLS, 401/403, 404, 5xx, timeouts, rate not reached, dropped, too few requests, slow tail), SLO MISSED / REGRESSION, other commands (vs, gate, history, curl, grpc, llm, agents, share, help). |
| `docs/guide/README.md`, `llms.txt`, `faq.md`, `ci.md` | Index rows for the six pages, llms.txt entries, FAQ intro and "numbers differ" link to troubleshooting and the migration pages, ci.md link to in-your-project. FAQ nav label is now "FAQ" (page title unchanged). |
| `scripts/sitegen/main.go` | Six new pages in the Guides nav. |
| `scripts/sitegen/markdown.go` (+ `TestStripComments`) | **Fix:** sitegen printed `<!-- ... -->` as visible text. HTML comments on one line, outside code fences and code spans, are now dropped (a line that held only a comment is removed). Needed for the TODO anchors below; also makes any future maintainer note safe. |
| `site/docs/` | Regenerated (every page's nav changed). |

## TODO anchors for the integrator

HTML comments `<!-- TODO(integrator): ... -->` (invisible on the site) where a parallel
feature should be linked or a line changed if it lands:

- `in-your-project.md`: `brench validate` (config check without load) step and hook.
- `from-k6.md`, `recipes.md` ("Check the request works"): one-request probe / dry-run.
- `from-locust-artillery.md`: environments / baseUrl / `--env-file`.
- `troubleshooting.md`: exit code for a 100%-failed run (today 0; the page tells scripts to add `--slo 'error-rate<1%'`), config discovery ("missing URL"), baseUrl ("has no scheme"), default run history (`history trend` error).

`grep -rn 'TODO(integrator)' docs/guide` lists them.

## Verification

Binary `go build -o .../s16docs-bin/brench.exe .` at 9cc6310. Servers on 127.0.0.1 only, my
range: `scripts/target` :20480, `scripts/grpctarget` :20481, `scripts/fakellm` :20482
(`--ttft 100ms --itl 10ms --tokens 32`), `scripts/sessionapp` :20483. All stopped by PID at the end.

Every brench command and config in the new pages was run (URLs swapped to the local servers,
durations shortened), and the sample output pasted is real. Examples:

```text
$ for r in 500 ... 8000; do brench 'http://127.0.0.1:20480/sleep?ms=2' --rate $r -d 3s --warmup 1s --allow-private --slo 'p99<20ms,error-rate<1%' -q || ...; done
... 4,000.0 req/s, p50 3.93 ms, p99 19.4 ms, p99.9 25.7 ms, 100.00% ok, SLO met
... 8,000.0 req/s, p50 4.56 ms, p99 59.8 ms, p99.9 114 ms, 100.00% ok, SLO MISSED (p99 59.77ms (want < 20ms))
limit: last good rate was below 8000

$ brench vs .../sleep?ms=1 .../sleep?ms=3 --label-a main --label-b feature --rounds 4 --round 2s -c 10 --allow-private -q
brench vs: main is 1.60x faster than feature at p50 (95% CI 1.42x–2.1x, p = 0.029). [completed]

$ brench gate --baseline-target .../sleep?ms=1 .../sleep?ms=3 -c 10 -d 1s --rounds 7 --allow-private --md gate.md   -> exit 1
$ brench run -f me.yaml (API_TOKEN unset)   -> exit 2, "...API_TOKEN is not set (or is empty): set it before running"
$ npm run --silent bench:ci                 -> brench: health completed, ... SLO met
$ sh pre-push (server up / server down)     -> benchmark runs / "pre-push: ... is not up, skipping the benchmark"
```

Also run: k6-style stages config, vegeta-style weighted config, Locust-style weighted login,
Artillery-style sequence with stages + CSV, `--stages ...w`, `--max-rate`, `-o csv:steps`,
`--share-dir`, `report --md -`, `--history` + `history trend`, JUnit on a missed SLO (dirs
created by brench), ws, grpc, llm, and ~45 error cases for troubleshooting.

**Not executed:** Make, Task and just (not installed here; the recipe lines are the same
brench commands that were run), Docker/compose (no Docker images allowed on this disk), and
the GitHub/GitLab/CircleCI/Jenkins YAML (no CI here; the brench lines in them were run, the
action inputs match `action.yml`). The ghcr image is documented as "after the first release".

Competitor facts: a research pass over the official docs (k6 options/thresholds/executors/
metrics, vegeta README, oha/hey/wrk/wrk2 READMEs, Locust configuration and locustfile docs,
Artillery test-script/HTTP engine/CLI/ensure/report pages). Notable: hey `-q` is per worker;
oha `--latency-correction` is ignored without `-q`/`--burst-delay`; wrk2 code requires `-R`;
`artillery report` has been removed; `ensure.maxErrorRate` is legacy. Claims the docs did not
confirm (k6 CO correction, vegeta's timing method, Locust CO) are not made.

Checks: `gofmt -l .` empty; `go vet ./...` ok; `go run ./scripts/mangen -check` ok; `go run ./scripts/sitegen -check` "60 pages and files up to date, links ok" (anchors included); `go test ./... -count=1` all ok (no FAIL); `go test ./scripts/sitegen` ok incl. golden files and `TestStripComments`. golangci-lint not run.

## Found while writing (not fixed; outside docs)

- A weighted step with `weight: 0` runs at weight 1 (the default), so there is no
  "run once per user" step; documented as such in the Locust guide.
- Numbers on this machine were noisy (other workstreams running): e.g. ws p50 38 ms at 200 msg/s.
  The recipes say the output is from a busy laptop.
- Known items from the UX audit that the docs work around today (another workstream may fix):
  100%-failed runs exit 0 (O1), `host:port` hint suggests https for localhost (D5),
  `brench help nope` topic list misses `trends` (D4).

## Likely conflicts

- `scripts/sitegen/main.go` page list and every `site/docs/*.html` (nav). Resolve by keeping
  both page lists and rerunning `go run ./scripts/sitegen`.
- `docs/guide/README.md`, `llms.txt`, `docs/guide/faq.md`, `docs/guide/ci.md`: a few added lines.
- `docs/guide/recipes.md`: rewritten; if another branch edits it, merge by section.
- Not touched: getting-started.md, cli.md, README.md, CHANGELOG, HANDOFF, ROADMAP, board.
  README.md could get one line pointing at the migration guides and in-your-project.
