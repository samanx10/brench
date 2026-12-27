# Performance gates in CI

`brench gate` fails a build when the code got measurably slower. It fails only when the difference is **statistically significant and bigger than a threshold**, so one noisy run on a shared CI machine does not fail a pull request; a real 20% slowdown does.

There are two ways to get the numbers it compares, and they are not equally trustworthy:

| Mode | How | Use it when |
|---|---|---|
| **Interleaved** (recommended) | `--baseline-target URL`: the job starts the base build and the PR build side by side, and brench measures them in alternating rounds, like `brench vs`. | Always, if you can build and start the base branch in the same job. |
| Sequential | `--baseline FILE` (a baseline saved earlier, for example on the default branch) or `--current FILE`. | You cannot run the base build in the PR job. |

**Why interleaved.** Hosted runners drift: CPU steal, noisy neighbours and frequency scaling move numbers between jobs and within one job. In a sequential gate the baseline and the PR were measured at different times, so drift is indistinguishable from a code change. We have seen an *unchanged* PR fail a sequential gate with p50 1.54x (p = 0.008) on a busy machine, and a real 5 ms to 7 ms slowdown pass. No threshold fixes drift of 50%: it only trades false failures for missed regressions. Interleaving runs baseline and current one right after the other in every round (order alternating: baseline, current, then current, baseline), so a slow stretch slows both sides of the rounds it hits, and the per-round ratio current/baseline cancels it.

## How the decision is made

For each metric (p50, p95, p99, throughput, error rate) brench takes one value per run (sequential) or per round and side (interleaved). Every metric is reported; only the **gated** metrics can fail the gate.

**Gated metrics and the multiple-comparison correction.** Testing five metrics at alpha 0.05 each gives an unchanged build five chances to fail: in a simulation of unchanged builds with realistic scatter (p50 and throughput 4%, p95 10%, p99 30% per run) the uncorrected gate false-failed 7–9% of the time instead of 5%. brench therefore:

- gates on **p50, throughput and errorRate by default** (`--metrics`, for example `--metrics p50,p99,throughput` or `--metrics all`). p95 and p99 are still measured and shown, marked "not gated"; if one of them would have failed on its own the report says so and gives the `--metrics` flag that would gate on it;
- adjusts the p-values of the gated metrics together with the **Holm–Bonferroni** correction: sort the k p-values, multiply the smallest by k, the next by k−1 and so on, and keep them monotone. A gated metric is significant when its adjusted p < `--alpha`. This keeps the chance that an unchanged build fails at most alpha whatever the correlation between the metrics. The same simulation gives a false-fail rate of 0.4–1.8% (alpha 0.05) with the correction in both modes, and a 20% slowdown is still caught in 100% of 500 comparisons. The test is `internal/gate/sim_test.go`.

The report shows both: `p` is each metric's own test, `adjustedP` (JSON), "Adjusted p" (Markdown) and the `p*` column (terminal) are what the gate decided on.

**Interleaved** (`--baseline-target`, `--rounds N`, default 8 with the default metrics):

- **Test:** exact two-sided Wilcoxon signed-rank test on the paired per-round differences, on a log scale (log of current/baseline). Pairing is what cancels drift; an unpaired test would only spread the drift over both samples.
- **Size:** median of the per-round ratios current/baseline, with a bootstrap 95% confidence interval.
- **Minimum:** with n pairs the smallest possible p is 2/2^n, and under Holm the most significant of k gated metrics must beat alpha/k. With the default three metrics that is 0.0167, so at least 7 rounds are needed (2/128 = 0.016) and the default is 8, which still detects a regression when one round goes the other way. One gated metric needs 6 (default 7); all five need 8 (default 9). brench refuses `--rounds` below the minimum. More rounds give more power; each round runs `--duration` on each side (default 10s), plus `--warmup` once per side.
- **Default `--max-regression`: 10%.**

**Sequential** (`--baseline` / `--baseline-url` / `--current`):

- **Test:** two-sided Mann–Whitney U on the per-run values (no assumption that they are normally distributed).
- **Size:** median of current / median of baseline, with a bootstrap 95% confidence interval.
- Fewer than 3 runs on a side: the metric is reported as "too few runs" and never fails. With the default three gated metrics, fewer than 5 runs per side can never reach the Holm threshold, so brench warns; **use at least 5, ideally 6–8 runs** (4 is enough with `--metrics p50`).
- **Default `--max-regression`: 25%**, because drift between the two measurement times adds to any real difference. The report always carries a warning that the sides were measured at different times.

**Both modes:**

