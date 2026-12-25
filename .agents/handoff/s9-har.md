# Handoff: s9-har (Sprint 9, HAR redirects and weighted ordering)

Status: done

Branch `s9/har` in `../brench-wt/s9-har`, cut from `sprint8` (`f169861`). Local commits only, nothing pushed.

## Landed

| Commit | What |
|---|---|
| `186c119` | `feat(cli)`: HAR import folds a recorded 3xx and the request the browser made to follow it into one step, named `GET /welcome -> /home`. Folded only when it is the request the redirect makes: 303, and 301/302 after anything but GET/HEAD, become GET without a body; 307/308 keep method and body (body must match); URL = Location (header, else `redirectURL`) resolved against the request URL, fragment ignored; within the next 10 entries; each follow-up is claimed once; at most 2 hops (the engine's `CheckRedirect` stops at the third), so a third hop stays its own step. Values are extracted from the final response (`harStep.resp`), the 3xx responses (`harStep.via`) feed the cookie jar detection and the correlator's cookie origins. stderr note lists the folded chains. `--keep-redirects` (`HAROptions.KeepRedirects`) keeps them apart. Works in sequence and weighted mode. |
| `a84275d` | `feat(engine)`: weighted steps wait for their values. `plan.linkNeeds` (weighted only) gives each step `needs`: `.Vars.X` used plainly in its URL/header/body templates where another step extracts X (own extracts excluded; uses inside `or`/`and`/`not` and `if`/`with` conditions do not count; parse-tree walk `varRefs`). `sender.iteration`: when the picked step is not ready, `pickReady` picks by weight among ready steps; the original pick is counted (measured window only) in `stepAcc.skipped` -> new additive `models.StepStats.Skipped` (`skipped,omitempty`) and `PartialStep.Skipped` (distributed merge). If nothing is ready (a cycle), the pick is sent as before. Fast path untouched when no step has needs (`plan.deferring`). Terminal and Markdown step tables get a `skipped` column + footnote only when any pick was skipped. HAR weighted import now emits plain `{{.Vars.x}}` (no recorded `or` fallbacks), help text and note updated. |
| `d27041a` | docs: import.md "Redirects" section + weighted correlation rewritten, cli.md flag table, config.md (weighted steps wait, `or` does not wait), report-schema.md (`StepStats.skipped`, weighted mode). Site regenerated (`sitegen -check`: 44 up to date). |

## Design choice (item 2)

Engine-side deferral, not import-time grouping. Grouping a producer -> consumer chain into one weighted unit would need a new scenario concept (sub-sequences) and, for a real session where everything depends on the login, collapses weighted mode into sequence mode. Deferral needs no config change at all (needs are inferred from the templates the plan already compiles), keeps the weights for everything that is ready, and the only schema change is one additive report field. Re-picking a ready step instead of sending nothing keeps closed-loop workers from spinning and constant-rate slots from being lost. Old imported configs keep their `(or .Vars.x `recorded`)` fallbacks and behave exactly as before, because a use inside `or` is optional by definition.

Limits (documented): a step that needs only a cookie does not wait (the engine sees template values, not cookie needs); values a step uses up (spent CSRF, deleted item) still fail when stale. Values only in a folded 3xx's own response (e.g. a token in its Location used later) are not extracted.

## Files outside the usual area

- `internal/models/models.go` (orchestrator-owned): `StepStats.Skipped`, additive. `docs/report-schema.md` documents it.
- Engine (`internal/loadtest/plan.go`, `sender.go`, `recorder.go`, `export.go`): scenario/plan/sender/recorder logic only. `h1.go` and `transport.go` untouched.
- `scripts/sessionapp/main.go`: `App.HomeHits` counter for the e2e test.

## Evidence

- Tests: `internal/importer/har_redirect_test.go` (`TestHARFoldsRedirects`: 303 relative, 302 POST->GET absolute, 307 same body, 307 other body not folded, 301 PUT not folded, 303 POST->POST not folded, URL mismatch, interleaved request + cross-host, 3-hop chain keeps the third, 304 without Location; `--keep-redirects` for each; `TestHARFoldedRedirectCorrelates`: follow-up's JSON extracted on the 3xx step, 3xx cookie to the jar, weighted folds), `internal/loadtest/weighted_needs_test.go` (`TestWeightedStepWaitsForItsValues`: login weight 1 vs item weight 50, 0 bad item requests, skipped > 0, skipped not in totals; `TestPlanNeeds`), updated weighted golden and `TestCorrelateWeighted`. `scripts/sessionapp/replay_e2e_test.go`: sequence replay 7 steps all 2xx and `/home` hit once per folded step request (both clients), `--keep-redirects` 8 steps and `/home` hit at least twice per iteration (both clients); weighted on both clients: every step 2xx at least once, no 401 on bearer steps, owner listing never fails, skipped > 0.
- Smoke, real binaries (sessionapp on 127.0.0.1:18940, stopped by PID): record -> `import har` (note: folded `GET /welcome -> GET /home`, 7 steps) -> `run -c 4 -d 3s` sequence: 7 steps x 24, 0 failed on h1 and nethttp. Weighted: h1 skipped 26, nethttp 18; no 401 on any bearer step; `GET /api/items` 0 failed; remaining failures are the stateful ones (403 spent/mismatched CSRF on POST /login, POST /api/items, DELETE; 404 deleted items) plus 10-13 x 401 on `GET /welcome -> /home` picked before the user logged in (cookie-only need). `--keep-redirects` import: 8 steps, 7 correlations incl. cookie `seen`.
- 2026-12-25 Windows, Go 1.27.5: `gofmt -l` clean, `go vet ./...` clean, `go test ./... -count=1` all ok (23 packages).

## Left / ideas

- HTML report (`internal/server/report.go`, ui-owned) and the web UI do not show `skipped` yet; JSON, terminal and Markdown do.
- `PartialStep.Skipped` merge in distributed runs has no dedicated test.
- Cookie-only needs in weighted mode (e.g. `GET /welcome` needs the `sid` cookie): an import could add an extract of the cookie on its setter and an explicit need, which needs a schema field (`needs:`) or a template no-op; not done.
- Not run with `-race` (no gcc on Windows).
