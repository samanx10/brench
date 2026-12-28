// Display texts for the parts of a result the CLI adds: the run --baseline
// comparison, response checks and test data. Pure functions (no DOM), so a
// Go test runs them under node and compares them with internal/baseline.Rows
// and the HTML report.

const sign = (v, d) => `${v >= 0 ? '+' : '-'}${Math.abs(v).toFixed(d)}`;
const trim = (v) => String(Math.round(v * 1000) / 1000);

/** p as internal/stats.FormatP writes it: two significant digits. */
export function formatP(p) {
  if (!(typeof p === 'number') || Number.isNaN(p) || p < 0) return 'n/a';
  if (p < 0.001) return '< 0.001';
  if (p >= 0.995) return '1.0';
  const digits = 1 - Math.floor(Math.log10(p));
  const scale = 10 ** digits;
  let r = Math.round(p * scale) / scale;
  if (p < 0.05 && r >= 0.05) r = Math.floor(p * scale) / scale;
  return r.toFixed(digits);
}

function value(m, v) {
  if (m.name === 'rps') return `${v.toFixed(1)} req/s`;
  if (m.name === 'errorRate') return `${v.toFixed(2)}%`;
  if (v >= 100) return `${v.toFixed(0)} ms`;
  if (v >= 10) return `${v.toFixed(1)} ms`;
  return `${v.toFixed(2)} ms`;
}
function delta(m) {
  const c = m.change || 0;
  if (m.name === 'errorRate') return `${sign(c, 2)} pp`;
  if (Math.abs(c) < 0.01 && c !== 0) return `${sign(c * 100, 1)}%`;
  return `${sign(c * 100, 0)}%`;
}
function test(m) {
  if (m.p === undefined || m.p === null) return 'not tested, low confidence';
  if (m.significant) return 'significant';
  return `not significant, p = ${formatP(m.pAdjusted)}`;
}
function limit(m) {
  if (m.threshold === undefined || m.threshold === null) return '';
  if (m.name === 'errorRate') return `+${trim(m.threshold)} pp`;
  if (m.name === 'rps') return `-${trim(m.threshold * 100)}%`;
  return `+${trim(m.threshold * 100)}%`;
}

/** The comparison's metrics as rows of texts, like baseline.Rows in Go. */
export function baselineRows(b) {
  if (!b || !Array.isArray(b.metrics)) return [];
  return b.metrics.map((m) => ({
    metric: m.name === 'errorRate' ? 'error rate' : m.name,
    baseline: value(m, m.baseline || 0), current: value(m, m.current || 0),
    change: delta(m), test: test(m), limit: limit(m), status: m.status || '',
  }));
}

/** The heading and method sentence of the baseline panel (as the HTML report). */
export function baselineHead(b) {
  const runs = b.runs === 1 ? '1 saved run' : `${b.runs || 0} saved runs`;
  let head = `Against ${b.source || 'the baseline'} (${runs})`;
  if (b.ref) head += `, ref ${b.ref}`;
  let note = b.method === 'windows'
    ? `Changes use the whole-run numbers; significance is a Mann-Whitney test over per-second windows with Holm correction (alpha ${b.alpha}). Confidence ${b.confidence}: the two runs were measured at different times.`
    : `Too few per-second windows to test significance: changes only (confidence ${b.confidence}).`;
  if (b.failOn) note += ` Fails on: ${b.failOn}.`;
  return { head, note };
}

/** Pill class of a baseline status. */
export const baselinePill = (s) => ({ regression: 'pill pill-fail', worse: 'pill pill-warn', better: 'pill pill-pass' }[s] || 'pill');

/** Response checks as rows: name (step: check), passes, fails, pass rate text. */
export function checkRows(checks) {
  if (!Array.isArray(checks)) return [];
  return checks.map((c) => {
    const n = (c.passes || 0) + (c.fails || 0);
    let pct = 'n/a';
    if (n > 0) {
      const f = ((c.passes || 0) / n) * 100;
      pct = c.fails > 0 && f > 99.99 ? '>99.99%' : `${f.toFixed(2)}%`;
    }
    return { name: c.step ? `${c.step}: ${c.name}` : c.name, passes: c.passes || 0, fails: c.fails || 0, pct };
  });
}

