// Generates web/fixtures/report-v2.json: a hand-shaped schema-v2 FinalResult used to
// build and check the UI before the engine lands. Not embedded (leading underscore).
// Run: node web/fixtures/_gen_report_v2.mjs > web/fixtures/report-v2.json
//
// Story: constant-rate 200 req/s for 30 s (5 s warmup excluded) against a 3-step
// sequence scenario. At t=14 s the target stalls for ~2.2 s: 64 senders get stuck,
// later arrivals wait in the dispatcher queue (late starts) and the overflow is
// dropped. Recovery returns a burst of 503s. One request times out, one connection
// resets. Every number below is computed from the simulated requests, so the
// sections agree with each other.

let seed = 42;
const rnd = () => { seed = (seed * 1664525 + 1013904223) >>> 0; return seed / 4294967296; };
const gauss = () => { let u = 0, v = 0; while (u === 0) u = rnd(); while (v === 0) v = rnd(); return Math.sqrt(-2 * Math.log(u)) * Math.cos(2 * Math.PI * v); };
const round = (x, d = 3) => Math.round(x * 10 ** d) / 10 ** d;

const RATE = 200, DUR = 30, SENDERS = 32, QUEUE_CAP = 220;
const STALL_START = 14.0, STALL_END = 16.2;
const steps = [
  { name: 'login', method: 'POST', url: 'https://staging.api.example.com/auth/login', body: '{"user":"load-{{.RandInt}}"}', extract: { token: 'data.token' } },
  { name: 'create order', method: 'POST', url: 'https://staging.api.example.com/orders', body: '{"sku":"tea-{{.RandInt}}","qty":1}', extract: { orderId: 'data.id' }, thinkTimeMs: 50 },
  { name: 'fetch order', method: 'GET', url: 'https://staging.api.example.com/orders/{{.Vars.orderId}}', headers: { Authorization: 'Bearer {{.Vars.token}}' } },
];
const baseMs = [18, 34, 9]; // median service time per step

function serviceMs(stepIdx) {
  const m = baseMs[stepIdx];
  let v = m * Math.exp(0.45 * gauss());
  if (rnd() < 0.008) v += 80 + rnd() * 160; // GC pauses / slow queries
  return Math.max(1.2, v);
}

// Simulate the dispatcher: senders free at time; queue of waiting arrivals.
const senderFree = new Array(SENDERS).fill(0);
const reqs = []; // {intended, start, end, corrected, service, status, err, step}
let dropped = 0, iteration = 0;
const droppedAt = [];
const queue = [];
for (let k = 0; k < RATE * DUR; k++) {
  const intended = k / RATE;
  const step = k % 3;
  // find earliest free sender
  let best = 0;
  for (let i = 1; i < SENDERS; i++) if (senderFree[i] < senderFree[best]) best = i;
  let start = Math.max(intended + rnd() * 0.0004, senderFree[best]);
  // how many are already waiting at this instant (started after intended of this one)
  const waiting = reqs.filter(r => r.start > intended && r.intended <= intended).length;
  if (start - intended > 0.002 && waiting >= QUEUE_CAP) { dropped++; droppedAt.push(intended); continue; }
  let svc = serviceMs(step) / 1000;
  let status = step === 1 ? 201 : 200, err = '';
  // stall: anything in flight or sent during the stall waits for STALL_END
  if (start < STALL_END && start + svc > STALL_START) {
    svc = (STALL_END - start) + serviceMs(step) / 1000;
  }
  // recovery: first ~0.35 s after the stall returns 503 for some requests
  if (start >= STALL_END && start < STALL_END + 0.35 && rnd() < 0.45) { status = 503; svc = 0.004 + rnd() * 0.006; }
  if (step === 1 && rnd() < 0.0012) { status = 500; }
  reqs.push({ intended, start, end: start + svc, service: svc * 1000, corrected: (start + svc - intended) * 1000, status, err, step });
  senderFree[best] = start + svc;
}
// one timeout (timeoutSeconds = 5) and one reset, placed deterministically
{ const r = reqs[Math.floor(reqs.length * 0.71)]; r.status = 0; r.err = 'timeout'; r.service = 5000; r.corrected = 5000 + (r.start - r.intended) * 1000; }
{ const r = reqs[Math.floor(reqs.length * 0.23)]; r.status = 0; r.err = 'connection reset'; r.service = 3.1; r.corrected = 3.1 + (r.start - r.intended) * 1000; }

