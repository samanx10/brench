# Find the highest rate under an SLO

"How much can it take?" is the question behind most load tests, and most tools make you guess rates until one breaks. `brench find` answers it with one number you can put in a PR or a capacity doc:

```bash
brench find http://127.0.0.1:8080/api --allow-private --slo 'p99<200ms,error-rate<1%'
```

```text
  step     rate   reached       p50       p99  errors in flight    cpu  result
     1       25      25.0   22.7 ms   64.1 ms      0%       0.6     0%  pass
     2       50      50.0   28.2 ms   72.1 ms      0%       1.4     0%  pass
     3      100       100   24.8 ms   48.5 ms      0%       2.4     0%  pass
     4      200       200    623 ms    798 ms      0%     119.9     1%  FAIL p99 was 798 ms (want < 100 ms)
     5      150       150   23.1 ms   64.0 ms      0%       3.6     1%  pass
     6      175       175   21.8 ms   32.3 ms      0%       3.8     1%  pass
     7      187       187    232 ms    263 ms      0%      43.0     0%  FAIL p99 was 263 ms (want < 100 ms)
     8      181       181   22.4 ms   51.4 ms      0%       4.5     1%  pass

Verdict: Sustains 181 req/s at p99 51.4 ms; at 187 req/s p99 was 263 ms (want
  < 100 ms); the target answered slowly: first byte p99 261 ms.
```

(`--slo 'p99<100ms,error-rate<1%' --start 25 --step-duration 5s` against a local server with 4 workers of 20 ms each, `scripts/target` `/cap?ms=20&slots=4`: about 190 req/s is its real limit.)

## How it searches

1. Each **step** is a short fixed-rate run (`--step-duration`, default 10 s, after `--warmup`, default 2 s). Latency counts from each request's *scheduled* send time, so a target that falls behind shows the queueing users would feel.
2. A step **passes** when every `--slo` check passes and it reached 95% of its rate.
3. From `--start` (default 50 req/s) the rate **doubles** until a step fails (or `--max` passes: "sustains at least --max").
4. Then it **binary-searches** between the last rate that passed and the first that failed, until the gap is within `--precision` (default 5%). If the first step fails, it halves down first.

Usually 8-14 steps: two to three minutes with the defaults.

## Why a step failed

A failing step names the check that missed ("p99 was 410 ms (want < 200 ms)") and the reason from its findings: requests queued, errors (with the most common kind), a stall, or where its slowest requests' time went (server wait, new connections, queueing; see `tail-cause` in [Reading results](https://samanx10.github.io/brench/docs/reading-results.md)).

## When the answer is "brench, not the target"

The search stops instead of guessing when:

- half or more of a step's requests fail: the target is down or refusing, not slow;
- a failing step shows **brench itself** was the limit (its CPU above 85%, or it could not send on schedule) twice at the same rate. The first time, the step is marked "run again" and repeated, so one busy moment on this machine (another program, a late timer) does not end the search. The verdict then says the target's limit is *above* what this machine can send. Rerun from a faster machine, or spread every step over several machines with `--agents`.

The `cpu` column is brench's own CPU share during each step; a note names the busiest step when it was over 85%.

## From several machines

When one machine cannot send enough, `--agents` sends every step from [agents](https://samanx10.github.io/brench/docs/reference/distributed.md) that share its rate, with the same search and verdict:

```bash
brench find https://staging.example.com/api --slo 'p99<200ms' --agents ssh://load1,ssh://load2
```

Each step dials the agents again and merges their histograms. Every agent needs at least 1 req/s, so the lowest rate tried is the number of agents. The `cpu` column is the busiest agent's. A step an agent did not finish stops the search with exit 3: its merged numbers would blame the target for a share nobody sent.

## The capacity model

With 6 or more steps, brench fits Gunther's **Universal Scalability Law** to reached rate against requests in flight (Little's law: rate x mean service time) and shows it only when it explains at least 95% of the variance: where throughput peaks, or the ceiling contention puts on it. It is a model of the steps measured, not a measurement; the report says how far it extrapolates. A peak is named only when the steps show it: throughput falling at two or more steps past the best one, or holding flat over several; one step that queued for a moment (in a sweep, requests in flight follow the rate, they do not set it) is not a fall-off.

## Honest limits

- One client machine (or the same agents), short steps: a rate that passes 10 s may still fail over an hour (memory, GC, caches filling). The verdict prints the command to confirm it: `brench run URL --rate N -d 5m --slo '...'`.
- Without `-c` or `--max-in-flight`, up to 1,000 requests may be in flight, so the cap is not what fails a step.
- Exit codes: 0 a rate met the SLO, 1 none did, 2 usage error, 3 a step could not run, 130 interrupted.

Every flag: [CLI reference](https://samanx10.github.io/brench/docs/cli.md#brench-find).
