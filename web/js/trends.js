// History > Trends: one target's runs over time (GET /api/trends), a chart of
// p50, p99, throughput or errors with the significant slowdowns marked, the
// server's plain-English reading, and the comparison of any two runs with the
// baseline test (GET /api/trends/compare). Layout and texts: trendmodel.js.
import { html, render, trusted, icon, whenTag, fmtWhenShort, toast } from './util.js';
import { getJson } from './share.js';
import { baselineMarkup } from './report.js';
import { layout, shortRunId, tickDecimals, trendsHash, valueText, changeText, testText, pointLabel, metricLabel } from './trendmodel.js';

const METRICS = [['p50', 'p50'], ['p99', 'p99'], ['rps', 'Throughput'], ['errors', 'Errors']];
const LASTS = [10, 20, 50];
// URL-given values not in the list are added by seedTrends
let st = { groups: null, err: '', target: '', metric: 'p99', last: 20, trend: null, terr: '', picks: [], cmp: null, cmpErr: '' };
let box = null, hooks = {}, resizeBound = false, lastWidth = 0;

/** Seeds the view from an address (#history/trends?...): target, metric, last. */
export function seedTrends(p) {
  if (!p) return;
  if (p.target) st.target = p.target;
  if (p.metric) st.metric = p.metric;
  if (p.last) { st.last = p.last; if (!LASTS.includes(p.last)) LASTS.push(p.last); LASTS.sort((a, b) => a - b); }
}

// keeps the address on the view shown, so it can be shared or reloaded
function syncHash() {
  const h = trendsHash({ target: st.target, metric: st.metric, last: st.last });
  if (location.hash !== h) history.replaceState(null, '', `${location.pathname}${location.search}${h}`);
}

/** Draws the Trends view into el. hooks: open(id), sideBySide(a, b). */
export async function showTrends(el, h) {
  box = el; hooks = h || {};
  if (!resizeBound) {
    resizeBound = true;
    let t = 0;
    addEventListener('resize', () => { clearTimeout(t); t = setTimeout(() => { if (box && box.isConnected && st.trend && chartWidth() !== lastWidth) draw(); }, 120); });
  }
  draw();
  const r = await getJson('/api/trends');
  if (!r.ok) { st.groups = []; st.err = r.missing ? 'This brench server has no trends endpoint.' : r.message; draw(); return; }
  st.groups = (r.data && r.data.targets) || []; st.err = '';
  // a linked target may be the URL alone ("http://x/api" for "GET http://x/api")
  const hit = st.groups.find((g) => g.target === st.target) || st.groups.find((g) => g.target.split(' ')[1] === st.target);
  st.target = hit ? hit.target : st.groups.length ? st.groups[0].target : '';
  if (st.target) await loadTrend(); else draw();
}

async function loadTrend() {
  st.picks = []; st.cmp = null; st.cmpErr = '';
  const q = new URLSearchParams({ target: st.target, metric: st.metric, last: String(st.last) });
  const r = await getJson(`/api/trends?${q}`);
  if (r.ok) { st.trend = r.data; st.terr = ''; } else { st.trend = null; st.terr = r.message || 'not found'; }
  syncHash();
  draw();
}

function chartWidth() {
  const w = box && box.querySelector('.trend-chart');
  return Math.max(280, Math.round((w ? w.clientWidth : box ? box.clientWidth - 48 : 640)));
}

