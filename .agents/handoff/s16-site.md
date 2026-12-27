# Handoff: s16-site (branch s16/site)

The public site is complete per the banger-ui completeness checklist: see `.agents/s16-site-completeness.md` for every row with Built/QA.

## What landed
- `a45c786` feat(sitegen): new files `chrome.go` (head/header/footer), `layout.go` (docs + site page layout, JSON-LD, edit/report links), `sitepages.go` (changelog, roadmap, security + `docs/site/safety.md`, badges, privacy, accessibility, licence, 404), `licenses.go` (third-party notices from go.mod + module cache, Go fonts, web-font licences), `feed.go` (Atom), `search.go` (search.json), `seo.go` (sitemap, llms.txt, llms-full.txt), `og.go` (40 social cards + icons + manifest), `inject.go` (footer markers), tests in `site_test.go`. Sources in `docs/site/*.md`.
- `8b798c6` feat(site): `assets/search.js`, `assets/share.js`, copy feedback in `site.js` (Copied ✓, 1.5 s, width lock, aria-live), footer/search/share block at the end of `base.css`, site-page/404/print styles in `docs.css`, `site/badges/benchmarked-with-brench.svg`, `site/.well-known-suggested/` (robots.txt, security.txt, README).
- `61c6d32` regenerated `site/` (+ gallery uses the footer markers, canonical, icons, search); `pages.yml` now also triggers on CHANGELOG.md, SECURITY.md, LICENSE, llms.txt, go.mod, internal/render.
- `ad23582` docs/maintainers.md "Root files for the site" (owner ASK), completeness checklist.

## Behaviour changes
- sitegen now owns, besides `site/docs/`: `404.html`, `changelog.html|xml`, `roadmap.html`, `security.html`, `privacy.html`, `accessibility.html`, `badges.html`, `license.html`, `search.json`, `sitemap.xml`, `llms.txt`, `llms-full.txt`, `favicon-32.png`, `apple-touch-icon.png`, `site.webmanifest`, `site/docs/og/*.png`, `site/docs/**/*.md` (Markdown copies), and the footer between `<!-- sitegen:footer -->` / `<!-- /sitegen:footer -->` in hand-written pages (list `handPages` in seo.go: index.html, gallery/index.html).
- `-check` also validates full `https://samanx10.github.io/brench/...` URLs (canonical, og:image, sitemap, feed, llms.txt).
- PNGs compare by an embedded SHA-256 of their SVG (tEXt chunk), the feed compares without dates: stable across OS/arch and days.
- Docs pages that linked CHANGELOG.md / SECURITY.md / docs/ROADMAP.md on GitHub now link the site pages.

## Integrator / landing builder must know
- **Landing (`site/index.html`)**: add `<!-- sitegen:footer --><!-- /sitegen:footer -->` where the footer goes, then run sitegen; add `<script src="assets/search.js" defer data-root=""></script>` for the header search; `assets/share.js` enhances any `<button data-share data-share-url=… data-share-title=… hidden>`; add favicon-32/apple-touch/manifest links and the theme-color values `#f8f5f1` / `#0c0e13`.
- **Fonts**: after `site/assets/fonts/*.woff2` + `OFL.txt` land, re-run `go run ./scripts/sitegen` so the licence page lists them and carries the OFL text.
- **Tokens**: my CSS uses existing names plus spec names with fallbacks (`--tail`, `--seen`, `--d-ui`, `--d-state`, `--ease-out`). base.css change is an appended block only (likely trivial conflict with the landing's token edit). `site.js` diff is ~20 lines in the copy-button section (landing spec also touches copy feedback: keep one).
- **sitegen/main.go conflicts**: build() was restructured (`gen` type). The landing's planned `-data` step should be another `gen` step or a flag in main(); `handPages` in seo.go lists hand-written pages for the sitemap/footer.
- After merging everything: `go run ./scripts/sitegen && go run ./scripts/sitegen -check`.

## Evidence
- `go vet ./scripts/sitegen` ok; `gofmt -l .` empty; `go test ./scripts/sitegen -count=1` ok (116 s on this loaded machine); `go run ./scripts/sitegen -check` → `sitegen: 147 pages and files up to date, links ok`.
- Browser (Playwright, Chromium, 127.0.0.1:20420/20421): changelog 1440, docs/ci share menu + Copy link → "Copied" + live "Link copied", code Copy, footer 1440, licence full page, 404 (status 404, only console entry is the document's own 404), privacy 375 dark (no horizontal overflow), footer 375, search 1440 (`--rate`) and 375 dark (`p99`), Ctrl+K open / Esc close returns focus to the button, roadmap 0 console messages. Screenshots: `~\dev\brench-research\site-shots\`.
- Not done: Lighthouse/axe runs, 200% zoom pass, print preview, a full 6-width matrix (only 375/1440). Full `go test ./...` not run (only sitegen changed besides static files; the machine was very slow: each `go` command took ~1 min).

## Left / ASK
- robots.txt, security.txt: owner picks user-site repo or custom domain (docs/maintainers.md).
- About, contact email, imprint, AI disclosure for the site, socials: owner facts.
- Search ranking is simple (word-start + keyword weights); flags in the CLI reference can rank below glossary entries.
- llms-full.txt is 528 KB and Markdown copies add ~520 KB; OG cards ~1.2 MB.
