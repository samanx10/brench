// Pure maths for two report charts, shared by the web report (charts.js) and kept
// in step with the HTML report (internal/server/report_nines.go; a Go test runs
// both on the same input):
//   - Latency by percentile (Gil Tene's "nines" chart): x is how many nines
//     (-log10(1 - F)), so 90%, 99%, 99.9% get equal room, y is latency.
//   - Latency heatmap: seconds across, log latency bands up, count per cell: from
//     the engine's per-second histograms (intervals[].heat, every request) when the
//     report has them, else from the sampled requests.

/** nines(F): -log10(1-F); for F >= 1 the last resolvable nine, log10(n). */
export function nines(f, n) {
  if (f >= 1) return Math.log10(Math.max(1, n));
  if (f <= 0) return 0;
  return -Math.log10(1 - f);
}
export const NINES_LABELS = ['0%', '90%', '99%', '99.9%', '99.99%', '99.999%', '99.9999%'];

/**
 * ninesSteps(buckets): the step line of latency by percentile from histogram buckets
 * ([{leMs, count}] ascending). Returns { n, xMax, lo, hi, log, steps: [{x0, x1, y}] }:
 * for percentiles between x0 and x1 (in nines) the latency is y (the bucket's upper
 * bound). null when there are no requests.
 */
export function ninesSteps(buckets) {
  const b = (buckets || []).filter((x) => x && x.leMs > 0 && x.count > 0);
  const n = b.reduce((a, x) => a + x.count, 0);
  if (!n) return null;
  let cum = 0, prev = 0;
  const raw = b.map((x) => { cum += x.count; const s = { x0: nines(prev, n), x1: nines(cum / n, n), y: x.leMs }; prev = cum / n; return s; });
  const maxN = raw[raw.length - 1].x1;
  const xMax = Math.min(Math.max(Math.ceil(maxN - 1e-9), 2), 6);
  const steps = raw.filter((s) => s.x0 < xMax).map((s) => ({ ...s, x1: Math.min(s.x1, xMax) }));
  const lo = b[0].leMs, hi = b[b.length - 1].leMs;
  return { n, xMax, lo, hi, log: hi / lo > 100, steps };
}

/**
 * heatBins(samples, durationSec): counts per (second, latency band) from samples
 * ([{t, latencyMs}]). Bands are log-spaced, 4 per decade, from floor(log10(lo)) to
 * ceil(log10(hi)). Columns are 1 s, or ceil(duration / 120) s for longer runs.
 * Returns { cols, rows, colSec, e0, e1, perDecade, max, plotted, cells: Int32Array(cols*rows) }
 * (cell index = col*rows + row, row 0 = fastest band); null under 50 samples.
 */
export const HEAT_MIN_SAMPLES = 50;
export function heatBins(samples, durationSec) {
  const s = (samples || []).filter((p) => p && p.latencyMs > 0 && Number.isFinite(p.latencyMs));
  if (s.length < HEAT_MIN_SAMPLES) return null;
  let lo = Infinity, hi = 0, tmax = durationSec || 0;
  for (const p of s) { lo = Math.min(lo, p.latencyMs); hi = Math.max(hi, p.latencyMs); tmax = Math.max(tmax, p.t); }
  const perDecade = 4;
  const e0 = Math.floor(Math.log10(lo));
  let e1 = Math.ceil(Math.log10(hi));
  if (e1 <= e0) e1 = e0 + 1;
  const rows = (e1 - e0) * perDecade;
  const colSec = tmax > 120 ? Math.ceil(tmax / 120) : 1;
  const cols = Math.max(1, Math.ceil(tmax / colSec));
  const cells = new Int32Array(cols * rows);
  let max = 0;
  for (const p of s) {
    const c = Math.min(cols - 1, Math.floor(Math.max(0, p.t || 0) / colSec));
    const r = Math.min(rows - 1, Math.max(0, Math.floor((Math.log10(p.latencyMs) - e0) * perDecade)));
    const v = ++cells[c * rows + r];
    if (v > max) max = v;
  }
  return { cols, rows, colSec, e0, e1, perDecade, max, plotted: s.length, cells };
}
/**
 * heatFromIntervals(series, durationSec): the same grid as heatBins, from the
 * engine's per-second band counts (intervals[].heat / heatBand0: band k holds
 * [10^(k/4), 10^((k+1)/4)) ms). Every request is counted, so it is exact; plotted
 * is the number of requests and exact is true. null when a window with requests
 * has no counts (older reports, inexact distributed seconds) or no request was made.
 */
export function heatFromIntervals(series, durationSec) {
  const ivs = (series || []).filter((x) => x && x.requests > 0);
  if (!ivs.length) return null;
  let lo = Infinity, hi = -Infinity, total = 0;
  for (const iv of ivs) {
    if (!Array.isArray(iv.heat) || !iv.heat.length) return null;
    const b0 = iv.heatBand0 || 0;
    let sum = 0;
    iv.heat.forEach((n, i) => { if (n > 0) { lo = Math.min(lo, b0 + i); hi = Math.max(hi, b0 + i); sum += n; } });
    if (sum !== iv.requests) return null;
    total += sum;
  }
  const perDecade = 4;
  const e0 = Math.floor(lo / perDecade);
  let e1 = Math.ceil((hi + 1) / perDecade);
  if (e1 <= e0) e1 = e0 + 1;
  const rows = (e1 - e0) * perDecade;
  let tmax = durationSec || 0;
  for (const iv of series) tmax = Math.max(tmax, iv.t || 0);
  const colSec = tmax > 120 ? Math.ceil(tmax / 120) : 1;
  const cols = Math.max(1, Math.ceil(tmax / colSec));
  const cells = new Int32Array(cols * rows);
  let max = 0;
  for (const iv of ivs) {
    const w = Math.max(0, Math.ceil((iv.t || 0) - 1e-9) - 1); // the window: t is its end
    const c = Math.min(cols - 1, Math.floor(w / colSec));
    const b0 = iv.heatBand0 || 0;
    iv.heat.forEach((n, i) => {
      if (!(n > 0)) return;
      const r = Math.min(rows - 1, Math.max(0, b0 + i - e0 * perDecade));
      const v = (cells[c * rows + r] += n);
      if (v > max) max = v;
    });
  }
  return { cols, rows, colSec, e0, e1, perDecade, max, plotted: total, cells, exact: true };
}
/** The report's heatmap: exact from the per-second counts, else from the samples. */
export const heatFor = (series, samples, durationSec) => heatFromIntervals(series, durationSec) || heatBins(samples, durationSec);
/** Cell opacity: 0.12 + 0.88 * sqrt(count / max), so one request still shows. */
export const heatAlpha = (count, max) => (count > 0 && max > 0 ? 0.12 + 0.88 * Math.sqrt(count / max) : 0);
