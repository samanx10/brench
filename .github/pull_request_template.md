## What and why

<!-- One or two sentences. Link the issue: Fixes #123 -->

## How it was checked

<!-- Commands and their output. Engine changes: a real run against a local
target, ideally next to oha/wrk2. UI changes: screenshots at 1440 and 375 px. -->

- [ ] `gofmt -l .` is empty, `go vet ./...` and `go test ./... -count=1` pass
- [ ] Docs and `CHANGELOG.md` (Unreleased) updated if behaviour changed
- [ ] No personal data (hostnames, IPs, auth headers, bodies) in reports, logs or fixtures
- [ ] Commits follow Conventional Commits (`feat(scope): …`, `fix(scope): …`)
