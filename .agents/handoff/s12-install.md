# s12-install handoff

Branch `s12/install` from `sprint11` 423649e. **Stopped early: C: fell to 786 MB
free during the goreleaser snapshot** (rule: stop below 1.0 GB). Snapshot
container killed, scratch cleared (back to ~1.7 GB). Nothing pushed or tagged.

## Landed

- 40553d9 `feat(cli)`: `brench version --check` (opt-in, one GET to the GitHub
  releases API, 3 s timeout, User-Agent brench/<v>; handles 404 = no release,
  403/429 rate limit, timeouts, dev/pseudo-versions, pre-releases) and
  `--json`. `brench help version` documents it. Tests: cmd_version_test.go.
- b5cd435 `feat(release)`: `scripts/mangen` writes `packaging/man/brench.1` +
  19 subcommand pages and `packaging/completions/{brench.bash,_brench,brench.fish,brench.ps1}`
  from the CLI help in-process. `-check` mode; `TestGeneratedUpToDate` also
  checks the cask's `manpages:` list matches. `.goreleaser.yaml`: before hook
  `go run ./scripts/mangen -check`, archives get `man/` and `completions/`,
  cask gets `manpages` + `completions` (fields confirmed against the
  goreleaser 2.20.7 jsonschema). **Run `go run ./scripts/mangen` after any
  help-text change** (merging other workstreams' help edits will make the
  test fail until regenerated).
- 03549a1 `fix(serve)` (touches server/config, outside cli ownership; minimal):
  the image listens on 0.0.0.0, which disabled the loopback-only Host check,
  so a DNS-rebinding page could reach a container's UI published on
  127.0.0.1. New `--allowed-hosts` / `ALLOWED_HOSTS` (names/IPs, `loopback`,
  `*`); both Dockerfiles set `ALLOWED_HOSTS=loopback`; GET /health and
  /readyz exempt for probes. Tests: internal/server/allowed_hosts_test.go.
  `go test ./internal/server ./internal/config` pass.
- 3518992 `feat(install)`: install.sh `--dry-run`, `--sudo` (never sudo
  otherwise), `BRENCH_API_URL`, usage text, PATH hint; install.ps1 `-DryRun`,
  PATH changed only with consent (`-AddToPath`/`BRENCH_ADD_TO_PATH=1`, or a
  Y/n prompt when interactive), `-NoPath`, WOW64 arch fix. shellcheck
  (koalaman/shellcheck:stable, -s sh) clean; PSScriptAnalyzer 1.x (all
  severities) clean. `.gitattributes`: LF for `*.sh`, packaging/man,
  packaging/completions (system git has autocrlf=true; a CRLF checkout made
  `mangen -check` fail inside goreleaser).
- 09fd579 `docs`: README + getting-started one-liners per OS marked "after
  the first release", docs/install.md (script flag tables, man/completions,
  container serve safety), maintainers.md v0.2.0 owner checklist + local dry
  run; site regenerated, `sitegen -check` ok.

## Not verified (disk)

- `goreleaser check` passed (2.20.7, Docker). Full `release --snapshot` did
  not finish: killed during the six builds. Archive contents with man/ and
  completions/ are therefore unchecked.
- install.sh / install.ps1 end-to-end against a fake release server: only
  the ps1 `-DryRun` and the "latest lookup fails" path were run.
- Container image build + `brench version` + host-target run: not done.
- Full `go test ./...`: not run (only cli version/help/completion, mangen,
  server, config). gofmt + vet clean on touched packages.

## Next

Free disk, then: snapshot in Docker from a `git -c core.autocrlf=false
clone` with GOCACHE mounted from scratch (command in maintainers.md), check
`tar tzf` shows man/ and completions/, serve dist with busybox httpd inside
alpine and run install.sh (pinned + BRENCH_API_URL latest + bad checksum),
python http.server on 127.0.0.1:19461 for install.ps1, build
packaging/goreleaser.Dockerfile with a linux binary, full `go test ./...`.
