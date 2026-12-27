# Maintainer notes

One-time repository setup and the release routine. Everything here needs
owner rights on `github.com/samanx10/brench`; contributors can ignore it.

## Checklist: cut v0.2.0

Everything the owner has to do, in order. Each step links to its details
below. Nothing here can be done by a contributor or an agent. v0.2.0 is the
first published release: there is no earlier tag, GHCR package, tap or
bucket yet.

**A. One-time GitHub settings (do these first, any order)**

- [ ] **Pages:** `samanx10/brench` > Settings > Pages > Build and deployment >
      Source: **GitHub Actions**. Then Actions > `pages` > Run workflow on
      `main`; it must end with a deploy step, not the "GitHub Pages is not
      enabled" warning ([1](#1-github-pages-the-site-in-site)).
- [ ] **Tap repo:** github.com/new > owner `samanx10`, name `homebrew-tap`,
      **Public**, no README, no .gitignore, no license
      ([2](#2-homebrew-tap-and-scoop-bucket)).
- [ ] **Bucket repo:** the same for `samanx10/scoop-bucket`.
- [ ] **Tokens:** Settings (your profile) > Developer settings > Personal
      access tokens > Fine-grained tokens > Generate new token, twice:
      resource owner `samanx10`, "Only select repositories" =
      `homebrew-tap` (then `scoop-bucket`), Repository permissions >
      **Contents: Read and write** (Metadata: Read is added by itself),
      nothing else, an expiry you will remember (put the date in your
      calendar: an expired token silently skips the cask or manifest).
- [ ] **Secrets:** `samanx10/brench` > Settings > Secrets and variables >
      Actions > New repository secret: `HOMEBREW_TAP_GITHUB_TOKEN` and
      `SCOOP_BUCKET_GITHUB_TOKEN` (exact names; repository secrets, not
      environment secrets, not Dependabot secrets).
- [ ] **Actions permissions:** Settings > Actions > General: "Allow all
      actions and reusable workflows" (or allow `actions/*`, `docker/*`,
      `goreleaser/*`, `golangci/*`, `anchore/*`); Workflow permissions:
      **Read repository contents and packages permissions** (read-only).
      `release.yml` and `pages.yml` ask for the write scopes they need.
- [ ] **Ruleset for `main`, after the last force-push:** until the
      release, `main` is rewritten on purpose (each sprint is amended into
      one commit and force-pushed). Create this ruleset only once that
      final pre-release force-push is done; with it, the next force-push or
      direct push is refused. Settings > Rules > Rulesets > New branch
      ruleset, name `main`, Enforcement **Active**, target "Include default
      branch", with: Restrict deletions, Block force pushes, Require a pull
      request (0 or 1 approvals), Require status checks to pass with the nine
      checks listed in [4](#4-branch-protection-for-main-suggested) (they
      appear in the picker once they have run on a PR). Add yourself (Repository
      admin) to the bypass list only if you push to `main` directly.
- [ ] **Ruleset for tags (optional, recommended):** New tag ruleset, target
      `v*`, Restrict creations, updates and deletions, bypass list: Repository
      admin. Then only you can push or move a release tag.

**B. The release commit**

- [ ] **Green main:** every required check passes on the `main` commit you
      will tag (Actions > ci, the latest run on `main`).
- [ ] **Changelog** on a branch, merged by PR: in `CHANGELOG.md` change
      `## [Unreleased]` to `## [0.2.0] - YYYY-MM-DD` (the tag date), add an
      empty `## [Unreleased]` above it, and replace the last line
      `[Unreleased]: https://github.com/samanx10/brench/commits/main` with

      ```
      [Unreleased]: https://github.com/samanx10/brench/compare/v0.2.0...HEAD
      [0.2.0]: https://github.com/samanx10/brench/releases/tag/v0.2.0
      ```

      Commit message `chore(release): v0.2.0` (goreleaser leaves it out of the
      notes). Wait for `ci` to pass on `main` after the merge.
- [ ] **Optional local dry run:** see [Local dry run](#local-dry-run).

**C. Tag and publish**

- [ ] **Tag** the merged commit (annotated):

      ```bash
      git switch main && git pull --ff-only
      git tag -a v0.2.0 -m "brench v0.2.0"
      git push origin v0.2.0
      ```

- [ ] **Watch** Actions > release. It runs `go test -short`, then goreleaser.
      Note: goreleaser pushes the image (`:0.2.0` and `:latest`), the cask and
      the Scoop manifest **while the release is still a draft**, and those
      point at the release's download URLs, which answer 404 until you
      publish. Publish soon after the job ends.
- [ ] **Review the draft** (Releases > brench v0.2.0): six archives
      (`brench_0.2.0_{linux,darwin,windows}_{amd64,arm64}` .tar.gz/.zip),
      `checksums.txt`, six `.sbom.json`, notes grouped by Features / Bug fixes
      / ...; edit the notes if needed, keep "Set as the latest release"
      ticked, then **Publish release**.
- [ ] **Image visibility:** your profile > Packages > `brench` > Package
      settings > Danger zone > Change visibility > **Public**; under "Manage
      Actions access" check `samanx10/brench` has **Write** (the first push
      links it through the `org.opencontainers.image.source` label)
      ([3](#3-container-image-visibility)).
- [ ] **Tap and bucket:** `samanx10/homebrew-tap` has `Casks/brench.rb` and
      `samanx10/scoop-bucket` has `brench.json`, each from a commit
      "brew: brench v0.2.0" / "scoop: brench v0.2.0". If one is missing, the
      job log says "skipped" (secret missing or expired).

**D. After publishing**

- [ ] **Smoke-test the install paths** (step 7 of
      [Cutting a release](#cutting-a-release-v020)), including
      `brench version --check` and a `uses: samanx10/brench@v0.2.0` action run
      (the action downloads the release instead of building).
- [ ] **Docs:** drop the "after the first release" / "not published yet"
      notes from README.md, docs/install.md and docs/guide/getting-started.md,
      then `go run ./scripts/sitegen` and commit `docs: v0.2.0 is out`.
- [ ] **Never move or delete a published tag.** A broken release gets a
      v0.2.1.

## One-time setup

### 1. GitHub Pages (the site in `site/`)

Settings > Pages > Build and deployment > **Source: GitHub Actions**.

Then re-run the `pages` workflow (Actions > pages > Run workflow). Until Pages
is enabled the workflow still checks `site/` (generated docs up to date, links
and anchors) but skips the deploy with the warning "GitHub Pages is not
enabled". The first run on `main` (d2457da) failed at `actions/configure-pages`
for this reason.

#### Root files for the site: robots.txt and security.txt (owner decision)

A project site has no root of its own, so `robots.txt` and
`/.well-known/security.txt` cannot be served from `site/`: crawlers and
security researchers look only at `https://samanx10.github.io/robots.txt` and
`https://samanx10.github.io/.well-known/security.txt`. Ready-to-paste copies
are in `site/.well-known-suggested/`. Pick one:

- **User-site repo:** create (or open) `samanx10/samanx10.github.io`, add
  `robots.txt` at its root and `security.txt` under `.well-known/`, and
  enable Pages for it. Its `robots.txt` names the brench sitemap.
- **Custom domain:** point a domain at the Pages site, then move both files
  into `site/` (`site/robots.txt`, `site/.well-known/security.txt`) and update
  `siteURL` in `scripts/sitegen/main.go`.

Either way, renew the `Expires:` line of `security.txt` before it passes
(RFC 9116 requires it). Until then, submit
`https://samanx10.github.io/brench/sitemap.xml` in Google Search Console if
you want the docs indexed sooner.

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

Add this only after the final pre-release force-push of `main` (until then
`main` is rewritten on purpose; this ruleset refuses that):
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
   - `curl -fsSL https://raw.githubusercontent.com/samanx10/brench/main/scripts/install.sh | sh -s -- --dry-run`, then without `--dry-run`
   - Windows: `irm https://raw.githubusercontent.com/samanx10/brench/main/scripts/install.ps1 | iex`
   - `go install github.com/samanx10/brench@v0.2.0`
   - `docker run --rm ghcr.io/samanx10/brench:0.2.0 version`
   - `brew install samanx10/tap/brench` (then `man brench-run` and tab
     completion work) and `scoop install brench` (once the tokens exist)
   - `brench version --check` says "You have the latest release, v0.2.0."

### Local dry run

`goreleaser check` validates the config; `goreleaser release --snapshot
--clean --skip=publish` builds everything into `dist/` without publishing
(syft on PATH for SBOMs, Docker with buildx for the images; add
`--skip=docker,sbom` without them). goreleaser runs `go run ./scripts/mangen
-check` first: if you changed any help text, run `go run ./scripts/mangen`
and commit `packaging/man` and `packaging/completions`. Without a local
goreleaser, the official image (it has syft) works from a clean clone; on
Windows clone with `git -c core.autocrlf=false clone` first:

```bash
docker run --rm -v "$PWD:/src" -w /src --entrypoint sh goreleaser/goreleaser:latest \
  -c 'git config --global --add safe.directory /src && goreleaser check && goreleaser release --snapshot --clean --skip=publish,docker'
```

A snapshot of a clone without tags is versioned `0.0.1-next` and its cask
and Scoop URLs point at a `v0.0.0` tag; that is a snapshot artefact, a real
tag gives `0.2.0` and `.../download/v0.2.0/...`. Check that each archive
holds `brench`, `LICENSE`, `README.md`, `CHANGELOG.md`, `man/` (20 pages) and
`completions/` (4 files): `tar tzf dist/brench_*_linux_amd64.tar.gz`.

The release image is `packaging/goreleaser.Dockerfile` with the binaries
goreleaser built. Without `dockers_v2` (it needs buildx and a registry
login), the same image builds by hand:

```bash
mkdir -p ctx/linux/amd64 ctx/linux/arm64
cp dist/brench_linux_amd64_v1/brench ctx/linux/amd64/
cp dist/brench_linux_arm64_v8.0/brench ctx/linux/arm64/
cp packaging/goreleaser.Dockerfile ctx/Dockerfile
docker build -t brench:snap ctx            # and --platform linux/arm64 for the other
docker run --rm brench:snap version
docker run -d --name b -p 127.0.0.1:8080:8080 brench:snap
curl -s http://127.0.0.1:8080/health       # {"status":"ok",...}; docker top b shows uid 65532
```

The install scripts and the action's download step can be run against
`dist/` without publishing: serve the folder from 127.0.0.1 under GitHub's
paths (`/samanx10/brench/releases/download/<tag>/<asset>` and
`/repos/samanx10/brench/releases/latest` answering `{"tag_name":"<tag>"}`),
then

```bash
BRENCH_ALLOW_HTTP=1 \
BRENCH_API_URL=http://127.0.0.1:19861/repos/samanx10/brench/releases/latest \
BRENCH_DOWNLOAD_URL=http://127.0.0.1:19861/samanx10/brench/releases/download/v0.0.1-next \
  sh scripts/install.sh --dir /tmp/brench-test --dry-run     # then without --dry-run
```

(`install.ps1` reads the same variables; add `$env:BRENCH_TEST_ENV_KEY =
'Software\brench-test'` so `-AddToPath` writes a scratch registry key, not
your PATH; delete that key afterwards). For the action script set
`GITHUB_SERVER_URL` and `GITHUB_API_URL` to the server, plus `VERSION`,
`BIN_DIR`, `RUNNER_OS`, `RUNNER_ARCH`. `go test -run
'TestInstall|TestActionInstall' .` does all of this against a fake release
with a stub binary, and runs in CI.

`brench version --check` has no URL override in the binary (it only ever
asks api.github.com); `internal/cli/cmd_version_test.go` covers no release,
an older, the same and a newer release against a local server.

Signing: none is configured (no cosign or GPG keys exist), and the release
does not need it; checksums.txt plus HTTPS from GitHub is what the install
scripts verify.

A tag with a pre-release suffix (`v0.3.0-rc.1`) is marked as a pre-release and
does not move the `latest` image tag.

If the release job fails after the tag is pushed: delete the draft release,
fix on `main`, delete the tag (`git push origin :refs/tags/v0.2.0` and
`git tag -d v0.2.0`) and tag again. Never move a tag that was published.
If the job failed after goreleaser pushed the image, cask or manifest, the
re-run overwrites them.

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
- Every `go test` step runs through `go run ./scripts/citest <go test
  arguments>`: it runs `go test -json`, prints what plain `go test` prints
  (package lines and the output of failing tests) and ends with a list of the
  failing tests. On Actions each failing test is also an annotation (`::error`,
  `::warning` in the timing jobs) with its name and first 20 lines of output.
  Annotations can be read without signing in, where job logs cannot:
  `curl -s https://api.github.com/repos/samanx10/brench/commits/<sha>/check-runs`
  lists the jobs, and `.../check-runs/<id>/annotations` shows each failure.

### Reproducing a CI-only failure

`scripts/ci-stress.sh` runs the suite the way a slow shared runner does: each
round copies the tracked files (uncommitted edits included) into a fresh
`golang:<go.mod version>` container with `--cpus=N` and runs
`go test -short -cpu 1,2 -count=5 ./...`, with the host module cache mounted
read only and `GOPROXY=off`. It needs Docker and bash (Git Bash on Windows).

```bash
scripts/ci-stress.sh                     # --cpus=1 and --cpus=2, -short, -count=5
scripts/ci-stress.sh -c 2 -n 3 -f        # full suite (timing tests too)
scripts/ci-stress.sh -c 1 -n 20 -p ./internal/loadtest -r 'TestEngineRecordsClientCPU'
```

Logs land in `ci-stress-out/` (git-ignored, or `$CI_STRESS_OUT`); failing
tests are listed at the end and the exit status is 1. For the Windows runner,
run the suite from PowerShell (the job's default shell) with the CPUs kept
busy by another process, `GOMAXPROCS=1`, and `TEMP`/`TMP` set to an 8.3 short
path (the runner's is `C:\Users\RUNNER~1\AppData\Local\Temp`), in a clone
made after `git config --global core.autocrlf false` as the job does.
