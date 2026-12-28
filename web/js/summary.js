// "In plain words" and "What next" for a run. The reading itself (verdict,
// trust, ranked findings, next steps) is brench's internal/insights, the same
// one the terminal, Markdown, HTML and MCP readings use: the server sends it as
// result.insights (GET /api/tests/{id}/results, the WebSocket final frame) or
// reads any result on POST /api/insights. Nothing here judges the numbers
// again; this file arranges the reading and turns finding ids into form
// actions. Pure functions, so node tests run them without a page.
import { fmtInt, isNum } from './util.js';

const TONE = { critical: 'bad', warning: 'warn' };
const LEVEL = { high: 'solid', medium: 'caveats', low: 'weak' };

/**
 * reading(rep, { demo }) -> null when there is no reading, else {
 *   tone: 'good' | 'warn' | 'bad',          // from the most severe finding
 *   verdict: string,                        // insights' one-sentence headline
 *   trust: { level: 'solid' | 'caveats' | 'weak', name: 'high' | 'medium' | 'low', why: string },
 *   findings: [{ id, severity, title, detail, next }],
 *   notes: [string]                         // UI context insights cannot know (the demo target)
 * }
 */
export function reading(rep, { demo = false } = {}) {
  if (!rep || typeof rep !== 'object' || !Array.isArray(rep.findings)) return null;
  const findings = rep.findings.map((f) => ({ id: f.id, severity: f.severity || 'info', title: f.title || '', detail: f.detail || '', next: f.next || '' }));
  const top = findings[0];
  const notes = [];
  if (demo) notes.push('The demo target runs inside this brench process and shares its CPU with the load generator: good for learning the UI, not a measurement of anything real.');
  return {
    tone: (top && TONE[top.severity]) || 'good',
    verdict: rep.verdict || '',
    trust: { level: LEVEL[rep.trust] || 'caveats', name: rep.trust || 'medium', why: rep.trustWhy || '' },
    findings,
    notes,
  };
}

const has = (rep, id) => !!(rep && Array.isArray(rep.findings) && rep.findings.some((f) => f.id === id));
const serious = (rep) => !!(rep && Array.isArray(rep.findings) && rep.findings.some((f) => f.severity === 'warning' || f.severity === 'critical'));

/**
 * whatNext(v, rep) -> [{ id, label, why, patch? }]. Form actions for the
 * findings in rep (insights): patch is a TestConfig change the report can apply
 * to the form ({} for actions that are not a config change).
 */
