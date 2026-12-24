# Handoff: s5-ci (Sprint 5, CI)

Status: done

Branch `s5/ci` (worktree `C:\Users\Admin\dev\brench-wt\s5-ci`), cut from dbc9a15 (same tree as `main` d2457da). Local commits only, not pushed.

## What failed on GitHub (first push of main, d2457da)

| Run | Job | Step | Cause |
|---|---|---|---|
| ci 51562977258 | golangci-lint (job 159362513108) | golangci-lint-action@v8 | 6 findings: QF1001 `scripts/sitegen/markdown.go:707`, QF1002 `internal/compare/analyze.go:181`, QF1003 `internal/cli/cmd_llm.go:201`, misspell `internal/cli/suggest_test.go:27,30` (intentional typos), ineffassign `internal/server/server.go:287` |
| ci 51562977258 | test (ubuntu-latest) (job 159362513098) | go test -race | exit 1, no annotation detail (logs need auth). Reproduced in `golang:1.27.5` with `-race`: `TestSequenceAtConstantRate` (196 of 200 iterations) and `TestWeightedScenarioAndLegacyExtractor` (209:88 outside 2.5–3.5) in `internal/loadtest` |
| pages 51562976948 | deploy (job 159362512122) | configure-pages@v5 | Pages not enabled in repo settings |
| all | all | — | warning: Node 20 actions deprecated (checkout@v4, setup-go@v5, golangci-lint-action@v8, …) |

Passed in that run: test macos, test windows, oldest Go, smoke, site, govulncheck, goreleaser check.

## Commits

- 985fd99 `fix(lint)`: the six findings; `//nolint:misspell` on the two typo test inputs; lint timeout 3m → 10m (a local GOOS=linux run hit 3m under load). Touches `internal/server/server.go` (orchestrator-owned): corsMiddleware rewritten without the dead assignment, same behaviour.
- 5da7320 `test(engine)`: sequence test checks started + `DroppedIterations` == 200, step 2 ≤ step 1 and within `Workers` of it, no bad tokens; weighted test uses a 4.5 sd binomial bound on the login share (n ≥ 50). Touches `internal/loadtest` (engine-owned), test file only.
- 5827d28 `chore(ci)`: all actions to current Node 24 majors, checked via `releases/latest` and each tag's `action.yml` (`using: node24`): checkout v7.0.1, setup-go v7.1.0, upload-artifact v7.0.2, cache v6.1.0, configure-pages v6.0.0, upload-pages-artifact v5.0.1 (composite on upload-artifact v7), deploy-pages v5.0.1, golangci-lint-action v10.0.0, goreleaser-action v7.3.0, docker setup-qemu v4.4.0 / setup-buildx v4.4.1 / login v4.8.0. `anchore/sbom-action/download-syft@v0` already node24. golangci-lint pinned to v2.16.0. Same bumps in action.yml, README, docs/ci.md, docs/guide/ci.md, examples/ci/perf.yml, site regenerated.
- d97684a `chore(ci)`: pages.yml asks `GET /repos/{repo}/pages`; on 404 it warns "GitHub Pages is not enabled" and skips configure/upload/deploy (the site check still runs). Any other status goes on to configure-pages as before.
- dd98606 `chore(ci)`: test matrix and min-go run `go test -short` (ubuntu with `-race`); new `timing` matrix job (3 OSes, `continue-on-error: true`, 30 min) runs the full suite. Lint job renamed to `golangci-lint`.
- b7683b0 `docs`: `docs/maintainers.md` (Pages, tap/bucket repos and `HOMEBREW_TAP_GITHUB_TOKEN` / `SCOOP_BUCKET_GITHUB_TOKEN`, GHCR visibility, ruleset and required checks, v0.2.0 tag steps), linked from CONTRIBUTING.

## Evidence (local)

- `golangci-lint v2.16.0 run` with GOOS=windows/linux/darwin: 0 issues. `actionlint`: clean. `go run ./scripts/sitegen -check`: up to date, links ok.
- Linux `golang:1.27.5`, full `-race` before the fix: only the two loadtest tests failed (all other 18 packages ok).
- The two fixed tests, `-race -count=15` with 8 CPU burners in the container: 30/30 pass.
- Linux container `gofmt`, `go vet ./...`, `go test -short -race -count=1 ./...`: all 19 packages ok.
- Windows `go vet ./...`, full `go test -count=1 ./...` (no -short) in parallel with the container run: all 19 packages ok.
- No containers left; no images created (`golang:1.27.5` already existed). Container runs used the host module cache read-only because the container could not reach proxy.golang.org (TLS timeout).

## Needs a push to confirm

- ci.yml green on all three OSes with the new action majors and no Node 20 warning; `timing` jobs' behaviour on shared runners.
- The pages 404 check with `GITHUB_TOKEN` (expected 404 while disabled; after enabling, deploy).
- release.yml with goreleaser-action v7 / docker v4 (only on a `v*` tag).

## Owner actions

Enable Pages (Source: GitHub Actions); create `samanx10/homebrew-tap` and `samanx10/scoop-bucket` and add the two token secrets; make the GHCR package public after the first release; add the branch ruleset (required checks listed in docs/maintainers.md, not the timing jobs); then tag v0.2.0.
