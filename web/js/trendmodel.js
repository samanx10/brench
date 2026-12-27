// The Trends chart as numbers: where each run goes, the line through the
// comparable runs, the axis ticks, and the texts of a step. Pure functions
// (no DOM), so a Go test runs them under node and checks them against
// internal/trend (ValueText, ChangeText, TestText). The reading itself is
// written by the server (internal/trend); nothing here judges a change.

/** A metric's value with its unit, like trend.ValueText. */
export function valueText(metric, v) {
  if (metric === 'rps') return `${v.toFixed(1)} req/s`;
  if (metric === 'errors') return `${v.toFixed(2)}%`;
  if (v >= 100) return `${v.toFixed(0)} ms`;
  if (v >= 10) return `${v.toFixed(1)} ms`;
  return `${v.toFixed(2)} ms`;
}

const signed = (v, d) => `${v >= 0 ? '+' : '-'}${Math.abs(v).toFixed(d)}`;

/** A step's change, like trend.ChangeText: "+18%", "-3.2%", "+0.40 pp". */
export function changeText(metric, ch) {
  if (metric === 'errors') return `${signed(ch, 2)} pp`;
  if (Math.abs(ch) < 0.1) return `${signed(ch * 100, 1)}%`;
  return `${signed(ch * 100, 0)}%`;
}

/** p as internal/stats.FormatP writes it, in trend.PText's words. */
export function pText(p) {
  let s;
  if (!(typeof p === 'number') || Number.isNaN(p) || p < 0) s = 'n/a';
  else if (p < 0.001) s = '< 0.001';
  else if (p >= 0.995) s = '1.0';
  else {
    const digits = 1 - Math.floor(Math.log10(p));
    const scale = 10 ** digits;
    let r = Math.round(p * scale) / scale;
    if (p < 0.05 && r >= 0.05) r = Math.floor(p * scale) / scale;
    s = r.toFixed(digits);
  }
  return s.startsWith('<') ? `p ${s}` : `p = ${s}`;
}

const significant = (st) => st === 'worse' || st === 'better' || st === 'regression';

/** A step's test in words, like trend.TestText. */
export function testText(pt) {
  if (pt.change === undefined || pt.change === null) return '';
  if (!pt.status || pt.status === 'untested' || pt.p === undefined || pt.p === null) return 'not tested';
  return `${significant(pt.status) ? 'significant' : 'noise'}, ${pText(pt.p)}`;
}

/** A significant worsening: the chart marks it. */
export const isSlowdown = (pt) => pt.status === 'worse' || pt.status === 'regression';

/** The metric's name in a label. */
export function metricLabel(metric) {
  return { p50: 'p50', p95: 'p95', p99: 'p99', rps: 'Throughput', errors: 'Error rate' }[metric] || metric;
}

/** Nice axis ticks between lo and hi (about n of them). */
export function ticks(lo, hi, n = 4) {
  if (!(hi > lo)) {
    const v = hi;
    if (v === 0) { lo = 0; hi = 1; } else { lo = v - Math.abs(v) * 0.1; hi = v + Math.abs(v) * 0.1; }
  }
  const raw = (hi - lo) / n;
  const mag = 10 ** Math.floor(Math.log10(raw));
  const step = [1, 2, 2.5, 5, 10].map((m) => m * mag).find((s) => s >= raw) || 10 * mag;
  const start = Math.floor(lo / step) * step;
  const out = [];
  for (let v = start; v <= hi + step * 1e-9 && out.length < 12; v += step) out.push(Math.round(v / step) * step);
  if (out[out.length - 1] < hi) out.push(out[out.length - 1] + step);
  return out;
}

/**
 * Lays the trend out in a box of w x h pixels (pad: room for the axis).
 * Points keep the trend's order (oldest first) and are spaced evenly: runs
 * are events, not a time axis. Returns { pts, path, yTicks, x0, x1, y0, y1 }.
 */
