// Hand-rolled canvas charts: per-second time series, request scatter, latency histogram.
// Colours come from CSS custom properties at draw time, so theme changes just redraw.
import { cssVar, fmtMs, fmtAxisMs, fmtRate, fmtInt, escapeHtml, statusClass, statusLabel, isNum } from './util.js';

const registry = new Set();
export function redrawAll() { registry.forEach((c) => c.draw()); }

function niceMax(v) {
  if (!(v > 0)) return 1;
  const p = Math.pow(10, Math.floor(Math.log10(v)));
  const f = v / p;
  const n = f <= 1 ? 1 : f <= 2 ? 2 : f <= 2.5 ? 2.5 : f <= 5 ? 5 : 10;
  return n * p;
}
function niceStep(range, target, quarter = false) {
  const raw = range / Math.max(1, target);
  const p = Math.pow(10, Math.floor(Math.log10(raw)));
  const f = raw / p;
  return (f <= 1 ? 1 : f <= 2 ? 2 : quarter && f <= 2.5 ? 2.5 : f <= 5 ? 5 : 10) * p;
}
/** round axis: returns {max, ticks[]} with ~n steps of 1/2/2.5/5 x 10^k */
function axis(v, n = 4) {
  if (!(v > 0)) v = 1;
  const st = niceStep(v, n, true);
  const max = Math.ceil(v / st - 1e-9) * st;
  const ticks = []; for (let x = 0; x <= max + st / 2; x += st) ticks.push(x);
  return { max, ticks };
}
/** integer axis (counts): whole-number steps of at least 1; nothing to count gives 0–1 */
function axisInt(v, n = 4) {
  if (!(v > 1)) return { max: 1, ticks: [0, 1] };
  const st = Math.max(1, Math.round(niceStep(v, n)));
  const max = Math.ceil(v / st - 1e-9) * st;
  const ticks = []; for (let x = 0; x <= max; x += st) ticks.push(x);
  return { max, ticks };
}
/** time axis in whole seconds; a label that rounds to one already shown is dropped */
function secondTicks(xMax, pw, X) {
  const step = Math.max(1, Math.round(niceStep(xMax || 1, Math.max(2, Math.floor(pw / 70)))));
  const out = [], seen = new Set();
  for (let t = 0; t <= xMax + 1e-9; t += step) { const lbl = Math.round(t); if (seen.has(lbl)) continue; seen.add(lbl); out.push({ v: lbl, x: X(lbl) }); }
  return out;
}
const col = (c) => (c && c.startsWith('--') ? cssVar(c) : c);

class Base {
  constructor(canvas, label) {
    this.canvas = canvas;
    this.ctx = canvas.getContext('2d');
    canvas.setAttribute('role', 'img');
    if (label) canvas.setAttribute('aria-label', label);
    const wrap = canvas.parentElement;
    this.tip = document.createElement('div');
    this.tip.className = 'chart-tip';
    this.tip.hidden = true;
    wrap.appendChild(this.tip);
    this.ro = new ResizeObserver(() => this.draw());
    this.ro.observe(canvas);
    canvas.addEventListener('pointermove', (e) => this.hover(e));
    canvas.addEventListener('pointerleave', () => { this.hoverX = null; this.hp = null; this.hi = null; this.tip.hidden = true; this.draw(); });
    registry.add(this);
  }
  destroy() { this.ro.disconnect(); registry.delete(this); this.tip.remove(); }
  setup() {
    const dpr = window.devicePixelRatio || 1;
    const r = this.canvas.getBoundingClientRect();
    this.W = Math.max(10, r.width); this.H = Math.max(10, r.height);
    if (this.canvas.width !== Math.round(this.W * dpr) || this.canvas.height !== Math.round(this.H * dpr)) {
      this.canvas.width = Math.round(this.W * dpr); this.canvas.height = Math.round(this.H * dpr);
    }
    const c = this.ctx;
    c.setTransform(dpr, 0, 0, dpr, 0, 0);
    c.clearRect(0, 0, this.W, this.H);
    c.font = `11px ${cssVar('--font-mono')}`;
    c.textBaseline = 'middle';
    return c;
  }
  showTip(htmlStr, x, y) {
    this.tip.innerHTML = htmlStr;
    this.tip.hidden = false;
    const tw = this.tip.offsetWidth, th = this.tip.offsetHeight;
    let left = x + 14; if (left + tw > this.W) left = x - tw - 14; if (left < 0) left = 0;
    let top = y - th / 2; if (top < 0) top = 0; if (top + th > this.H) top = this.H - th;
    this.tip.style.left = left + 'px'; this.tip.style.top = top + 'px';
  }
  frame(c, P, yTicks, yFmt, xTicks, xFmt, rightTicks, rightFmt) {
    c.strokeStyle = cssVar('--grid'); c.lineWidth = 1; c.fillStyle = cssVar('--ink-muted');
    c.textAlign = 'right';
    yTicks.forEach(({ v, y }) => {
      c.beginPath(); c.moveTo(P.l, Math.round(y) + 0.5); c.lineTo(this.W - P.r, Math.round(y) + 0.5); c.stroke();
      c.fillText(yFmt(v), P.l - 6, y);
    });
    if (rightTicks) { c.textAlign = 'left'; rightTicks.forEach(({ v, y }) => c.fillText(rightFmt(v), this.W - P.r + 6, y)); }
    c.textAlign = 'center'; c.textBaseline = 'top';
    xTicks.forEach(({ v, x }) => c.fillText(xFmt(v), x, this.H - P.b + 6));
    c.textBaseline = 'middle';
    c.strokeStyle = cssVar('--line-strong');
    c.beginPath(); c.moveTo(P.l, this.H - P.b + 0.5); c.lineTo(this.W - P.r, this.H - P.b + 0.5); c.stroke();
  }
}

