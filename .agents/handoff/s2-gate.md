# Handoff: gate workstream (`s2/gate`)

Written 2026-12-23 on the Windows dev machine (go1.27.3). Local commits only, nothing pushed.

## Commits

| Hash | Commit |
|---|---|
| b44bef3 | feat(gate): baseline format and significance-based regression decision |
| 284c804 | feat(gate): brench gate command with saved baselines and N-run mode |
| 9a8c5cd | feat(gate): composite GitHub Action with cached baseline and one PR comment |
| 02e6fb2 | docs(gate): CI guide with copy-paste workflow and decision rules |
| (this) | docs(agents): gate handoff and board ticks |

## What exists

- `internal/gate/`: `Baseline{schemaVersion, createdAt, ref, runs: [FinalResult]}` with `Decode` (also accepts a single `brench run --json` result) / `Encode`; `Evaluate(base, cur, Options)` → `Report` with per-metric medians, ratio current/baseline, bootstrap 95% CI, Mann–Whitney p, status. Metrics: p50, p95, p99, throughput (higher is better), errorRate (judged in percentage points, `MaxErrorIncrease` default 1, because 0/0 ratios mean nothing). Regression = p < alpha AND |ratio−1| > MaxRegression in the worse direction (this is `stats.Compare`'s rule, applied with direction). `MinRunsForSignificance(alpha)` = 4 at 0.05: with 3 runs per side Mann–Whitney can never reach p < 0.05, so we warn. Renderers: text (≤ 80 cols except verdict/warning lines), Markdown starting with `<!-- brench-gate -->` (no emoji), JSON.
- `internal/cli/cmd_gate.go`: `brench gate` — `--baseline` (repeatable), `--baseline-url`, `--current` (repeatable), `--runs N` (default 5), `--save-baseline`, `--max-regression` (`0.1` or `10%`), `--max-error-increase`, `--alpha`, `--md`, `--json` (`-` = stdout, text report moves to stderr), `--ref`. All other args go to the existing `parseRunArgs`, so every run flag and `-f config` works. Runs N engines sequentially, Ctrl-C → 130. Exit 0 pass / 1 regression / 2 usage / 3 run failed.
- `action.yml` (composite): choose mode (auto: save on non-PR events on the default branch, else gate) → setup-go (from brench's go.mod) → build brench from `github.action_path` (= the `uses:` ref) or `go install @version` → `actions/cache/restore@v4` (prefix restore-keys, newest default-branch baseline) → `scripts/gate/run.sh` → `actions/cache/save@v4` keyed by sha → `scripts/gate/comment.sh` (gh api, finds comment by marker AND author `github-actions[bot]`, PATCH or POST; failure is a warning, e.g. forks) → fail step on regression. Outputs: regressed, exit-code, report-md, report-json, mode.
- `.github/workflows/brench-gate-example.yml`: runnable in this repo (`uses: ./`, scripts/target on 127.0.0.1:18090).
- `docs/ci.md`: decision rules, local usage, flag table, baseline format, copy-paste workflow, inputs/outputs, caveats.

## Evidence

```text
go test ./internal/gate ./internal/cli ./internal/config -count=1   -> ok
gofmt -l internal                                                   -> clean
go vet ./internal/...                                               -> clean
```

Synthetic tests (`internal/gate/gate_test.go`): same → pass; 20% slower → p50/p95/p99 regression, throughput unchanged; 25% per-run jitter same centre over 20 seeds → never fails; +5% significant but under threshold → pass; throughput −30% → regression, +40% → improvement; error rate 0 vs ~5% → regression; 2 runs → "too few runs" + warning. CLI tests: files pass/fail, `--md -`, `--baseline-url` (httptest, 404 → exit 2), 11 usage errors → exit 2, and `TestGateRealRuns` (httptest server, save 4 runs on a 5 ms route, same route → 0, 20 ms route → 1; passed 4 times in a row).

Real binary against `scripts/target` on 127.0.0.1:18120 (`-c 2 -d 2s --runs 5`): save baseline `/sleep?ms=20` → 0; gate same route → **PASS, exit 0** (all p ≥ 0.55); gate `/sleep?ms=60` → **FAIL, exit 1** (p50 1.51x, CI 1.35x–3.05x, p=0.008; throughput 0.70x, p=0.012).

Honest failure seen first: with `-c 4 /sleep?ms=5`, the same route failed (p50 6.8 → 20 ms) because the machine load changed between baseline and current (7 other agents were running). That is real drift, not a gate bug: sequential baseline/current cannot cancel it. Docs say so and recommend more runs, longer duration, or a dedicated runner.

Action logic run locally with fake env (Git Bash): `run.sh` no baseline → notice + exit 0 + outputs; `save` → baseline written, `saved=true`; same route → `exit-code=0 regressed=false`; slow route → `exit-code=1 regressed=true`, step exits 0 so the comment still posts; bad flag → exit 2. `comment.sh` with a fake `gh` on PATH: no existing comment → POST; existing id → PATCH that id; body without marker → marker prepended. `actionlint` (go run, latest) on the example workflow: 0 errors; it parses `action.yml` metadata (a deliberately bad workflow reports the missing required `command` input and an unknown input). action.yml also loaded with PyYAML: composite, 8 steps, every `run` step has `shell: bash`.

## Not tested (cannot run GitHub Actions here)

- The action end to end on GitHub: setup-go with `go-version-file` pointing at `github.action_path`, cache restore/save scoping between default branch and PRs, `github.event.repository.default_branch` in auto mode, real `gh api` calls (the jq filter itself was not run: no jq locally), permissions, fork behaviour.
- shellcheck (not installed). macOS runners. Windows runners are documented as unsupported.
- `go install github.com/samanx10/brench@<version>` path (needs a published module).

## Files outside my ownership

- `internal/cli/app.go`: one `case "gate"` in the dispatcher, one `case "gate"` in `helpTopic` (2 lines, help topic was needed for `brench help gate`), one line in the main help.
- `scripts/gate/run.sh`, `scripts/gate/comment.sh`: new files the action calls via `$GITHUB_ACTION_PATH`; kept out of action.yml so they can be tested locally.

## Surprises / notes for the orchestrator

- The worktree checked out with every file showing CRLF-only diffs; I ran `git checkout -- .` (diff with `--ignore-cr-at-eol` was empty) before working. Python on Windows writes CRLF in text mode: use `newline=''`.
- `go test ./internal/loadtest` fails `TestEngineConnectionRefused` on Windows: the error string is Windows' "No connection could be made because the target machine actively refused it", which the test does not expect. Pre-existing, not touched.
- The session scratchpad is shared between agents: another agent overwrote my `scratchpad/brench.exe` mid-test. Use a per-workstream subdirectory.
- My cleanup mistake: I stopped the local target with `taskkill /IM target.exe`, which also killed one other `target.exe` (PID 14824) that may have belonged to another workstream's test. Afterwards I only killed by PID. Nothing of mine is still running.
- Possible follow-up: an interleaved gate (`brench gate --baseline-cmd` building both versions and alternating runs like `brench vs`) would remove the machine-drift problem shown above.
