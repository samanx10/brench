# CI gate

Fail a pull request when performance really got worse, not when the CI machine had a noisy minute. Two approaches: plain assertions on one run, or `brench gate` against a baseline.

## Two approaches

- **Assertions.** Put limits such as `maxP99Ms: 250` in a config and let the exit code fail the job. Simple, and good for hard limits ("never above 250 ms"). On shared CI machines a tight limit will flake.
- **`brench gate`.** Run the benchmark several times, compare those runs with a saved baseline using a statistical test, and fail only on a significant regression larger than `--max-regression`. Good for "did this pull request make it slower?".

## Assertions, JUnit and Markdown

Start the service in the job, benchmark it, and let the exit code gate the build:

```yaml
# .github/workflows/bench.yml
jobs:
  bench:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
      - uses: actions/setup-go@v5
        with: { go-version: "1.27.5" }
      - run: go install github.com/samanx10/brench@latest
      - run: ./start-my-service.sh &        # your service on 127.0.0.1:8080
      - name: benchmark
        run: |
          brench run -f bench.yaml --allow-private \
            --junit brench.xml --json brench.json --md - >> "$GITHUB_STEP_SUMMARY"
      - uses: actions/upload-artifact@v4
        if: always()
        with: { name: brench, path: "brench.*" }
```

- The step fails with exit code 1 when an assertion fails, 2 on a config mistake and 3 when the run itself failed.
- `--md -` writes a Markdown summary (headline table, coordinated-omission note, assertions, folded details) to stdout for the job summary or a PR comment. The full terminal report still appears in the log, on stderr.
- `--junit` gives test-report tools one test case per run.
- `--json` keeps the full schema v2 report for later.

The service runs on loopback inside the job, so `--allow-private` is needed.

## brench gate

```bash
# On the default branch: run 5 times and save a baseline.
brench gate -f bench.yaml --runs 5 --save-baseline base.json

# On a pull request: run 5 times and compare with the baseline.
brench gate --baseline base.json -f bench.yaml --runs 5 --md comment.md
brench gate --baseline-url "$BASELINE_URL" -f bench.yaml --runs 5 --md comment.md

# Or compare two files you already have.
brench gate -f bench.yaml --runs 5 --save-baseline cur.json
brench gate --baseline base.json --current cur.json
```

