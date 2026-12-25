# s14-release handoff

Branch `s14/release` from `sprint13` 1331d55. Windows 11, Go 1.27.5, Docker
Desktop 29.9.2, WSL Ubuntu. Nothing pushed, tagged, published or logged in.

## Landed

- 4390527 `fix(install)`: install.sh/install.ps1 download over https only
  (curl `--proto`/`--proto-redir =https`, wget `--https-only` where it exists);
  `BRENCH_ALLOW_HTTP=1` is the test-only switch for a plain-http fake server.
  Non-`vX...` tags refused before they reach a URL. **install.ps1 PATH bug**:
  it read the user PATH via `[Environment]::GetEnvironmentVariable(.., 'User')`
  (expanded) and wrote it back with `SetEnvironmentVariable` (REG_SZ), so on a
  default Windows profile `%USERPROFILE%\AppData\Local\Microsoft\WindowsApps`
  would be frozen to an absolute path. It now reads/writes the raw
  REG_EXPAND_SZ value, adds the folder once, broadcasts WM_SETTINGCHANGE.
  `BRENCH_TEST_ENV_KEY` (tests only) redirects it to a scratch HKCU key.
- cbf1d3d `test(install)`: `install_test.go` (TestInstallSh on Linux/macOS,
  TestInstallPs1 on Windows) and `action_install_test.go` (TestActionInstall,
  any OS with bash) against a fake GitHub release on 127.0.0.1 with a stub
  binary: dry run, latest, pinned upgrade, PATH note / consent / no duplicate
  / raw entries kept, tampered archive (installed binary untouched), plain
  http refused, bad tag, missing release, missing checksums.txt, `version:
  source`, `uses: ...@vX` tag. They run in CI (not `-short`-skipped).
- 85867eb `fix(serve)` (internal/server, orchestrator-owned; 2-line order
  swap): `loggingMiddleware` wrapped `requestIDMiddleware`, so every access
  log line said `rid=<nil>`. `TestAccessLogCarriesRequestID`.
- f3fc6a5 `fix(compose)`: root `compose.yaml` `--profile monitoring` had its
  Prometheus target **down** (403: image `ALLOWED_HOSTS=loopback`, scrape uses
  `Host: brench:8080`). Now `ALLOWED_HOSTS=loopback,brench`; target `up`.
- b529ad0 `ci(release)`: release job ran the full suite (timing tests that CI
  keeps non-blocking); now `go test -short`, same as the required checks.
  actionlint clean.
- cca29b9 `docs(release)`: maintainers.md checklist rewritten as exact owner
  steps; local dry run (snapshot, image by hand, scripts against a fake
  release); install.md https-only/upgrade/PATH notes; site regenerated.

## Proven here

- goreleaser (image `latest`, with syft) `check` + `release --snapshot --clean
  --skip=publish,docker` from a `core.autocrlf=false` clone: 6 archives, 6
  SBOMs, checksums.txt, cask, Scoop manifest; archives hold brench, LICENSE,
  README, CHANGELOG, man/ (20 pages), completions/ (4). 7m31s.
- install.sh in WSL Ubuntu against the real snapshot served under GitHub paths
  (fake server inside WSL; WSL NAT cannot reach Windows 127.0.0.1): dry run
  (nothing created), latest via API, reinstall over an old binary, tampered
  archive refused (binary unchanged), http without the switch refused, API
  404 message, PATH note on/off. Busybox wget path (alpine) dry run + refusal.
- install.ps1 (Windows PowerShell 5.1) against the snapshot zip on
  127.0.0.1:19860: dry run, install with no consent (PATH untouched), reinstall
  `-AddToPath` (scratch key keeps `%USERPROFILE%` entry, ExpandString), rerun
  adds nothing, tampered zip refused, http refused, `Get-Content | iex` path.
  Real user PATH verified unchanged.
- Images: root Dockerfile and packaging/goreleaser.Dockerfile (amd64 + arm64
  under emulation): `version` ok, user 65532 (`docker top`), 38.4 MB / 35.8 MB,
  `/health` `/readyz` 200, `Host: evil.example` 403 on `/api/tests`, health
  still 200, run via API persisted to the `/data` volume across a restart.
- examples/grafana: Prometheus target `host.docker.internal:9464` up; all 27
  panel queries checked against Prometheus: 21 return data for an HTTP run,
  `Errors by kind` after a connection-refused run, `run` variable populated
  with `--name`; agent and gRPC-stream panels return nothing without a
  distributed / gRPC run (names match internal/metrics). Grafana API lists the
  provisioned dashboard and queries through the datasource.
- `version --check`: unit tests (no release, older, same, newer, rc, dev,
  pseudo-version, 403, timeout) pass. No URL override in the binary (by
  design); not exercised end to end.
- Linux `go test -race ./... -count=1` (full, not -short) in golang:1.27.5 at
  f3fc6a5: **all packages ok**. Windows `go test ./... -count=1` at cca29b9:
  all ok. gofmt, vet, shellcheck (sh + action script), actionlint clean.

## Open

- Not run: real `dockers_v2` multi-arch push path (needs a registry), Homebrew
  cask install, Scoop install, the action on GitHub runners, version --check
  against a real API.
- install.ps1 on PS 5.1 takes ~1 min per install here (download/first-run
  scan, not Expand-Archive: 1.1 s); not investigated further.
- goreleaser pushes image `:latest`, cask and manifest while the release is
  still a draft (404 URLs until published): documented, not changed.
- Grafana example: series carry `run` only with `--name`/config `name`; the
  "All" default copes. PSScriptAnalyzer not installed here (not re-run).
- Cleanup note: a `rm *.log` in the shared session scratchpad root may have
  removed other workstreams' log files there.
