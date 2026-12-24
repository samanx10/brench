# Maintainer notes

One-time repository setup and the release routine. Everything here needs
owner rights on `github.com/samanx10/brench`; contributors can ignore it.

## One-time setup

### 1. GitHub Pages (the site in `site/`)

Settings > Pages > Build and deployment > **Source: GitHub Actions**.

Then re-run the `pages` workflow (Actions > pages > Run workflow). Until Pages
is enabled the workflow still checks `site/` (generated docs up to date, links
and anchors) but skips the deploy with the warning "GitHub Pages is not
enabled". The first run on `main` (d2457da) failed at `actions/configure-pages`
for this reason.

### 2. Homebrew tap and Scoop bucket

`.goreleaser.yaml` publishes a Homebrew cask and a Scoop manifest to two
separate repositories. Without their tokens the files are generated into
`dist/` and not pushed, so a release never fails for want of them.

1. Create two **public, empty** repositories (no README needed):
   - `samanx10/homebrew-tap` (cask goes to `Casks/brench.rb`;
     users run `brew install samanx10/tap/brench`)
   - `samanx10/scoop-bucket` (manifest `brench.json`; users run
     `scoop bucket add samanx10 https://github.com/samanx10/scoop-bucket`
     then `scoop install brench`)
2. Create one fine-grained personal access token per repository (or one for
   both): Settings > Developer settings > Fine-grained tokens, repository
   access "Only select repositories", permission **Contents: Read and write**.
   Nothing else.
3. Add them to `samanx10/brench` under Settings > Secrets and variables >
   Actions > New repository secret, with exactly these names:
   - `HOMEBREW_TAP_GITHUB_TOKEN`
   - `SCOOP_BUCKET_GITHUB_TOKEN`

The release workflow passes them to goreleaser; the built-in `GITHUB_TOKEN`
cannot push to other repositories.

### 3. Container image visibility

The release pushes `ghcr.io/samanx10/brench`. A new GHCR package starts
**private**. After the first release: your profile > Packages > brench >
Package settings > Change visibility > Public, and check that it is linked to
the `brench` repository (the image's `org.opencontainers.image.source` label
does this automatically).

### 4. Branch protection for `main` (suggested)

Settings > Rules > Rulesets > New branch ruleset, target `main`:

- Require a pull request before merging (0 or 1 approvals; squash merge).
- Require status checks to pass, with these checks from `ci.yml`:
  `test (ubuntu-latest)`, `test (macos-latest)`, `test (windows-latest)`,
  `test (oldest Go in go.mod)`, `build and smoke run`,
  `docs site is generated`, `golangci-lint`, `govulncheck`,
  `goreleaser check`.
  Do **not** require the `timing tests (real network, non-blocking, ...)`
  jobs: they run the real-comparison tests on shared runners and are allowed
  to fail.
- Block force pushes and deletions.
- Optionally restrict tag creation for `v*` to admins.

Settings > Actions > General: keep "Workflow permissions" at read-only; each
workflow asks for what it needs (`pages`, `release`).

## Cutting a release (v0.2.0)

1. `main` is green on all required checks, and the last `pages` run deployed.
2. In `CHANGELOG.md`, rename `## [Unreleased]` to `## [0.2.0] - YYYY-MM-DD`,
   add a fresh empty `## [Unreleased]` above it, and update the links at the
   bottom. Commit: `chore(release): v0.2.0`.
3. Optional local dry run: `make release-snapshot`
   (`goreleaser release --snapshot --clean`), then look in `dist/`.
4. Tag and push the tag:

   ```bash
   git switch main && git pull --ff-only
   git tag -a v0.2.0 -m "brench v0.2.0"
   git push origin v0.2.0
   ```

5. The `release` workflow runs the tests, then goreleaser builds the six
   archives, `checksums.txt`, SBOMs, the multi-arch image, the cask and the
   Scoop manifest, and creates a **draft** release named `brench v0.2.0`.
6. Read the draft's notes, check the assets, then **Publish release**.
7. Check the install paths:
   - `curl -fsSL https://raw.githubusercontent.com/samanx10/brench/main/scripts/install.sh | sh`
   - `go install github.com/samanx10/brench@v0.2.0`
   - `docker run --rm ghcr.io/samanx10/brench:0.2.0 version`
   - `brew install samanx10/tap/brench` and `scoop install brench` (once the
     tokens exist)

A tag with a pre-release suffix (`v0.3.0-rc.1`) is marked as a pre-release and
does not move the `latest` image tag.

If the release job fails after the tag is pushed: delete the draft release,
fix on `main`, delete the tag (`git push origin :refs/tags/v0.2.0` and
`git tag -d v0.2.0`) and tag again. Never move a tag that was published.

## CI notes

- All actions are pinned to their current major version (Node 24 runtime):
  `actions/checkout@v7`, `actions/setup-go@v7`, `actions/upload-artifact@v7`,
  `actions/cache@v6`, `actions/configure-pages@v6`,
  `actions/upload-pages-artifact@v5`, `actions/deploy-pages@v5`,
  `golangci/golangci-lint-action@v10.0.0` (golangci-lint pinned to a fixed v2
  release), `goreleaser/goreleaser-action@v7`, `docker/*@v4`. Bump them
  together and run `actionlint` afterwards.
- The blocking test jobs run `go test -short` (with `-race` on Linux). The
  end-to-end tests that run real comparisons, gates or subprocesses for
  seconds each and judge the timing (`t.Skip` under `testing.Short()`, for
  example in `internal/compare`, `internal/cli/cmd_gate_test.go`,
  `internal/loadtest/clock_test.go`) run without `-short` in the
  `timing tests (real network, non-blocking, <os>)` jobs, which have
  `continue-on-error: true`: a noisy shared runner cannot block a merge, and
  a real regression still shows as a red job. Every other test asserts
  invariants that hold on a loaded machine; fix a flaky one by its assertion,
  not by adding it to `-short`.
- golangci-lint is pinned in `ci.yml` (`version: v2.16.0`); `make lint` uses
  whatever is installed locally.
