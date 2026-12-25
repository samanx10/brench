# Sprint 12, workstream ci: handoff

Branch `s12/ci` from `sprint11` 423649e. Goal: make brench the easiest load gate to put in CI.

## Landed

- be1f162 `feat(baseline)`: new `internal/baseline` (Compare, ParseFailOn, Line/Headline/Regressions); additive `FinalResult.baseline` (`models.BaselineComparison`, `BaselineMetric`) documented in docs/report-schema.md; insights rule `baseline` (critical on regression, warning on significant worsening, else info); `gate.Holm` exported (wrapper over the existing holm).
- 15edf92 `feat(cli)`: `run --baseline FILE`, `--save-baseline FILE`, `--fail-on-regression 10% | p99:10%,rps:-5%,error-rate:1` (also `run --agents`); terminal block, Markdown section + badge, JUnit failure, exit 1. CI output (`internal/cli/ci.go`) for run, run --agents, vs, gate: `$GITHUB_STEP_SUMMARY` append (skipped when `--md` or stdout already is that file), `$GITHUB_OUTPUT` keys, `::error`/`::warning`/`::notice` on stderr when `GITHUB_ACTIONS=true`; `--github-summary FILE`, `--no-ci-output`, `BRENCH_CI_OUTPUT=off`. quickstart passes `--no-ci-output` to its internal runs.
- bdc72dd `feat(ci)`: `action.yml` keeps the gate modes and gains command mode (`args`, `config`, `slo`, `working-directory`, `allow-private`, `comment-on-pr` off by default, `upload-artifact`, `artifact-name`, `token`), `version: latest` default (release for a `v*` action ref, else newest release; archive verified against `checksums.txt`; no release: build from the action checkout; explicit tag without archive: `go install`). Scripts `scripts/action/install.sh`, `scripts/action/run.sh`; `scripts/gate/comment.sh` takes `MARKER`. New workflow `.github/workflows/action-test.yml` (ubuntu + windows x latest/source; pass case, must-fail case, vs; actionlint + shellcheck job).
- 6dd6300 `docs`: docs/guide/ci.md rewritten (approaches, action, automatic output, plain workflow, baseline + keeping it, GitLab junit template, Jenkins/others, gate kept), cli.md, reading-results.md, docs/ci.md version row, README (one docs-list line + the action line), sitegen nav label "CI and load gates", site regenerated.
- 7114b0d `test(ci)`: root `action_test.go` lints action.yml (composite, bash shells, pinned majors, defined inputs/step ids, scripts exist, upload-artifact used) and that every workflow `uses:` is version pinned.

## Decisions and notes

- Baseline significance: Mann-Whitney over per-second windows (>= 5 a side; 4 can never pass Holm over 5 metrics), Holm across p50/p95/p99/rps/errorRate. Labelled medium confidence (different times, autocorrelated seconds); fewer windows = deltas only, low confidence, and a limit then fails on the change alone. Change values come from the whole-run HDR numbers.
- A missing `--baseline` file is a note (+ `::warning`), not an error, so first CI runs pass and `--save-baseline` creates it. A corrupt file is exit 2. Failed runs are not saved.
- Annotations go to stderr (the Actions runner parses both streams); keeps `-o json > f` clean.
- The gate step of the action sets `BRENCH_CI_OUTPUT=off` because `scripts/gate/run.sh` writes the summary itself.
- `run.sh` appends `summary.md` itself only if brench did not (an older release without CI output).

## Evidence

- `go test ./internal/baseline ./internal/insights ./internal/cli ./internal/gate` pass; full `go test ./... -count=1`: all packages pass except one internal/loadtest timing failure under 5-agent machine load (untouched package); a rerun of internal/loadtest passed; gofmt and go vet clean; golangci-lint: only 2 pre-existing QF1001 findings (cmd_init.go, insights/format.go) with the local version.
- `actionlint` v1.7.12 on all workflows (resolves the local action's inputs): 0 findings. shellcheck is not installed on this machine: the CI lint job runs it; not run locally.
- `scripts/action/install.sh` against a local fake release server (127.0.0.1:19402): verified download installs; tampered archive -> checksum mismatch, exit 1; missing tag / no release / unreleased action ref -> notice + `installed=false`.
- `scripts/action/run.sh` with a real brench against scripts/target (127.0.0.1:19401): outputs `p50_ms ... exit_code=1`, `::error title=brench SLO::...`, summary appended once, reports in OUT_DIR; bad inputs exit 2.
- Manual: 2 ms vs 4 ms sleep target, 8 s runs: `p50 +178% vs baseline (significant) ... REGRESSION (limit +10%)`, `rps -62% ... REGRESSION (limit -5%)`, exit 1.

## Left / for the integrator

- The action test workflow has not run on GitHub (no push from here). First real run will exercise the source-build fallback; the download path is only tested locally.
- HTML report (`internal/server/report.go`, ui-owned) shows the baseline only through the insights finding; no dedicated table.
- Web UI / API ignore `baseline` (CLI only), like `slo`.
- Files outside the cli workstream touched: `internal/models/models.go` (additive), `docs/report-schema.md`, `internal/gate/family.go` (exported Holm), `internal/insights/*` (new rule), `scripts/sitegen/main.go` (nav label).
- llms.txt still says "CI gate"; left alone.