function chartMarkup(tr) {
  const w = chartWidth(), h = w < 480 ? 220 : 260;
  lastWidth = w;
  const L = layout(tr, w, h, { l: w < 480 ? 50 : 60, r: 14, t: 18, b: 30 });
  const dec = tickDecimals(L.yTicks.map((t) => t.v));
  const fmtY = (v) => v.toFixed(dec);
  const xLabels = [0, L.pts.length - 1].filter((v, i, a) => a.indexOf(v) === i && L.pts[v]);
  const first = tr.points[0] && new Date(tr.points[0].createdAt), lastD = tr.points.length && new Date(tr.points[tr.points.length - 1].createdAt);
  const oneDay = first && lastD && first.toDateString() === lastD.toDateString();
  const label = `${metricLabel(tr.metric)} over ${tr.points.length} runs of ${tr.target}. ${tr.reading}`;
  return trusted(`<svg class="trend-svg" width="${w}" height="${h}" viewBox="0 0 ${w} ${h}" role="group" aria-label="${esc(label)}">
    ${L.yTicks.map((t) => `<line class="tg" x1="${L.x0}" x2="${L.x1}" y1="${t.y.toFixed(1)}" y2="${t.y.toFixed(1)}"/><text class="tl" x="${L.x0 - 8}" y="${(t.y + 4).toFixed(1)}" text-anchor="end">${esc(fmtY(t.v))}</text>`).join('')}
    <text class="tl" x="${L.x0}" y="${L.y1 - 6}" text-anchor="start">${esc(tr.unit)}</text>
    ${xLabels.map((i) => `<text class="tl" x="${L.pts[i].x.toFixed(1)}" y="${h - 8}" text-anchor="${i === 0 && L.pts.length > 1 ? 'start' : 'end'}">${esc(oneDay ? shortTime(tr.points[i].createdAt) : shortDate(tr.points[i].createdAt))}</text>`).join('')}
    <path class="tline" d="${L.path}"/>
    ${L.pts.map((p) => {
      const lab = esc(pointLabel(tr, p, fmtWhenShort(tr.points[p.i].createdAt)));
      const picked = st.picks.includes(p.id) ? ' picked' : '';
      const dot = !p.comparable
        ? `<rect class="tdot tother" x="${(p.x - 4.5).toFixed(1)}" y="${(p.y - 4.5).toFixed(1)}" width="9" height="9"/>`
        : `<circle class="tdot${p.slowdown ? ' tslow' : ''}" cx="${p.x.toFixed(1)}" cy="${p.y.toFixed(1)}" r="${p.slowdown ? 5.5 : 4.5}"/>`;
      const mark = p.slowdown ? `<path class="tmark" d="M${p.x.toFixed(1)},${(p.y - 16).toFixed(1)} l5,-8 l-10,0 z" transform="rotate(180 ${p.x.toFixed(1)} ${(p.y - 18.7).toFixed(1)})"/>` : '';
      return `<g class="tpt${picked}" tabindex="0" role="button" data-pt="${esc(p.id)}" aria-label="${lab}"><circle class="thit" cx="${p.x.toFixed(1)}" cy="${p.y.toFixed(1)}" r="14"/>${mark}${dot}<title>${lab}</title></g>`;
    }).join('')}
  </svg>`);
}

function esc(s) {
  return String(s).replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));
}
function shortDate(iso) {
  const d = new Date(iso);
  return Number.isNaN(d.getTime()) ? '' : d.toLocaleDateString(undefined, { day: 'numeric', month: 'short' });
}

function shortTime(iso) {
  const d = new Date(iso);
  return Number.isNaN(d.getTime()) ? '' : d.toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit' });
}

function readingMarkup(tr) {
  const last = tr.points[tr.points.length - 1];
  const bad = tr.streakDirection === 'worse';
  const sig = last && (last.status === 'worse' || last.status === 'regression');
  const cls = bad && sig ? 'banner banner-fail' : bad ? 'banner banner-warn' : 'banner';
  return html`<div class="${cls} trend-reading" role="status"><span aria-hidden="true">${icon(bad ? 'alert' : 'info')}</span><div><p><strong>${tr.reading}</strong></p>
    <p class="hint">Load: ${tr.shape} · ${tr.comparable} of ${tr.points.length} runs comparable${tr.otherShapes && tr.otherShapes.length ? html` · <span class="muted">other load shown as squares, not compared</span>` : ''}</p></div></div>`;
}

