# Handoff: s3-release (branch s3/release)

Stopped early on request. Everything below is committed locally; nothing pushed, no tags, nothing published.

## Landed

| Commit | What |
|---|---|
| 4757352 | `internal/buildinfo` (Info, Resolve with debug.ReadBuildInfo fallback, Line, Set/Current). `cli.BuildInfo` is now an alias; `main.go` calls `cli.StampBuild`. `/health` returns version, commit, date, goVersion. Default `User-Agent: brench/<version>` for runs (`loadtest/plan.go`) and llm streams unless the user sets one. Last "API Benchmark Server" log line renamed. Tests: buildinfo, TestDefaultUserAgent, TestHealth. |
| eab2cbf | Dockerfile: multi-stage, `distroless/static-debian12:nonroot`, ldflags VERSION/COMMIT/DATE, /data owned by 65532, no HEALTHCHECK (no shell). compose: loopback only, read_only, cap_drop ALL, no-new-privileges. .dockerignore tightened. |
| 94d4f21, a75fb55 | ci.yml: test matrix ubuntu/macos/windows (autocrlf off on Windows for golden files), `-race` on ubuntu, gofmt on ubuntu, smoke + shellcheck, golangci-lint (has staticcheck), govulncheck, `goreleaser check`, min-go job on the go.mod floor. Builds/scans use `go-version: stable`. |
| f0f1faf | `scripts/install.sh` (POSIX, curl or wget, sha256sum/shasum/openssl, root -> /usr/local/bin else ~/.local/bin, `--version`, `--dir`, `BRENCH_DOWNLOAD_URL`), `scripts/install.ps1`. No telemetry. |
| f19f5a7 | Makefile: `vuln`, `release-check`, `release-snapshot` (existing build/test/lint/install kept). |
| dc37756 | `.goreleaser.yml` renamed to `.goreleaser.yaml`: 6 targets, CGO off, trimpath, mod_timestamp, archives with LICENSE/README/CHANGELOG, sha256 checksums, SBOMs, conventional-commit changelog groups, `dockers_v2` -> ghcr.io/samanx10/brench (`latest` only for non-prereleases) via `packaging/goreleaser.Dockerfile`, `homebrew_casks` (samanx10/homebrew-tap) and `scoops` (samanx10/scoop-bucket), both skipped unless HOMEBREW_TAP_GITHUB_TOKEN / SCOOP_BUCKET_GITHUB_TOKEN set; draft releases. release.yml: tests, qemu, buildx, ghcr login, syft, goreleaser. |
| b11649c, 7cffeb0, (this commit) | CHANGELOG.md (Unreleased, planned v0.2.0), SECURITY.md, CONTRIBUTING.md, CODE_OF_CONDUCT.md, issue/PR templates, docs/install.md, README install lines, AGENTS.md goreleaser filename. |

Old-name sweep: no `api-benchmark` left outside intentional legacy notes (schema 1 compatibility, flag aliases, tests asserting the rename). Prometheus metrics and `/health` were already `brench`.

## Verified (Windows, Go 1.27.3)

- `go build ./...`, `go vet ./...`, `gofmt -l` clean; `go test ./... -count=1` all ok. Once `TestReportV2Sections` (loadtest, 3000 rps for 2 s) got 4508/5000 samples under full-suite load; passed 3/3 alone and on rerun: known timing flake. No `-race` (no gcc).
- ldflags build: `brench v0.2.0-test (commit 8f86f80, built 2026-12-24T00:00:00Z, go1.27.3, windows/amd64)`; plain build falls back to the VCS stamp. `/health` -> `{"commit":"8f86f80","date":"2026-12-24T00:00:00Z","goVersion":"go1.27.3","service":"brench","status":"ok","version":"v0.2.0-test"}`.
- Docker (GO_VERSION=1.24): image 22.8 MB, `version` ok, `/health` ok, /data owned 65532, runs with `--read-only --cap-drop ALL`; `docker compose config` ok.
- install.sh in alpine (busybox wget) against a fake local release: user -> ~/.local/bin, root -> /usr/local/bin, checksum mismatch exits 1. shellcheck clean. install.ps1 against a fake zip: checksum ok, installed (`-NoPath`).
- actionlint clean on all workflows (pages.yml and brench-gate-example.yml untouched).
- `goreleaser check` (goreleaser/goreleaser:latest in Docker, on a scratch clone): "1 configuration file(s) validated" after moving off deprecated `dockers`/`brews`.

## Not verified / half-done

- `goreleaser release --snapshot` was cut off by the stop: it got through hooks and started all 6 builds; archives, checksums, SBOM, cask/scoop generation and `dockers_v2` image build were NOT seen to complete. Rerun: `goreleaser release --snapshot --clean` on a normal clone (the worktree's `.git` file does not resolve inside a container).
- Homebrew cask `install_steps` quarantine hook syntax is taken from goreleaser docs, untested on macOS.
- `make` targets not run (no make on this machine); the commands they wrap were run by hand.
- Dockerfile stays on `golang:1.24-alpine`: a rebuild with 1.27 was attempted but did not complete before the stop; untested.
- govulncheck locally reports 7 stdlib vulns in go1.27.3 (fixed in 1.27.4/1.27.5) and none in dependencies. Go 1.24 (go.mod floor, old Dockerfile default) is out of support, so CI and release use `stable`; consider bumping the Dockerfile GO_VERSION and the go.mod floor.
- Workflows never ran on GitHub. macOS/Windows runners may expose timing-test flakes.

## Next steps

1. Run the snapshot fully and inspect dist/ (archive names must match install scripts: `brench_<ver>_<os>_<arch>.tar.gz|zip`).
2. Create samanx10/homebrew-tap and samanx10/scoop-bucket plus the two tokens before the first tag.
3. Bump Dockerfile GO_VERSION to a supported Go after a test build.
4. Tag v0.2.0 only after the board's ui workstream lands (web UI v2 is not on this branch; CHANGELOG does not claim it).
