package cli

// firstRunHelp is what plain `brench` prints: a short start, not every
// command. `brench help` still prints the full list.
const firstRunHelp = `brench: load tests that measure what your users wait.

New here? Start with one of these:
  brench quickstart                         a 5-second demo on a built-in server, explained
  brench init                               answer a few questions, get a ready config
  brench https://your.service/health        benchmark a URL (10 connections, 10 s)

More examples:
  brench https://your.service/ --rate 100 -d 30s   100 requests/s on a fixed schedule
  brench vs https://old.example https://new.example  is B faster than A? (statistics)
  brench serve                                       the web UI on http://127.0.0.1:8080

Only test systems you own or may test. On your own machine add --allow-private.

  brench help            every command      brench help glossary   p50, p99 and friends
  brench doctor          check this machine brench help run        every run flag
`

// glossaryHelp is `brench help glossary`: the words in a brench report,
// from zero. docs/guide/glossary.md is the longer version.
const glossaryHelp = `brench glossary: the words in a report, in plain English.

Latency
  How long one request took, from when it was sent (or due) to the last byte
  of the answer. Measured in milliseconds (ms); 1,000 ms = 1 s.

p50, p90, p99, p99.9 (percentiles)
  Sort every request by latency. p50 is the one in the middle: half were
  faster. p99 is the one 99% of the way along: 1 in 100 were slower. p99.9:
  1 in 1,000 were slower. brench computes them from every request (an HDR
  histogram), never from a sample.
  Why p99 matters: a page that makes 50 requests hits a 1-in-100 slow one
  about 40% of the time. Averages hide that; percentiles show it.

mean (average)
  The sum divided by the count. One very slow request moves it a lot and a
  bimodal service has no "typical" mean, so read p50 and p99 first.

Throughput, req/s
  Requests completed per second during the measured window. brench shows it
  per second too, so a slowdown shows when it happens.

Closed model (-c N)
  N connections; each sends its next request only after the last answer.
  Answers "how fast can N clients go?". When the server slows down, so does
  the load. Good for finding maximum throughput.

Open model (--rate N)
  N requests every second on a fixed schedule, whether or not earlier ones
  came back. Answers "what do users wait at N requests per second?". Real
  users behave like this: they do not wait for each other.

Coordinated omission (CO)
  The closed model's blind spot. When the server stalls, a closed-loop tool
  stops sending, so the requests users would have sent during the stall are
  never measured and p99 looks far too good. With --rate, brench times each
  request from when it was due, so waiting in line counts.

Service time
  Latency from when a request was actually sent. Next to the scheduled-time
  latency of a --rate run, the gap is time spent waiting to be sent.

Dropped
  With --rate, requests that were due while --max-in-flight requests were
  already open. Counted, never silently skipped: the target could not keep up.

Warmup (--warmup D)
  Load sent first and left out of every number, so cold caches, JIT and new
  connections do not skew the result.

Success rate, errors
  Share of responses with a 2xx or 3xx status. Network errors (refused,
  timeout, reset) and 4xx/5xx statuses are listed by kind.

Significant (brench vs, brench gate)
  The difference is unlikely to be noise: brench ran both sides in
  interleaved rounds and tested them (vs: Mann-Whitney U; gate: Wilcoxon;
  default p < 0.05). "No significant difference" is an answer, not a
  failure.

Longer version with examples: docs/guide/glossary.md
`