function tableMarkup(tr) {
  const rows = tr.points.map((p, i) => {
    const picked = st.picks.includes(p.id);
    const ch = p.change !== undefined && p.change !== null ? changeText(tr.metric, p.change) : '';
    const slow = p.status === 'worse' || p.status === 'regression';
    return html`<tr class="${picked ? 'trend-sel' : ''}">
      <td class="stk-head"><span class="num muted">${i + 1}</span> ${p.name || html`<code>${shortRunId(p.id)}</code>`}</td>
      <td class="num stk-row" data-label="When" style="white-space:nowrap">${whenTag(p.createdAt, { short: true })}</td>
      <td class="num r" data-label="${metricLabel(tr.metric)}">${valueText(tr.metric, p.value)}</td>
      <td class="num r ${slow ? 'delta-up' : ''}" data-label="Change">${p.comparable ? ch || html`<span class="muted">first</span>` : html`<span class="muted">—</span>`}</td>
      <td class="hint" data-label="Test">${p.comparable ? testText(p) : html`other load: ${p.shape}`}${slow ? html` <span class="pill pill-fail">worse</span>` : ''}</td>
      <td class="stk-full"><div class="row" style="justify-content:flex-end">
        <label class="trend-pick"><input type="checkbox" data-pick="${p.id}" ${picked ? trusted('checked') : ''} ${!picked && st.picks.length >= 2 ? trusted('disabled') : ''}><span>Compare</span></label>
        <button class="btn btn-sm" type="button" data-open-run="${p.id}" aria-label="${`Open run ${i + 1}`}">Open</button></div></td></tr>`;
  });
  return html`<div class="tbl-scroll"><table class="tbl hist-tbl tbl-stack">
    <caption class="sr-only">Runs in this trend, oldest first</caption>
    <thead><tr><th scope="col">Run</th><th scope="col">When</th><th scope="col" class="r">${metricLabel(tr.metric)}</th><th scope="col" class="r">Change</th><th scope="col">Test</th><th scope="col" class="r"><span class="sr-only">Actions</span></th></tr></thead>
    <tbody>${rows}</tbody></table></div>`;
}

function compareMarkup() {
  if (st.picks.length < 2) {
    return html`<p class="hint trend-cmp-hint">${st.picks.length ? 'Pick one more run to compare.' : 'Tick Compare on two runs to test the change between them.'}</p>`;
  }
  if (st.cmpErr) return html`<div class="banner banner-warn">${icon('alert')}<p>Compare failed: ${st.cmpErr}.</p></div>`;
  if (!st.cmp) return html`<p class="chart-empty">Testing the two runs…</p>`;
  return html`<div class="trend-cmp">${baselineMarkup({ baseline: st.cmp }, { title: 'The newer run against the older', older: 'Older run', newer: 'Newer run', noVerdict: true })}
    <p class="row" style="margin-top:var(--s-3)"><button class="btn btn-sm" type="button" data-side>Show side by side</button><button class="btn btn-sm btn-ghost" type="button" data-clearpicks>Clear</button></p></div>`;
}

function draw() {
  if (!box) return;
  const tr = st.trend;
  let body;
  if (st.groups === null) body = html`<p class="chart-empty">Loading targets…</p>`;
  else if (st.err) body = html`<div class="banner banner-warn">${icon('alert')}<p>Could not load trends: ${st.err}.</p></div>`;
  else if (!st.groups.length) body = html`<div class="empty" style="padding:var(--s-6) 0"><h3>No completed runs yet</h3><p class="empty-lede">Run the same benchmark a few times; each target's runs then show here as a trend.</p></div>`;
  else {
    const opts = st.groups.map((g) => html`<option value="${g.target}" ${g.target === st.target ? trusted('selected') : ''}>${g.name ? `${g.name} · ` : ''}${g.target} (${g.runs} ${g.runs === 1 ? 'run' : 'runs'})</option>`);
    const seg = METRICS.map(([k, l]) => html`<button class="chip" type="button" data-metric="${k}" aria-pressed="${String(st.metric === k)}">${l}</button>`);
    body = html`<div class="trend-controls">
        <label class="field trend-target"><span>Target</span><select id="trTarget">${opts}</select></label>
        <div class="field"><span id="trMetricL">Metric</span><div class="chips" role="group" aria-labelledby="trMetricL">${seg}</div></div>
        <label class="field trend-last"><span>Runs</span><select id="trLast">${LASTS.map((n) => html`<option value="${n}" ${n === st.last ? trusted('selected') : ''}>last ${n}</option>`)}</select></label>
      </div>
      ${st.terr ? html`<div class="banner banner-warn">${icon('alert')}<p>${st.terr}.</p></div>` : ''}
      ${tr ? html`${readingMarkup(tr)}
        <div class="trend-chart">${chartMarkup(tr)}</div>
        <p class="legend trend-legend"><span><i style="color:var(--ink)"></i>${metricLabel(tr.metric)} per run, oldest to newest</span><span><b class="tkey tkey-slow" aria-hidden="true"></b>significantly worse than the run before</span>${tr.otherShapes && tr.otherShapes.length ? html`<span><b class="tkey tkey-other" aria-hidden="true"></b>other load, not compared</span>` : ''}<span class="muted">Click a point to open its run.</span></p>
        ${tableMarkup(tr)}
        <div id="trCmp">${compareMarkup()}</div>
        ${(tr.notes || []).map((n) => html`<p class="hint" style="margin-top:var(--s-2)">${n}</p>`)}` : html`<p class="chart-empty">Loading the trend…</p>`}`;
  }
  render(box, html`<section class="panel" aria-labelledby="trend-h">
    <div class="panel-head"><div class="panel-title"><h2 id="trend-h">Trends</h2><p class="hint">Is a target getting slower? Its runs with the same load, oldest to newest, each step tested like <code>brench run --baseline</code>.</p></div></div>
    ${body}</section>`);
  wire();
}

