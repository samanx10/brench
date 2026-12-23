// History list and A/B compare. Works for schema-2 runs and older schema-1 runs.
import { html, render, trusted, icon, fmtMs, fmtInt, fmtRate, fmtPct, fmtWhen, isNum, toast } from './util.js';
import { normalize } from './normalize.js';
import { TimeChart } from './charts.js';
import { modeName } from './report.js';

const LIMIT = 20;
let offset = 0, rows = [], total = 0, pick = { A: '', B: '' }, cmpCharts = [], state = 'loading', errMsg = '';
let root, onOpen;

export function initHistory(el, open) { root = el; onOpen = open; }

export async function loadHistory() {
  if (!root) return;
  if (!rows.length) { state = 'loading'; draw(); }
  try {
    const r = await fetch(`/api/tests?limit=${LIMIT}&offset=${offset}`);
    if (!r.ok) throw new Error(`server answered ${r.status}`);
    const d = await r.json();
    rows = (d.tests || []).map(normalize); total = d.total || 0; state = 'ready';
  } catch (e) { state = 'error'; errMsg = e.message; }
  draw();
}

function statusCell(v) {
  const cls = { completed: 'pill', cancelled: 'pill pill-warn', failed: 'pill pill-fail' }[v.status] || 'pill pill-live';
  return html`<span class="${cls}">${v.status || '—'}</span>`;
}

function draw() {
  cmpCharts.forEach((c) => c.destroy()); cmpCharts = [];
  if (state === 'loading') { render(root, html`<section class="panel"><p class="chart-empty">Loading saved runs…</p></section>`); return; }
  if (state === 'error') {
    render(root, html`<section class="panel"><div class="banner banner-warn">${icon('alert')}<div><p><strong>Could not load history.</strong></p><p>${errMsg}. Is the brench server still running?</p></div></div><p style="margin-top:var(--s-3)"><button class="btn" type="button" data-retry>Try again</button></p></section>`);
    root.querySelector('[data-retry]').addEventListener('click', loadHistory);
    return;
  }
  const body = rows.map((v) => html`<tr class="${pick.A === v.id || pick.B === v.id ? 'sel' : ''}">
      <td><span class="ab" role="group" aria-label="${`Compare ${v.name || v.target}`}">
        <label><input type="radio" name="pickA" value="${v.id}" ${pick.A === v.id ? trusted('checked') : ''} aria-label="Use as A"><span>A</span></label>
        <label><input type="radio" name="pickB" value="${v.id}" ${pick.B === v.id ? trusted('checked') : ''} aria-label="Use as B"><span>B</span></label></span></td>
      <td><div class="t-name">${v.name || v.target}</div>${v.name ? html`<div class="t-url">${v.target}</div>` : ''}</td>
      <td class="num" style="white-space:nowrap">${fmtWhen(v.createdAt)}</td>
      <td>${modeName(v.executor)}${v.schema < 2 ? html` <span class="pill pill-warn" title="Saved by an older brench">v1</span>` : ''}</td>
      <td>${statusCell(v)}${v.assertions ? html` <span class="${v.assertions.passed ? 'pill pill-pass' : 'pill pill-fail'}">${v.assertions.passed ? 'pass' : 'fail'}</span>` : ''}</td>
      <td class="num r">${fmtRate(v.throughput)}</td>
      <td class="num r">${fmtMs(v.latency.p99)}</td>
      <td class="num r">${fmtPct(v.successRate, 1)}</td>
      <td><div class="row" style="justify-content:flex-end">
        <button class="btn btn-sm" type="button" data-open="${v.id}">Open</button>
        <a class="btn btn-sm" href="${`/api/tests/${encodeURIComponent(v.id)}/report.html`}" target="_blank" rel="noopener" aria-label="${`HTML report for ${v.name || v.target}`}">${icon('doc')}<span class="sr-only">HTML report</span></a>
        <button class="btn btn-sm btn-ghost" type="button" data-del="${v.id}" aria-label="${`Delete ${v.name || v.target}`}">${icon('x')}</button></div></td>
    </tr>`);
  const pages = total > LIMIT;
  render(root, html`
    <section class="panel" aria-labelledby="hist-h">
      <div class="panel-head"><div class="panel-title"><h2 id="hist-h">Saved runs</h2><p class="hint">Pick an <strong>A</strong> and a <strong>B</strong> to compare two runs. Compare runs of the same mode, target and setup.</p></div>
        <button class="btn btn-sm" type="button" data-refresh>Refresh</button></div>
      ${rows.length ? html`<div class="tbl-scroll"><table class="tbl hist-tbl">
          <thead><tr><th scope="col">Compare</th><th scope="col">Run</th><th scope="col">When</th><th scope="col">Mode</th><th scope="col">Status</th><th scope="col" class="r">Req/s</th><th scope="col" class="r">p99 ms</th><th scope="col" class="r">Success</th><th scope="col" class="r"><span class="sr-only">Actions</span></th></tr></thead>
          <tbody>${body}</tbody></table></div>
          ${pages ? html`<div class="pager"><span class="num">${offset + 1}–${Math.min(offset + LIMIT, total)} of ${total}</span>
            <button class="btn btn-sm" type="button" data-page="-1" ${offset === 0 ? trusted('disabled') : ''}>Newer</button>
            <button class="btn btn-sm" type="button" data-page="1" ${offset + LIMIT >= total ? trusted('disabled') : ''}>Older</button></div>` : ''}`
        : html`<div class="empty" style="padding:var(--s-6) 0"><h3>No saved runs yet</h3><p class="empty-lede">Every finished, stopped or failed run is saved here with its full report. Start one from the Run tab.</p></div>`}
    </section>
    <div id="cmp"></div>`);
  root.querySelector('[data-refresh]').addEventListener('click', loadHistory);
  root.querySelectorAll('[data-open]').forEach((b) => b.addEventListener('click', () => openRun(b.dataset.open)));
  root.querySelectorAll('[data-del]').forEach((b) => b.addEventListener('click', () => del(b.dataset.del)));
  root.querySelectorAll('[data-page]').forEach((b) => b.addEventListener('click', () => { offset = Math.max(0, offset + Number(b.dataset.page) * LIMIT); loadHistory(); }));
  root.querySelectorAll('input[name="pickA"], input[name="pickB"]').forEach((i) => i.addEventListener('change', () => {
    pick[i.name === 'pickA' ? 'A' : 'B'] = i.value; draw();
    const f = root.querySelector(`input[name="${i.name}"][value="${CSS.escape(i.value)}"]`); if (f) f.focus();
  }));
  compare();
}