- **Regression** when a gated metric's adjusted p < `--alpha` (default 0.05) **and** the ratio is worse than `--max-regression`. For throughput, worse means lower.
- **Error rate** is judged in percentage points (`--max-error-increase`, default 1), because a ratio of zero errors means nothing. Interleaved mode tests the paired per-round differences.
- **Too noisy to judge.** If nothing regressed but p50 scatters more than `--max-noise` (default 20%, a coefficient of variation), the result is "too noisy to judge" rather than a pass: a real regression could be hiding in the noise. Interleaved mode measures the scatter of the per-round ratios, which stays low under drift; sequential mode uses the larger of the two sides' per-run scatter. The exit code is 0 with a warning, or 1 with `--fail-on-noise`. Fix it with longer rounds, more rounds, `--warmup`, or a quieter runner.

The baseline and the current runs should measure the same thing (same URL path, load and duration, same runner type). In sequential mode brench warns when the configurations differ.

## Locally

```bash
# Interleaved (recommended): base build on :8080, your build on :8081.
brench gate --baseline-target http://127.0.0.1:8080/api --rounds 8 --md comment.md \
  http://127.0.0.1:8081/api -c 10 -d 10s --warmup 2s --allow-private

# Sequential: save a baseline: 5 runs of the same benchmark.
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
| `--baseline-target URL` | | Baseline build's URL: interleaved mode. |
| `--current-target URL` | | Current build's URL in interleaved mode (or give it as the URL argument). |
| `--rounds N` | 8 | Paired rounds in interleaved mode. Default and minimum depend on the gated metrics: 8 / 7 for the default three, 7 / 6 for one, 9 / 8 for all five. Each round lasts `--duration` per side. |
| `--metrics LIST` | `p50,throughput,errorRate` | Metrics that can fail the gate: any of `p50`, `p95`, `p99`, `throughput`, `errorRate`, or `all`. Their p-values are Holm-adjusted together. |
| `--baseline PATH` | | Baseline file; repeatable. A `brench run --json` result counts as one run. |
| `--baseline-url URL` | | Download the baseline over HTTP(S). |
| `--current PATH` | | Current runs from files instead of running; repeatable. |
| `--runs N` | 5 | Runs to make when benchmarking (sequential mode). |
| `--save-baseline PATH` | | Run N times and write a baseline file. |
| `--max-regression F` | 10% interleaved, 25% sequential | Relative change that fails (`0.1` or `10%`). |
| `--max-error-increase F` | 1 | Error-rate increase in percentage points that fails. |
| `--alpha F` | 0.05 | Significance level of the whole gate (after the Holm correction). |
| `--max-noise F` | 20% | Noise limit (coefficient of variation of p50) above which a pass becomes "too noisy to judge". |
| `--fail-on-noise` | off | Exit 1 when the result is too noisy to judge. |
| `--md PATH`, `--json PATH` | | PR-comment Markdown / machine-readable report (`-` for stdout). |
| `--ref S` | | Label stored in a saved baseline. |

Exit codes: **0** no regression (or too noisy to judge without `--fail-on-noise`), **1** regression (or too noisy with `--fail-on-noise`), **2** usage error (bad flags, missing baseline), **3** a run failed, **130** Ctrl-C.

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

The repository root is a composite action. It writes the result to the job summary, keeps **one** PR comment up to date (found by a hidden `<!-- brench-gate -->` marker) and fails the job on a regression.

### Interleaved (recommended): base build and PR build side by side

Check out the base commit next to the PR, build and start both, and point `baseline-target` at the base build. No cache is involved and the gate works on the first pull request. Copy this into `.github/workflows/perf.yml` and change the build/start commands and the URLs:

```yaml
name: perf

on:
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
      - uses: actions/checkout@v7
        with:
          path: pr
      - uses: actions/checkout@v7
        with:
          ref: ${{ github.event.pull_request.base.sha }}
          path: base

      - name: Build and start both builds
        run: |
          # build and start each checkout in the background on its own port
          (cd base && ./scripts/start-server.sh --port 8080) &
          (cd pr && ./scripts/start-server.sh --port 8081) &
          for port in 8080 8081; do
            ok=
            for i in $(seq 1 50); do
              curl -fsS "http://127.0.0.1:$port/health" >/dev/null && { ok=1; break; }
              sleep 0.2
            done
            [ -n "$ok" ] || { echo "server on $port did not start"; exit 1; }
          done

      - uses: samanx10/brench@main # pin a release tag or commit SHA in real use
        with:
          baseline-target: http://127.0.0.1:8080/api/items
          command: http://127.0.0.1:8081/api/items -c 10 -d 10s --warmup 2s --allow-private
          rounds: "8"
