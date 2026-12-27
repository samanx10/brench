# Is it actually faster?

**Two identical servers: brench said "no significant difference" both times we asked. A server 10% slower: brench missed it with 4 rounds, caught it at p50 with 6 rounds (p = 0.045), and caught it clearly with 12 rounds (p = 0.002). At p99 it never claimed a difference, because on this machine p99 was too noisy to support one.**

That last part is the point. A comparison tool that always finds a winner is a random number generator. This is what `brench vs` does on a noisy laptop when the answer is "nothing changed", and when the answer is "10% slower".

| Identical (12 rounds) | 10% slower (12 rounds) |
|---|---|
| ![identical servers card](https://samanx10.github.io/brench/docs/case-studies/is-it-faster/identical-12-rounds/og.svg) | ![10% slower card](https://samanx10.github.io/brench/docs/case-studies/is-it-faster/slower-12-rounds/og.svg) |

## The setup

Two copies of `scripts/target` on two ports stand in for two builds of a service. `/sleep?ms=10` answers after 10 ms; `/sleep?ms=11` after 11 ms, i.e. 10% slower.

```bash
go build -o target ./scripts/target
./target -addr 127.0.0.1:18230 &
./target -addr 127.0.0.1:18231 &

# Identical
brench vs "http://127.0.0.1:18230/sleep?ms=10" "http://127.0.0.1:18231/sleep?ms=10" \
  --allow-private --label-a "v1 (10 ms)" --label-b "v1 copy (10 ms)" \
  --rate 200 --round 5s --rounds 12 --warmup 2s \
  --share-dir docs/case-studies/is-it-faster/identical-12-rounds

# 10% slower
brench vs "http://127.0.0.1:18230/sleep?ms=10" "http://127.0.0.1:18231/sleep?ms=11" \
  --allow-private --label-a "v1 (10 ms)" --label-b "v2 (11 ms)" \
  --rate 200 --round 5s --rounds 12 --warmup 2s \
  --share-dir docs/case-studies/is-it-faster/slower-12-rounds
```

The same commands were run with `--rounds 4` and `--rounds 6`. Each round sends 200 req/s for 5 s to one side; rounds alternate A,B then B,A so drift on the machine hits both sides. Every metric is compared across the per-round values with a Mann–Whitney U test and a bootstrap 95% confidence interval of the median ratio B/A. A side "wins" a metric only when p < 0.05, the CI excludes 1.0, and the change is above 5%.

Machine: Windows 11 laptop, Intel Core i5-1135G7 (4 cores, 8 threads), 16 GB RAM, Go 1.27.3, brench at commit `8f86f80`, loopback. Other builds and test suites were running on the machine, and its load changed during the session.

## Results

| Case | Rounds per side | Verdict | p50 B/A (95% CI, p) | p99 B/A (95% CI, p) |
|---|---:|---|---|---|
| identical | 6 | no significant difference | 1.05x (0.63–1.35, 0.589) | 1.21x (0.34–4.3, 0.818) |
| identical | 12 | no significant difference | 0.96x (0.64–1.37, 0.773) | 1.01x (0.51–1.98, 0.885) |
| 10% slower | 4 | no significant difference | 1.44x (0.43–2.2, 0.486) | 1.21x (0.54–4.8, 0.686) |
| 10% slower | 6 | **v1 faster at p50** | **1.11x (1.03–1.15, 0.045)** | 1.46x (0.79–2.1, 0.180) |
| 10% slower | 12 | **v1 faster at p50** | **1.11x (1.06–1.29, 0.002)** | 1.95x (0.62–3.4, 0.053) |

Each run's full output is in `is-it-faster/<case>/` (`result.json`, `report.html`, `summary.md`, posters, badge).

What this shows:

- **No false positives.** With identical servers, the merged p99 differed by 49% in one run (411 ms vs 275 ms in the 6-round run, measured while the machine was very busy) and the per-round p99 ranged from 47 ms to 584 ms. A one-shot comparison would have crowned a winner. brench's CI was 0.34x–4.3x: "we cannot tell".
- **Rounds buy resolution.** The true p50 ratio is 11/10 = 1.10x. With 4 rounds the CI (0.43x–2.2x) was far too wide to say anything. With 6 rounds it just excluded 1.0, at p = 0.045. With 12 rounds the estimate was the same 1.11x with p = 0.002.
- **p99 is harder than p50.** The true p99 difference is also about 1 ms, but p99 on this machine swung by tens of milliseconds between rounds. Even 12 rounds were not enough (p = 0.053, CI 0.62x–3.4x). If the tail is what you care about, you need a quieter machine, longer rounds, or more of them.
- **The minimum is 4.** With 3 rounds per side, a Mann–Whitney test cannot reach p < 0.05 at all; brench's help says so and its default is 6.

### A run that did not detect it

We ran the 6-round 10% case once more later, through [examples/vs/two-versions.sh](https://github.com/samanx10/brench/blob/main/examples/vs/two-versions.sh), at a busier moment (p50 was around 17–21 ms instead of 11–12 ms). Result: p50 1.16x, 95% CI 0.92x–1.65x, p = 0.045, and verdict "no significant difference". The p-value was under 0.05, but the CI included 1.0, so brench did not count it. Same code, same servers, noisier machine, different answer. That is the honest behaviour: when noise grows, the tool should say less, not more.

## Why interleaving matters: two gate runs

`brench gate` answers the same question for CI. It has two modes ([docs/ci.md](https://samanx10.github.io/brench/docs/reference/ci.md)): **sequential** (`--baseline` or `--baseline-url`: the baseline runs, then later the current build), and **interleaved** (`--baseline-target URL`), which measures the baseline and the current build in alternating paired rounds like `brench vs` and is the recommended mode. The two runs below are why. Both are real runs of [examples/ci/gate-local.sh](https://github.com/samanx10/brench/blob/main/examples/ci/gate-local.sh), which uses sequential mode (5 baseline runs, then 5 current runs, on the same target):

- **First version of the script** (closed loop, `-c 4 -d 3s`, PR 2 = 5 ms → 7 ms): the **no-change** PR failed the gate (p50 1.54x, CI 1.19x–2.87x, p = 0.008; throughput 0.61x), and the **real slowdown passed** (p50 1.01x, p = 0.548). The machine got busier between the baseline and the current runs, and nothing in a sequential design can separate that from a code change. Full output: [gate/sequential-run-1.txt](https://samanx10.github.io/brench/docs/case-studies/is-it-faster/gate/sequential-run-1.txt).
- **Current script** (open model `--rate 100 -d 4s`, PR 2 = 5 ms → 20 ms): the no-change PR passed (p50 1.13x, CI 0.57x–2.35x, p = 0.690) and the 4x slowdown failed (p50 2.01x, CI 1.29x–9.51x, p = 0.008). Full output: [gate/sequential-run-2.txt](https://samanx10.github.io/brench/docs/case-studies/is-it-faster/gate/sequential-run-2.txt). (Both files show the load warning in the wording brench prints now, "closed loop, 4 workers" rather than `executor=closed ... rate=0`; the numbers are as recorded.)

These runs were recorded before the gate gated on a subset of metrics with a multiple-comparison correction, so their p-values are each metric's own test. The statistics did their job in both: given 5 slow-looking runs and 5 fast-looking runs, p = 0.008 is the right answer. The design is what failed.

What the gate does now:

- **Interleaved mode** (`--baseline-target`, `--rounds N`, default 8 with the default metrics) runs baseline and current right after each other in every round, alternating the order, and tests the paired per-round ratios current/baseline with an exact Wilcoxon signed-rank test. A slow stretch slows both sides of the rounds it hits, so drift cancels in the ratio.
- **Gated metrics** default to **p50, throughput and errorRate** (`--metrics`); p95 and p99 are measured and shown but marked "not gated". The gated p-values are **Holm–Bonferroni adjusted** together, and a gated metric fails only when its adjusted p < `--alpha` (0.05) and the change is worse than `--max-regression`. With three gated metrics the smallest p must beat 0.05/3, which needs at least 7 paired rounds; the default of 8 leaves room for one round going the other way.

If you cannot start the base build in the same job and must use sequential mode, run it on a dedicated or quiet runner, and treat a single failure on a shared laptop with suspicion.

## Caveats

- **Loopback on a busy Windows laptop.** A 10 ms sleep measured a merged p50 between 10.9 and 21 ms depending on the moment. Absolute numbers here describe this machine, not the target.
- **Each configuration ran once** (the 6-round 10% case twice). These are illustrations of how the verdict behaves, not a power study. A proper one would repeat each case many times and count how often the difference is detected.
- **Per-round values, not per-request.** The test compares one value per round (for example each round's p50), so the sample size is the number of rounds, not the 12,000 requests. That is deliberate: requests within a round are not independent.
