# Performance gates in CI

`brench gate` fails a build when the code got measurably slower. It compares several runs of the current build against several runs of a baseline and fails only when the difference is **statistically significant and bigger than a threshold**. One noisy run on a shared CI machine does not fail a pull request; a real 20% slowdown does.

## How the decision is made

For each metric (p50, p95, p99, throughput, error rate) brench takes one value per run, so 5 baseline runs and 5 current runs give 5 + 5 values.

- **Test:** two-sided Mann–Whitney U on the per-run values (no assumption that they are normally distributed).
- **Size:** median of current / median of baseline, with a bootstrap 95% confidence interval.
- **Regression** when p < `--alpha` (default 0.05) **and** the ratio is worse than `--max-regression` (default 10%). For throughput, worse means lower.
- **Error rate** is judged in percentage points (`--max-error-increase`, default 1), because a ratio of zero errors means nothing.
- Fewer than 3 runs on a side: the metric is reported as "too few runs" and never fails. With 3 runs per side no difference can reach p < 0.05 at all, so brench warns; **use at least 4, ideally 5–7 runs**.

The baseline and the current runs should measure the same thing (same URL, load and duration, same runner type). brench warns when the configurations differ.

Run-to-run noise on hosted runners is real: CPU steal, noisy neighbours and frequency scaling all move numbers between jobs. The significance test absorbs noise *within* each side; it cannot fix a baseline measured on a different class of machine. If your gate flaps, raise `--runs`, raise `--duration`, add `--warmup`, or use a self-hosted runner.

## Locally

```bash
# Save a baseline: 5 runs of the same benchmark.
brench gate --save-baseline base.json --runs 5 \
  http://127.0.0.1:8080/api -c 10 -d 10s --warmup 2s --allow-private

# Later: run 5 more times and compare. Exit 1 on regression.
brench gate --baseline base.json --runs 5 --md comment.md \
  http://127.0.0.1:8080/api -c 10 -d 10s --warmup 2s --allow-private

# Or compare files you already have (baseline files or `brench run --json` results).
brench gate --baseline base.json --current cur.json
brench gate --baseline-url https://example.com/perf/base.json --current cur.json
```

Every flag that is not a gate flag is a normal `brench run` flag; `-f config.yaml` works too. `brench help gate` lists the gate flags.

| Flag | Default | Meaning |
|---|---|---|
| `--baseline PATH` | | Baseline file; repeatable. A `brench run --json` result counts as one run. |
| `--baseline-url URL` | | Download the baseline over HTTP(S). |
| `--current PATH` | | Current runs from files instead of running; repeatable. |
| `--runs N` | 5 | Runs to make when benchmarking. |
| `--save-baseline PATH` | | Run N times and write a baseline file. |
| `--max-regression F` | 10% | Relative change that fails (`0.1` or `10%`). |
| `--max-error-increase F` | 1 | Error-rate increase in percentage points that fails. |
| `--alpha F` | 0.05 | Significance level. |
| `--md PATH`, `--json PATH` | | PR-comment Markdown / machine-readable report (`-` for stdout). |
| `--ref S` | | Label stored in a saved baseline. |

Exit codes: **0** no regression, **1** regression, **2** usage error (bad flags, missing baseline), **3** a run failed, **130** Ctrl-C.

Baseline file format:

```json
{
  "schemaVersion": 1,
  "createdAt": "2026-12-23T10:00:00Z",
  "ref": "3f2c1ab",
  "runs": [ { "schemaVersion": 2, "latency": { "p50": 4.1, "p99": 9.8 }, "throughput": 2410.5, "...": "a full brench run --json result per run" } ]
}
```

## GitHub Actions

The repository root is a composite action. On pushes to the default branch it saves a baseline in the Actions cache; on pull requests it restores the newest baseline, runs the same benchmark, writes the result to the job summary, keeps **one** PR comment up to date (found by a hidden `<!-- brench-gate -->` marker) and fails the job on a regression.

Copy this into `.github/workflows/perf.yml` and change the "Start" step and the `command`:

```yaml
name: perf

on:
  push:
    branches: [main]
  pull_request:

permissions:
  contents: read
  pull-requests: write # lets the action post and update its PR comment

concurrency:
  group: perf-${{ github.ref }}
  cancel-in-progress: true

jobs:
  gate:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4

      - name: Start the app
        run: |
          # build and start your server in the background, listening on 127.0.0.1
          ./scripts/start-server.sh &
          for i in $(seq 1 50); do
            curl -fsS http://127.0.0.1:8080/health >/dev/null && exit 0
            sleep 0.2
          done
          echo "server did not start"; exit 1

      - uses: samanx10/brench@main # pin a release tag or commit SHA in real use
        with:
          command: http://127.0.0.1:8080/api/items -c 10 -d 10s --warmup 2s --allow-private
          runs: "5"
          max-regression: 10%
```

`--allow-private` is needed because the app listens on loopback; brench blocks private addresses otherwise.

### Inputs

| Input | Default | Meaning |
|---|---|---|
| `command` | required | `brench run` flags: URL or `-f config.yaml` plus load flags. Split on whitespace without shell quoting, so put headers and bodies in a config file. |
| `runs` | `5` | Runs per side. |
| `max-regression` | `10%` | Relative change that fails. |
| `max-error-increase` | `1` | Error-rate increase in percentage points that fails. |
| `alpha` | `0.05` | Significance level. |
| `mode` | `auto` | `auto`: save on non-PR events on the default branch, gate otherwise. Or force `save` / `gate`. |
| `cache-key` | `default` | Separate baselines for several gates in one repo. |
| `comment` | `true` | Post/update the PR comment. |
| `fail-on-regression` | `true` | Fail the job on a regression (set `false` to only report). |
| `github-token` | `github.token` | Token for the comment. |
| `version` | empty | `go install github.com/samanx10/brench@<version>`. Empty builds brench from the action checkout, i.e. exactly the ref in `uses:`. |
| `go-version` | empty | Go for the build; empty uses brench's `go.mod`. |
| `setup-go` | `true` | Set `false` if the job already set up Go. |

### Outputs

`regressed` (`true`/`false`), `exit-code` (0/1/2/3), `report-md` and `report-json` (file paths), `mode` (`save`/`gate`).

### Notes

- **First run:** a pull request opened before the default branch has a baseline gets a "no baseline" notice and passes. Push to the default branch (or run the workflow there) once.
- **Cache:** baselines are stored under `brench-baseline-<os>-<cache-key>-<sha>`; pull requests restore the newest key with that prefix from the default branch. Caches expire after 7 days without use, after which the next default-branch push saves a new one.
- **Forks:** pull requests from forks get a read-only token, so the comment cannot be posted; the action warns and the result is still in the job summary and the exit status.
- **Comment author:** the action edits only comments by `github-actions[bot]` that start with the marker. If you pass a personal or app token, set `COMMENT_AUTHOR` in the step's `env` to that login.
- **Runners:** written for `ubuntu-latest` (bash, gh and Go available). macOS runners should work; Windows runners are not supported.

### Without the action

```yaml
      - run: go install github.com/samanx10/brench@main
      - uses: actions/cache/restore@v4
        with: { path: perf, key: perf-${{ github.sha }}, restore-keys: perf- }
      - run: brench gate --baseline perf/baseline.json --runs 5 --md gate.md http://127.0.0.1:8080/ -d 10s --allow-private
```

The same works in any CI: save a baseline file on the main branch as an artifact, download it in the pipeline under test, run `brench gate`, and use the exit code.
