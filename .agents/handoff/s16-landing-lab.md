# s16/landing-lab: the Lab landing page on the real site

Branch `s16/landing-lab`, cut from `sprint16` at 1115755. The owner picked the "Lab" design
(`brench-research/landing-v3/lab/`); this branch ports it, unchanged in design, into `site/` as the home page
and makes it a first-class site page. The old v1 page is on `s16/landing-v1` and is not here.

## Commits

- a1350e3 feat(sitegen): generate the landing page's histogram data and p99 table from the case study runs
- 984731c feat(site): one copy-button behaviour for written and added buttons, keyboard focus on scrolling code, search button mount point
- 52010f6 feat(site): the Lab landing page, with the shared footer, docs search, real dated runs and a new social card
- 8a76e92 style(site): docs surfaces and browser theme colours follow the landing page's blue-white and ink-navy
- 72e0731 fix(site): narrow-phone nav fits with search, copy buttons keep their width, caption paths wrap, licence file link outside its summary, header tint
- e53d69e fix(site): Docs stays in the landing nav on small screens, inline commands wrap on phones, footer names every protocol
- (this note)

## What landed

- **Home page** `site/index.html` + `site/assets/home.css` (Lab's style.css), `home.js` (Lab's app.js),
  `benchy.js`, `assets/img/` (screenshots, Benchy still), `assets/fonts/` (Geist, Geist Mono, Geist Pixel
  Square/Circle woff2 + `OFL-Geist.txt`). Removed the old `home.css` content, `co-sim.js` (nothing else
  referenced it; only an old handoff note) and the unreferenced `site/og.svg`.
