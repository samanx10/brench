# Sprint 16 site: completeness checklist with Built / QA

From `brench-research/s16-completeness.md` (banger-ui `templates/completeness-checklist.md`). Only rows owned by the **site** workstream are filled; landing rows (hero, demos, install tabs, deep-linked demo state, landing JSON-LD, landing OG) belong to the landing builder and are marked "landing".
QA = checked in Chromium (Playwright) on a local static server at 127.0.0.1:20420/20421 mapping `/brench/` to `site/`, at 1440 and 375, light and dark. Screenshots: `brench-research/site-shots/`.

| Item | Scope | Built | QA | Notes |
|---|---|---|---|---|
| App shell & navigation (Changelog link) | IN | yes: footer Product column on every generated page and the gallery | 1440 + 375 | Header unchanged except the search button. |
| Command palette / docs search | LATER → built | yes: `assets/search.js` + `site/search.json` (sitegen) | `/` and Ctrl/⌘K open; arrows, Enter, Esc; loading, empty, no-match, load-failed states | 137 KB raw index, fetched on first open (prefetched on hover). |
| Help / docs link | IN | yes (unchanged) | – | |
| Feedback button | IN | yes: footer "Report a problem" (issues/new/choose) and per-page "Report a problem with this page" (prefilled title + URL) | links resolve | No widget. |
| Changelog (+ feed) | IN | yes: `changelog.html` from CHANGELOG.md, Atom `changelog.xml` (one entry per ### section) | 1440 | Dates: released versions from their heading; Unreleased entries keep their first-seen date; `-check` ignores dates. |
| Roadmap | IN | yes: `roadmap.html` from docs/ROADMAP.md | -check | |
| Docs / help centre | IN | yes: + edit link, report link, Markdown copy, prev/next (had), canonical, JSON-LD, per-page OG | 1440 + 375 | |
| Security / trust centre | IN | yes: `security.html` = SECURITY.md + `docs/site/safety.md` (safe defaults, responsible use) | -check | |
| Accessibility statement | IN | yes: `accessibility.html` from `docs/site/accessibility.md` | -check | Self-assessment, says so. |
| Privacy | IN | yes: `privacy.html` from `docs/site/privacy.md` | 375 dark | Facts verified by grep: no cookies/analytics/third-party requests in `site/`; only `brench-theme` in localStorage today; CLI network = `version --check` only (cmd_version.go). Not lawyer-reviewed (stated). |
| Licence page + third-party + fonts | IN | yes: `license.html`: MIT text, table + full texts of Go + every go.mod module (generated from the module cache), Go fonts, web-font licences read from `site/assets/fonts/*.txt` if present | 1440 full | Re-run sitegen after the landing fonts land so the OFL appears. |
| Acceptable use | IN | yes: "Responsible use" on the security page; footer line on every page | – | |
| Custom 404 | IN | yes: generated `404.html`, "This request was never sent.", strip of 40 ticks with one hatched gap, search hint, 3 exits | 1440 | 404 status itself logs one console "Failed to load resource" (the document's own 404), expected. |
| Favicon + touch icon | IN | yes: `favicon-32.png`, `apple-touch-icon.png` (180, generated) | files exist | |
| Web manifest + theme-color | IN | yes: `site.webmanifest`, theme-color per scheme on generated pages and gallery | – | |
| OG images per page | IN (case studies) / LATER (guides) → both built | yes: `site/docs/og/*.png` (40 cards, ~1.2 MB total; case studies use their real `og.svg`) | card viewed | Each PNG carries the SHA-256 of its SVG; `-check` compares the hash, so arm64/amd64 pixel noise never fails CI. |
| Titles, descriptions, canonicals | IN | yes, unique per generated page | -check (absolute links checked) | |
| sitemap.xml | IN | yes | -check | |
| robots.txt | ASK | suggested file in `site/.well-known-suggested/`, owner step in docs/maintainers.md | – | Project site has no root. |
| JSON-LD | IN (landing) / IN (docs) | docs: TechArticle + BreadcrumbList per page | – | Landing SoftwareApplication = landing builder. |
| security.txt | ASK | suggested file in `site/.well-known-suggested/` | – | |
| llms.txt + Markdown docs | IN | yes: `site/llms.txt` (repo llms.txt with absolute site links + every page), `site/llms-full.txt`, `site/docs/**/*.md` copies | -check | |
| Footer | IN | yes: three columns, generated; hand-written pages get it between `<!-- sitegen:footer -->` markers (gallery done) | 1440 + 375 | Landing must add the markers. |
| Share (Web Share + fallback) | IN | yes: `assets/share.js` on every docs/site page; native sheet on touch devices, menu elsewhere: Copy link (inline Copied), X, LinkedIn, Bluesky, email | 1440 click-through | Landing can reuse it with `data-share`. |
| "Built with" badge | IN | yes: `badges.html` + `site/badges/benchmarked-with-brench.svg`, real case-study badges, copyable Markdown/HTML | 1440 | |
| Copy with inline "Copied ✓" | Delighter | yes: label swap 1.5 s, width locked, aria-live announce, failure selects text | clicked | site.js (small diff). |
| Designed 404 | Delighter | yes | yes | |
| Print styles | LATER → built | yes: docs.css print block (chrome hidden, link URLs printed, no breaks inside code/tables) | not printed | |
| Skip link | IN | yes (every page) | keyboard | |
| Long-text tolerance / 320 | IN | no page overflow at 375 (scrollWidth ≤ viewport) | 375 | Long code lines scroll inside the block (pre-existing behaviour). |
| About / Contact email / Imprint / AI disclosure (site) / socials | ASK | not built | – | Owner facts. |
