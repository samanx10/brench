# CI: load tests and performance gates

Put a load test in CI in a few lines, and fail the build only for a reason you chose: a missed SLO, a regression against the last good run, or a statistically significant slowdown of a pull request. brench writes the result where CI shows it (job summary, step outputs, annotations, JUnit) without extra glue.

## Pick an approach

| You want to fail when ... | Use | Notes |
|---|---|---|
| a hard limit is missed ("p99 under 250 ms, under 1% errors") | `--slo 'p99<250ms,error-rate<1%'` | Simplest. Leave headroom: shared CI machines are noisy. Add `--abort-on-fail` to stop a long run as soon as a check has clearly failed; narrow a check with `p99{step=login}<500ms` or `error-rate{status=5xx}<0.1%`. |
| this run is worse than the last good run | `brench run --baseline base.json --fail-on-regression p99:10%` | One run per job; the baseline is a file you keep (artifact, cache or committed). Medium confidence at best. |
| a pull request made it slower, beyond doubt | `brench gate --baseline-target URL` (interleaved) | Measures the base and the PR build in alternating rounds, so runner drift cancels. The strongest test. |
| a Go handler misses its objective in the unit tests | `brenchtest.Run` + `AssertP99Below` / `RequireSLO` in `go test` | No service to start: the handler runs on an `httptest` server. See the [Go library](https://samanx10.github.io/brench/docs/go-library.md). |

All three can be combined, and all three work with the GitHub Action, a plain workflow, GitLab or anything that runs a binary. Copy-paste setups for Make, Task, just, npm, a git hook, docker compose, GitLab, CircleCI and Jenkins are in [brench in your project](https://samanx10.github.io/brench/docs/in-your-project.md).

## Start with brench init ci

```bash
brench init ci github        # or gitlab, circleci, jenkins
```

writes a ready CI file for your project: it starts your service (replace the `TODO` line, or pass `--start "make run &"`), waits until it answers, runs `brench run` on `brench.yaml` (or the URL you give) with `--slo` and keeps the reports, JUnit included. `--gate` writes the GitHub pull-request gate described [below](#the-action-in-gate-mode). The sections below explain each piece; see [brench init ci](https://samanx10.github.io/brench/docs/cli.md#ci-files-brench-init-ci) for the flags.

## GitHub Action

The repository root is a composite action (`action.yml`). It downloads the brench release for the runner and checks it against the release's `checksums.txt` (while there is no release, or with `version: source`, it builds brench from the action's own checkout), runs your brench command, puts the Markdown summary in the job summary, uploads the JSON, Markdown and HTML reports as an artifact, and fails the job with brench's exit code.

```yaml
# .github/workflows/load.yml
name: load test
on: [push, pull_request]
permissions:
  contents: read
jobs:
  load:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v7
      - run: ./start-my-service.sh &          # your service on 127.0.0.1:8080
      - uses: samanx10/brench@main            # pin a release tag or commit SHA in real use
        with:
          args: run http://127.0.0.1:8080/api -c 20 -d 30s --warmup 5s
          slo: p99<250ms,error-rate<1%
          allow-private: "true"               # the service runs on loopback in the job
```

`args` is any brench command without the word `brench`: `run ...` (a URL or a flag first also means `run`), `ws ...`, `grpc ...`, `curl ... -- curl ...`, `vs URL_A URL_B ...` or `gate ...`. It is split on whitespace without shell quoting, so put headers and bodies in a config file and pass `config: bench.yaml` (alone it runs `brench run -f bench.yaml`). The action adds `--json`, `--md` (and `--html` for run, ws, grpc and curl) pointing into its output directory, so leave those out.

Command-mode inputs (the gate inputs are [below](#the-action-in-gate-mode)):

| Input | Default | Meaning |
|---|---|---|
| `args` | empty | The brench command line. Setting `args` or `config` selects command mode. |
| `config` | empty | Config file; adds `-f FILE`. |
| `slo` | empty | `--slo` checks (run, ws, grpc, curl). A miss exits 1. |
| `working-directory` | `.` | Where brench runs; relative paths resolve from here. |
| `allow-private` | `false` | `ALLOW_PRIVATE=true`, for a service on 127.0.0.1 in the job. |
| `comment-on-pr` | `false` | Post or update one PR comment with the summary (needs `pull-requests: write`). One comment per `cache-key`. |
| `upload-artifact` | `true` | Upload the reports with `actions/upload-artifact`. |
| `artifact-name` | `brench-results` | Artifact name; make it unique per job in a matrix. |
| `fail-on-regression` | `true` | Fail the job when brench exits 1 (missed SLO or assertion, baseline regression, gate failure). Usage errors (2) and failed runs (3) always fail it. |
| `version` | `latest` | `latest`: the release named by the `uses:` ref when that is a tag, else the newest release. `vX.Y.Z`: that release (`go install` when it has no archive). `source`: build from the action's checkout. |
| `token` | `github.token` | Only for the API call that finds the newest release (rate limit). |
| `go-version`, `setup-go` | empty, `true` | Go for building from source; set `setup-go: "false"` if the job already set up Go. |

Outputs: `exit-code`, `report-md`, `report-json`, `report-html`, `mode`, `version` (the downloaded release), and from `run`/`ws`/`grpc`/`curl`: `p50_ms`, `p95_ms`, `p99_ms`, `rps`, `error_rate` (percent), `slo_pass` (`true`, `false` or empty), `slo_aborted` (`true` when `--abort-on-fail` stopped the run, else empty), `checks_pass_rate` (percent of `--check` evaluations that passed, empty without checks) and `baseline_regressed`. Use them in later steps, for example `${{ steps.load.outputs.p99_ms }}`. `.github/workflows/action-test.yml` is a working example against brench's own test server.

## Automatic CI output

Inside GitHub Actions, `brench run`, `brench vs` and `brench gate` do this on their own, with or without the action:

- **Job summary.** The Markdown summary is appended to `$GITHUB_STEP_SUMMARY`. Not twice: when `--md` already points there, or stdout is redirected there (`--md - >> "$GITHUB_STEP_SUMMARY"`), brench leaves it alone. `--github-summary FILE` sends the summary to FILE instead, in any CI or locally.
- **Step outputs.** Key results go to `$GITHUB_OUTPUT`: `p50_ms`, `p95_ms`, `p99_ms`, `rps`, `error_rate` (percent of requests that failed), `requests`, `slo_pass`, `slo_aborted` (with `--abort-on-fail`), `checks_pass_rate` (with `--check`), `baseline_regressed` and `baseline_p99_change` (with `--baseline`), `result` (`pass` or `fail`) and `exit_code` for run; `gate_status` (`pass`, `fail`, `noisy`), `regressed`, `noisy` and `exit_code` for gate; `vs_winner` (`a`, `b` or `none`) and `vs_verdict` for vs. Give the step an `id` to read them.
- **Annotations.** `::error` lines for each missed SLO check, failed assertion, baseline regression and gate regression, `::warning` for critical findings of the insights engine (for example most requests failed) and a too-noisy gate, `::notice` for the vs verdict. They are printed on stderr, so `-o json > out.json` stays clean, and they only appear when `GITHUB_ACTIONS=true`.
- **Off switch.** `--no-ci-output` (run, vs, gate) or `BRENCH_CI_OUTPUT=off` in the environment turns all of it off.

```yaml
      - id: load
        run: brench run http://127.0.0.1:8080/api -d 30s --allow-private --slo 'p99<250ms'
      - run: echo "p99 was ${{ steps.load.outputs.p99_ms }} ms"
        if: always()
```

## Plain GitHub workflow

Without the action, install brench and run it; the exit code gates the job:

```yaml
# .github/workflows/bench.yml
jobs:
  bench:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v7
      - uses: actions/setup-go@v7
        with: { go-version: "1.27.5" }
      - run: go install github.com/samanx10/brench@latest
      - run: ./start-my-service.sh &        # your service on 127.0.0.1:8080
      - name: benchmark
        run: brench run -f bench.yaml --allow-private --junit brench.xml --json brench.json --html brench.html
      - uses: actions/upload-artifact@v7
        if: always()
        with: { name: brench, path: "brench.*" }
```

- The step fails with exit code 1 when an assertion, SLO check or baseline limit fails, 2 on a config mistake and 3 when the run itself failed.
- The job summary, step outputs and annotations come for free (see above). `--md FILE` also writes the summary to a file for a PR comment.
- `--junit` gives test-report tools one test case per run: a missed SLO or a baseline regression is a failure.
- `--json` keeps the full schema v2 report, which is also a baseline for the next run.

The service runs on loopback inside the job, so `--allow-private` (or `ALLOW_PRIVATE=true`) is needed.

## Baseline regression: brench run --baseline

Compare each run with a saved result and fail when it got worse:

```bash
brench run -f bench.yaml --baseline base.json --fail-on-regression p99:10%,rps:-5% --save-baseline base.json
```

Example output, under the usual report:

```
Baseline base.json (1 run, medium confidence), fail on p99:10%,rps:-5%
  p50 +4% vs baseline (not significant, p = 0.31): 4.10 ms, was 3.94 ms
  p95 +9% vs baseline (significant): 9.74 ms, was 8.94 ms
  p99 +12% vs baseline (significant): 13.9 ms, was 12.4 ms, REGRESSION (limit +10%)
  rps -2% vs baseline (not significant, p = 0.42): 851.0 req/s, was 868.5 req/s
  error rate +0.00 pp vs baseline (not significant, p = 1.0): 0.00%, was 0.00%
  result: REGRESSION, exit code 1
```

| Flag | Meaning |
|---|---|
| `--baseline FILE` | A result saved with `--save-baseline` or `--json`, or a `brench gate --save-baseline` file (several runs: their medians are used). A FILE that does not exist yet is a note, not an error, so the first run of a pipeline passes and saves one. |
| `--save-baseline FILE` | Save this run as the next baseline, after the comparison, so it can be the same file as `--baseline`. A failed run is not saved. |
| `--fail-on-regression LIMITS` | Exit 1 when a metric got worse by more than its limit. `10%` applies to p50, p95, p99 and rps; a list names metrics: `p99:10%,rps:-5%,error-rate:1`. Limits are the tolerated worsening (higher latency, lower throughput, more errors); the sign is optional. `error-rate` is in percentage points. Needs `--baseline`. |

How it decides, per metric (p50, p95, p99, rps, error rate):

- **The change** is from the whole-run numbers the report shows: this run's p99 against the baseline's p99.
- **Significance**, when both sides have at least 5 per-second windows with requests: a Mann–Whitney U test over the per-second values, Holm-adjusted across the five metrics, plus a bootstrap CI of the median per-second ratio (in the JSON). With fewer windows (runs under about 5 s) the change is shown without a test and labelled **low confidence**.
- **A regression** is a change worse than its limit that is significant, or that could not be tested. A significant change within the limits is reported as `worse` or `better` and does not fail.
- **Confidence is medium at best.** The baseline was measured at another time, maybe on another runner, and neighbouring seconds are correlated, so the test can call machine drift a change. For a pull request decision that holds up, use the [interleaved gate](#brench-gate). Keep the load identical between runs; brench notes when the baseline used different load.

The comparison is the additive `baseline` block of the JSON report ([schema](https://samanx10.github.io/brench/docs/reference/report-schema.md#baseline-comparison-baseline-in-a-run-result)), a section of the Markdown summary, a JUnit failure on a regression and a finding in "What this means".

### Keeping the baseline

- **Workflow artifact.** Save on the default branch, download the newest in later runs (with `actions/download-artifact` and a `run-id`, or `gh run download`). Artifacts expire (90 days by default).
- **Actions cache.** Simple and per branch scope; a cache restored with a prefix key falls back to the newest default-branch entry:

  ```yaml
      - uses: actions/cache/restore@v6
        with:
          path: base.json
          key: brench-base-${{ github.sha }}
          restore-keys: brench-base-
      - run: brench run -f bench.yaml --allow-private --baseline base.json --fail-on-regression p99:15% --save-baseline base.json
      - uses: actions/cache/save@v6
        if: github.ref == 'refs/heads/main'
        with:
          path: base.json
          key: brench-base-${{ github.sha }}
  ```

- **Committed file.** Check `bench/base.json` into the repository and refresh it on purpose (`--save-baseline bench/base.json` locally or in a release job). Reviewable, never expires, but recorded on one machine: compare on similar hardware.

## Trends across CI runs

A baseline answers "is this build slower than that one?". A history answers "has it been getting slower?" ([Trends](https://samanx10.github.io/brench/docs/trends.md)). `brench run --history FILE` adds each run to a history file (the format `brench serve` keeps, redacted the same way, written under the same lock) and reads it first, so a run that continues a worsening streak gets a `trend` finding in its report, job summary and annotations. `brench history trend --history FILE --latest -o md` writes the trend of the target just run as Markdown, and `brench report result.json --html report.html --history FILE` adds the finding to a report made later. Keep the file between workflow runs with the Actions cache: a new key per run (the cache is immutable), restored by prefix.

```yaml
      - uses: actions/cache/restore@v6
        with:
          path: bench-history.json
          key: brench-history-${{ github.run_id }}
          restore-keys: brench-history-
      - run: brench run -f bench.yaml --allow-private --history bench-history.json
      - run: brench history trend --history bench-history.json --latest -o md >> "$GITHUB_STEP_SUMMARY"
      - uses: actions/cache/save@v6
        if: github.ref == 'refs/heads/main'      # only the default branch adds to the history
        with:
          path: bench-history.json
          key: brench-history-${{ github.run_id }}
```

With the action, the `history` input does both steps in the middle: it adds `--history FILE` to `run`, `ws`, `grpc` and `curl`, and appends the trend of the target the step just ran (`--latest`) to the job summary, unless the run failed.

```yaml
      - uses: samanx10/brench@main
        with:
          args: run http://127.0.0.1:8080/health -c 10 -d 10s
          allow-private: "true"
          history: bench-history.json
```

Only runs with the same load shape are compared, so keep the load flags fixed; a changed load starts a new series (the old runs stay listed). Runs on shared runners are noisy: each step is tested over per-second windows (runs of 5 s or more), and a slowdown on one runner type is medium confidence. To gate a pull request, use `--baseline` or `brench gate`; the trend is for watching the default branch over weeks. Without a cache, `brench history trend --dir results/` reads a folder of saved `-o json` results (for example downloaded artifacts).

## GitLab CI

GitLab reads JUnit reports into the merge request and pipeline views. A missed SLO or a baseline regression is a failed test case there, and the job fails on the exit code:

```yaml
# .gitlab-ci.yml
load-test:
  image: buildpack-deps:bookworm-curl     # any image with sh, curl and tar
  variables:
    BRENCH_VERSION: v0.2.0                # or latest
  script:
    - curl -fsSL https://raw.githubusercontent.com/samanx10/brench/main/scripts/install.sh | sh -s -- --dir /usr/local/bin
    - ./start-my-service.sh &
    - brench run -f bench.yaml --allow-private --slo 'p99<250ms,error-rate<1%'
        --junit brench.xml --json brench.json --md brench.md --html brench.html
  artifacts:
    when: always
    paths: [brench.json, brench.md, brench.html]
    reports:
      junit: brench.xml
```

For a baseline, keep `brench.json` from the default branch (cache or `needs:` artifacts) and add `--baseline brench-base.json --fail-on-regression p99:10%`. GitLab has no job summary file; `--md` gives Markdown for a merge request note.

## Jenkins and other CI

Anything that runs a binary works: the exit code is the gate (0 pass, 1 a check failed, 2 usage error, 3 run failed) and `--junit` is the report.

```groovy
// Jenkinsfile
stage('load test') {
  steps {
    sh 'brench run -f bench.yaml --allow-private --junit brench.xml --json brench.json --html brench.html'
  }
  post {
    always {
      junit 'brench.xml'
      archiveArtifacts artifacts: 'brench.*'
    }
  }
}
```

Azure Pipelines (`PublishTestResults@2` with `testResultsFormat: JUnit`), CircleCI (`store_test_results`), Buildkite and TeamCity read the same file. Use `--github-summary FILE` to get the Markdown summary written to a file anywhere.

## brench gate

`brench gate` has two modes. **Interleaved** is the one to use whenever the job can build and start the base branch next to the pull request.

```bash
# Interleaved (recommended): base build on :8080, the pull request on :8081.
brench gate --baseline-target http://127.0.0.1:8080/api --rounds 8 --md comment.md \
  http://127.0.0.1:8081/api -c 10 -d 10s --warmup 2s --allow-private

# Sequential: on the default branch, run 5 times and save a baseline ...
brench gate -f bench.yaml --runs 5 --save-baseline base.json
# ... and on a pull request, run 5 times and compare with it.
brench gate --baseline base.json -f bench.yaml --runs 5 --md comment.md

# Or compare files you already have.
brench gate --baseline base.json --current cur.json
```

**Why interleaved.** CI machines drift: noisy neighbours, CPU steal and frequency scaling move numbers between jobs and within one job. A sequential gate compares numbers measured at different times, so drift looks exactly like a code change. On a busy laptop an *unchanged* pull request failed a sequential gate with p50 1.54x (p = 0.008) while a real 5 to 7 ms slowdown passed ([case study](https://samanx10.github.io/brench/docs/case-studies/is-it-faster.md)). Interleaved mode measures the base build and the pull request one right after the other in every round, alternating which goes first, so a slow stretch hits both sides and the per-round ratio cancels it.

How the decision is made, for each metric (p50, p95, p99, throughput and error rate):

- **Gated metrics.** Every metric is measured and reported, but only the gated ones can fail the gate: by default p50, throughput and error rate (`--metrics`; add `p95`, `p99` or use `all`). Testing several metrics at alpha 0.05 each gives an unchanged build several chances to fail, so the gated metrics' p-values are adjusted together with the **Holm–Bonferroni** correction and a gated metric is significant only when its *adjusted* p is below `--alpha`. A metric that is not gated shows as `not gated`; if it would have failed on its own, the report says so and prints the `--metrics` value that would gate it. Details: [docs/ci.md](https://samanx10.github.io/brench/docs/reference/ci.md).

- **Interleaved:** one value per round and side. An exact Wilcoxon signed-rank test on the paired per-round ratios decides whether there is a difference, and the median ratio with a bootstrap 95% confidence interval says how big. With n rounds the smallest possible p is 2/2^n, and under Holm the best of k gated metrics must beat alpha/k: with the default three gated metrics `--rounds` must be at least 7 (default 8); one metric needs 6, all five need 8. Default `--max-regression`: **10%**.
- **Sequential:** one value per run on each side, compared with a Mann–Whitney U test and a bootstrap confidence interval of the median ratio, as in [`brench vs`](https://samanx10.github.io/brench/docs/compare.md#reading-the-verdict). The report warns that the sides were measured at different times. Default `--max-regression`: **25%**, because drift adds to any real difference.
- A metric is a **regression** only when the difference is significant (the Holm-adjusted p is below `--alpha`) **and** worse than `--max-regression`. Error rate is judged in percentage points instead (`--max-error-increase`, default 1).
- **Too noisy to judge.** When nothing regressed but p50 scatters more than `--max-noise` (default 20%), the result is "too noisy to judge" rather than a pass, because a real regression could hide in the noise. It exits 0 with a warning, or 1 with `--fail-on-noise`. Longer or more rounds, `--warmup` or a quieter runner fix it.

| Flag | Default | Meaning |
|---|---|---|
| `--baseline-target URL` | | The base build's URL: selects interleaved mode. |
| `--current-target URL` | | The pull request's URL in interleaved mode (or give it as the URL argument). |
| `--rounds N` | 8 | Paired rounds in interleaved mode. Each round runs `-d` on each side. Minimum 7 with the default gated metrics (6 for one, 8 for five); fewer is refused. |
| `--baseline PATH` | | Baseline file on disk (sequential). Repeatable; a `brench run --json` result counts as one run. |
| `--baseline-url URL` | | Download the baseline over HTTP(S). |
| `--current PATH` | | Results to check, instead of running. Repeatable. |
| `--runs N` | 5 | How many runs to make (sequential). 5 is the minimum that can be significant with the default gated metrics. |
| `--save-baseline PATH` | | Run N times and write a baseline file. |
| `--max-regression X` | 10% interleaved, 25% sequential | Largest worsening that is tolerated even when significant: `0.1` or `10%`. |
| `--max-error-increase X` | 1 | Error-rate increase, in percentage points, that fails. |
| `--alpha X` | 0.05 | Significance level of the whole gate (after the Holm correction). |
| `--metrics LIST` | `p50,throughput,errorRate` | Metrics that can fail the gate: any of `p50`, `p95`, `p99`, `throughput`, `errorRate`, or `all`. Their p-values are Holm-adjusted together. |
| `--max-noise X` | 20% | Scatter of p50 (coefficient of variation) above which a pass becomes "too noisy to judge". |
| `--fail-on-noise` | off | Exit 1 when the result is too noisy to judge. |
| `--md PATH` | | PR comment: a table with ratio, CI, p, adjusted p and verdict per metric. `-` writes to stdout. |
| `--json PATH` | | The same as JSON. |
| `--ref S` | | Label stored in a saved baseline, for example a commit. |

Every other flag is a `brench run` flag (`-f bench.yaml`, a URL, `-c`, `--rate`, `--allow-private`, ...) and applies to each run or round.

Exit codes: **0** no regression (or too noisy to judge without `--fail-on-noise`), **1** regression (or too noisy with `--fail-on-noise`), **2** usage error (bad flags, missing baseline), **3** a run failed, **130** interrupted.

### Baseline file

A baseline is plain JSON: the baseline format version, when and for which ref it was made, and the full report of each run.

```json
{
  "schemaVersion": 1,
  "createdAt": "2026-12-23T10:00:00Z",
  "ref": "3f2c1ab",
  "runs": [ { "...": "a FinalResult (report schema v2), as written by --json" } ]
}
```

### How many runs or rounds?

Interleaved mode needs at least 7 rounds with the default gated metrics (8 is the default); more rounds give more power to see a small change. In sequential mode, with fewer than 3 runs per side there is not enough data and brench cannot call anything a regression. With the default three gated metrics, fewer than 5 runs per side can never reach the Holm threshold, so brench warns: use at least 5, ideally 6 to 8 runs per side (4 is enough with `--metrics p50`). Each run or round can be short (10 to 20 seconds).

## The action in gate mode

Without `args` or `config`, the [action](#github-action) runs `brench gate` on the `command` you give: it writes the result to the job summary, keeps one PR comment up to date (using the `gh` CLI) and fails the job on a regression. (`args: gate ...` in command mode also works, without the cached baseline and the gate comment.)

**Interleaved:** check out the base commit next to the pull request, start both builds, and point `baseline-target` at the base build. No cache is involved, and it works on the first pull request.

```yaml
# .github/workflows/perf.yml
name: perf
on:
  pull_request:
permissions:
  contents: read
  pull-requests: write      # to post the PR comment
jobs:
  gate:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v7
        with: { path: pr }
      - uses: actions/checkout@v7
        with: { ref: "${{ github.event.pull_request.base.sha }}", path: base }
      - run: |
          (cd base && ./start-my-service.sh --port 8080) &
          (cd pr && ./start-my-service.sh --port 8081) &
          sleep 2                                    # or poll a health URL
      - uses: samanx10/brench@main   # pin a release tag or commit SHA in real use
        with:
          baseline-target: http://127.0.0.1:8080/api
          command: http://127.0.0.1:8081/api -c 10 -d 10s --warmup 2s --allow-private
          rounds: "8"
```

**Sequential:** without `baseline-target`, the action saves a baseline in the Actions cache on pushes to the default branch and, on pull requests, restores the newest one and compares. Use it only when the base build cannot run in the pull request's job.

| Input | Default | Meaning |
|---|---|---|
| `command` | empty (required in gate modes) | `brench run` flags: a URL or `-f config.yaml` plus load flags. Split on whitespace without shell quoting, so put headers and bodies in a config file. |
| `baseline-target` | empty | The base build's URL. Setting it selects interleaved mode. |
| `rounds` | empty | Paired rounds (interleaved). Empty uses brench's default (8 with the default gated metrics). |
| `metrics` | empty | Metrics that can fail the gate, comma-separated; empty is `p50,throughput,errorRate`. |
| `runs` | `5` | Runs per side (sequential). |
| `max-regression` | empty | Relative change that fails. Empty: 10% interleaved, 25% sequential. |
| `max-noise` | empty | Noise limit; empty is 20%. |
| `fail-on-noise` | `false` | Fail the job when the result is too noisy to judge. |
| `max-error-increase` | `1` | Error-rate increase, in percentage points, that fails. |
| `alpha` | `0.05` | Significance level of the whole gate (Holm-adjusted). |
| `mode` | `auto` | `auto`: command when `args` or `config` is set; interleaved when `baseline-target` is set; otherwise save on pushes to the default branch and gate everything else. Or force `command`, `interleaved`, `save` or `gate`. |
| `cache-key` | `default` | Name of this benchmark, so several sequential gates in one repo keep separate baselines. |
| `comment` | `true` | Post or update one PR comment (needs `pull-requests: write`). |
| `fail-on-regression` | `true` | Fail the job on a regression. |
| `github-token` | `github.token` | Token for the PR comment. |
| `version`, `go-version`, `setup-go`, `token` | | As in [command mode](#github-action). |
| `allow-private`, `working-directory`, `upload-artifact`, `artifact-name` | | As in command mode; the artifact holds `gate.md` and `gate.json`. |

Outputs: `regressed`, `noisy`, `status` (`pass`, `fail` or `noisy`), `exit-code` (0, 1, 2 or 3), `report-md`, `report-json`, `version` and `mode` (`interleaved`, `save` or `gate`). A full interleaved example lives in `.github/workflows/brench-gate-example.yml`; [docs/ci.md](https://samanx10.github.io/brench/docs/reference/ci.md) has more notes (first run, cache keys, forks, comment author). Pin the action to a tag or commit SHA, not `main`, so a new brench release cannot change your gate without a pull request.

### Without the action

The sequential flow with only brench and standard actions:

```yaml
name: brench gate
on:
  push:
    branches: [main]
  pull_request:
permissions:
  contents: read
  pull-requests: write
jobs:
  gate:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v7
      - uses: actions/setup-go@v7
        with: { go-version: "1.27.5" }
      - run: go install github.com/samanx10/brench@latest
      - run: ./start-my-service.sh &        # your service on 127.0.0.1:8080

      - name: restore baseline
        if: github.event_name == 'pull_request'
        uses: actions/cache/restore@v6
        with:
          path: base.json
          key: brench-baseline-${{ github.event.repository.default_branch }}-${{ github.event.pull_request.base.sha }}
          restore-keys: brench-baseline-${{ github.event.repository.default_branch }}-

      - name: save a new baseline (default branch)
        if: github.event_name == 'push'
        run: ALLOW_PRIVATE=true brench gate -f bench.yaml --runs 5 --save-baseline base.json
      - if: github.event_name == 'push'
        uses: actions/cache/save@v6
        with:
          path: base.json
          key: brench-baseline-${{ github.event.repository.default_branch }}-${{ github.sha }}

      - name: gate (pull request)
        if: github.event_name == 'pull_request'
        env:
          GH_TOKEN: ${{ github.token }}
        run: |
          set +e
          ALLOW_PRIVATE=true brench gate -f bench.yaml --runs 5 --save-baseline cur.json || exit 3
          brench gate --baseline base.json --current cur.json --md comment.md
          code=$?
          gh pr comment ${{ github.event.pull_request.number }} --edit-last --body-file comment.md \
            || gh pr comment ${{ github.event.pull_request.number }} --body-file comment.md
          exit $code
```

`ALLOW_PRIVATE=true` is the environment form of `--allow-private`, needed because the service runs on loopback in the job.

## Keeping CI numbers honest

- **Measure both sides in the same job.** Interleaved mode does this for you. A sequential baseline from a fast runner against a PR on a slow one is a hardware comparison; rebuild the baseline when runner types change.
- **Repeat, do not tighten.** Five short runs and a statistical test beat one long run against a tight threshold.
- **Benchmark on loopback** inside the job, so internet latency does not join the measurement.
- **Look at the comment, not only the exit code.** The table shows the ratio and its interval; a wide interval means the runner was noisy.