/**
 * Per-second time series.
 * series: [{key, label, color, kind: 'line'|'bar'|'area', axis: 'left'|'right', dash}]
 * opts: {yFmt, rightFmt, xMax, target: {value, label}, unit}
 */
export class TimeChart extends Base {
  constructor(canvas, series, opts = {}) {
    super(canvas, opts.label);
    this.series = series; this.opts = opts; this.data = [];
  }
  update(data, opts) { this.data = data || []; if (opts) Object.assign(this.opts, opts); this.draw(); }
  draw() {
    const c = this.setup();
    const o = this.opts, d = this.data;
    const hasRight = this.series.some((s) => s.axis === 'right');
    let lmax = 0, rmax = 0;
    for (const p of d) for (const s of this.series) {
      const v = p[s.key]; if (!isNum(v)) continue;
      if (s.axis === 'right') rmax = Math.max(rmax, v); else lmax = Math.max(lmax, v);
    }
    if (o.target && isNum(o.target.value)) lmax = Math.max(lmax, o.target.value * 1.08);
    // an empty secondary axis (nothing dropped) is not drawn and takes no room
    const rightData = rmax > 0;
    const P = { l: 46, r: hasRight && rightData ? 40 : 12, t: 10, b: 22 };
    const pw = this.W - P.l - P.r, ph = this.H - P.t - P.b;
    const xMax = Math.max(o.xMax || 0, d.length ? d[d.length - 1].t : 0, 5);
    const LA = o.integer ? axisInt(lmax, 4) : axis(lmax * 1.03, 4), RA = axisInt(rmax, 2); lmax = LA.max; rmax = RA.max;
    const X = (t) => P.l + (t / xMax) * pw;
    const Y = (v) => P.t + ph - (v / lmax) * ph;
    const YR = (v) => P.t + ph - (v / rmax) * ph;
    this.geom = { P, X, xMax, pw };
    const yt = LA.ticks.map((v) => ({ v, y: Y(v) }));
    const rt = hasRight && rightData ? RA.ticks.map((v) => ({ v, y: YR(v) })) : null;
    const xt = secondTicks(xMax, pw, X);
    this.frame(c, P, yt, o.tickFmt || (o.yFmt === fmtMs ? fmtAxisMs : (o.yFmt || fmtRate)), xt, (v) => `${v}s`, rt, o.rightFmt || fmtInt);

    if (!d.length) {
      c.fillStyle = cssVar('--ink-muted'); c.textAlign = 'center'; c.font = `12px ${cssVar('--font-sans')}`;
      c.fillText(o.emptyText || 'Waiting for the first full second…', P.l + pw / 2, P.t + ph / 2);
      return;
    }
    if (o.target && isNum(o.target.value)) {
      c.save(); c.strokeStyle = col('--d-target'); c.setLineDash([5, 4]); c.lineWidth = 1.25;
      const y = Math.round(Y(o.target.value)) + 0.5;
      c.beginPath(); c.moveTo(P.l, y); c.lineTo(this.W - P.r, y); c.stroke(); c.restore();
      // label at the left end, above the line, where no bar or data label sits
      c.fillStyle = col('--ink-muted'); c.textAlign = 'left'; c.textBaseline = 'bottom';
      c.fillText(o.target.label || 'target', P.l + 4, Math.max(P.t + 12, y - 3)); c.textBaseline = 'middle';
    }
    const slot = pw / xMax;
    // bars first, so lines always draw on top of them
    for (const s of this.series) {
      if (s.kind !== 'bar') continue;
      const sy = s.axis === 'right' ? YR : Y;
      const bw = s.ghost ? Math.max(1.5, Math.min(4, slot * 0.3)) : Math.max(1.5, slot * 0.62);
      c.save(); c.fillStyle = col(s.color); if (s.ghost) c.globalAlpha = 0.4;
      for (const p of d) { const v = p[s.key]; if (!(v > 0)) continue; const x = X(p.t - 0.5); const y = sy(v); c.fillRect(x - bw / 2, y, bw, P.t + ph - y); }
      c.restore();
    }
    for (const s of this.series) {
      const sy = s.axis === 'right' ? YR : Y;
      const color = col(s.color);
      if (s.kind === 'bar') continue;
      c.save(); c.strokeStyle = color; c.lineWidth = s.width || 1.75; c.lineJoin = 'round';
      if (s.dash) c.setLineDash(s.dash);
      c.beginPath(); let started = false;
      for (const p of d) { const v = p[s.key]; if (!isNum(v)) { started = false; continue; } const x = X(p.t), y = sy(v); if (!started) { c.moveTo(x, y); started = true; } else c.lineTo(x, y); }
      c.stroke(); c.restore();
      if (s.kind === 'area') {
        c.save(); c.globalAlpha = 0.08; c.fillStyle = color; c.beginPath();
        c.moveTo(X(d[0].t), P.t + ph); for (const p of d) if (isNum(p[s.key])) c.lineTo(X(p.t), sy(p[s.key]));
        c.lineTo(X(d[d.length - 1].t), P.t + ph); c.closePath(); c.fill(); c.restore();
      }
    }
    if (this.hoverX != null) {
      let best = d[0];
      for (const p of d) if (Math.abs(X(p.t) - this.hoverX) < Math.abs(X(best.t) - this.hoverX)) best = p;
      const x = Math.round(X(best.t)) + 0.5;
      c.strokeStyle = cssVar('--line-strong'); c.lineWidth = 1; c.beginPath(); c.moveTo(x, P.t); c.lineTo(x, P.t + ph); c.stroke();
      const rows = this.series.map((s) => {
        const v = best[s.key]; const f = s.fmt || (s.axis === 'right' ? (o.rightFmt || fmtInt) : (o.yFmt || fmtRate));
        return `<div><i style="background:${col(s.color)}"></i>${escapeHtml(s.label)} <b>${escapeHtml(isNum(v) ? f(v) : '—')}</b>${escapeHtml(s.unit || o.unit || '')}</div>`;
      }).join('');
      this.showTip(`<div class="muted">second ${escapeHtml(Math.round(best.t))}</div>${rows}`, x, P.t + ph / 3);
    }
  }
  hover(e) { const r = this.canvas.getBoundingClientRect(); this.hoverX = e.clientX - r.left; this.draw(); }
}

