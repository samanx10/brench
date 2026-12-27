# Completeness checklist: brench web UI (`brench serve`), Sprint 16

Track: Standard (existing app, adopted design system in `web/style.css`; see `.agents/handoff/ui.md`). This file fills the **Core** and **Delighters** sections of the banger-ui checklist (`templates/completeness-checklist.md`). The other sections (Trust, Growth and Global) belong to the public site and the landing page; the site and landing builders cover them.

The web UI is a local tool. One person runs it on their own machine with `brench serve` on 127.0.0.1. It has no accounts, no billing, no email and no server-side user data beyond the run history file. Every row that depends on those is **N/A**, with the reason given.

**Key:** IN = in scope this sprint · HAD = was already built, checked again this sprint · LATER · N/A. "QA" means checked in a real browser with Playwright at 1440 and 375, in light and dark, with reduced motion. Screenshots are in `brench-research/webux-shots/`.

## Core

| Item | Scope | Reason / notes | Built | QA |
|---|---|---|---|---|
| App shell & navigation | HAD | Tabs for Run, Compare, LLM and History. Arrow keys move between them, <kbd>1</kbd>–<kbd>4</kbd> and `g r/h/c/l` jump to one, and a skip link leads to the results. The open tab is now kept in the address as `?view=`. | yes | yes |
| Command palette (⌘K) / global search | IN | It existed already, with actions and presets. This sprint added: *Jump to* each form section, the 6 most recent runs (fetched when the palette opens), the docs (web UI, reading a report, FAQ), Check for updates, Report a problem, and Allow or Block local targets. Every typed word must match, in any order. Group tags sit on the right. The input has an aria-label. | yes | yes (375 dark) |
| Deep links & URL-preserved state | IN | The form goes into `?config=` as you edit, debounced by 300 ms. This is the same format as Copy config link. Secrets are written as `[redacted]` or left out. The whole draft, secrets included, is kept in sessionStorage for the tab, so a reload restores it. `?view=` keeps the tab. The existing deep links still work: `#history/trends?...`, `?view=compare&id=`, `?fixture=`. | yes | yes: a reload restored the URL, Authorization, the JSON body and the auto Content-Type, and the address held `"Authorization":"[redacted]"` |
| Sign up / sign in (+ OAuth / passkeys?) | N/A | A local single-user tool. The API has no login by design (web-ui.md "Safe binding"). | – | – |
| Email verification + expired-link page | N/A | No accounts, no email. | – | – |
| Password reset / magic link | N/A | No accounts. | – | – |
| MFA + recovery codes | N/A | No accounts. | – | – |
| Active sessions + sign out everywhere | N/A | No sessions. | – | – |
| Session-expiry warning | N/A | No sessions. | – | – |
| Account deletion (in-app + public web page) | N/A | No account. History rows can be deleted from History, and the file is the user's own (`data/runs.json`). | – | – |
| Data export | HAD | Each run offers JSON, CSV, an HTML report, Markdown and share images (Share or download). History has "Open a file…". | yes | spot-checked |
| First-run / onboarding checklist | IN | The three-step guide already existed. Fixed: the preset cards were unclickable (#1). The default first run is now shorter, 10 s at 20/s with a 2 s warmup. A local target or the demo target gets **Allow local targets** on a loopback serve (#11). | yes | yes: `elementFromPoint` on all 5 presets hits the preset at 1440 and 375, and a real click on Steady load set 100/s, 30 s |
| Sample data / templates | HAD | Demo target (`/demo`), sample report (`?fixture=report-v2`), presets. | yes | yes |
| Empty / loading / error / partial / offline / 403 states | IN | New charts: the nines chart says "No histogram was recorded" or "No histogram in schema-1 runs". The heatmap says "Too few sampled requests (n; it needs 50)" or "No sampled requests". The palette's recent runs fail silently when offline, and the rest of the palette still works. Local targets: a 403 or 409 from the switch becomes a toast with the reason and the restart command. Live controls: 404 and 409 show as a plain sentence under the controls and in a toast. The update check: 404 ("this server cannot check"), 502 (GitHub's reason) and offline. Start errors are scrolled into view and focused (#11). Everything else was already covered (History, Compare, LLM, Trends). | yes | yes: error, start error, update check (real answer "No brench release has been published yet.") |
| "New version available" banner | IN | `brench version --check` stores no data and must never check on its own, so the page checks only on request: footer **Check for updates** or the palette. That calls `GET /api/version/check`, where serve makes the same request to GitHub and keeps the answer for an hour. When a release is newer, a banner shows "brench vX is out", What changed and How to upgrade. It can be dismissed per release. | yes | button and real answer yes; the banner was checked by its unit path only (no newer release exists) |
| Settings: profile, security, notifications, appearance, language & region, integrations, billing | N/A, except appearance | No accounts. Appearance is the theme toggle (<kbd>T</kbd>, which follows the system until you choose). Serve settings are command-line flags on purpose. | – | – |
| Toasts with undo | LATER | The only destructive actions are deleting a saved setup or a history run, and both ask with `confirm()`. Undo would need a soft delete in the store, which is the engine's file. | – | – |
| Notification inbox | N/A | Nothing happens to a local tool while you are away. | – | – |
| Email: templates + working unsubscribe + preference centre | N/A | No email. | – | – |
| Push permission priming (mobile/PWA) | N/A | Not a PWA. | – | – |
| Help / docs link + `?` shortcut sheet | IN | The `?` sheet existed and now links to the docs. New: footer Docs and Shortcuts, palette docs entries, and a "?" help note on every field (existing). | yes | yes |
| Feedback button | IN | Footer **Report a problem** and the palette entry open a new GitHub issue with the brench version, the view and the browser family (for example "Chrome 131 on Windows") filled in. It never includes the full user agent, targets, headers or results, and the issue body asks the reporter to leave secrets out. | yes | unit-tested (`TestWebFeedbackURL`), link checked |

## Delighters (chosen 5)

| Item | Chosen? | Why it fits | Built | QA |
|---|---|---|---|---|
| Copy with inline "Copied ✓" | yes | Developers copy CLI lines, links and restart commands all day. The button confirms in place, and a polite live region repeats it for screen readers. Used for the first-run **Copy** (CLI), the report **Copy CLI**, **Copy config link** and the restart command. | yes | yes |
| Undo instead of confirm | no | Needs a soft delete in the store (engine-owned): LATER. | – | – |
| Typed confirmation for irreversible actions | no | Nothing irreversible is big enough. | – | – |
| Optimistic updates | no | A benchmark must show only server truth. | – | – |
| Autosave indicator + draft recovery | yes (recovery) | The form survives a reload, from the address plus a per-tab draft. There is no indicator, because the address bar is the indicator. | yes | yes |
| Smart paste (image upload / link cards) | had | Import curl already reads a pasted curl command. | yes | – |
| Relative time with exact-time hover | yes | History, Compare, LLM and Trends tables show "5 min ago", "yesterday" or "4 days ago" (the date after a week). The report header shows the exact time followed by "· 6 days ago". The tooltip holds the exact local and UTC time. A minute timer refreshes them. | yes | yes ("6 days ago" in the fixture header) |
| Trash & restore | no | Store-owned: LATER. | – | – |
| Milestone celebration (reduced-motion safe) | no | Off-tone for an instrument. | – | – |
| Time-aware / personalised copy | no | – | – | – |
| Designed 404 moment | no | The SPA has one route. A bad `?fixture` or a bad `?id` shows an error state. | – | – |
| Opt-in sound / haptics | no | – | – | – |
| Easter egg | no | – | – | – |
| Year-in-review / stats card | no | Share images already exist. | – | – |
| Founder note in onboarding | no | – | – | – |
| **Domain delighter: latency-by-percentile ("nines") chart + latency heatmap** | yes | They are the most screenshot-worthy part of a run (concept 10). They appear in the web report and the HTML report, and a Go test checks that the two draw from the same model. | yes | yes (1440 light, fixture and a real run) |
| **Domain delighter: live controls (rate ±, pause, stop)** | yes | Steering a run is the fastest way to find a knee. The controls are feature-detected against the stats builder's endpoint. | yes (UI) | yes, against a mocked endpoint (routeWebSocket + route) |
