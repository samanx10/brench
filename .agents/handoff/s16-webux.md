# Handoff: s16-webux (branch `s16/webux`)

Date: 2026-12-27. Base: `sprint15` @ 9cc6310. Track: banger-ui Verified, Standard track (existing vanilla UI, design system in `web/style.css`). Completeness checklist (Core + Delighters): `.agents/s16-webui-completeness.md`.

## What landed

| Commit | What |
|---|---|
| `feat(serve): let the web UI allow local targets...` | `POST/GET /api/local-targets` (`internal/server/api_local.go`), `runLimits()` used by runs, compare, gRPC discovery and LLM runs. `GET /api/version/check` (`api_version.go`) with the check wired from the CLI (`internal/cli/serve_version.go`, `srv.SetVersionCheck`). serve prints a one-line hint at start. serve help gets a paragraph. Man page regenerated. |
| `feat(report): latency-by-percentile chart and latency heatmap in the HTML report` | `internal/server/report_nines.go` (+ test): inline SVG, wide and narrow variants, two panels after Distribution. |
| `feat(ui): latency-by-percentile chart and latency heatmap in the web report` | `web/js/nines.js` (pure model), `NinesChart` and `HeatChart` in `charts.js`, panels in `report.js`. |
| `fix(ui): first-run preset cards take clicks again` | #1 / W1: `.help-demo` is positioned again, with `pointer-events: none` and `::after { content: none }`. |
| `feat(ui): allow local targets from the page, live run controls, help and update check in the footer` | `local.js`, `support.js`, the `live.js` controls and error view, `main.js` (reveal and focus after Start, the local-target precheck, `?view=`), `util.js` (relTime, whenTag, copyWithFeedback). |
| `feat(ui): the form lives in the address...` | `config.js` and `index.html`: `?config=` draft with secrets left out, a per-tab sessionStorage draft, no default headers, Content-Type follows a JSON body, first run 10 s at 20/s with a 2 s warmup, Max in-flight placeholder `auto: N`. |
| `feat(ui): command palette jumps to form sections...` | `keys.js`: Jump to, recent runs, docs, update check, feedback, local targets on and off, multi-word filter. |
| (last commits) | Tests (`webux_test.go`), docs (`web-ui.md`, `cli.md`), `site/docs`, nines-label collision fix, this handoff and the checklist. |

## Decisions

**#11 local targets.** The rule is in a long comment in `api_local.go`. In short: `--allow-private` on a loopback listener is already fine in serve's safety model, because serve warns only for non-loopback binds. So the page may flip that same switch (an `atomic.Bool` that sets AllowPrivate on the limits of new runs), but only when:
- the listener is loopback (checked on both `s.loopback` and `config.Host`);
- `--allowed-hosts` is empty;
- `--cors` is empty;
- the peer is loopback with no `X-Forwarded-For`, `X-Real-IP` or `Forwarded` header.

The existing originGuard already refuses cross-origin POSTs and non-loopback Host names. Otherwise the page gets 403 with the reason and the exact restart command (`brench serve --allow-private [--host H] [--port P]`), and shows it with a copy button. A server started with `--allow-private` answers 409, and the page cannot turn it off. The switch is never saved.

The switch covers all private ranges, not loopback only. A loopback-only mode would need a new allow mode in `loadtest`'s guards, which belong to the engine. The note in the UI says it is "the same as --allow-private".

Known limit: a reverse proxy on this machine that forwards remote users with `Host: localhost` and no forwarding headers cannot be told apart from a local browser. Such a setup already exposes the unauthenticated API to those users.

**Update check.** `brench version --check` stores nothing and promises never to check on its own. So the page checks only when you ask (footer or palette): serve makes the same GitHub request and keeps the answer for 1 h. The banner appears only when a release is newer, and it can be dismissed per release.

**URL state.** `?config=` uses the existing link format. Credential header values become `[redacted]`. URL logins and secret query values become `redacted`. Data rows and the inline CA are dropped. On load, `applyConfig`'s `withoutRedacted` strips the redacted headers. The full form, secrets included, is kept in sessionStorage keyed to the exact `?config=` value, so only a reload of the same tab restores the secrets. Configs longer than 6,000 base64 characters (a big body) stay out of the address.

## Integration notes (for the integrator)

