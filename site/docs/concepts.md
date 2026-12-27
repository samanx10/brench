# Concepts

What the numbers in a benchmark mean and how they can lie, explained from zero. Read this once and you can defend every number brench prints.

## Latency and throughput

**Latency** is how long one request takes, from the moment it should have been sent until the answer arrives. You feel it as waiting.

**Throughput** is how many requests finish per second (req/s). It measures how much work the server gets done.

The two are linked but not the same. A server can do 10,000 req/s while some people wait two seconds. A benchmark that reports only throughput tells you nothing about those people. brench always reports both, and it reports latency as a distribution, not one number.

## Percentiles

Sort every request by how long it took. The **p50** (the median) is the one in the middle: half were faster, half were slower. The **p99** is the one 99% of the way along: 99 of 100 requests were faster than it.

| Percentile | Read it as |
|---|---|
| p50 | Half of requests were faster than this. The typical experience. |
| p90 | 9 in 10 were faster. |
| p95 | 19 in 20 were faster. |
| p99 | 99 in 100 were faster. The slow end people notice. |
| p99.9 | 999 in 1,000 were faster. |
| max | The single slowest request, exact. |

Why care about the 1 in 100? One page load usually makes many requests. If a page makes 20 calls, the chance that at least one of them is slower than the p99 is `1 - 0.99^20`, about 18%. Your p99 is something many users meet on most visits.

A percentile needs enough requests behind it. With 50 requests there is no real p99: it is just the slowest request. brench flags p99 with fewer than 100 requests and p99.9 with fewer than 1,000.

## Why the mean hides the tail

The **mean** (average) adds every latency and divides by the count. A few very slow requests barely move it.

Take 100 requests: 99 take 10 ms and one takes 2,000 ms. The mean is about 30 ms. That sounds fine. But one person in a hundred waited two seconds, and the p99 and max say so. brench shows the mean because people ask for it, with a reminder that averages hide the slow tail.

## How brench counts: the HDR histogram

Many quick tools keep a sample of requests, or average percentiles from each second. Both lose the tail. brench records **every** request into an HDR histogram ("high dynamic range"): a set of buckets from 1 µs to 60 s that keeps 3 significant digits at every scale. A request of 1.234 ms and one of 1,234 ms are both stored to within 0.1%.

Rules that follow from this:

- p50 to p99.9 are read from the histogram of every request. The max is exact.
- Percentiles are never averaged. To combine seconds, rounds or machines, brench **merges histograms** and then reads the percentile. The average of two p99s is not a p99 of anything.
- The scatter plot in the web UI uses a sample of at most 5,000 requests. That sample is only for drawing; no number comes from it.

## Open and closed load

There are two ways to generate load, and they answer different questions.

**Closed load** (fixed concurrency, `-c N`). N clients. Each sends a request, waits for the answer, then sends the next. Throughput is whatever the server allows. It answers "how fast can N clients go?". This is how `wrk`, `hey` and `ab` work by default.

**Open load** (fixed rate, `--rate N`). Requests are due on a schedule: request k is due at `start + k / rate`, whether or not earlier ones came back. Real users behave like this: they do not wait for each other before clicking. It answers "what do users wait at N requests per second?".

brench chooses open load when you set a rate, and closed load otherwise. The report always says which model ran.

By default open load spaces requests evenly, like a metronome. Real users arrive at random moments, sometimes several at once, and those clumps are what makes a busy server queue. `--arrival poisson` sends at random moments with the same average rate (and `--arrival burst:N` in batches of N), so the p99 shows that queueing; latency still counts from each request's scheduled time. See [arrival patterns](https://samanx10.github.io/brench/docs/tracing.md#arrival-patterns---arrival).

## Coordinated omission

Closed load has a blind spot. When the server slows down, the clients slow down with it, because each one is stuck waiting. So the load tool **stops sending exactly when it hurts**. The requests that real users would have sent during the slow period are never sent, so they are never measured. The tool and the server have "coordinated" to omit the bad numbers. Gil Tene named this **coordinated omission**.

A worked example. A server answers in 1 ms, but once during a 10-second test it freezes for 1 second.

- **Closed load, 1 connection.** About 9,000 requests take 1 ms. One request takes 1,000 ms (the one stuck in the freeze). The tool reports **p99 = 1 ms**. The freeze is a single slow request out of nine thousand.
- **What users saw.** Users kept arriving at 1,000 per second, about 10,000 requests in total. The 1,000 who arrived during the freeze waited anywhere from 1,000 ms (arrived at the start of it) down to about 1 ms (arrived at the end). That is 10% of all requests. The 100 slowest waited more than about 900 ms, so **p99 is about 900 ms**.

Same server, same freeze. The first number is off by nearly 1,000 times.

