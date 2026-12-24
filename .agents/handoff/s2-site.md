# Handoff: site workstream (`s2/site`)

Written 2026-12-23. Local commits only, nothing pushed, no AI trailers.

## Commits

| Hash | Commit |
|---|---|
| eb16bf3 | chore(ci): publish site/ to GitHub Pages with a link check |
| 87829e2 | feat(site): shared layout, tokens and theme toggle |
| 63656ab | feat(site): interactive coordinated-omission simulation |
| f6a47a5 | feat(site): example report gallery from real brench runs |
| abb75bb | feat(site): add the gallery's report data (data/ is ignored for the history store) |
| 51df15a | docs: guides for every brench feature |
| f8094e3 | feat(site): docs layout and reference pages |
| 2a53c3c | feat(site): landing page |
| c72422e | fix(site): mobile code blocks and hero report, PNG social card, OG tags on docs |
| (this) | docs(agents): site handoff, screenshots and board ticks |

## What exists

- `site/` static, no build step, all links relative (works under `/brench/` on GitHub Pages). No external fonts, CDNs or analytics. `base.css` reuses the token names and values of `web/style.css`; light/dark via `html[data-theme]` + `prefers-color-scheme`, toggle stored in `localStorage["brench-theme"]`.
- `site/index.html` landing: pitch, quickstart, honesty story with the simulation (`assets/co-sim.js`, container `#demo`), features run/vs/share/gate/llm/mcp/dist, comparison table vs k6/oha/vegeta/wrk2 (from README), install, FAQ, OG tags (`og.png`, `og.svg`).
- Simulation defaults reproduce the README example: closed loop 9,000 requests p99 1.00 ms; open model 10,000 requests p99 901 ms, p99.9 991 ms.
- `site/docs/` 12 pages with one layout (sidebar, on-this-page, prev/next): index (getting started), concepts, cli, config, web-ui, compare, ci, llm, mcp, distributed, share, faq. Markdown sources of the same content in `docs/guide/`.
- `site/gallery/` renders 6 real reports client-side from `site/gallery/data/*.json` (made with this branch's binary against `scripts/target` on 127.0.0.1:18162; commands shown on each card). Closed vs open on the same stalling endpoint: closed p99 16.5 ms at 3,205 req/s; fixed rate 200 req/s p99 488 ms.
- `.github/workflows/pages.yml`: link check over every relative href/src, then upload `site/` and deploy. Enable Pages with "Source: GitHub Actions" once.

## Verification

- Browser pass at 1440 and 375, light and dark, on landing, docs, gallery: no console errors, no horizontal overflow at 375, simulation and gallery work. Every internal link and docs anchor resolves (also checked by the workflow script locally: 0 broken).
- Independent Banger critique: 79/100 before fixes, 83/100 after (responsive 6 to 8, technical 8 to 9, consistency 7 to 8). Below the 85 bar; see P2 list.
- Screenshots: `.agents/handoff/site-shots/` (final-*, co-demo, docs-*, gallery-*).
- All test servers and targets started by the agents were killed by PID.

## Open issues

1. Docs and landing describe vs, report/share, gate, llm, mcp and agent from the board spec; those land on other branches. Recheck after merge, especially: the `brench llm` base URL/`--model` form on the landing, `--round` and `--max-regression` value formats, `action.yml` inputs (docs point to the file instead of listing them).
2. README vs code (code was documented): an empty `STORE_PATH` env falls back to `data/runs.json` (only `--store-path ""` is memory-only); default `--max-in-flight` 1000 is capped by `MAX_WORKERS`; README CI section still calls repeated statistical runs a roadmap item. README belongs to cli.
3. `site/gallery/data/` is force-added because the root `.gitignore` ignores `data/`. Keep it tracked.
4. Gallery JSON shows a `-dirty` brench version and local timezone offsets in timestamps (no hostnames, users or paths). Regenerate from a clean tagged build before release.
5. `404.html` uses absolute `/brench/` paths, so it only works under that sub-path.
6. P2 design: left accent bars on callouts and gallery cards read as templated; spare space above the wrapped install command at 375; faint highlight behind the logo on the gallery report view.