- **First-class page:** canonical, description, OG/Twitter tags, JSON-LD `SoftwareApplication`, favicon.svg /
  favicon-32 / apple-touch / manifest / Atom link, theme-color `#f8faff` / `#0b0d14` (Lab's paper and ink-navy).
  Shared footer between `<!-- sitegen:footer -->` markers, laid out the Lab way (crosshair marks, mono column
  labels); the closing "Measure the wait. Not the tool." section ends `<main>`; the giant pixel wordmark with the
  walking Benchy and the credits line sit after the footer in `<aside class="coda" aria-label="Credits">`
  (wordmark `aria-hidden`). Docs search: `search.js` now mounts in any `[data-search-mount]` (Lab's nav)
  before `[data-search-before]`, falls back to `.site-header .wrap` as before. All links relative and checked;
  Lab's broken doc links fixed (`docs/guide/*.html` → `docs/*.html`, case-study file names).
- **Theme:** Lab's System/Light/Dark radiogroup stores the same `brench-theme` key with the same values as
  `site.js` (`light`/`dark`; System removes the key), fires `brench:theme`, and follows changes from other tabs.
  Verified: dark chosen on home → docs page opens dark; docs toggle → home shows Light checked; System → key removed.
- **Docs next to it** (token-only, `base.css`): light and dark surfaces (`--bg`, `--surface`, `--surface-sunk`,
  `--line`, `--line-strong`, `--grid`) take Lab's values; ink, accent, status colours untouched. sitegen's
  theme-color constants and the manifest follow (`chrome.go`), the apple-touch icon pad too. Header blur mix
  switched to sRGB (oklch mixing with transparent tinted it pink). Docs OG cards still use the old warm paper
  (`og.go cBg`); changing it regenerates ~50 PNGs, left for the integrator to decide.
- **Copy buttons, one implementation** (`site.js`): written buttons (`button.copy[data-copy]`,
  `[data-copy-from="prev"]`) and auto-added `.copy-btn`s share one handler: "Copied ✓", polite live region,
  "Press Ctrl+C" + selection on failure, width reserved by CSS (`min-width` fits "Copied ✓", so nothing moves).
  `pre` and `.code-chip > code` that scroll sideways get `tabindex="0"` (axe `scrollable-region-focusable`),
  re-checked on resize, font load and tab switches. Lab's own copy code removed from home.js.
- **Data:** new sitegen step `landing` (`scripts/sitegen/landing.go`, tests in `landing_test.go`) builds
  `site/assets/data/p99-hiding-hist.js` (48 log bins from `docs/case-studies/p99-hiding/{closed,open}/result.json`,
  reproduces Lab's bins exactly) and writes the no-JS table rows between `<!-- sitegen:p99-table -->` markers,
  so `sitegen -check` fails if the page drifts from the case study. The histogram labels (counts, req/s) now
  come from that data. `injectFooters` composes with earlier steps. `.gitignore` un-ignores `site/assets/data/`
  (the repo-wide `data/` rule hid it).
- **Dated fixtures** `site/assets/data/runs/2026-12-27/` (+ README.txt with machine, build, commands),
  linked from the captions: the web UI run, its `explain_result`, quickstart output, the two gate runs, the vs run.
- **Re-shot UI from the current build** (`go build` of this worktree, v0.0.0-20261227145554-111575562cae):
  same framing as Lab (1360×860 @2x desktop, 390×760 @2x phone, light and dark). The machine was busy (another
  process at ~85% CPU), so the numbers are not Lab's: three identical runs gave p99 556.0 / 557.6 / 569.9 ms
  with 174 / 11 / 243 dropped; the page uses the 557.6 ms run (service p99 31.15 ms, 11,989 requests, 11 dropped)
  and every number on the page (Inside copy, alt text, card bars, chat card, quickstart replay) now matches its
  raw file. The caption says "other work running". Gate rows and the vs fixture are Lab's runs from the same day
  (earlier build 8319033a), labelled as such in the README.
- **Social card** `site/og.png` 1200×630, screenshot of `docs/site/og-home.html` (a dedicated layout using the
  page's own CSS, fonts and Benchy; instructions in the file).
- **Fixes found on the way:** `docs/guide/concepts.md` linked the removed `#demo`; now links `index.html#tail`.
  Licence page: the font licence's file link was inside `<summary>` (axe nested-interactive); moved out (sitegen).
  Narrow phones: with the search button the nav overflowed at 375/320; GitHub hides ≤440 px, Install ≤360 px.
  Footer runner never restarted after a hidden tab; fixed. Dark "next" label contrast 4.14 → accent-ink.

## Evidence

- `go run ./scripts/sitegen && go run ./scripts/sitegen -check` → `sitegen: 179 pages and files up to date, links ok`
- `go test ./scripts/... -count=1` → ok (mangen, schemagen, sessionapp, sitegen, target); `gofmt -l .` empty; `go vet ./...` clean.
- Playwright on a static server of `site/` (127.0.0.1:20802), screenshots in `brench-research/landing-lab-shots/`
  (`final-{320,375,768,1440,1920,dark-1440,dark-375}-{full,hero}.png`, `v-nojs-full.png`, `v-reduced-hero.png`,
  `v-search-dialog.png`, `v-docs-*.png`, `v-gallery.png`):
  0 console errors/warnings and 0 failed requests at every size and theme; no element past the viewport edge.
- axe-core 4.10 (light + dark): 0 violations on `/` (1440 and 375), `/docs/index.html`, `/docs/concepts.html`,
  `/changelog.html`, `/gallery/`, `/license.html` (after the summary fix).
- Keyboard: skip link → brand → nav → search → theme (roving) → GitHub → Install → hero CTAs → Benchy controls →
  caption links → tabs (arrow keys) → copy buttons → FAQ summaries → closing CTAs → footer. `/` opens search;
  "gate" finds `docs/ci.html#the-action-in-gate-mode`.
- Benchy: lap clock advances on screen (00:01.4 → 00:02.4), frozen when scrolled away (00:02.6 → 00:02.6);
  reduced motion starts paused (aria-pressed=true), no seasonal packets. No-JS: Benchy still image, table,
  all install/editor panels with labels.
- Copy: "Copied ✓", live region "Copied to the clipboard", clipboard holds the two commands.

## Ruthless-critic pass (independent agent, banger-ui ruthless-critic.md, standalone)

Score 73/100, ITERATE (no brief or evidence folder; scored on the hard gates). Fixed, without changing the design:
- Nav lost every link below 980 px: "Docs" now stays at all widths and takes the Install button's place on
  phones (the hero has Install).
- FAQ inline `go install ...` ran off the column at 320/375 (hidden by `overflow-x`): inline commands in running
  text wrap on phones. Re-checked at 320/375/768 with all FAQs open: nothing past the edge.
- Footer tagline said only HTTP; now "Honest load tests for HTTP, WebSocket and gRPC from one Go binary." (every page).
Not changed, on purpose: the two brand marks (see below), the docs header's own theme toggle and link set (not
restyling docs), Lab's darker outer canvas in dark mode (the column itself matches docs `#0b0d14`), 26 px theme
buttons (pass WCAG 2.2 24 px), and the walking sprite crossing the b/h ascenders (the bump-the-letters gag).
Kept by the critic: honest labels and captions, reduced motion and keyboard behaviour, the hero/Benchy/wordmark.

## Left / for the integrator

- Brand mark: the site favicon and docs header use the polyline mark (as the web app does); Lab's nav uses the
  pixel stopwatch. Kept both on purpose (the app's logo is the polyline); owner may want one.
- Docs OG cards keep the warm paper background (see above).
- Likely conflicts with other s16 work: `site/assets/base.css`, `site/assets/site.js`, `site/assets/search.js`,
  `scripts/sitegen/{sitepages,inject,chrome,og}.go`, regenerated `site/**` (re-run sitegen after merging).
- Temp files: binaries and raw screenshots are in `brench-research/landing-lab-shots/tmp/` (delete when done).