See both load models against the same stalling server in the [histogram on the home page](https://samanx10.github.io/brench/#tail), drawn from every request of the [hidden p99 case study](https://samanx10.github.io/brench/docs/case-studies/p99-hiding.md).

brench deals with this in two ways:

1. **Fixed-rate runs measure from the schedule.** Each request's latency starts at the time it was due, not when it finally got sent. Waiting in line counts.
2. **Closed-loop runs say what they cannot see.** A `-c N` run reports service time and prints a note that queueing is not visible in it, with a hint to rerun at a fixed rate.

## Service time and latency from the schedule

In a fixed-rate run brench measures two things for every request:

- **Latency** (from the schedule): from the moment the request was due until the response. This is what a user feels.
- **Service time**: from the moment the request was actually sent until the response. This is what the server spent on it.

When the server keeps up, the two are almost equal. When it stalls, requests queue behind the slow ones, and latency grows while service time does not. The report shows both, and the coordinated-omission section prints the gap: "468 ms of that p99 was waiting in line behind slow requests."

In a closed-loop run, service time is the only latency there is, and the report labels it that way.

## Dropped requests

A fixed-rate run keeps at most `--max-in-flight` requests open at once (default 1,000). If the server is so slow that this many are already waiting, the next request that falls due cannot be sent. brench counts it as **dropped**. It never skips it silently, and it never shifts the schedule to catch up later.

Dropped requests mean the target could not keep up with the rate you asked for. If you see them, either the server is overloaded at that rate (a real finding), or the limit is too low for the latency you have. Raise `--max-in-flight` or lower the rate.

## Warmup

The first seconds of a run are often slower: connection pools fill, caches warm, a JIT compiles hot code. `--warmup 5s` runs load for 5 seconds first and then leaves it out of **every** number. The report says how much warmup ran and that it was not counted. The measured window, not the wall-clock time, is the duration in the report.

## Per-second windows, not running averages

The time series in brench has one point per second, and each point describes **only that second**: requests, req/s, p50, p95, p99 and max for that window.

Many tools plot a running average instead: "average latency since the start". A running average flattens a collapse. If the server is fine for 50 seconds and then terrible for 10, the running average barely rises, and it falls slowly long after the server has recovered. Independent windows show the collapse when it happens and the recovery when it happens. For fixed-rate runs, each request is counted in the window of the time it was due.

## Comparing two results

Two runs never give exactly the same numbers. The machine, the network and the server all add noise. So "B's p99 was 5% higher" might mean B is slower, or might mean nothing. `brench vs` and `brench gate` decide with statistics, not with one run against one threshold.

**Rounds.** `brench vs A B` runs several short rounds, alternating the order (A, B, B, A, ...). Drift on the machine, such as a background job or a CPU getting hot, then hits both sides equally. Each round gives one p99 (and p50, throughput and so on) per side. `brench gate` does the same with whole runs.

**Mann–Whitney U test: is there a difference at all?** Put all the round values from both sides into one list and rank them from fastest to slowest. If A and B were really the same, A's and B's values would be mixed evenly through the ranking. If B's values pile up at the slow end, that is unlikely to be chance. The **p-value** is the chance of seeing a split at least this lopsided if there were no real difference. A small p (below `--alpha`, default 0.05) means "this is very unlikely to be noise". The test uses ranks, not raw values, so one wild round cannot swing it.

**Bootstrap confidence interval: how big is the difference?** brench takes the ratio of medians, B over A. To see how sure that ratio is, it resamples the rounds with replacement 2,000 times, computes the ratio each time, and keeps the middle 95% of the results. "1.8x slower, 95% CI 1.6x–2.0x" means: our best estimate is 1.8x, and the true ratio is very likely between 1.6x and 2.0x. An interval that includes 1.0x means "could be no difference".

**When a difference counts.** brench calls a result significant only when both hold: p is below alpha, **and** the median ratio moves by more than the minimum change (`--min-change`, default 5%). The second rule stops tiny but real differences, such as 0.5% on a huge sample, from being reported as wins or regressions.

**How many rounds?** With fewer than 3 per side there is not enough data and brench says so. With exactly 3 per side, the smallest possible p-value is 0.1, so nothing can be significant at alpha 0.05. With 4 it is about 0.03, and with the default 6 rounds about 0.002. More rounds give a tighter interval.

## Where to go next

- [Getting started](https://samanx10.github.io/brench/docs/index.md) to run these ideas against the local test server.
- [Compare two targets](https://samanx10.github.io/brench/docs/compare.md) for `brench vs` in practice.
- [Gallery](https://samanx10.github.io/brench/gallery/) for real reports that show coordinated omission and dropped requests.
- [Benchmark methodology](https://github.com/samanx10/brench/blob/main/.agents/skills/benchmark-methodology/SKILL.md), the rules every number in brench follows.
