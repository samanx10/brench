# Trends: is my service getting slower?

One benchmark tells you how fast a service is today. A trend tells you whether it is getting slower. `brench history trend` and the web UI's **History > Trends** view read the run history that `brench run`, `brench serve` and `brench mcp` share, and show how one target's numbers moved from run to run, with each step tested for significance and the result in plain words.

```text
$ brench history trend http://127.0.0.1:8080/api
p99 trend GET http://127.0.0.1:8080/api
closed loop, 4 workers, 6s · 9 runs, 8 comparable
data/runs.json

    #  when              run                p99     change  test
    1  2026-12-26 16:18  c4d83803       20.0 ms
    2  2026-12-26 16:18  c613857b       23.2 ms       +16%  noise, p = 0.90
    3  2026-12-26 16:18  a85a2422       16.9 ms             other load: closed loop, 16 workers, 6s
    ...
    8  2026-12-26 16:19  4e52ceb2       41.8 ms       +28%  significant, p = 0.011
    9  2026-12-26 16:19  da4adc48       65.5 ms       +57%  significant, p = 0.011

  ▁▂▁▁▄▃▄█  20.0 ms -> 65.5 ms

p99 has risen 2 runs in a row, +101% since 16:19: the last change was a real slowdown (p = 0.011, medium confidence).
```

## Where the runs come from