function wire() {
  const sel = box.querySelector('#trTarget');
  if (sel) sel.addEventListener('change', () => { st.target = sel.value; loadTrend().then(() => focusSel('#trTarget')); });
  const last = box.querySelector('#trLast');
  if (last) last.addEventListener('change', () => { st.last = Number(last.value); loadTrend().then(() => focusSel('#trLast')); });
  box.querySelectorAll('[data-metric]').forEach((b) => b.addEventListener('click', () => {
    st.metric = b.dataset.metric; loadTrend().then(() => focusSel(`[data-metric="${st.metric}"]`));
  }));
  box.querySelectorAll('[data-pt]').forEach((g) => {
    const go = () => open(g.dataset.pt);
    g.addEventListener('click', go);
    g.addEventListener('keydown', (e) => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); go(); } });
  });
  box.querySelectorAll('[data-open-run]').forEach((b) => b.addEventListener('click', () => open(b.dataset.openRun)));
  box.querySelectorAll('[data-pick]').forEach((c) => c.addEventListener('change', () => {
    const id = c.dataset.pick;
    st.picks = c.checked ? [...st.picks, id].slice(-2) : st.picks.filter((x) => x !== id);
    st.cmp = null; st.cmpErr = '';
    draw(); focusSel(`[data-pick="${CSS.escape(id)}"]`);
    if (st.picks.length === 2) runCompare();
  }));
  const side = box.querySelector('[data-side]');
  if (side && hooks.sideBySide) side.addEventListener('click', () => { const [a, b] = ordered(); hooks.sideBySide(a, b); });
  else if (side) side.hidden = true;
  const clr = box.querySelector('[data-clearpicks]');
  if (clr) clr.addEventListener('click', () => { st.picks = []; st.cmp = null; draw(); });
}

function focusSel(q) { const n = box && box.querySelector(q); if (n) n.focus(); }

function open(id) { if (hooks.open) hooks.open(id); }

// older run first: it is the baseline of the comparison
function ordered() {
  const idx = (id) => st.trend.points.findIndex((p) => p.id === id);
  return [...st.picks].sort((a, b) => idx(a) - idx(b));
}

async function runCompare() {
  const [a, b] = ordered();
  const r = await getJson(`/api/trends/compare?a=${encodeURIComponent(a)}&b=${encodeURIComponent(b)}`);
  if (st.picks.length !== 2) return;
  if (r.ok) st.cmp = r.data; else { st.cmpErr = r.message || 'error'; toast(`Compare failed: ${st.cmpErr}`, true); }
  const act = document.activeElement && document.activeElement.dataset ? document.activeElement.dataset.pick : '';
  draw();
  if (act) focusSel(`[data-pick="${CSS.escape(act)}"]`);
}
