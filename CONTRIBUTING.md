# Contributing to brench

Thanks for helping. brench is built by people and coding agents together, and
the same rules apply to both.

## Before you start

- Read [AGENTS.md](AGENTS.md): the principles (honest numbers, one binary,
  safe by default, readable, no personal data), the layout and the checks.
- For anything that produces or shows a number, read
  [the methodology rules](.agents/skills/benchmark-methodology/SKILL.md).
- For a larger change, open an issue first so we can agree on the approach.

## Development

You need Go (the version in `go.mod` or newer). No CGO, no Node, no build step
for the web UI.

```bash
git clone https://github.com/samanx10/brench && cd brench
go build -o brench . && ./brench version
go test ./... -count=1
go run ./scripts/target &          # local test target on 127.0.0.1:18090
./brench http://127.0.0.1:18090/ --allow-private -c 20 -d 5s
```

With `make`: `make build`, `make test`, `make check` (gofmt, vet, race tests),
`make lint` (golangci-lint v2), `make vuln` (govulncheck), `make help`.

Some engine tests check timing (rates, stalls) and can be flaky on a very busy
machine; rerun the single package before assuming a real failure.

## Pull requests

- One logical change per pull request; keep the diff focused.
- Commits follow [Conventional Commits](https://www.conventionalcommits.org/):
  `feat(engine): …`, `fix(cli): …`, `docs: …`, `chore(ci): …`. The release
  notes are grouped by these types.
- Run the checks before pushing: `gofmt -l .`, `go vet ./...`,
  `go test ./... -count=1` (plus `-race` where you have a C toolchain).
- Engine changes need a real run against a local target, ideally compared with
  a reference tool such as `oha` (see
  [verify-brench](.agents/skills/verify-brench/SKILL.md)). Paste the numbers.
- UI changes need screenshots at 1440 px and 375 px wide.
- Update docs and `CHANGELOG.md` (under **Unreleased**) when behaviour changes.
  Every claim in the docs must be true of the code.

Bug reports with the `--json` report attached are the most useful kind (it
contains no hostnames, IPs or auth headers).

## Releases (maintainers)

Tag `vX.Y.Z` on `main` and push the tag; `.github/workflows/release.yml` runs
goreleaser and creates a **draft** release. Check the notes and artifacts, then
publish. Try it locally first with `make release-snapshot`. One-time setup
(Pages, Homebrew tap, Scoop bucket, tokens, branch protection) and the full
checklist are in [docs/maintainers.md](docs/maintainers.md).

CI runs `go test -short` as the blocking check; the real-comparison timing
tests run in separate non-blocking jobs. Run `go test ./...` without `-short`
locally before a change to the engine, gate or compare code.

By contributing you agree that your work is released under the [MIT license](LICENSE)
and that you follow the [code of conduct](CODE_OF_CONDUCT.md).