Every finished run of `brench run` (and `curl`, `ws`, `grpc`), of `brench serve` (web UI and HTTP API) and of `brench mcp` (`run_benchmark`) is saved in one history file, the [run history](https://samanx10.github.io/brench/docs/dev-loop.md#the-run-history) (a CLI run is left out with `--no-save` or `BRENCH_NO_SAVE=1`). `brench run --history FILE` adds a run to another file too, for example one a CI cache keeps (see [Trends across CI runs](https://samanx10.github.io/brench/docs/ci.md#trends-across-ci-runs)). `brench history trend` reads:

1. `--history FILE` (also `--store-path FILE`) when given,
2. else the `STORE_PATH` environment variable,
3. else `data/runs.json` (the old `brench serve` default) when it exists in the current folder,
4. else `<user config dir>/brench/runs.json`.

Or, with `--dir DIR`, the brench results saved in a folder: files written by `-o json`/`--json`, `--save-baseline` and `brench gate` baseline files, and history files (other JSON files are skipped with a note; a run found twice counts once).

Only completed runs with at least one request count. Failed, stopped and running runs are left out.

## Which runs are compared

Runs are grouped by **target**: the protocol (for WebSocket and gRPC), the method and the URL, with any login or secret query value redacted (a scenario uses its first step's URL and says it is a scenario). `brench history trend` with no target lists the targets in the history; with one target in it, that target is shown.

Within a target, only runs with the latest run's **load shape** are compared: the load model, rate and workers (the same words `brench run --baseline` uses to warn about a different load) and the duration, plus the number of stages. A run with another shape is listed and named ("other load: closed loop, 16 workers, 6s"), drawn as a hollow square in the web chart, and never mixed into the steps or the reading: 200 req/s and 2,000 req/s measure different things.

`--name N` picks the runs labelled N (`--name` on `brench run`, the Name field of the web form) instead of a URL; the latest such run's target is used. `--last N` keeps the newest N runs of the target (default 20, at most 500).

## How a step is tested

For every two neighbouring comparable runs:

- **Change** is the whole-run value against the run before: `+12%` for p50, p95, p99 and throughput, percentage points (`+0.40 pp`) for the error rate. These are the numbers the reports show.
- **Test** is the comparison `brench run --baseline` makes: a Mann-Whitney test over the two runs' per-second windows, Holm-adjusted over p50, p95, p99, rps and error rate. It says *significant* when the adjusted p-value is below 0.05, *noise* otherwise. A run with fewer than 5 per-second windows with requests (a run shorter than about 5 s, or one saved by an older brench) is *not tested*, and a step that was not tested is never called significant.

Read a significant step as medium confidence: the two runs were measured at different times, so a busier machine or network on one of them is not excluded. For a decision that holds up on shared CI runners, measure both builds in alternating rounds with [`brench gate --baseline-target`](https://samanx10.github.io/brench/docs/ci.md).

## The reading

The reading is one sentence written by brench (`internal/trend`), the same in the terminal, the JSON, the web UI and the `trend` finding:

- **A streak**: how many steps in a row, ending at the latest run, went the same way past a 1% floor (0.01 points for the error rate), and the change since the run the streak started from: "p99 has risen 3 runs in a row, +18% since 12 Dec". A step smaller than the floor ends a streak.
- **The last step's test**: "the last change was a real slowdown (p = 0.011, medium confidence)", "the last change is within run-to-run noise (p = 0.40)" or "the last change was not tested ..., so it may be noise".
- A worsening streak of 3 or more steps where no single step is significant adds "No single step is significant, but a steady drift is worth a closer look."
- Otherwise: "p99 held steady in the last run (+0.4%); over 8 comparable runs it ranged from 19.8 ms to 23.2 ms", or, with one comparable run, "no trend yet".

Throughput falling, latency or the error rate rising is *worse*; the reverse is *better*.

## In the terminal

```bash
brench history trend                                         # list the targets
brench history trend http://127.0.0.1:8080/api --metric p99  # one target
brench history trend --name checkout --metric rps --last 10 -o md
brench history trend https://api.example.com/ -o json --store-path runs.json
brench history trend --dir results/ --metric rps             # saved -o json files
brench run http://127.0.0.1:8080/api -d 10s --history bench-history.json   # add a run
```

| Flag | Meaning |
|---|---|
| `TARGET` | A URL as the runs used it (a login can be left out), or `"METHOD URL"` as the target list prints it. |
| `--name N` | The runs labelled N, instead of TARGET. |
| `--metric M` | `p50`, `p95`, `p99` (default), `rps` (also `throughput`) or `errors` (also `error-rate`). |
| `--last N` | The newest N runs of the target (default 20, 1 to 500). |
| `--latest` | The target of the newest completed run in the history (the run a CI step just added) instead of TARGET. |
| `-o, --output F` | `text` (default), `json` (the trend document below), `csv` (one row per run) or `md` (a Markdown table and the reading, for a PR comment or a CI step summary). |
| `--history P` | The history file (see above; `--store-path` is the same flag). |
| `--dir D` | Read the brench results saved in folder D instead. |
| `--no-color` | No colours (also `NO_COLOR=1`; never when the output is not a terminal). |

On a terminal narrower than 64 columns the table drops the run id and the time and shortens the test (`sig p=0.011`). Significant slowdowns are red, untested or noise-level worsening steps yellow. Exit codes: 0, or 2 for a bad flag, a missing history file or a target with no completed runs.

The CSV columns are `id,createdAt,name,shape,comparable,metric,value,unit,change,direction,status,p`.

## In the web UI

**History > Trends** shows the same per target: pick the target, the metric (p50, p99, Throughput, Errors) and how many runs. The reading sits above a chart of the runs, oldest to newest; a filled red point with a marker is a significant worsening on the run before, a hollow square a run with another load. Click a point (or focus it and press Enter) to open that run's report. The view has its own address, `/#history/trends?target=...&metric=p99&last=20`, so a link opens it on the same target and metric. Tick **Compare** on any two runs in the table to test the newer one against the older one with the baseline test (the same table as a `--baseline` report), or **Show side by side** for the A vs B view. See [Web UI and API](https://samanx10.github.io/brench/docs/web-ui.md#history).

## The trend finding

A run that continues a worsening streak gets a `trend` finding in its report wherever the history is read: the web report, the HTML report and `GET /api/tests/{id}/results` of `brench serve`, MCP `run_benchmark`, `get_run` and `explain_result`, the terminal report, Markdown, HTML and CI output of `brench run --history FILE`, and `brench report run.json --history FILE`: when this run and the one before it each got worse than the run before them, among the target's last 10 runs with the same load. It is a **warning** when this run's own step is significant and **info** (with "may be noise" or "within noise") when it is not. p99, p50, throughput and the error rate are checked in that order, and the first metric with such a streak is named (p99 is what users feel at the tail), unless a later metric's last step is significant and the earlier one's is not: a tested slowdown beats a streak that may be noise. The finding names one metric; `brench history trend --metric M` and the web chart show any. See [Reading results](https://samanx10.github.io/brench/docs/reading-results.md#every-finding).

## The trend document (JSON)

`brench history trend -o json` and `GET /api/trends?target=...` answer a trend document; see [Report schema](https://samanx10.github.io/brench/docs/reference/report-schema.md#trend-brench-history-trend). `GET /api/trends` lists the targets, `GET /api/trends/compare?a=ID&b=ID` compares two runs ([Web UI and API](https://samanx10.github.io/brench/docs/web-ui.md#http-api)).