export function whatNext(v, rep) {
  const out = [];
  const w = v.words;
  const total = v.total || 0;
  const open = v.executor === 'constant-rate';
  const cfg = v.cfg || {};
  const MAX_RATE = 10000;
  // --rate's unit (iterations/s in a sequence scenario) and the throughput in it
  const unit = v.rateUnit || w.rate;
  const tput = v.rateThroughput || v.throughput;
  if (!total || has(rep, 'no-requests')) return [{ id: 'rerun', label: 'Run it again', why: 'Check the target is up and the URL is right, then try again.' }];
  if (v.failed === total) return [{ id: 'rerun', label: 'Fix the target and run again', why: 'Every request failed: check the status table, the URL, headers and auth first.'.replace('request', w.one) }];
  const healthy = rep ? !serious(rep) : false;
  if ((has(rep, 'closed-loop') || (!rep && !open)) && !w.gap && v.throughput > 0) {
    const r = Math.max(1, Math.round(tput * 0.8));
    out.push({ id: 'fixed', label: `Try a fixed rate of ${fmtInt(r)} ${unit}`, why: 'About 80% of what this run reached: shows the latency users would feel, waiting in line included.', patch: { executor: 'constant-rate', requestsPerSecond: Math.min(MAX_RATE, r), maxInFlight: 0 } });
  }
  if (open && healthy && v.targetRps) {
    const r = Math.min(MAX_RATE, v.targetRps * 2);
    if (r > v.targetRps) out.push({ id: 'push', label: `Push harder: ${fmtInt(r)} ${unit}`, why: 'This rate was comfortable. Doubling it finds where latency starts to climb.', patch: { requestsPerSecond: r } });
  }
  const behind = has(rep, 'rate-missed') || has(rep, 'queueing') || has(rep, 'errors') || has(rep, 'timeouts') || has(rep, 'saturation');
  if (open && behind && v.targetRps > 1) {
    const r = Math.max(1, Math.round(Math.min(v.targetRps, tput || v.targetRps) * 0.5));
    out.push({ id: 'ease', label: `Back off to ${fmtInt(r)} ${unit}`, why: 'This rate was too much (errors, queueing or a missed target). Half finds a comfortable rate to compare against.', patch: { requestsPerSecond: r } });
  }
  if (!open && (has(rep, 'errors') || has(rep, 'timeouts')) && (cfg.workers || 0) > 1) {
    const c = Math.max(1, Math.round(cfg.workers / 2));
    out.push({ id: 'fewer', label: `Fewer clients: ${fmtInt(c)}`, why: 'Errors under this concurrency: halve it to find where they start.', patch: { workers: c } });
  }
  if (has(rep, 'short-run') || has(rep, 'few-samples') || (!rep && (total < 1000 || v.durationSec < 30))) {
    out.push({ id: 'longer', label: 'Run for 60 seconds', why: 'A longer run gives a steadier p99 and catches slow moments a short one misses.', patch: { durationSeconds: 60, requests: 0, warmupSeconds: Math.max(cfg.warmupSeconds || 0, 5) } });
  } else if ((has(rep, 'warm-up') || !v.warmupSec) && !w.gap && !(cfg.stages && cfg.stages.length)) {
    out.push({ id: 'warmup', label: 'Add 5 seconds of warmup', why: 'Keeps cold connections and caches out of the numbers.', patch: { warmupSeconds: 5 } });
  }
  if (healthy && !v.assertions && !v.slo && isNum(v.latency.p99) && v.latency.p99 > 0) {
    const g = Number((v.latency.p99 * 1.25).toPrecision(2));
    out.push({ id: 'gate', label: `Add an SLO: p99 under ${g} ms`, why: '25% above this run. Later runs fail (exit 1 in CI) when they get slower, which is how regressions get caught.', patch: { slo: `p99<${g}ms,error-rate<1%` } });
  }
  out.push({ id: 'rerun', label: 'Run it again', why: 'Repeat 3 times before you trust a change: differences smaller than the run-to-run spread are noise.' });
  if (w.proto === 'http' || w.proto === 'websocket' || w.proto === 'grpc') out.push({ id: 'compare', label: 'Compare with another URL', why: 'The Compare tab runs two targets in alternating rounds and says whether the difference is real.' });
  return out.slice(0, 5);
}

/** applyPatch(cfg, patch): a copy of cfg with patch applied (assertions merged). */
export function applyPatch(cfg, patch = {}) {
  const out = { ...cfg, ...patch };
  if (patch.assertions) out.assertions = { ...(cfg.assertions || {}), ...patch.assertions };
  if (patch.executor === 'constant-rate' && !(patch.maxInFlight > 0)) delete out.maxInFlight;
  // a new rate with the cap brench picked for the old one: let it pick again (rate, 10 to 1,000)
  const auto = (r) => Math.min(1000, Math.max(10, r || 0));
  if (patch.requestsPerSecond && cfg.maxInFlight && cfg.maxInFlight === auto(cfg.requestsPerSecond)) { delete out.maxInFlight; out.workers = auto(patch.requestsPerSecond); }
  // a fixed rate with stages: the stages set the rate, a single rate replaces them
  if (patch.requestsPerSecond && out.stages) delete out.stages;
  return out;
}

/** sloLines(slo) -> [{ pass, text }] for the slo block (models.SLOResult). */
export function sloLines(slo) {
  if (!slo || !Array.isArray(slo.checks)) return [];
  const num = (x) => (Number.isInteger(x) ? String(x) : Math.abs(x) >= 100 ? x.toFixed(1) : x.toFixed(2));
  return slo.checks.map((c) => ({
    pass: !!c.pass,
    text: c.measured === false
      ? `${c.metric} ${c.op} ${c.threshold}${c.unit || ''}: not measured (no requests)`
      : `${c.metric} ${num(c.actual)}${c.unit || ''} (want ${c.op} ${c.threshold}${c.unit || ''})`,
  }));
}
