# Compare two targets

`brench vs A B` benchmarks two targets on the same machine in interleaved rounds and tells you whether one is really faster, with a confidence interval and a p-value.

## Why not just run twice?

Run the same benchmark twice and you get two different p99s. Background jobs, CPU frequency, caches and the network all add noise, and they drift over time. If you run A for a minute and then B for a minute, any drift in between lands entirely on B.

`brench vs` fixes both problems:

- **Interleaving.** It runs short rounds, alternating the order: A, B, then B, A, and so on. Drift hits both sides equally, and neither side always goes first.
- **Statistics.** Each round gives one value per side for each metric. brench compares those values with a Mann–Whitney U test and a bootstrap confidence interval, so it can tell a real difference from noise. [Concepts](https://samanx10.github.io/brench/docs/concepts.md#comparing-two-results) explains both tests in plain words.

## Run a comparison

```bash
brench vs https://old.example.com/api https://new.example.com/api --rate 500 --warmup 5s
brench vs http://127.0.0.1:3000/ http://127.0.0.1:3001/ --allow-private \
  -c 50 --rounds 8 --label-a node --label-b rust
```

Every `brench run` flag works and forms the **shared base config**: executor, rate or concurrency, method, headers, body, warmup and timeout are the same for both sides. Warmup runs once per side before its first round. `-d` is ignored (each round lasts `--round`) and `--junit` is refused, because a comparison has no pass or fail.

| Flag | Default | Meaning |
|---|---|---|
| `--rounds N` | 6 | Rounds per side, 3 or more (fewer is refused, except with `--until-confident`, where it is the rounds per look). |
| `--round D` | 10s | Load per side in one round: `10s`, `1m` or plain seconds. |
| `--label-a S`, `--label-b S` | A, B | Names for the two sides in every report. |
| `--alpha X` | 0.05 | Significance level. A difference needs a p-value below this. |
| `--min-change X` | 5% | Smallest change in the median ratio that counts: `0.05` or `5%`. |
| `--until-confident` | off | Stop as soon as the answer is clear (see [below](#stop-when-the-answer-is-clear)). |
| `--max-rounds N` | 30 | Most rounds per side with `--until-confident`. |
| `--json PATH` | | Comparison as JSON. `-` writes to stdout. |
| `--md PATH` | | Markdown summary for a pull request. `-` writes to stdout. |
| `--html PATH` | | Self-contained HTML report: verdict, every metric with its 95% CI and p, the rounds as a chart and a table, the setup. |
| `--csv PATH` | | One row per metric as CSV (`-o FILE.rounds.csv` or `-o csv:rounds`: one row per round of each side). |
| `-o, --output F` | text | Like `run`: `json`, `md`, `html`, `csv`, `csv:rounds`, `text` or `quiet` to stdout, or a file by its extension. |
| `--share-dir DIR` | | Poster, social card, badge, HTML report, Markdown and JSON in DIR. See [Share](https://samanx10.github.io/brench/docs/share.md). |
| `-q, --quiet` | | Print only the verdict line. |

With the defaults a comparison takes about 2 × 6 × 10 s = 2 minutes, plus warmup. With `--until-confident` the start line says "at most" and the time it gives is the most it can take (2 × `--max-rounds` × `--round`).

> [!NOTE]
> With 3 rounds per side the smallest possible p-value is 0.1, so nothing can reach alpha 0.05. Use at least 4 rounds; the default 6 gives a smallest p of about 0.002.

## Stop when the answer is clear

How many rounds is enough? Too few and a real difference stays "not significant"; too many and a clear win costs minutes. `--until-confident` picks for you:

```bash
brench vs http://127.0.0.1:3000/ http://127.0.0.1:3001/ --allow-private \
  --rate 500 --round 5s --until-confident
```

It runs `--rounds` rounds per side (6 by default), then takes a **look**: it tests p99 and stops when

- **the difference is clear**: p99 is significant (same rule as below) at this look's alpha, or
- **there is no difference worth calling**: the confidence interval of the p99 ratio lies within `--min-change` either way ("no difference larger than 5%"), or
- it reached `--max-rounds` (30 by default) without either.

Otherwise it runs another `--rounds` rounds and looks again. Each look prints one line, for example `look 2 of 5 after 12 rounds: p99 p = 0.31, needs p < 0.011; next look at 18 rounds`, and the verdict ends with why it stopped:

```text
fast is 4.8x faster than slow at p99 (95% CI 3.6x–6.0x, p = 0.0020).
Stopped after 12 rounds per side (look 2 of 5): the p99 difference was clear
(p = 0.0020, below this look's alpha 0.011).
```

**Why each look gets a smaller alpha.** Testing after every batch and stopping at the first p < 0.05 calls noise a difference far more often than 5% of the time: every look is another chance. In brench's simulation of identical sides with 5 looks, that "peeking" named a winner in 9.4% of comparisons. `--until-confident` gives each look only a share of `--alpha` (Lan-DeMets alpha spending, Pocock type: alpha × ln(1 + (e − 1) t), where t is the share of `--max-rounds` done); the shares add up to `--alpha`, so the false-positive rate stays at most alpha (2.4% in the same simulation). With the defaults the five looks test at 0.015, 0.011, 0.0093, 0.0078 and 0.0068. O'Brien-Fleming spending, the other common choice, spends almost nothing at the first look (about 0.00001), which Mann–Whitney over 6 rounds a side can never reach (its smallest p is 0.0022), so the first looks could never stop.

The winner is decided by p99 alone, the metric the looks test. Other metrics keep their own significance in the table; the verdict mentions a throughput or p50 difference p99 does not share. `--json` adds a `sequential` block (looks taken, the schedule, the alpha used and the reason, see the [report schema](https://samanx10.github.io/brench/docs/reference/report-schema.md#comparison-brench-vs)). `-q` prints only the verdict.

`brench gate` keeps a fixed `--rounds`: a CI gate should take the same time on every run.

## Reading the verdict

The terminal report shows a side-by-side table, a ratio bar per metric and one verdict sentence, for example:

```text
B is 2.9x faster than A at p99 (95% CI 2.7x–3.1x, p = 0.002)
```

- **2.9x** is the ratio of the median round values. It always comes with the raw numbers next to it in the table.
- **95% CI 2.7x–3.1x** is the bootstrap confidence interval: the true ratio is very likely in this range. If the range includes 1.0x, the difference could be zero.
- **p** is the Mann–Whitney p-value: the chance of a split this lopsided if A and B were really the same.

A metric is **significant** only when p is below `--alpha`, the median ratio moves by more than `--min-change`, **and** the confidence interval does not include 1.0x. The verdict is decided by p99 first, then throughput, then p50; if two significant headline metrics disagree, the verdict says the result is mixed and no side wins. If nothing is significant, the verdict says there is no significant difference.

Metrics compared: p50, p95, p99, p99.9, throughput and error rate. For latency and error rate lower is better; for throughput higher is better, and brench flips the direction so "better" always means better.

Each side's headline numbers come from **merging the histograms of all its rounds**, not from averaging the rounds. The per-round values are kept for the statistical test and shown as dots in the web UI.

So the ratio is not always the two headline numbers divided: one slow round pulls a merged tail percentile such as p99.9 up a lot, but moves the median of the per-round ratios little. In one run p99.9 read A 9.103 ms, B 16.247 ms (merged, B / A 1.78) with a median round ratio of 0.72. The CSV has both columns: `merged_ratio_b_over_a` and `median_round_ratio_b_over_a`; the verdict, the CI and `--min-change` use the median round ratio.

`brench vs` exits with 0 whenever the comparison ran, whatever the verdict. It exits 2 on a usage error, 3 when a round failed or an output could not be written, and 130 when interrupted (finished rounds are still reported). To fail a build on a regression, use [`brench gate`](https://samanx10.github.io/brench/docs/ci.md).

## JSON output

`--json` writes a `Comparison` object:

| Field | Meaning |
|---|---|
| `schemaVersion`, `id`, `name`, `createdAt`, `status` | Identity and lifecycle, as for a run. |
| `config` | `base` (the shared run config), `targetA`, `targetB`, `labelA`, `labelB`, `rounds`, `roundSeconds`, `alpha`, `minChange`, and with `--until-confident` `untilConfident` and `maxRounds`. |
| `a`, `b` | Each side: `label`, `target`, `result` (a full run report with all rounds merged) and `rounds` (per-round `index`, `startedAt`, `throughput`, `errorRate`, `latency`). |
| `metrics` | One entry per metric: `name`, `unit`, `lowerIsBetter`, `a`, `b` (merged values), `ratio` (the median of the per-round B / A ratios, not `b / a`), `ciLow`, `ciHigh`, `p`, `significant`, `better`, and the per-round values `roundsA`, `roundsB`. |
| `verdict` | The one-sentence verdict. |
| `winner` | `"a"`, `"b"`, or `""` for no significant difference. |
| `environment` | brench and Go version, OS, architecture and CPUs. |
| `sequential` | `--until-confident` only: `looks`, `looksPlanned`, `roundsUsed`, `maxRounds`, `batch`, `schedule` (rounds and alpha of every look), `nominalAlpha` (the alpha the last look used), `stopped` (`difference`, `equivalent`, `max-rounds` or `interrupted`) and `reason`. |

```bash
brench vs "$A" "$B" --json - | jq '.metrics[] | select(.name=="p99") | {ratio, ciLow, ciHigh, p, significant}'
```

## Fair comparisons

- Run both targets on the same kind of machine and network path. Comparing a local server with a remote one measures the network.
- Keep the load generator idle otherwise. If its CPU is near 100%, both numbers are a floor.
- Prefer a fixed rate (`--rate`) when the question is "what do users wait". With fixed concurrency, the faster side also gets more requests.
- Compare builds, not guesses: same config, same data, same warmup.

## In the web UI and API

`POST /api/compare` starts a comparison with the same safety rules and limits as a test, and shares the one-active-run slot with tests. `GET /api/compare/{id}` returns the `Comparison`, `GET /api/compare` lists them, `POST /api/compare/{id}/stop` stops one, `DELETE /api/compare/{id}` deletes one and `/ws/compare/{id}` streams progress. The web UI shows comparisons in history with side-by-side numbers, ratio bars with confidence whiskers and per-round dots.