async function fetchRun(id) {
  const r = await fetch(`/api/tests/${encodeURIComponent(id)}/results`);
  if (!r.ok) throw new Error(r.status === 404 ? 'that run no longer exists' : `server answered ${r.status}`);
  return r.json();
}
async function openRun(id) {
  try { onOpen(await fetchRun(id)); } catch (e) { toast(`Could not open the run: ${e.message}`, true); }
}
async function del(id) {
  const v = rows.find((x) => x.id === id);
  if (!confirm(`Delete "${v ? v.name || v.target : id}" from history? This cannot be undone.`)) return;
  try {
    const r = await fetch(`/api/tests/${encodeURIComponent(id)}`, { method: 'DELETE' });
    if (!r.ok) throw new Error(`server answered ${r.status}`);
    if (pick.A === id) pick.A = ''; if (pick.B === id) pick.B = '';
    toast('Run deleted'); loadHistory();
  } catch (e) { toast(`Delete failed: ${e.message}`, true); }
}

function deltaCell(a, b, worseWhenUp) {
  if (!isNum(a) || !isNum(b)) return html`<td class="num r delta-same">—</td><td class="num r delta-same"></td>`;
  const d = b - a; const pct = a ? d / a * 100 : 0;
  const same = Math.abs(pct) < 2;
  const worse = !same && (worseWhenUp ? d > 0 : d < 0);
  const cls = same ? 'delta-same' : worse ? 'delta-up' : '';
  const word = same ? 'about the same' : worse ? 'worse' : 'better';
  const mag = Math.abs(a) >= 100 || Math.abs(b) >= 100 ? fmtInt(Math.abs(d)) : Math.abs(d).toFixed(2);
  return html`<td class="num r ${cls}">${d > 0 ? '+' : d < 0 ? '\u2212' : ''}${mag}</td><td class="num r ${cls}">${a ? `${pct > 0 ? '+' : ''}${pct.toFixed(1)}%` : ''} <span class="hint" style="display:inline">${word}</span></td>`;
}

