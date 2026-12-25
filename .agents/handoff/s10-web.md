# Handoff: s10-web (branch `s10/web`, Windows)

Status: done

Date: 2026-12-25. Base: `sprint9` (82eec23). Windows 11, Go 1.27.5, node 22. Ports: 19060 (scripts/target), 19061 (`brench serve --allow-private`), 19062 (`brench serve` without private targets, to check the refused paths). All stopped by PID. Local commits only, no AI trailers.

Goal: a UI a beginner can use in 60 seconds and an expert finds powerful. Browser: Playwright MCP at 1440, 768 and 375 px, light and dark, plus keyboard checks.

## Commits

| Hash | Commit |
|---|---|
| 4677365 | feat(server): /api/capabilities and a built-in /demo target for the web UI's first run |
| 7a9d96e | feat(ui): guided first run, field help, plain-English summary and expert controls |
| fca73c9 | fix(ui): actionable run errors, focused URL errors and a fresh in-flight cap for a new rate |
| a2272c9 | docs: web UI first-run guide, field help, plain-words summary, keyboard and the new UI endpoints |
| 53439b9 | feat(ui): load a request body from a file in the browser; no Run again on sample reports |
| 02e2976 | fix(ui): field descriptions include the inline hint, checkbox help is named, extract hint keeps its backslash (with this note) |

## Audit findings (severity-ranked), all fixed unless marked

1. **High: share images never showed in `brench serve`.** `share.js` asks `/api/capabilities` before drawing the Poster / OG card / Badge buttons, and no server answered it (the SPA fallback read as "no"). Added the endpoint; the buttons now appear on every saved run.
2. **High: a first-time user hit a blank form.** No target to try, no idea what rate or duration to pick. Now a three-step guide: demo target (`/demo` on the same server), four presets (quick check, steady load, find the limit, ramp up), a Compare shortcut, and a Start button once a target is set.
3. **High: "Same run from a terminal" silently dropped pass/fail gates.** `brench run` has no gate flags, so copying the line lost them (scenarios only got a comment). Setups with gates or a scenario now show `brench run -f brench.json` and a button saves that file. The file is exactly the API's TestConfig and loads with the CLI's strict loader (tested in Go with `DisallowUnknownFields`, and run for real: `brench run -f brench.json` passed its gates).
4. **High: no plain-language reading of a report.** Reports open with "In plain words" (throughput vs target, p99/p50, failures, gates) and a trust verdict with caveats first: < 1,000 requests, short run, no warmup, Concurrency = service time, > 1% failed, dropped, missed target rate, queueing at p99, demo target, schema 1. Then "What next" suggestions.
5. **Medium: API options missing from the forms.** Added `assertions.minSuccessRate`, `assertions.requireStatus` (HTTP), `scenario.cookies`, per-step `headers`, `grpc.connections` (1–64, `--connections` on the CLI line). Compare: method, headers, body, timeout, alpha, min change, and a live `brench vs` line (HTTP only; `brench vs` has no ws/grpc flags, and the line says so).
6. **Medium: reopening a run filled Max in-flight with the cap the server picked for an empty field.** A later higher rate kept the old cap and dropped requests. The form now shows it empty when it equals the auto value, and rate suggestions reset an auto cap.
7. **Medium: a run that did not start was a dead end.** The error view now says what usually fixes it (private target → `--allow-private`, 409 one run at a time, 429 start limit, server unreachable) and offers *Edit the setup* / *Back to the first-run guide*.
8. **Medium: invalid or missing URL.** The toast now gives a fixed example; the field opens (phone layout unfolds), gets `aria-invalid` and focus.
9. **Medium: no rerun.** *Run again* in the report header, *Rerun* in history rows. Suggestions fill the form and never start a run; *Run again* starts at once. Sample (fixture) reports cannot start runs.
10. **Low: field hints were not linked to inputs.** Fields with help now have `aria-labelledby` (label text without the ? button) and `aria-describedby` (inline hint + help note).
11. **Low: smooth scrolling ignored `prefers-reduced-motion`.** Fixed (new animations are covered by the existing global reduced-motion rule).
12. **Low:** history had no filter and saved setups could not be deleted (both added); the GET body placeholder read like content (hint now says "Leave empty for GET"); body files can be loaded in the browser (sent inline, size checked against `limits.maxBodyBytes`, so the API still never takes a path).