- **Live controls (stats builder):** the UI is built against `POST /api/runs/{id}/control` with `{"action":"rate","rate":N}` and `{"action":"pause"|"resume"|"stop"}`, which answers 200 `{state, rate, segment}`. It feature-detects on `control: {state, rate, segment}` in the live WebSocket frames. 404 and 409 show the server's `error` text, with a default sentence when there is none. The `id` is the test id from `POST /api/tests`. Only the mocked path was verified (Playwright `routeWebSocket` + `route`, screenshot `04-live-controls-mocked-1440-light.png`). Once stats lands, run one real run and check that the "Completed / below target" tile reads the new rate (the UI updates `cfg.requestsPerSecond` from `control.rate`). Also check whether the paused state should change the phase pill.
- **Likely conflicts:**
  - `internal/server/handlers.go`: two `s.limits` → `s.runLimits()` changes.
  - `server.go`: two new fields.
  - `api_ui.go`: two routes and the `localTargets` capability.
  - `internal/cli/app.go`: the serveHelp paragraph.
  - `internal/cli/serve.go`: the hint line and `SetVersionCheck`.
  - `docs/guide/web-ui.md`, `docs/guide/cli.md`, and the regenerated `site/docs/*` and `packaging/man/brench-serve.1`. Rerun sitegen and mangen after the merge.
  - Any other builder that adds a `loadtest.NewEngine(…, s.limits)` call in `internal/server` must use `s.runLimits()`.
- **Not touched:** CHANGELOG, HANDOFF, ROADMAP, board. Suggested CHANGELOG lines:
  - Added: Allow local targets from the web UI (loopback serve), `/api/local-targets`, `/api/version/check`, the nines chart and the heatmap (web and HTML report), palette additions, the footer, relative times, URL state.
  - Behaviour changes: the web form starts with no headers and a 10 s / 20 rps / 2 s warmup run; the address now carries `?config=` and `?view=`.
  - Fixed: the preset cards.

## Behaviour changes

- The default first run in the web form is now 10 s at 20/s with a 2 s warmup (it was 30 s at 100/s with a 5 s warmup). The Content-Type row is gone from a fresh form. On a GET it was never sent anyway (`bodyHeaders`); a JSON body adds it.
- The page address changes as you edit (`?config=`) and as you switch tabs (`?view=`).
- `brench serve` prints one extra line on stderr when local targets are blocked on a loopback listener.
- `/api/capabilities` gains `localTargets`. `allowPrivate` and `demo.usable` now follow the switch.

## Real output

```
$ brench serve --host 127.0.0.1 --port 20400 --store-path ./data/runs.json
brench v0.0.0-...+dirty web UI on http://127.0.0.1:20400  (Ctrl-C to stop)
Testing a service on this machine? Allow local targets from the page, or restart with --allow-private.

$ curl -s 127.0.0.1:20400/api/local-targets            # after "Allow local targets" in the page
{"allowed":true,"fromFlag":false,"restart":"brench serve --allow-private --port 20400","session":true,"toggle":true}
$ curl -s -XPOST -H 'Origin: https://evil.example' -d '{"allow":false}' 127.0.0.1:20400/api/local-targets
cross-origin request refused (origin https://evil.example): add it to --cors to allow it
$ curl -s -XPOST -H 'X-Forwarded-For: 203.0.113.9' -d '{"allow":true}' 127.0.0.1:20400/api/local-targets
{"error":"only a browser on this machine can allow local targets","restart":"brench serve --allow-private --port 20400"}
$ curl -s 127.0.0.1:20400/api/version/check            # a real GitHub request
{"version":"v0.0.0-...+dirty","updateAvailable":false,"note":"No brench release has been published yet."}
$ brench help serve
...
Local targets without a restart: on the default loopback listener (no --cors,
no --allowed-hosts) the web UI can allow them until the server stops
("Allow local targets"). Anywhere else it shows the command to restart with.
```

## Browser evidence (Playwright, serve on 127.0.0.1:20400, scripts/target on :20401)

Screenshots are in `~\dev\brench-research\webux-shots\`.

- **#1 presets:** a hit-test over every visible control (`elementFromPoint` at its centre must be the control or inside it) found 35 controls at 1440 and 0 covered. All 5 presets were hit at 1440 and at 375. A real Playwright click on *Steady load* set 100/s, 30 s. Before the fix, every preset hit `help-btn help-demo` (audit W1).
- **#11:**
  - With the form scrolled to the bottom (scrollY 1134), Start on `http://127.0.0.1:20401/` scrolled the results into view and focused the alert. Screenshot: `01-start-error-local-1440-light.png` (taken before the client-side precheck existed, so it shows the server's longer message).
  - Allow local targets turned the box into "Local targets are allowed … Start run again". The retried run completed (600 requests, 100%) and the report shows both new charts (`02-nines-heatmap-1440-light.png`).
  - In the first-run guide, Allow brings back "Use the demo target", and the run-bar line changes to "Local targets are allowed until brench serve stops." Screenshots: `07-first-run-1440-light.png`, `09-demo-set-1440-light.png`.
