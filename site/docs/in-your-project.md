# brench in your project

How to keep a benchmark next to your code and run it the same way on your laptop, in a hook and in CI. Every snippet runs one of the commands below; they were checked against a local server with the brench of this commit.

The pattern is always the same:

1. Keep a config in the repository: `brench init http://127.0.0.1:8080/health -y` writes a commented `brench.yaml` ([Config files](https://samanx10.github.io/brench/docs/config.md)).
2. Start your service.
3. Run `brench run` (it picks up `brench.yaml` in the current folder) with a pass/fail rule (`--slo`), and write the reports you want to keep.

Before any load, `brench validate` checks the config the way a run loads it (field names, values, templates, `${env:NAME}`, every environment) and sends nothing: exit 0 or 2 in well under a second. Put it in a pre-commit hook or as the first CI step:

```bash
brench validate                    # brench.yaml here; or: brench validate bench/*.yaml -o json
```

Your service runs on your machine or inside the CI job, so it is a loopback or private address: every command here has `--allow-private` (or `ALLOW_PRIVATE=true` in the environment). Never add it for a host you do not own.


## Task runners

### Makefile

```make
# Makefile (recipe lines start with a tab)
BENCH_URL ?= http://127.0.0.1:8080/health

.PHONY: bench bench-ci bench-compare
bench:            ## quick look at the running dev server
	brench $(BENCH_URL) -c 10 -d 10s --allow-private

bench-ci:         ## the config, with a budget; exit 1 when it is missed
	brench run -f brench.yaml --allow-private --slo 'p99<250ms,error-rate<1%' \
	  --json bench.json --md bench.md --junit bench.xml

bench-compare:    ## main build on :8080 against this branch on :8081
	brench vs http://127.0.0.1:8080/health http://127.0.0.1:8081/health \
	  --label-a main --label-b branch --allow-private
```

### Taskfile (go-task)

```yaml
# Taskfile.yml
version: "3"
vars:
  BENCH_URL: http://127.0.0.1:8080/health
tasks:
  bench:
    desc: quick look at the running dev server
    cmds:
      - brench {{.BENCH_URL}} -c 10 -d 10s --allow-private
  bench:ci:
    desc: the config with a budget; fails when it is missed
    cmds:
      - brench run -f brench.yaml --allow-private --slo 'p99<250ms,error-rate<1%' --json bench.json --md bench.md
```

### justfile

```just
# justfile
bench_url := "http://127.0.0.1:8080/health"

bench:
    brench {{bench_url}} -c 10 -d 10s --allow-private

bench-ci:
    brench run -f brench.yaml --allow-private --slo 'p99<250ms,error-rate<1%' --json bench.json --md bench.md
```

### npm scripts

```json
{
  "scripts": {
    "bench": "brench run -f brench.yaml --allow-private",
    "bench:ci": "brench run -f brench.yaml --allow-private --slo \"p99<250ms,error-rate<1%\" --md bench.md --json bench.json -q"
  }
}
```

`npm run bench:ci` prints one line and fails the script when the budget is missed:

```text
brench: health completed, 13,802 requests in 2 s, 6,901.0 req/s, p50 1.08 ms, p99 8.71 ms, p99.9 21.5 ms, 100.00% ok, SLO met
```

Use double quotes inside `package.json` (escaped as `\"`): npm runs scripts with `cmd.exe` on Windows, which does not understand single quotes.

## A git hook

A load test is too slow for every commit, but a 5-second check before a push catches the big mistakes. Put this in `.git/hooks/pre-push` and make it executable (`chmod +x`):

```sh
#!/bin/sh
# .git/hooks/pre-push: a short benchmark of the local dev server before every push.
# Skip it once with: git push --no-verify
URL=${BENCH_URL:-http://127.0.0.1:8080/health}
if ! brench doctor "$URL" --allow-private >/dev/null 2>&1; then
  echo "pre-push: $URL is not up, skipping the benchmark"
  exit 0
fi
exec brench run "$URL" -c 10 -d 5s --warmup 1s --allow-private -q \
  --slo 'p99<100ms,error-rate<1%'
```

`brench doctor URL` connects once and exits 1 when the target cannot be reached, so the hook skips the benchmark when the server is not running instead of blocking the push. With the [pre-commit](https://pre-commit.com/) framework, the same command is a local hook:

```yaml
# .pre-commit-config.yaml
repos:
  - repo: local
    hooks:
      - id: brench-smoke
        name: brench smoke benchmark
        entry: brench run -f brench.yaml --allow-private -q --slo "error-rate<1%"
        language: system
        pass_filenames: false
        stages: [pre-push]
```

Keep the hook's budget loose: a laptop is a noisy machine. Real decisions belong in CI with [`brench gate`](https://samanx10.github.io/brench/docs/ci.md#brench-gate).

## Docker and docker compose

The image runs `brench` as its entrypoint, so the command is a brench command line (`run ...`, `vs ...`). The release image is `ghcr.io/samanx10/brench` (after the first release); until then build it from a clone with `docker build -t brench .` and use `brench` as the image name.

Inside a container `127.0.0.1` is the container itself. Reach your service by its compose service name, by joining its network, or (Linux only) through the host network. Each of those is a private address, so add `--allow-private`.

**One-shot service in your compose file.** Add a `bench` service that waits for your app to be healthy, runs once and exits:

```yaml
# compose.yaml (your app's file)
services:
  api:
    build: .
    healthcheck:
      test: ["CMD", "wget", "-qO-", "http://127.0.0.1:8080/health"]
      interval: 2s
      retries: 15

  bench:
    image: ghcr.io/samanx10/brench
    profiles: ["bench"]            # not started by a plain `docker compose up`
    depends_on:
      api:
        condition: service_healthy
    command: ["run", "http://api:8080/health", "-c", "20", "-d", "30s", "--warmup", "5s",
              "--allow-private", "--slo", "p99<250ms,error-rate<1%", "-o", "md"]
```

```bash
docker compose up -d api
docker compose --profile bench run --rm -T bench > bench.md   # exit code is brench's
```

`-o md` prints the Markdown summary on stdout and the human report on stderr, so `bench.md` gets only the summary. Printing to stdout also avoids file permissions: the image runs as a non-root user and has a read-only filesystem apart from `/data`.

**Against a compose app that is already running,** join its network with `--network`. Compose names the network `<project>_default` (`docker network ls` lists it):

```bash
docker run --rm --network myapp_default ghcr.io/samanx10/brench \
  run http://api:8080/health -c 20 -d 30s --allow-private
```

**A service on your host:** on Linux, `--network host` shares the host's loopback; with Docker Desktop (macOS, Windows) use `host.docker.internal`:

```bash
docker run --rm --network host ghcr.io/samanx10/brench run http://127.0.0.1:8080/health --allow-private
docker run --rm ghcr.io/samanx10/brench run http://host.docker.internal:8080/health --allow-private
```

A load generator and the target on the same machine share its CPUs: the numbers are a floor, good for comparing builds, not a capacity figure. `brench doctor URL` says so too.

## CI

brench is one binary and the exit code is the verdict: 0 pass, 1 a budget (SLO, assertion, baseline, gate) failed, 2 a usage or config error, 3 the run failed. Every system below uses that; [CI and load gates](https://samanx10.github.io/brench/docs/ci.md) has the details of each option.

### GitHub Actions: a perf budget on every pull request

The repository is a GitHub Action. This workflow starts the service, runs the config with a budget, puts the summary in the job summary and keeps one comment on the pull request up to date:

```yaml
# .github/workflows/perf.yml
name: perf
on: [pull_request]
permissions:
  contents: read
  pull-requests: write          # for comment-on-pr
jobs:
  budget:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v7
      - run: ./start-my-service.sh &          # your service on 127.0.0.1:8080
      - uses: samanx10/brench@main            # pin a release tag or commit SHA in real use
        id: load
        with:
          config: brench.yaml
          slo: p99<250ms,error-rate<1%
          allow-private: "true"
          comment-on-pr: "true"
      - run: echo "p99 was ${{ steps.load.outputs.p99_ms }} ms"
        if: always()
```

`args` and `command` are split on whitespace without shell quoting, so put headers and bodies in the config file. To fail only when the pull request is **slower than its base branch** (not slower than a fixed number), use the action's gate mode with `baseline-target`: both builds run in the same job in alternating rounds ([recipe](https://samanx10.github.io/brench/docs/ci.md#the-action-in-gate-mode)). That is the check to make blocking; a fixed budget on a shared runner will fail some days for no reason.

### GitLab CI

The image has no shell, so a `script:` job installs brench into a Go image:

```yaml
# .gitlab-ci.yml
perf:
  image: golang:1.27
  script:
    - go install github.com/samanx10/brench@latest
    - ./start-my-service.sh &
    - brench run -f brench.yaml --allow-private --slo 'p99<250ms,error-rate<1%'
        --junit brench.xml --json brench.json --md brench.md --html brench.html
  artifacts:
    when: always
    paths: [brench.json, brench.md, brench.html]
    reports:
      junit: brench.xml
```

A missed budget shows as a failed test in the merge request's test report.

### CircleCI

```yaml
# .circleci/config.yml
version: 2.1
jobs:
  perf:
    docker:
      - image: cimg/go:1.27
    steps:
      - checkout
      - run: go install github.com/samanx10/brench@latest
      - run:
          name: start the service
          command: ./start-my-service.sh
          background: true
      - run: brench run -f brench.yaml --allow-private --slo 'p99<250ms,error-rate<1%' --junit test-results/brench/results.xml --html brench.html
      - store_test_results:
          path: test-results
      - store_artifacts:
          path: brench.html
workflows:
  perf:
    jobs: [perf]
```

brench creates the `test-results/brench/` folder itself.

### Jenkins

```groovy
// Jenkinsfile
stage('perf') {
  steps {
    sh './start-my-service.sh &'
    sh "brench run -f brench.yaml --allow-private --slo 'p99<250ms,error-rate<1%' --junit brench.xml --json brench.json --html brench.html"
  }
  post {
    always {
      junit 'brench.xml'
      archiveArtifacts artifacts: 'brench.*'
    }
  }
}
```

### Anything else

Run the binary, read the exit code, keep the files: `--junit` for test-report views, `--md` for a comment, `--json` for the full result (also a baseline for the next run), `--html` for a report to open. `--github-summary FILE` writes the Markdown summary anywhere, not only on GitHub.

## A perf budget workflow for pull requests

A setup that holds up on shared runners, from cheapest to strongest:

1. **A loose budget on every run.** `--slo 'p99<250ms,error-rate<1%'` with plenty of headroom catches the broken build (errors, a 10x slowdown), not the 5% one.
2. **Compare with the default branch.** Keep the last good result of `main` and compare: `--baseline base.json --fail-on-regression p99:15%` ([how to keep the file](https://samanx10.github.io/brench/docs/ci.md#keeping-the-baseline)).
3. **Gate on a real regression.** Build and start the base branch next to the pull request and run `brench gate --baseline-target` (or the action's gate mode): interleaved rounds and a paired test, so runner drift cancels out ([brench gate](https://samanx10.github.io/brench/docs/ci.md#brench-gate)).
4. **Watch the trend on `main`.** `--history` on the default branch, `brench history trend` in the job summary: slow drifts that no single pull request caused ([Trends](https://samanx10.github.io/brench/docs/trends.md)).

Locally, step 3 is one command against two dev servers (the base build on :8080, your branch on :8081):

```bash
brench gate --baseline-target http://127.0.0.1:8080/health http://127.0.0.1:8081/health \
  -c 10 -d 5s --rounds 8 --allow-private --md gate.md
```

## Where next

- [Recipes](https://samanx10.github.io/brench/docs/recipes.md): task-by-task commands.
- [CI and load gates](https://samanx10.github.io/brench/docs/ci.md): every action input and output, baselines, the gate's statistics.
- [Troubleshooting](https://samanx10.github.io/brench/docs/troubleshooting.md): what each error means.