// WebSocket and gRPC samples carry ok (they have no HTTP status): a failure
// is drawn like a 5xx. Other samples are classed by their status.
export const sampleClass = (p) => (p.ok === true ? 'ok' : p.ok === false ? '5xx' : statusClass(p.status));
const sampleColor = (p) => ({ ok: '--d-ok', '4xx': '--d-4xx', '5xx': '--d-5xx', net: '--d-net' })[sampleClass(p)];
const sampleLabel = (p) => (p.ok === true ? 'succeeded' : p.ok === false ? (p.error || 'failed') : statusLabel(p.status));

/** Request scatter: x = intended start (s), y = latency (log), colour = status. */
export class ScatterChart extends Base {
  constructor(canvas, opts = {}) { super(canvas, opts.label); this.opts = opts; this.samples = []; }
  update(samples, opts) { this.samples = samples || []; if (opts) Object.assign(this.opts, opts); this.draw(); }
  draw() {
    const c = this.setup(); const s = this.samples; const o = this.opts;
    const P = { l: 52, r: 12, t: 10, b: 22 };
    const pw = this.W - P.l - P.r, ph = this.H - P.t - P.b;
    let lo = Infinity, hi = 0, tmax = o.xMax || 0;
    for (const p of s) { if (p.latencyMs > 0) { lo = Math.min(lo, p.latencyMs); hi = Math.max(hi, p.latencyMs); } tmax = Math.max(tmax, p.t); }
    if (!isFinite(lo)) { lo = 1; hi = 1000; }
    const l0 = Math.floor(Math.log10(Math.max(lo, 0.01))), l1 = Math.ceil(Math.log10(Math.max(hi, lo * 10)));
    const X = (t) => P.l + (t / Math.max(tmax, 1)) * pw;
    const Y = (v) => P.t + ph - ((Math.log10(Math.max(v, 0.01)) - l0) / (l1 - l0)) * ph;
    this.geom = { X, Y };
    const yt = []; for (let e = l0; e <= l1; e++) yt.push({ v: Math.pow(10, e), y: Y(Math.pow(10, e)) });
    const xt = secondTicks(Math.max(tmax, 1), pw, X).filter((t) => t.v <= tmax + 1e-9 || t.v === 0);
    this.frame(c, P, yt, (v) => (v >= 1000 ? `${v / 1000}s` : `${v}ms`), xt, (v) => `${v}s`);
    if (!s.length) return;
    const groups = ['ok', '4xx', '5xx', 'net'];
    for (const g of groups) {
      c.fillStyle = col(({ ok: '--d-ok', '4xx': '--d-4xx', '5xx': '--d-5xx', net: '--d-net' })[g]);
      c.globalAlpha = g === 'ok' ? 0.5 : 0.9;
      const r = g === 'ok' ? 1.6 : 2.4;
      for (const p of s) {
        if (sampleClass(p) !== g) continue;
        c.beginPath(); c.arc(X(p.t), Y(p.latencyMs), r, 0, Math.PI * 2); c.fill();
      }
    }
    c.globalAlpha = 1;
    (o.lines || []).forEach((ln) => {
      if (!isNum(ln.value)) return;
      const y = Math.round(Y(ln.value)) + 0.5;
      c.save(); c.strokeStyle = col(ln.color); c.setLineDash([4, 4]); c.beginPath(); c.moveTo(P.l, y); c.lineTo(this.W - P.r, y); c.stroke(); c.restore();
      c.fillStyle = col(ln.color); c.textAlign = 'left'; c.fillText(ln.label, P.l + 4, y - 7);
    });
    if (this.hp) {
      const p = this.hp;
      c.strokeStyle = cssVar('--ink'); c.lineWidth = 1.5; c.beginPath(); c.arc(X(p.t), Y(p.latencyMs), 5, 0, Math.PI * 2); c.stroke();
      this.showTip(`<div><i style="background:${col(sampleColor(p))}"></i><b>${escapeHtml(fmtMs(p.latencyMs))}\u202Fms</b></div><div class="muted">${escapeHtml(sampleLabel(p))}${p.step ? ' · ' + escapeHtml(p.step) : ''}</div><div class="muted">due at ${escapeHtml(p.t.toFixed(2))}\u202Fs</div>`, X(p.t), Y(p.latencyMs));
    }
  }
  hover(e) {
    if (!this.geom || !this.samples.length) return;
    const r = this.canvas.getBoundingClientRect(); const mx = e.clientX - r.left, my = e.clientY - r.top;
    let best = null, bd = 100;
    for (const p of this.samples) { const dx = this.geom.X(p.t) - mx, dy = this.geom.Y(p.latencyMs) - my; const d2 = dx * dx + dy * dy; if (d2 < bd) { bd = d2; best = p; } }
    this.hp = best; if (!best) this.tip.hidden = true; this.draw();
  }
}