Checked and fine: console 0 errors in every pass (the one expected entry is the browser's network log for a refused run's 400). Horizontal overflow 0 px at 375, 768 and 1440 on the guide, form, report, history and compare form. A canvas contrast scan of every new element found nothing under 4.5:1 in either theme (one apparent dark-theme miss was the 120 ms colour transition; re-measured at 9:1). Help notes open with Enter/click, close with Esc (focus returns to the button) or a click elsewhere.

## Features

- **Field help** (`web/js/help.js`, `HELP` in `hints.js`): every `[data-help]` field gets a ? button and a note (what it means + "Try:" value). 30+ fields in the run form, scenario steps, gRPC fields and the compare form. `TestWebHelpKeys` fails if a `data-help` key has no note.
- **Plain summary and what next** (`web/js/summary.js`): pure functions on `normalize()` output; node-tested.
- **Presets, demo, config file, copy CLI** in `config.js` (`PRESETS`, `applyPreset`, `useDemo`, `isDemoUrl`, `needsFile`, `configFileText`, `cliCommand(cfg, { fromForm })`, `parseStatusList`, `autoInFlight`).
- **Keyboard:** new `C` (copy CLI line) and `D` (demo target); the palette lists presets, demo and "download config file". `?` overlay updated.
- **Server** (`internal/server/api_ui.go`): `GET /api/capabilities` → `share`, `allowPrivate`, `demo {path, usable}`, `limits`; `/demo` and `/demo/...` with capped `ms`, `jitter`, `fail`, `bytes`; demo requests are logged at debug only. The demo is loopback, so it needs `--allow-private` like any local target; nothing bypasses the SSRF check. The form's number inputs take their `max` from `limits`.

## Screenshots

`C:\Users\Admin\AppData\Local\Temp\claude\s\191997941827\scratchpad\s10-web\shots\`: before-1440-empty.png, before-1440-report.png, before-375-dark-report.png; after-1440-empty.png, after-1440-help.png, after-1440-report-top.png (summary, what next, share images), after-1440-closed-report.png, after-1440-compare-form.png, after-1440-keys.png, after-768-empty.png, after-375-dark-history.png, after-375-dark-summary.png, after-375-scenario.png.

## Tests

- New `internal/server/api_ui_test.go`: `TestCapabilities` (both allow-private settings, POST refused), `TestDemoTarget` (knobs, caps, HEAD, bad values), `TestDemoTargetRun` (a real API run against `/demo`).
- New `internal/server/webui_test.go` (node, skipped without it; copies `web/js` into a temp ES-module package with tiny `document`/`location` stubs): `TestWebPlainSummary`, `TestWebCliAndConfigFile`, `TestWebCompareHeaderLines`, `TestWebHelpKeys`, `TestWebErrorFix`, `TestWebPatchResetsAutoInFlight`.
- `gofmt -l` clean, `go vet ./...` clean, `go run ./scripts/sitegen -check` 49 ok; full `go test ./... -count=1` passed (23 packages ok, exit 0).

## Integration notes

- Files outside UI ownership: `internal/server/api_ui.go`, `api_ui_test.go`, `webui_test.go`, `server.go` (route registration and the demo log skip), `docs/guide/web-ui.md`, `site/docs/web-ui.html` (generated).
- `web/js/config.js` changed a lot (empty state, cliCommand, collect/apply, validate). Other workstreams touching it should rebase onto this branch.
- **Candidates for the integrator once the cli workstream lands its flags:**
  - `--slo` / gate flags: `cliCommand` can emit them instead of pointing gated setups at `brench.json` (see `needsFile`).
  - `--cacert` / TLS skip-verify for HTTP: not in TestConfig today, so no UI field was added. When it is, add it to the Advanced section (an uploaded CA should travel inline, never as a path, to respect `CheckRemoteConfig`).
  - `--stages`: a stages editor could replace the single ramp-up field; the "Ramp up" preset would become a stages preset.
  - `brench vs` for ws/grpc: the compare CLI line currently says it is HTTP only.

## Left

- The live view has no plain-English line while running (the summary appears with the report).
- Each field's ? is one more tab stop; with ~30 fields that is noticeable for keyboard users. A roving "help mode" could replace them later.
- The LLM view was not re-audited beyond overflow and console.
- Playwright MCP logs land in `C:\Users\Admin\.playwright-mcp\` (shared folder, not cleaned).