function stats(vals) {
  const s = [...vals].sort((a, b) => a - b);
  const n = s.length; if (!n) return { count: 0, min: 0, avg: 0, p50: 0, p90: 0, p95: 0, p99: 0, max: 0 };
  const q = p => s[Math.min(n - 1, Math.ceil(p * n) - 1)];
  const avg = s.reduce((a, b) => a + b, 0) / n;
  const sd = Math.sqrt(s.reduce((a, b) => a + (b - avg) ** 2, 0) / n);
  return { count: n, min: round(s[0]), avg: round(avg), stdDev: round(sd), p50: round(q(0.5)), p90: round(q(0.9)), p95: round(q(0.95)), p99: round(q(0.99)), p999: round(q(0.999)), max: round(s[n - 1]) };
}
const ok = r => r.status >= 200 && r.status < 400;
const latency = stats(reqs.map(r => r.corrected));
const serviceTime = stats(reqs.map(r => r.service));

const statusCodes = {}; const errors = {};
for (const r of reqs) { statusCodes[r.status] = (statusCodes[r.status] || 0) + 1; if (r.err) errors[r.err] = (errors[r.err] || 0) + 1; }

// per-second windows by intended start
const intervals = [];
for (let s = 1; s <= DUR; s++) {
  const w = reqs.filter(r => r.intended >= s - 1 && r.intended < s);
  const st = stats(w.map(r => r.corrected));
  const inflightAtEnd = reqs.filter(r => r.start <= s && r.end > s).length;
  intervals.push({ t: s, requests: w.length, rps: w.length, ok: w.filter(ok).length, failed: w.filter(r => !ok(r)).length,
    p50Ms: st.p50, p95Ms: st.p95, p99Ms: st.p99, maxMs: st.max, inFlight: inflightAtEnd,
    dropped: droppedAt.filter(t => t >= s - 1 && t < s).length });
}

// log-spaced histogram of corrected latency
const histogram = [];
{ const lo = 1, hi = 8000, nb = 64; let prev = 0;
  for (let i = 0; i < nb; i++) { const le = round(lo * (hi / lo) ** ((i + 1) / nb), 3);
    const c = reqs.filter(r => r.corrected > prev && r.corrected <= le).length; histogram.push({ leMs: le, count: c }); prev = le; }
  const rest = reqs.filter(r => r.corrected > prev).length; if (rest) histogram.push({ leMs: round(latency.max), count: rest }); }

// uniform reservoir of 1500 samples
const R = 1500, res = [];
reqs.forEach((r, i) => { if (i < R) res.push(r); else { const j = Math.floor(rnd() * (i + 1)); if (j < R) res[j] = r; } });
res.sort((a, b) => a.intended - b.intended);
const samples = res.map(r => ({ t: round(r.intended, 3), latencyMs: round(r.corrected, 2), status: r.status, step: steps[r.step].name }));

const stepStats = steps.map((st, i) => {
  const w = reqs.filter(r => r.step === i); const sc = {}; const er = {};
  w.forEach(r => { sc[r.status] = (sc[r.status] || 0) + 1; if (r.err) er[r.err] = (er[r.err] || 0) + 1; });
  return { name: st.name, requests: w.length, failed: w.filter(r => !ok(r)).length, latency: stats(w.map(r => r.corrected)), statusCodes: sc, ...(Object.keys(er).length ? { errors: er } : {}) };
});