/** Latency histogram over log-spaced buckets, with percentile markers. */
export class HistChart extends Base {
  constructor(canvas, opts = {}) { super(canvas, opts.label); this.opts = opts; this.buckets = []; }
  update(buckets, opts) { this.buckets = (buckets || []).filter((b) => b.leMs > 0); if (opts) Object.assign(this.opts, opts); this.draw(); }
  draw() {
    const c = this.setup(); const b = this.buckets; const o = this.opts;
    const P = { l: 46, r: 12, t: 16, b: 22 };
    const pw = this.W - P.l - P.r, ph = this.H - P.t - P.b;
    if (!b.length) return;
    // trim empty leading/trailing buckets so the shape fills the width
    let i0 = b.findIndex((x) => x.count > 0); let i1 = b.length - 1; while (i1 > 0 && b[i1].count === 0) i1--;
    if (i0 < 0) i0 = 0;
    const lo = i0 > 0 ? b[i0 - 1].leMs : b[0].leMs / 1.15;
    const hi = b[i1].leMs;
    const L0 = Math.log10(lo), L1 = Math.log10(hi);
    const X = (v) => P.l + ((Math.log10(v) - L0) / (L1 - L0 || 1)) * pw;
    let cmax = 0; for (let i = i0; i <= i1; i++) cmax = Math.max(cmax, b[i].count);
    const CA = axisInt(cmax, 2); cmax = CA.max;
    const Y = (v) => P.t + ph - (v / cmax) * ph;
    const yt = CA.ticks.map((v) => ({ v, y: Y(v) }));
    const xt = []; for (let e = Math.ceil(L0); e <= Math.floor(L1); e++) xt.push({ v: Math.pow(10, e), x: X(Math.pow(10, e)) });
    if (L1 - L0 <= 2.2) [2, 5].forEach((m) => { for (let e = Math.floor(L0); e <= L1; e++) { const v = m * Math.pow(10, e); if (v > lo && v < hi && xt.length < 9) xt.push({ v, x: X(v) }); } });
    this.frame(c, P, yt, fmtInt, xt, (v) => (v >= 1000 ? `${v / 1000}s` : `${v}ms`));
    this.geom = { X, i0, i1, lo };
    const total = b.reduce((a, x) => a + x.count, 0);
    for (let i = i0; i <= i1; i++) {
      const left = i === 0 ? lo : Math.max(lo, b[i - 1].leMs);
      const x0 = X(left) + 0.5, x1 = X(b[i].leMs) - 0.5;
      const y = Y(b[i].count);
      c.fillStyle = col(this.hi === i ? '--accent' : '--d-ok');
      if (b[i].count > 0) c.fillRect(x0, Math.min(y, P.t + ph - 1), Math.max(1, x1 - x0), P.t + ph - Math.min(y, P.t + ph - 1));
    }
    // percentile markers: labels stay inside the plot, flip to the left of their line near
    // the right edge, and move down a row when they would collide with one already placed
    const marks = (o.markers || []).filter((m) => isNum(m.v) && m.v >= lo && m.v <= hi)
      .map((m) => ({ ...m, x: Math.round(X(m.v)) + 0.5 })).sort((a, z) => a.x - z.x);
    // Lines first, labels after, so no dashed line runs through a label. A label drops a row
    // when its box would touch one already in that row, or when its marker sits within a
    // label width of another marker's (p99 and p99.9 are often a few px apart).
    const placed = [];
    for (const m of marks) {
      c.save(); c.strokeStyle = col(m.color); c.lineWidth = 1.25; c.setLineDash([3, 3]);
      c.beginPath(); c.moveTo(m.x, P.t - 2); c.lineTo(m.x, P.t + ph); c.stroke(); c.restore();
      const w = c.measureText(m.label).width;
      let x0 = m.x + 4;
      if (x0 + w > this.W - P.r) x0 = m.x - 4 - w;
      x0 = Math.max(P.l + 2, Math.min(x0, this.W - P.r - w));
      let row = 0;
      while (placed.some((p) => p.row === row && ((x0 < p.x1 + 6 && x0 + w > p.x0 - 6) || Math.abs(m.x - p.mx) < Math.max(w, p.x1 - p.x0) + 8))) row++;
      placed.push({ m, x0, x1: x0 + w, mx: m.x, row });
    }
    c.save(); c.textAlign = 'left'; c.lineJoin = 'round'; c.lineWidth = 4; c.strokeStyle = col('--surface');
    for (const p of placed) {
      const y = P.t + 2 + p.row * 14;
      c.strokeText(p.m.label, p.x0, y);
      c.fillStyle = col(p.m.color); c.fillText(p.m.label, p.x0, y);
    }
    c.restore();
    if (this.hi != null) {
      const i = this.hi; let cum = 0; for (let k = 0; k <= i; k++) cum += b[k].count;
      const left = i === 0 ? lo : b[i - 1].leMs;
      this.showTip(`<div><b>${escapeHtml(fmtMs(left))}–${escapeHtml(fmtMs(b[i].leMs))}\u202Fms</b></div><div>${escapeHtml(fmtInt(b[i].count))} requests</div><div class="muted">${escapeHtml((cum / total * 100).toFixed(2))}% at or below</div>`, X(b[i].leMs), P.t + ph / 2);
    }
  }
  hover(e) {
    if (!this.geom) return;
    const r = this.canvas.getBoundingClientRect(); const mx = e.clientX - r.left;
    const { X, i0, i1, lo } = this.geom; let hit = null;
    for (let i = i0; i <= i1; i++) { const left = i === 0 ? lo : this.buckets[i - 1].leMs; if (mx >= X(left) && mx <= X(this.buckets[i].leMs)) hit = i; }
    this.hi = hit; if (hit == null) this.tip.hidden = true; this.draw();
  }
}