export function layout(trend, w, h, pad = { l: 56, r: 16, t: 20, b: 34 }) {
  const all = (trend && trend.points) || [];
  const vals = all.map((p) => p.value);
  const ys = vals.length ? ticks(Math.min(...vals), Math.max(...vals)) : [0, 1];
  let lo = ys[0], hi = ys[ys.length - 1];
  if (!(hi > lo)) hi = lo + 1;
  const x0 = pad.l, x1 = w - pad.r, y0 = h - pad.b, y1 = pad.t;
  const inset = 10; // points stay clear of the axis labels
  const step = all.length > 1 ? (x1 - x0 - 2 * inset) / (all.length - 1) : 0;
  const pts = all.map((p, i) => ({
    i, id: p.id, comparable: !!p.comparable, slowdown: isSlowdown(p), value: p.value,
    x: all.length > 1 ? x0 + inset + i * step : (x0 + x1) / 2,
    y: y0 - ((p.value - lo) / (hi - lo)) * (y0 - y1),
  }));
  const line = pts.filter((p) => p.comparable);
  const path = line.map((p, k) => `${k ? 'L' : 'M'}${p.x.toFixed(1)},${p.y.toFixed(1)}`).join(' ');
  const yTicks = ys.map((v) => ({ v, y: y0 - ((v - lo) / (hi - lo)) * (y0 - y1) }));
  return { pts, path, yTicks, x0, x1, y0, y1 };
}

/** Decimals that tell ticks apart: 20, 40 -> 0; 2.5, 5 -> 1; 0.25 -> 2. */
export function tickDecimals(tks) {
  if (tks.length < 2) return 1;
  const step = Math.abs(tks[1] - tks[0]);
  return Math.min(3, Math.max(0, -Math.floor(Math.log10(step) + 1e-9) + (step / 10 ** Math.floor(Math.log10(step)) === 2.5 ? 1 : 0)));
}

/** The Trends view's address: #history/trends?target=...&metric=...&last=... */
export const TRENDS_HASH = '#history/trends';
const METRIC_NAMES = ['p50', 'p95', 'p99', 'rps', 'errors'];

/** Reads a Trends address; null when hash is not one. Unknown values are dropped. */
export function parseTrendsHash(hash) {
  if (typeof hash !== 'string' || !(hash === TRENDS_HASH || hash.startsWith(`${TRENDS_HASH}?`))) return null;
  const q = new URLSearchParams(hash.slice(TRENDS_HASH.length + 1));
  const out = {};
  if (q.get('target')) out.target = q.get('target');
  if (METRIC_NAMES.includes(q.get('metric'))) out.metric = q.get('metric');
  const n = Number(q.get('last'));
  if (Number.isInteger(n) && n >= 1 && n <= 500) out.last = n;
  return out;
}

/** Writes a Trends address. */
export function trendsHash({ target, metric, last }) {
  const q = new URLSearchParams();
  if (target) q.set('target', target);
  if (metric) q.set('metric', metric);
  if (last) q.set('last', String(last));
  const s = q.toString();
  return s ? `${TRENDS_HASH}?${s}` : TRENDS_HASH;
}

/** The accessible name of one run in the chart. */
export function pointLabel(trend, pt, when) {
  const parts = [`Run ${pt.i + 1}${when ? `, ${when}` : ''}`, `${metricLabel(trend.metric)} ${valueText(trend.metric, pt.value)}`];
  const p = trend.points[pt.i];
  if (!p.comparable) parts.push(`other load: ${p.shape}`);
  else if (p.change !== undefined && p.change !== null) parts.push(`${changeText(trend.metric, p.change)} on the run before, ${testText(p)}`);
  if (pt.slowdown) parts.push('significantly worse');
  return `${parts.join('; ')}. Open the run.`;
}

/** The 8 characters of a run id that tell runs apart: the start of a server
 * id (a UUID), the end of a CLI one ("cli-" and the start time in
 * nanoseconds). Same rule as trend.ShortID. */
export function shortRunId(id) {
  const s = String(id || '');
  if (s.length <= 8) return s;
  return s.startsWith('cli-') ? s.slice(-8) : s.slice(0, 8);
}