- **#18:**
  - A fresh form has 0 header rows and the placeholder `auto: 20`.
  - Typing `{"a":1}` added `Content-Type: application/json`.
  - An Authorization header showed as `"[redacted]"` in `?config=`.
  - A reload restored the URL, Authorization `Bearer s3cret`, the body and the auto row, with no "Loaded config" toast.
- **Charts:** `03-fixture-nines-1440-light.png` and `08-nines-{1440,375}-{light,dark}.png`. The label collision seen in the 375 shot was fixed afterwards (placed labels, same rule in Go); that fix is unit-tested but has no new screenshot.
- **Palette, shortcuts, footer, banner:** `06-palette-375-dark.png` ("loc" → Allow local targets), `11-shortcuts-1440-light.png`, and `10-update-banner-1440-light.png` (the newer-release answer was mocked, because no release exists). The real check answered "No brench release has been published yet."
- **Live controls (mocked endpoint):** `04-live-controls-mocked-1440-light.png`. +10% set the rate to 55 and segment 1; Pause gave "paused" and the button read "Resume".
- **Copy:** the button read "Copied ✓" and then "Copy" again after 1.6 s. Reading the clipboard back returned an empty string in the shared headless browser, so the copied text itself was not confirmed.
- **Widths:** scrollWidth 1425 at 1440 and 360 at 375 (no overflow), light and dark, reduced motion.
- **Console:** 0 errors and 0 warnings across the fixture, first-run, allow, demo, banner and shortcut flows in a fresh page. The only error in the whole session was the browser's own "400" log for the refused `POST /api/tests`, which is why the page now checks local targets before sending.
- **Accessibility:**
  - Focus is visible on new controls (`outline: solid 2px` on the demo button after Tab).
  - The palette input has an aria-label.
  - A copy announces itself through an sr-only live region.
  - Errors and the live heading take focus after Start.
  - Live-control results are announced.
  - The new charts are canvases with `role=img` and an aria-label summary; the Go SVGs have `role="img"` and an `aria-label`.

## Tests

New tests:
- `api_local_test.go`: toggle; refusals for a network listener, allowed-hosts, cors, a proxied request, a foreign Origin and the flag; bad body; restart command.
- `api_version_test.go`: 404 without a check, 502, and the cache.
- `serve_version_test.go`: the notes match `version --check`; no release; rate limit.
- `report_nines_test.go`: written by a helper agent.
- `webux_test.go`:
  - the CSS overlay guard, including a generic check of `::after` hit areas;
  - relTime;
  - linkableConfig hides every secret and keeps the rest;
  - stepRate;
  - feedback URL and browserLine;
  - `TestWebNinesMatchesGo`: the JS and Go models agree on the domain, every step and the heatmap grid for the fixture.

Results:
- `go test ./internal/server -run 'Web|Nines|Heat|JS|FileName|LocalTargets|VersionCheck|Report'` ok (195 s).
- `go vet ./...` clean.
- `gofmt -l .` clean.
- Full suite: `go test ./... -count=1` run while other builders loaded the machine. 27 packages ok, including server (124 s). Root, cli and gate were killed by my 30-minute wall timeout. dist failed `TestConstantRateSplitsTheRate`, after 309 s, a timing test under load. Rerun one package at a time with `-timeout 60m`: cli ok (248 s), gate ok (49 s), dist ok (140 s), root ok (205 s).
- `sitegen -check`: 54 pages up to date, links ok. `mangen -check`: exit 0. golangci-lint: not run, because the machine was saturated by parallel suites. Vet is clean.

## Left / LATER

- Undo for deleting a setup or run (needs a soft delete in the store).
- A loopback-only allow mode (needs an engine guard mode).
- Live controls against the real endpoint.
- A heatmap from engine per-second buckets: the current one comes from the 5,000-sample reservoir and is labelled "sampled". An additive per-interval coarse histogram (about 24 buckets × seconds) would make it exact; that is engine work.
- Independent design critic not run: self-checked, not independently reviewed.
- Outside my area, noticed: the Playwright MCP browser is shared between builders, so other agents' navigations can land in the same tab. I worked in my own `context().newPage()` for the final pass.