async function compare() {
  const box = root.querySelector('#cmp');
  if (!pick.A || !pick.B) { render(box, ''); return; }
  if (pick.A === pick.B) { render(box, html`<section class="panel"><p class="hint">A and B are the same run. Pick two different runs.</p></section>`); return; }
  render(box, html`<section class="panel"><p class="chart-empty">Loading both runs…</p></section>`);
  let ra, rb;
  try { [ra, rb] = await Promise.all([fetchRun(pick.A), fetchRun(pick.B)]); } catch (e) { render(box, html`<section class="panel"><p class="hint">Compare failed: ${e.message}.</p></section>`); return; }
  const a = normalize(ra), b = normalize(rb);
  const warn = [];
  if (a.executor !== b.executor) warn.push('These runs used different load models, so their latencies measure different things.');
  if (a.schema < 2 || b.schema < 2) warn.push(`Run ${a.schema < 2 ? 'A' : 'B'} was saved by an older brench: its percentiles came from a sample.`);
  if (a.target !== b.target) warn.push('The targets differ.');
  warn.push('One run against one run says little: differences under run-to-run noise are not real. Repeat each at least 3 times.');
  const metrics = [
    ['Throughput', 'req/s', a.throughput, b.throughput, false],
    ['p50', 'ms', a.latency.p50, b.latency.p50, true],
    ['p95', 'ms', a.latency.p95, b.latency.p95, true],
    ['p99', 'ms', a.latency.p99, b.latency.p99, true],
    ['p99.9', 'ms', a.latency.p999, b.latency.p999, true],
    ['max', 'ms', a.latency.max, b.latency.max, true],
    ['Success', '%', a.successRate, b.successRate, false],
    ['Failed', 'requests', a.failed, b.failed, true],
    ['Dropped', 'requests', a.dropped, b.dropped, true],
  ];
  const fmt = (u, x) => (u === 'ms' ? fmtMs(x) : u === '%' ? fmtPct(x) : u === 'req/s' ? fmtRate(x) : fmtInt(x));
  render(box, html`<section class="panel" aria-labelledby="cmp-h">
    <div class="panel-head"><div class="panel-title"><h2 id="cmp-h">A vs B</h2><p class="hint">Change is B relative to A. Raw numbers always shown next to the change.</p></div></div>
    <div class="stack" style="margin-bottom:var(--s-4)">${warn.map((w, i) => html`<div class="${i < warn.length - 1 ? 'banner banner-warn' : 'banner'}">${icon(i < warn.length - 1 ? 'alert' : 'info')}<p>${w}</p></div>`)}</div>
    <div class="tbl-scroll"><table class="tbl">
      <thead><tr><th scope="col">Metric</th><th scope="col" class="r">A · ${a.name || a.id.slice(0, 8)}</th><th scope="col" class="r">B · ${b.name || b.id.slice(0, 8)}</th><th scope="col" class="r">Change</th><th scope="col" class="r">%</th></tr></thead>
      <tbody>${metrics.map(([n, u, x, y, wu]) => html`<tr><td>${n} <span class="muted">${u}</span></td><td class="num r">${fmt(u, x)}</td><td class="num r">${fmt(u, y)}</td>${deltaCell(x, y, wu)}</tr>`)}</tbody>
    </table></div>
    ${a.series.length && b.series.length ? html`<div class="chart-grid2" style="margin-top:var(--s-5)">
      <div><div class="panel-head" style="margin-bottom:var(--s-2)"><span class="label">p99 per second, ms${a.cumulative || b.cumulative ? ' (v1: running value)' : ''}</span><span class="legend"><span style="color:var(--ink)"><i></i>A</span><span style="color:var(--accent)"><i></i>B</span></span></div><div class="chart-wrap"><canvas class="chart" id="cmp-lat"></canvas></div></div>
      <div><div class="panel-head" style="margin-bottom:var(--s-2)"><span class="label">Throughput per second${a.cumulative || b.cumulative ? ' (v1: running average)' : ''}</span><span class="legend"><span style="color:var(--ink)"><i></i>A</span><span style="color:var(--accent)"><i></i>B</span></span></div><div class="chart-wrap"><canvas class="chart" id="cmp-rps"></canvas></div></div>
    </div>` : html`<p class="hint" style="margin-top:var(--s-4)">One of the runs has no time series, so there is no overlay chart.</p>`}
  </section>`);
  if (a.series.length && b.series.length) {
    const merged = new Map();
    const put = (s, k, src) => { for (const p of s) { const t = Math.round(p.t); const m = merged.get(t) || { t }; m[k] = p[src]; merged.set(t, m); } };
    put(a.series, 'aP99', 'p99Ms'); put(b.series, 'bP99', 'p99Ms'); put(a.series, 'aRps', 'rps'); put(b.series, 'bRps', 'rps');
    const data = [...merged.values()].sort((x, y) => x.t - y.t);
    const lat = new TimeChart(box.querySelector('#cmp-lat'), [{ key: 'aP99', label: 'A p99', color: '--ink' }, { key: 'bP99', label: 'B p99', color: '--accent' }], { yFmt: fmtMs, unit: ' ms', label: 'p99 per second, A versus B' });
    const rps = new TimeChart(box.querySelector('#cmp-rps'), [{ key: 'aRps', label: 'A', color: '--ink' }, { key: 'bRps', label: 'B', color: '--accent' }], { yFmt: fmtRate, unit: ' req/s', label: 'Throughput per second, A versus B' });
    lat.update(data); rps.update(data); cmpCharts.push(lat, rps);
  }
}
