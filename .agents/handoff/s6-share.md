# Handoff: share workstream (`s6/share`)

Written 2026-12-25. Local commits on `s6/share` only, nothing pushed.

## Commits

| Hash | Commit |
|---|---|
| 8de8f5e | feat(render): pure-Go PNG rasterizer for posters and Open Graph cards |
| 5b394bb | feat(report): --png, --og-png and --site static export with link-preview tags |
| a00aa57 | feat(share): brench share and self-hosted brench share-server with --share on run, vs and llm |
| 0a4dbb4 | fix(share): clearer dry-run message when no server is set |
| 323f256 | docs(share): share links, share server, static site and PNG export; GitHub Pages workflow |
| (this) | docs(agents): s6 share handoff and board tick |

## What landed

- `internal/render/png.go`: `PNG`, `PNGBytes`, `Rasterize`. Parses the SVG subset the renderers emit (rect with rx/stroke/fill-opacity, line, polyline, circle, text/tspan with size/weight/anchor/letter-spacing/dx, g with inherited attrs and scale()); skips defs/gradients/clip paths. `golang.org/x/image/vector` for anti-aliased shapes, embedded Go fonts (regular/medium/bold/mono/monobold) via opentype. Rasterizer is sized to each shape's bounding box. Canvas capped at 4096x4096. New dependency `golang.org/x/image v0.49.0` (+ indirect x/text v0.45.0, x/sys).
- `brench report --png/--og-png/--site DIR [--base-url URL]`; `--share-dir` now also writes `poster.png` and `og.png` (shareFiles list grew; vs/llm/dist tests iterate it, all pass).
- `internal/cli/share_export.go`: `scrubDoc` (redactDoc + URL userinfo and secret-looking query values, vs base body, agent error strings), OG/Twitter `metaTags` (escaped), `writeSharePage` (injects tags before `</head>` of the existing HTML reports), `writeSite`.
- `internal/cli/cmd_share_server.go`: `brench share-server` (routes and flags in `brench help share-server` and docs/guide/share.md). Storage `<id>.json` + `<id>.del` (SHA-256 of the delete token), atomic writes, IDs 16 random bytes base64url validated by regex before any file access. Rate limit per RemoteAddr counts every upload attempt (also bad tokens). CSP `default-src 'none'; style-src 'unsafe-inline'; img-src 'self' data:; ...` on every response, nosniff, no-referrer, DENY framing.
- `internal/cli/cmd_share.go`: `brench share` (upload, `--dry-run`, `--delete URL --delete-token`), env `BRENCH_SHARE_SERVER`/`BRENCH_SHARE_TOKEN`; `--share URL` on run, run --agents, vs, llm (link to stderr, failure exits 3).
- Docs: docs/guide/share.md (static site, Pages workflow, share links, server), docs/guide/cli.md, ROADMAP ticks, CHANGELOG Unreleased; site regenerated (share.md was already registered in sitegen).

## Evidence

- `gofmt` clean; `go vet ./...` for windows/linux/darwin; golangci-lint v2.16.0: 0 issues; govulncheck: no vulnerabilities; `go run ./scripts/sitegen -check`: 33 pages up to date, links ok; CGO_ENABLED=0 builds linux/darwin arm64 OK.
- `go test ./... -count=1` on Windows: every package ok.
- New tests: `internal/render/png_test.go` (all 20 OG/poster goldens rasterize at 1200x630 / 1080x1350, corner pixel = theme background, >2000 non-background samples; shape test checks exact pixels for rect/line/half-opaque circle/polyline/text; huge canvas rejected). `internal/cli/cmd_share_test.go`: upload/fetch/OG tags/CSP/assets/JSON/404 for bad ids/delete wrong+right token, token required, 413, 429, schema rejects, vs+llm upload, secrets (auth headers, api_key query, URL password, body, unknown fields, agent fingerprint/address) absent from stored file, page, JSON and dry-run; CLI upload + delete via env against httptest; `run --share` end to end; `--site` with/without `--base-url` and bad base URLs; `--png/--og-png`; meta escaping.
- Smoke with the real binary: share-server on 127.0.0.1:18500 with `--token`, `brench share vs-node-rust.json` → link + delete token; page headers (CSP, nosniff, DENY), og:* tags with absolute og.png; `/og.png` 200 image/png 108 KB; `report --site --base-url` wrote 9 files. Server stopped by PID. Visual check of rasterized OG card and poster: matches the SVG layout (Go fonts instead of system fonts).

## Leftovers / notes

- PNG text uses Go fonts, so widths differ a little from browser-rendered SVG (layout uses estimated widths anyway). Badge PNG not provided (badges use gradient/clip; SVG is what READMEs want).
- Share server rate limit keys on RemoteAddr; no X-Forwarded-For trust option (documented). No expiry/retention policy and no admin listing; add if needed.
- PNGs are rendered per request on the server (≈100–150 ms for a poster); `Cache-Control: public, max-age=300` only, no disk cache.
- Files touched outside ownership: `internal/cli/app.go` (dispatch, help, commandNames, run help lines), `flags.go` (`share` field + flag), `run.go`, `cmd_agent.go`, `cmd_vs.go`, `cmd_llm.go` (3–4 line `--share` hooks + help lines), `go.mod/go.sum`.

Status: done