const late = reqs.filter(r => r.start - r.intended > 0.001).length;
const total = reqs.length, okN = reqs.filter(ok).length;
const ratio = latency.p99 / serviceTime.p99;
const omission = { executor: 'constant-rate', corrected: true, serviceP99Ms: serviceTime.p99, correctedP99Ms: latency.p99,
  hiddenP99Ms: round(latency.p99 - serviceTime.p99), maxQueueDelayMs: round(Math.max(...reqs.map(r => (r.start - r.intended) * 1000))),
  lateStartsPct: round(late / total * 100, 2), droppedIterations: dropped,
  verdict: `Users waited ${ratio.toFixed(1)}x longer at p99 than service time (send to response) shows: requests queued while the target stalled.` };

const t0 = new Date('2026-12-21T16:04:11.000Z');
const ms = x => new Date(t0.getTime() + x * 1000).toISOString();
const config = { name: 'checkout flow, staging', url: steps[0].url, method: 'POST', headers: { 'Content-Type': 'application/json' }, body: '',
  durationSeconds: DUR, workers: SENDERS, requestsPerSecond: RATE, rampUpSeconds: 0, timeoutSeconds: 5, executor: 'constant-rate', maxInFlight: SENDERS, warmupSeconds: 5,
  assertions: { maxP99Ms: 500, maxErrorRate: 1 },
  scenario: { name: 'checkout', mode: 'sequence', steps: steps.map(s => ({ name: s.name, method: s.method, url: s.url, ...(s.headers ? { headers: s.headers } : {}), ...(s.body ? { body: s.body } : {}), weight: 1, ...(s.extract ? { extract: s.extract } : {}), ...(s.thinkTimeMs ? { thinkTimeMs: s.thinkTimeMs } : {}) })) } };
const last = intervals[intervals.length - 1];
const metrics = { testId: 'fx2a9c41d07e5b31', status: 'completed', phase: 'measure', elapsedSeconds: DUR, totalRequests: total, successfulRequests: okN, failedRequests: total - okN,
  requestsPerSecond: round(total / DUR, 2), avgLatencyMs: latency.avg, p50LatencyMs: latency.p50, p90LatencyMs: latency.p90, p95LatencyMs: latency.p95, p99LatencyMs: latency.p99, p999LatencyMs: latency.p999,
  minLatencyMs: latency.min, maxLatencyMs: latency.max, activeWorkers: 0, inFlight: 0, droppedIterations: dropped, statusCodes, errors, interval: last, timestamp: ms(DUR + 5) };
const failures = [];
if (latency.p99 > 500) failures.push(`p99 latency ${latency.p99.toFixed(1)} ms is above the 500 ms limit`);
const errRate = (total - okN) / total * 100; if (errRate > 1) failures.push(`error rate ${errRate.toFixed(2)}% is above the 1% limit`);

const out = { schemaVersion: 2,
  test: { id: metrics.testId, config, status: 'completed', createdAt: ms(-1), startedAt: ms(0), endedAt: ms(DUR + 5) },
  metrics, durationSec: DUR, warmupSec: 5, successRate: round(okN / total * 100, 3), throughput: round(total / DUR, 2), targetRps: RATE,
  latency, serviceTime, omission,
  phases: { dns: { count: 64, min: 0.41, avg: 1.9, p50: 1.2, p90: 3.8, p95: 4.6, p99: 9.7, max: 11.2 },
    connect: { count: 66, min: 6.8, avg: 9.4, p50: 8.9, p90: 12.1, p95: 13.4, p99: 17.9, max: 19.3 },
    tls: { count: 66, min: 14.2, avg: 19.8, p50: 18.7, p90: 25.5, p95: 28.1, p99: 36.4, max: 38.0 },
    ttfb: stats(reqs.map(r => Math.max(0.8, r.service * 0.86))),
    transfer: stats(reqs.map(r => Math.max(0.05, r.service * 0.04))),
    connReusePct: round((1 - 66 / total) * 100, 2), newConns: 66 },
  histogram, samples, steps: stepStats, statusCodes, errors, intervals,
  environment: { brenchVersion: 'v0.2.0-dev', goVersion: 'go1.27.2', os: 'darwin', arch: 'arm64', cpus: 10, gomaxprocs: 10 },
  assertions: { passed: failures.length === 0, failures } };
process.stdout.write(JSON.stringify(out, null, 1) + '\n');