// The counts behind some failures and requests, one line each: the same
// sentences as internal/render (CheckNotes, ExtractNotes, ResentNote).
const group = (n) => String(Math.round(n)).replace(/\B(?=(\d{3})+(?!\d))/g, ',');
const pl = (n, one, many) => (n === 1 ? one : many);
/** checkNotes(checks): why some of a check's failures failed (a cut body, a failed template). */
export function checkNotes(checks) {
  if (!Array.isArray(checks)) return [];
  return checks.flatMap((c) => {
    const why = [];
    if (c.cut > 0) why.push(`${group(c.cut)} read a body cut at MAX_RESPONSE_BODY_BYTES`);
    if (c.templateErrors > 0) why.push(`${group(c.templateErrors)} failed because the check's template failed`);
    if (!why.length) return [];
    return [`${c.step ? `${c.step}: ${c.name}` : c.name}: of ${group(c.fails || 0)} ${pl(c.fails, 'failure', 'failures')}, ${why.join('; ')}`];
  });
}
/** extractNotes(steps, mode): per step and variable, the responses an extract found nothing in. */
export function extractNotes(steps, mode) {
  if (!Array.isArray(steps)) return [];
  const sent = mode === 'sequence' ? '"<no value>"' : '"<no value>" or an earlier response\'s value';
  return steps.flatMap((st) => Object.keys(st.extractMisses || {}).filter((k) => st.extractMisses[k] > 0).sort()
    .map((k) => `${st.name}: extract ${k} found nothing in ${group(st.extractMisses[k])} of ${group(st.requests || 0)} ${pl(st.requests, 'response', 'responses')}; requests using it sent ${sent}`));
}
/** resentNote(result): requests sent twice after a kept-alive connection failed under them, or ''. */
export function resentNote(r) {
  const n = (r && r.resent) || 0;
  if (n <= 0) return '';
  return `${group(n)} ${pl(n, 'request was', 'requests were')} sent twice: a kept-alive connection failed under ${pl(n, 'it', 'them')}, so brench sent ${pl(n, 'it', 'them')} again on a new one; only the second answer is counted`;
}

/** One sentence per test-data source (never values). */
export function dataLines(data) {
  if (!Array.isArray(data)) return [];
  return data.map((d) => {
    const rows = new Intl.NumberFormat('en-US').format(d.rows || 0);
    let s = d.step ? `Test data ${d.source} (step ${d.step}): ${rows} rows, ${d.mode}.` : `Test data ${d.source}: ${rows} rows, ${d.mode}.`;
    if (d.note) s += ` ${d.note}`;
    return s;
  });
}

// ---------- client CPU and agents (environment.clientCpuPct, environment.agents) ----------
/** ClientCPUWarnPct in internal/insights: above it brench itself may be the bottleneck. */
export const CPU_WARN_PCT = 85;
const NN = '\u202F';
const thousands = (v) => String(Math.round(Math.abs(v))).replace(/\B(?=(\d{3})+(?!\d))/g, ',');

/** cpuText(pct): whole percents, "<1%" below one; '' when not measured (like the HTML report). */
export function cpuText(pct) {
  if (!(typeof pct === 'number') || !(pct > 0)) return '';
  return pct < 1 ? '<1%' : `${Math.round(pct)}%`;
}

/**
 * agentRows(env) -> [{ label, status, error, share, requests, offset, rtt, cpu, cpuHot, failed }]
 * One row per load agent of a distributed run, the same texts as the HTML
 * report's Agents table (rptAgents in internal/server/report.go).
 */
export function agentRows(env) {
  return ((env && env.agents) || []).map((a) => {
    const share = a.schedule ? a.schedule : a.rate > 0 ? `${thousands(a.rate)}${NN}req/s` : a.workers > 0 ? `${thousands(a.workers)} workers` : '—';
    const cpu = cpuText(a.clientCpuPct);
    return {
      label: a.label || '', status: a.status || '—', error: a.error || '', share,
      requests: thousands(a.requests || 0), offset: `${(a.clockOffsetMs || 0).toFixed(1)}${NN}ms`, rtt: `${(a.rttMs || 0).toFixed(1)}${NN}ms`,
      cpu: cpu || '—', cpuHot: a.clientCpuPct > CPU_WARN_PCT, failed: a.status === 'failed' || !!a.error,
    };
  });
}

/**
 * sideCpuRows(c, labelA, labelB) -> [{ k, v }]: each side's brench CPU in a
 * comparison (a.result.environment.clientCpuPct), the same texts as the HTML
 * report's setup ("brench CPU · node", "31% of the CPUs it may use"); sides
 * without a measurement are left out.
 */
export function sideCpuRows(c, labelA, labelB) {
  const out = [];
  [[labelA, c && c.a], [labelB, c && c.b]].forEach(([label, side]) => {
    const t = cpuText(side && side.result && side.result.environment && side.result.environment.clientCpuPct);
    if (t) out.push({ k: `brench CPU · ${label}`, v: `${t} of the CPUs it may use` });
  });
  return out;
}
