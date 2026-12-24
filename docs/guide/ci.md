# CI gate

Fail a pull request when performance really got worse, not when the CI machine had a noisy minute. Two approaches: plain assertions on one run, or `brench gate`, which compares the pull request with the base build.

## Two approaches

- **Assertions.** Put limits such as `maxP99Ms: 250` in a config and let the exit code fail the job. Simple, and good for hard limits ("never above 250 ms"). On shared CI machines a tight limit will flake.
- **`brench gate`.** Measure the base build and the pull request in alternating rounds (or against a saved baseline), compare them with a statistical test, and fail only on a significant regression larger than `--max-regression`. Good for "did this pull request make it slower?".

## Assertions, JUnit and Markdown

Start the service in the job, benchmark it, and let the exit code gate the build:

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
        run: |
          brench run -f bench.yaml --allow-private \
            --junit brench.xml --json brench.json --md - >> "$GITHUB_STEP_SUMMARY"
      - uses: actions/upload-artifact@v7
        if: always()
        with: { name: brench, path: "brench.*" }
```

- The step fails with exit code 1 when an assertion fails, 2 on a config mistake and 3 when the run itself failed.
- `--md -` writes a Markdown summary (headline table, coordinated-omission note, assertions, folded details) to stdout for the job summary or a PR comment. The full terminal report still appears in the log, on stderr.
- `--junit` gives test-report tools one test case per run.
- `--json` keeps the full schema v2 report for later.

The service runs on loopback inside the job, so `--allow-private` is needed.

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

**Why interleaved.** CI machines drift: noisy neighbours, CPU steal and frequency scaling move numbers between jobs and within one job. A sequential gate compares numbers measured at different times, so drift looks exactly like a code change. On a busy laptop an *unchanged* pull request failed a sequential gate with p50 1.54x (p = 0.008) while a real 5 to 7 ms slowdown passed ([case study](../case-studies/is-it-actually-faster.md)). Interleaved mode measures the base build and the pull request one right after the other in every round, alternating which goes first, so a slow stretch hits both sides and the per-round ratio cancels it.

How the decision is made, for each metric (p50, p95, p99, throughput and error rate):

- **Gated metrics.** Every metric is measured and reported, but only the gated ones can fail the gate: by default p50, throughput and error rate (`--metrics`; add `p95`, `p99` or use `all`). Testing several metrics at alpha 0.05 each gives an unchanged build several chances to fail, so the gated metrics' p-values are adjusted together with the **Holm–Bonferroni** correction and a gated metric is significant only when its *adjusted* p is below `--alpha`. A metric that is not gated shows as `not gated`; if it would have failed on its own, the report says so and prints the `--metrics` value that would gate it. Details: [docs/ci.md](../ci.md).

- **Interleaved:** one value per round and side. An exact Wilcoxon signed-rank test on the paired per-round ratios decides whether there is a difference, and the median ratio with a bootstrap 95% confidence interval says how big. With n rounds the smallest possible p is 2/2^n, and under Holm the best of k gated metrics must beat alpha/k: with the default three gated metrics `--rounds` must be at least 7 (default 8); one metric needs 6, all five need 8. Default `--max-regression`: **10%**.
- **Sequential:** one value per run on each side, compared with a Mann–Whitney U test and a bootstrap confidence interval of the median ratio, as in [`brench vs`](compare.md#reading-the-verdict). The report warns that the sides were measured at different times. Default `--max-regression`: **25%**, because drift adds to any real difference.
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

## GitHub Action

The repository root is a composite action (`action.yml`). It builds brench from the action's own ref (or `go install`s the `version` you give), runs the gate, writes the result to the job summary, keeps one PR comment up to date (using the `gh` CLI) and fails the job on a regression.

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
| `command` | required | `brench run` flags: a URL or `-f config.yaml` plus load flags. Split on whitespace without shell quoting, so put headers and bodies in a config file. |
| `baseline-target` | empty | The base build's URL. Setting it selects interleaved mode. |
| `rounds` | empty | Paired rounds (interleaved). Empty uses brench's default (8 with the default gated metrics). |
| `metrics` | empty | Metrics that can fail the gate, comma-separated; empty is `p50,throughput,errorRate`. |
| `runs` | `5` | Runs per side (sequential). |
| `max-regression` | empty | Relative change that fails. Empty: 10% interleaved, 25% sequential. |
| `max-noise` | empty | Noise limit; empty is 20%. |
| `fail-on-noise` | `false` | Fail the job when the result is too noisy to judge. |
| `max-error-increase` | `1` | Error-rate increase, in percentage points, that fails. |
| `alpha` | `0.05` | Significance level of the whole gate (Holm-adjusted). |
| `mode` | `auto` | `auto`: interleaved when `baseline-target` is set; otherwise save on pushes to the default branch and gate everything else. Or force `interleaved`, `save` or `gate`. |
| `cache-key` | `default` | Name of this benchmark, so several sequential gates in one repo keep separate baselines. |
| `comment` | `true` | Post or update one PR comment (needs `pull-requests: write`). |
| `fail-on-regression` | `true` | Fail the job on a regression. |
| `github-token` | `github.token` | Token for the PR comment. |
| `version` | empty | brench version to `go install`. Empty builds brench from the action's checkout, exactly the ref in `uses:`. |
| `go-version` | empty | Go version for the build; empty uses brench's `go.mod`. |
| `setup-go` | `true` | Set `false` if the job already installed Go. |

Outputs: `regressed`, `noisy`, `status` (`pass`, `fail` or `noisy`), `exit-code` (0, 1, 2 or 3), `report-md`, `report-json` and `mode` (`interleaved`, `save` or `gate`). A full interleaved example lives in `.github/workflows/brench-gate-example.yml`; [docs/ci.md](../ci.md) has more notes (first run, cache keys, forks, comment author). Pin the action to a tag or commit SHA, not `main`, so a new brench release cannot change your gate without a pull request.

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
