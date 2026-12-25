# Handoff: shareplus workstream (`s7/shareplus`)

Written 2026-12-25. Local commits on `s7/shareplus` only, nothing pushed.

## Commits

| Hash | Commit |
|---|---|
| 4dde8a9 | feat(render): PNG badge and brench report --badge-png |
| b8552a4 | feat(share): retention, quotas, admin API, trusted proxies and PNG cache for share-server |
| 46f7be4 | docs(share): expiry, admin, proxies, PNG cache and a deployment guide; systemd unit and compose file for share-server |
| (this) | docs(agents): s7 shareplus handoff |

## What landed

- **Retention** (`internal/cli/share_store.go`): `--max-age` (default 90d, `0` = never; accepts `Nd` plus Go durations), sweeper every minute plus one at start, expired reports 404 immediately on access even between sweeps. Uploader picks `?expires=D` (`brench share --expires 7d`), capped at `--max-age`, under 1m refused; response has `expiresAt`. Lowering `--max-age` applies to stored reports. `--max-reports` / `--max-total-bytes` evict oldest-first (upload time, then id), never the new upload. New per-report `<id>.meta` (kind, created, expires, size); Sprint 6 reports without it are indexed from file mtime and get a meta written. In-memory index built at start: one data dir per server process (documented).
- **Admin**: `--admin-token` / `BRENCH_SHARE_ADMIN_TOKEN` (≥16 chars, must differ from `--token`); without it the routes 404. `GET /api/admin/reports?limit=1..500&cursor=N` newest first, rows `id, kind, created, size, expires, url`, plus `total`, `totalBytes`, `next`; `DELETE /api/admin/reports/{id}`. Constant-time bearer compare (shared `bearerOK`, also used for upload token), separate 60/min per-client limiter, `Cache-Control: no-store`. Client: `brench share --list` (follows pages, table) and `--admin-delete URL|ID`.
- **Proxies** (`internal/cli/share_proxy.go`): `--trusted-proxies CIDR,IP,...`. Only when the peer is trusted: XFF right-to-left (multiple headers joined), first untrusted hop wins; X-Real-IP only without XFF; malformed entry stops at last trusted hop; IPv4-mapped IPv6 unmapped; hops with ports accepted. Used by the upload limiter, admin limiter and the new access log.
- **Access log**: slog text on stderr (`--quiet` off): method, path with 22-char ids replaced by `{id}`, status, bytes, ms, client.
- **PNG cache**: `DATA/cache/<id>.<og|poster|badge>.<dark|light|->.r<RendererVersion>.png`, atomic writes, dropped on delete/expiry/eviction, race with delete handled, stale-version and orphan files removed at start. `render.RendererVersion = "1"` (bump when PNG output changes). `ETag` on all `/r/{id}/*` images (SVG too), `If-None-Match` (weak compare, `*`, lists) → 304. `X-Cache: hit|miss` header.
- **Badge PNG**: `render.BadgePNG/BadgePNGSVG` (rasterizer-friendly, widths measured with the embedded Go font, 2x = 40 px tall), `VsBadgeText`/`LLMBadgeText` split out; `brench report --badge-png`, `badge.png` in `--share-dir`, `/r/{id}/badge.png`.
- **Deployment**: docs/guide/share.md sections Expiry, Admin, Behind a proxy, Deploy a share server (tokens, Docker run, Compose, systemd, Caddy, nginx, backup/restore); `packaging/brench-share.service` (DynamicUser, StateDirectory, EnvironmentFile for tokens, hardening), `packaging/share-server.compose.yaml` (127.0.0.1:8090, read-only, cap_drop ALL, trusts Docker bridge 172.16.0.0/12). docs/guide/cli.md and CHANGELOG Unreleased updated; site regenerated.

## Evidence

- `go test ./... -count=1` (Windows): every package ok. New tests in `internal/cli/share_server_ops_test.go`: expiry (fake clock, cap, refusals, immediate 404, files and cache removed, sweep count), legacy reports + restart + cache cleanup, report and byte quotas, admin (auth variants, paging, field whitelist, no delete tokens, delete, CLI `--list`/`--admin-delete`, wrong/missing token), admin off by default, flag validation, 13-case `clientIP` table (spoofing, forged left entries, garbage, IPv6/mapped), end-to-end rate-limit spoofing (untrusted XFF rotation still 429; trusted proxy gives distinct buckets; forged leftmost entries share one bucket), cache + ETag + theme key + badge.png + delete invalidation, `--expires` CLI. `internal/render/badge_png_test.go` checks pixels (rounded corner, label/message colours, text present, escaping). `TestReportPNGFlags` covers `--badge-png`.
- Cold vs warm: `go test ./internal/cli -bench SharePosterPNG -benchtime 20x` → cold 76.7 ms/op, warm 1.11 ms/op (~69x). Real binary over HTTP: poster.png miss 244 ms, hit 36 ms (curl total incl. connection setup); 304 on If-None-Match.
- golangci-lint v2.16.0: 0 issues for GOOS=windows, linux, darwin. `go vet ./...` clean (plus linux/darwin for internal/cli). gofmt clean. `go run ./scripts/sitegen` then `-check`: 35 pages up to date, links ok. `docker compose -f packaging/share-server.compose.yaml config -q` OK.
- Smoke with the real binary on 127.0.0.1:18640 (`--admin-token --token --trusted-proxies 127.0.0.1,::1 --max-age 1h`): upload with `--expires 10m` printed expiry, `--list` showed 2 rows, badge.png 200 image/png (viewed: correct), request with `X-Forwarded-For: 9.9.9.9` from trusted loopback logged as client 9.9.9.9, `--admin-delete` → 404 after and cache files gone, log paths show `{id}`. Server stopped by PID; data dir removed.

## Leftovers / notes

- `-race` not run: no cgo/gcc on this Windows machine. Run `go test -race ./internal/cli -run Share` on the Mac before merge.
- Deviation: the task named the byte quota `--max-bytes`, but that flag already means the per-upload limit (Sprint 6). Kept it and named the quota `--max-total-bytes` to avoid changing an existing flag's meaning.
- `--max-total-bytes` counts stored report JSON only, not `.del`/`.meta` or the PNG cache (documented).
- Expiry clamp is silent on the server (returns the capped `expiresAt`, CLI prints it) rather than refusing a longer request.
- The `/r/{id}` HTML page has no ETag (output depends on binary version, not just RendererVersion); images do.
- Admin listing pages by offset; fine for the expected scale, not stable under concurrent uploads.
- Files outside `internal/cli`: `internal/render/badge.go` (text helpers split), new `internal/render/badge_png*.go`, `packaging/*`, docs, CHANGELOG, site/docs.
- Process note: another agent uses the same scratchpad path and binary name `scratchpad/brench.exe` (its agents on 18632/18633 were running from it); I did not touch those processes.

Status: done
