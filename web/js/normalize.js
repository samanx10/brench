// Turns any stored FinalResult (schema 2, or schema 1 from older builds) into one
// view model, so the report, history and diff never have to guess field shapes.
import { isNum } from './util.js';
import { protoOf } from './proto.js';

const hasLat = (l) => l && (isNum(l.p50) || isNum(l.avg)) && (l.p50 || l.avg || l.max);

function latFromMetrics(m) {
  return {
    count: m.totalRequests, min: m.minLatencyMs, avg: m.avgLatencyMs,
    p50: m.p50LatencyMs, p90: m.p90LatencyMs, p95: m.p95LatencyMs, p99: m.p99LatencyMs,
    p999: m.p999LatencyMs || undefined, max: m.maxLatencyMs,
  };
}

export function executorOf(cfg, schema) {
  // schema 1 engines had only the closed executor (an RPS value was a throttle),
  // whatever the config asked for
  if (schema < 2) return 'closed';
  if (cfg.executor) return cfg.executor;
  return cfg.requestsPerSecond > 0 ? 'constant-rate' : 'closed';
}

export function normalize(r) {
  r = r || {};
  const schema = r.schemaVersion >= 2 ? r.schemaVersion : 1;
  const test = r.test || {};
  const cfg = test.config || {};
  const m = r.metrics || {};
  const executor = (schema >= 2 && r.omission && r.omission.executor) || executorOf(cfg, schema);
  const latency = hasLat(r.latency) ? r.latency : latFromMetrics(m);
  const total = m.totalRequests || latency.count || 0;
  const ok = isNum(m.successfulRequests) ? m.successfulRequests : Math.round(total * (r.successRate || 0) / 100);
  const failed = isNum(m.failedRequests) ? m.failedRequests : total - ok;

  let series = [], cumulative = false;
  if (Array.isArray(r.intervals) && r.intervals.length) {
    series = r.intervals;
  } else if (Array.isArray(r.timeSeries) && r.timeSeries.length) {
    // schema 1: cumulative snapshots; plot them but label them honestly
    cumulative = true;
    series = r.timeSeries.map((s) => ({
      t: s.elapsedSeconds, rps: s.requestsPerSecond, p50Ms: s.p50LatencyMs, p95Ms: s.p95LatencyMs,
      p99Ms: s.p99LatencyMs, maxMs: s.maxLatencyMs, failed: s.failedRequests, inFlight: s.activeWorkers,
    }));
  }
  const name = cfg.name || (cfg.scenario && cfg.scenario.name) || '';
  const words = protoOf(cfg, r.environment);
  const target = cfg.scenario && cfg.scenario.steps && cfg.scenario.steps.length
    ? `${cfg.scenario.steps.length}-step ${cfg.scenario.mode || 'weighted'} scenario`
    : words.proto === 'websocket' ? `WebSocket ${words.mode} ${cfg.url || ''}`
      : words.proto === 'grpc' ? `gRPC ${cfg.url || ''} ${(cfg.grpc && cfg.grpc.method) || ''}`.trim()
        : `${cfg.method || 'GET'} ${cfg.url || ''}`;
  return {
    raw: r, schema, id: test.id || '', status: test.status || m.status || '', error: test.error || '',
    createdAt: test.createdAt, startedAt: test.startedAt, endedAt: test.endedAt,
    cfg, name, target, executor, words, corrected: !!(r.omission && r.omission.corrected),
    durationSec: r.durationSec || m.elapsedSeconds || 0, warmupSec: r.warmupSec || 0, plannedSec: cfg.durationSeconds || 0,
    total, ok, failed, successRate: isNum(r.successRate) ? r.successRate : (total ? ok / total * 100 : 0),
    throughput: r.throughput || m.requestsPerSecond || 0,
    targetRps: r.targetRps || (executor === 'constant-rate' ? cfg.requestsPerSecond : 0) || 0,
    dropped: m.droppedIterations || (r.omission && r.omission.droppedIterations) || 0,
    latency, serviceTime: r.serviceTime || null, omission: r.omission || null, phases: r.phases || null,
    histogram: r.histogram || [], samples: r.samples || [], steps: r.steps || [],
    statusCodes: r.statusCodes || m.statusCodes || {}, errors: r.errors || m.errors || {},
    series, cumulative, environment: r.environment || null, assertions: r.assertions || null, slo: r.slo || null, insights: r.insights || null,
  };
}

export function intervalsCsv(v) {
  if (v.cumulative) {
    const head = 'elapsedSeconds,cumulativeRps,p50Ms,p95Ms,p99Ms,maxMs,failedTotal\n';
    return head + v.series.map((s) => [s.t, s.rps, s.p50Ms, s.p95Ms, s.p99Ms, s.maxMs, s.failed].join(',')).join('\n') + '\n';
  }
  const head = 't,requests,rps,ok,failed,p50Ms,p95Ms,p99Ms,maxMs,inFlight,dropped\n';
  return head + v.series.map((s) => [s.t, s.requests, s.rps, s.ok, s.failed, s.p50Ms, s.p95Ms, s.p99Ms, s.maxMs, s.inFlight, s.dropped].join(',')).join('\n') + '\n';
}