```

Both servers share the runner, so give them the same resources (same build flags, same database seed) and make sure one does not starve the other: brench only loads one at a time, but a background job in one server still steals CPU from the other. This repository's own [example workflow](https://github.com/samanx10/brench/blob/main/.github/workflows/brench-gate-example.yml) does exactly this with `scripts/target`.

### Sequential: cached baseline from the default branch

If you cannot run the base build in the PR job, the action can save a baseline in the Actions cache on pushes to the default branch and, on pull requests, restore the newest one and compare. This carries runner drift between the two jobs (see above), so the default threshold is 25%.

```yaml
name: perf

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

      - name: Start the app
        run: |
          ./scripts/start-server.sh &
          for i in $(seq 1 50); do
            curl -fsS http://127.0.0.1:8080/health >/dev/null && exit 0
            sleep 0.2
          done
          echo "server did not start"; exit 1

      - uses: samanx10/brench@main
        with:
          command: http://127.0.0.1:8080/api/items -c 10 -d 10s --warmup 2s --allow-private
          runs: "5"
```

`--allow-private` is needed because the app listens on loopback; brench blocks private addresses otherwise.

### Inputs

| Input | Default | Meaning |
|---|---|---|
| `command` | empty (required in gate modes) | `brench run` flags: URL or `-f config.yaml` plus load flags. Split on whitespace without shell quoting, so put headers and bodies in a config file. |
| `baseline-target` | empty | Baseline build's URL. Setting it selects interleaved mode. |
| `rounds` | empty | Paired rounds (interleaved). Empty uses brench's default (8 with the default metrics). |
| `metrics` | empty | Metrics that can fail the gate (`--metrics`). Empty: p50, throughput, errorRate. |
| `runs` | `5` | Runs per side (sequential). |
| `max-regression` | empty | Relative change that fails. Empty: 10% interleaved, 25% sequential. |
| `max-noise` | empty | Noise limit; empty is 20%. |
| `fail-on-noise` | `false` | Fail the job when the result is too noisy to judge. |
| `max-error-increase` | `1` | Error-rate increase in percentage points that fails. |
| `alpha` | `0.05` | Significance level of the whole gate (Holm-adjusted). |
| `mode` | `auto` | `auto`: interleaved when `baseline-target` is set; otherwise save on non-PR events on the default branch and gate otherwise. Or force `interleaved` / `save` / `gate`. |
| `cache-key` | `default` | Separate baselines for several gates in one repo. |
| `comment` | `true` | Post/update the PR comment. |
| `fail-on-regression` | `true` | Fail the job on a regression (set `false` to only report). |
| `github-token` | `github.token` | Token for the comment. |
| `version` | `latest` | `latest`: the release named by the `uses:` ref when that is a tag, else the newest release, checked against its `checksums.txt`; with no release, brench is built from the action checkout (exactly the ref in `uses:`). `vX.Y.Z`: that release (`go install` when it has no archive). `source`: always build from the checkout. |
| `go-version` | empty | Go for the build; empty uses brench's `go.mod`. |
| `setup-go` | `true` | Set `false` if the job already set up Go. |

### Outputs

`regressed` (`true`/`false`), `noisy` (`true`/`false`), `status` (`pass`/`fail`/`noisy`), `exit-code` (0/1/2/3), `report-md` and `report-json` (file paths), `mode` (`interleaved`/`save`/`gate`).

### Notes

- **First run (sequential only):** a pull request opened before the default branch has a baseline gets a "no baseline" notice and passes. Push to the default branch (or run the workflow there) once.
- **Cache (sequential only):** baselines are stored under `brench-baseline-<os>-<cache-key>-<sha>`; pull requests restore the newest key with that prefix from the default branch. Caches expire after 7 days without use, after which the next default-branch push saves a new one.
- **Forks:** pull requests from forks get a read-only token, so the comment cannot be posted; the action warns and the result is still in the job summary and the exit status.
- **Comment author:** the action edits only comments by `github-actions[bot]` that start with the marker. If you pass a personal or app token, set `COMMENT_AUTHOR` in the step's `env` to that login.
- **Runners:** written for `ubuntu-latest` (bash, gh and Go available). macOS runners should work; Windows runners are not supported.

### Without the action

```yaml
      - run: go install github.com/samanx10/brench@main
      - uses: actions/cache/restore@v6
        with: { path: perf, key: perf-${{ github.sha }}, restore-keys: perf- }
      - run: brench gate --baseline perf/baseline.json --runs 5 --md gate.md http://127.0.0.1:8080/ -d 10s --allow-private
```

The same works in any CI: save a baseline file on the main branch as an artifact, download it in the pipeline under test, run `brench gate`, and use the exit code.
