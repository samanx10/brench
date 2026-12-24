// One plain sentence per number. Shown inline next to the number, never only on hover.
export const HINT = {
  throughput: 'Requests that finished per second, averaged over the measured window.',
  targetRps: 'The rate you asked for. If the achieved rate is lower, the target or brench could not keep up.',
  requests: 'Every request in the measured window. Warmup is not included.',
  successRate: 'Share of requests that got a 2xx or 3xx response.',
  errors: 'Requests with a 4xx or 5xx status, or no response at all.',
  dropped: 'Requests the schedule wanted to send while max in-flight was full. Counted, never hidden.',
  inFlight: 'Requests sent and still waiting for a response.',
  elapsed: 'Time into the measured window.',
  p50: 'Half of all requests were faster than this. The typical experience.',
  p90: '9 in 10 requests were faster than this.',
  p95: '95 in 100 requests were faster than this.',
  p99: '1 in 100 requests was slower than this. At scale, that is a lot of people.',
  p999: '1 in 1,000 requests was slower than this. Needs at least 1,000 requests to mean much.',
  max: 'The single slowest request. Exact, not sampled.',
  min: 'The single fastest request.',
  avg: 'The mean. A few slow requests hide inside it, so read the percentiles.',
  stdDev: 'How spread out latencies are. Large next to the average means an uneven ride.',
  latencyOpen: 'Measured from when each request was due on the schedule, so waiting in line counts.',
  latencyClosed: 'Measured from when each request was actually sent (service time).',
  serviceTime: 'From actually sending to the full response. A closed-loop tool samples slow stretches less often, so it usually reports lower.',
  lateStarts: 'Requests that left more than 1 ms after their slot: senders were busy, or the load generator woke late.',
  jitter: 'No request waited for a free sender, so this gap is the load generator starting late (timer jitter), not the target.',
  precision: 'HDR histogram over every request: 1 µs unit, under 0.1% error. Values show 4 significant digits.',
  maxQueue: 'The longest any request waited past its slot before it could be sent.',
  hidden: 'Waiting before the request could be sent: p99 from the due time minus service-time p99.',
  dns: 'Looking up the host name. Only for new connections.',
  connect: 'Opening the TCP connection. Only for new connections.',
  tls: 'The TLS handshake. Only for new HTTPS connections.',
  ttfb: 'From the request being sent to the first byte back: mostly the server thinking.',
  transfer: 'From the first byte to the last: downloading the body.',
  connReuse: 'Requests that reused an open connection and skipped DNS, connect and TLS.',
  histogram: 'How many requests took each amount of time. A long tail to the right is where users suffer.',
  scatter: 'Each dot is one request: when it was due (x) and how long it took (y). Up to 5,000 picked at random.',
  perSecond: 'One point per second of the run, for that second only. Not a running average.',
  warmup: 'Load sent first to warm connections and caches. Never counted in any number.',
};

// Summary tiles carry a hint of six words or fewer. The full plain-English meaning of each
// percentile lives once, in the percentile table.
export const TILE = {
  p99: 'Slowest 1 in 100 requests.',
  p99Due: 'Slowest 1 in 100, from due time.',
  p99Live: 'Slowest 1 in 100, this second.',
  throughput: 'Finished per second, on average.',
  throughputLive: 'Finished in the last closed second.',
  success: 'Got a 2xx or 3xx.',
  requests: 'Measured window only, no warmup.',
  dropped: 'Not sent: in-flight cap was full.',
  droppedClosed: 'Only fixed-rate runs drop requests.',
  failedLive: 'Failed in the last closed second.',
  inFlight: 'Sent, still waiting for a reply.',
};

export const MODE_EXPLAIN = {
  'constant-rate': '<strong>Fixed rate</strong> sends requests on a schedule, whether or not earlier ones came back, the way real users arrive. Latency counts from when each request was due, so queueing shows up in the numbers.',
  closed: '<strong>Concurrency</strong> runs N clients that each wait for a reply before sending the next request. Good for "how fast can N clients go", but when the target slows down the clients slow down too, so queueing never shows in the latency.',
};

export const SCENARIO_EXPLAIN = {
  sequence: 'Each iteration runs every step in order, like one user: log in, create, fetch. Values pulled out with <strong>extract</strong> are available to later steps as <code>{{.Vars.name}}</code>.',
  weighted: 'Each request picks one step at random, in proportion to its weight. Use it to mix independent endpoints, for example 80% reads and 20% writes.',
};