For each metric (p50, p95, p99, throughput and error rate) brench takes one value per run on each side and compares the two sets with `stats.Compare`: a Mann–Whitney U test plus a bootstrap confidence interval of the median ratio, as in [`brench vs`](compare.md#reading-the-verdict). A metric is a **regression** only when the difference is significant **and** worse by more than `--max-regression` (default 10%). Error rate is judged in percentage points instead (`--max-error-increase`, default 1).

| Flag | Default | Meaning |
|---|---|---|
| `--baseline PATH` | | Baseline file on disk. Repeatable; a `brench run --json` result counts as one run. |
| `--baseline-url URL` | | Download the baseline over HTTP(S). |
| `--current PATH` | | Results to check, instead of running. Repeatable. |
| `--runs N` | 5 | How many runs to make. |
| `--save-baseline PATH` | | Run N times and write a baseline file. |
| `--max-regression X` | 10% | Largest worsening that is tolerated even when significant: `0.1` or `10%`. |
| `--max-error-increase X` | 1 | Error-rate increase, in percentage points, that fails. |
| `--alpha X` | 0.05 | Significance level. |
| `--md PATH` | | PR comment: a table with ratio, CI, p and verdict per metric. `-` writes to stdout. |
| `--json PATH` | | The same as JSON. |
| `--ref S` | | Label stored in a saved baseline, for example a commit. |

Every other flag is a `brench run` flag (`-f bench.yaml`, a URL, `-c`, `--rate`, `--allow-private`, ...) and applies to each run.

Exit codes: **0** no regression, **1** regression, **2** usage error (bad flags, missing baseline), **3** a run failed.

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

### How many runs?

With fewer than 3 runs per side there is not enough data and brench cannot call anything a regression. With 3 per side the smallest possible p-value is 0.1, so brench warns. Use at least 4, ideally 5 to 7 runs per side; each run can be short (10 to 20 seconds).

## GitHub Action

The repository root is a composite action (`action.yml`). It builds brench from the action's own ref (or `go install`s the `version` you give), saves a baseline in the Actions cache on pushes to the default branch, and on pull requests restores the newest baseline, runs the same benchmark, writes the result to the job summary, posts or updates one PR comment (using the `gh` CLI) and fails the job on a regression.

```yaml
# .github/workflows/brench-gate.yml
name: brench gate
on:
  push:
    branches: [main]
  pull_request:
permissions:
  contents: read
  pull-requests: write      # to post the PR comment
jobs:
  gate:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
      - run: ./start-my-service.sh &
      - uses: samanx10/brench@main   # pin a release tag or commit SHA in real use
        with:
          command: http://127.0.0.1:8080/api -c 10 -d 10s --warmup 2s --allow-private
          runs: "5"
          max-regression: 10%
```

| Input | Default | Meaning |
|---|---|---|
| `command` | required | `brench run` flags: a URL or `-f config.yaml` plus load flags. Split on whitespace without shell quoting, so put headers and bodies in a config file. |
| `runs` | `5` | Runs per side. |
| `max-regression` | `10%` | Relative change that fails: `0.1` or `10%`. |
| `max-error-increase` | `1` | Error-rate increase, in percentage points, that fails. |
| `alpha` | `0.05` | Significance level. |
| `mode` | `auto` | `auto` saves a baseline on pushes to the default branch and gates everything else; or force `save` or `gate`. |
| `cache-key` | `default` | Name of this benchmark, so several gates in one repo keep separate baselines. |
| `comment` | `true` | Post or update one PR comment (needs `pull-requests: write`). |
| `fail-on-regression` | `true` | Fail the job on a regression. |
| `github-token` | `github.token` | Token for the PR comment. |
| `version` | empty | brench version to `go install`. Empty builds brench from the action's checkout, exactly the ref in `uses:`. |
| `go-version` | empty | Go version for the build; empty uses brench's `go.mod`. |
| `setup-go` | `true` | Set `false` if the job already installed Go. |

Outputs: `regressed`, `exit-code` (0, 1, 2 or 3), `report-md`, `report-json` (gate mode only) and `mode` (`save` or `gate`). Baselines are cached under `brench-baseline-<os>-<cache-key>-<sha>`. A full example lives in `.github/workflows/brench-gate-example.yml`; [docs/ci.md](../ci.md) has more notes (first run, forks, comment author). Pin the action to a tag or commit SHA, not `main`, so a new brench release cannot change your gate without a pull request.

### Without the action

The same flow with only brench and standard actions:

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
      - uses: actions/checkout@v4
      - uses: actions/setup-go@v5
        with: { go-version: "1.27.5" }
      - run: go install github.com/samanx10/brench@latest
      - run: ./start-my-service.sh &        # your service on 127.0.0.1:8080

      - name: restore baseline
        if: github.event_name == 'pull_request'
        uses: actions/cache/restore@v4
        with:
          path: base.json
          key: brench-baseline-${{ github.event.repository.default_branch }}-${{ github.event.pull_request.base.sha }}
          restore-keys: brench-baseline-${{ github.event.repository.default_branch }}-

      - name: save a new baseline (default branch)
        if: github.event_name == 'push'
        run: ALLOW_PRIVATE=true brench gate -f bench.yaml --runs 5 --save-baseline base.json
      - if: github.event_name == 'push'
        uses: actions/cache/save@v4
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

- **Same machine for both sides.** A baseline from a fast runner against a PR on a slow one is a hardware comparison. Rebuild the baseline when runner types change.
- **Repeat, do not tighten.** Five short runs and a statistical test beat one long run against a tight threshold.
- **Benchmark on loopback** inside the job, so internet latency does not join the measurement.
- **Look at the comment, not only the exit code.** The table shows the ratio and its interval; a wide interval means the runner was noisy.
