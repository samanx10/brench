// History: saved runs (with the A/B compare of two runs), saved comparisons
// (brench vs) and LLM runs, with filter chips. Works for schema-2 and schema-1 runs.
import { html, render, trusted, icon, fmtMs, lat, fmtInt, fmtRate, fmtPct, whenTag, urlTag, isNum, toast } from './util.js';
import { normalize } from './normalize.js';
import { TimeChart } from './charts.js';
import { modeName } from './report.js';
import { getJson, times } from './share.js';
import { showTrends, seedTrends } from './trends.js';
import { TRENDS_HASH, shortRunId } from './trendmodel.js';
import { deleteWithUndo, named, RESTORED } from './undo.js';

const LIMIT = 20;
let offset = 0, rows = [], total = 0, pick = { A: '', B: '' }, cmpCharts = [], state = 'loading', errMsg = '';
let root, onOpen, openCompare = () => {}, openLlm = () => {}, onRerun = null, openFile = null;
let filter = 'all';
let query = '';
const matches = (v) => !query || `${v.name} ${v.target} ${v.status}`.toLowerCase().includes(query.toLowerCase());
const other = { compare: { rows: [], missing: true, err: '' }, llm: { rows: [], missing: true, err: '' } };
const listOf = (d) => (Array.isArray(d) ? d : (d && (d.comparisons || d.runs || d.items || d.llm || d.results)) || []);

/** Opens History on the Trends chip (the #history/trends address). */
export function openTrends(params) {
  filter = 'trends';
  seedTrends(params);
}

// leaving the Trends chip drops its address
function leaveTrendsHash() {
  if (location.hash.startsWith(TRENDS_HASH)) history.replaceState(null, '', `${location.pathname}${location.search}`);
}

export function initHistory(el, open, opts = {}) {
  root = el; onOpen = open;
  if (opts.openCompare) openCompare = opts.openCompare;
  if (opts.openLlm) openLlm = opts.openLlm;
  if (opts.rerun) onRerun = opts.rerun;
  if (opts.openFile) openFile = opts.openFile;
}

async function loadOther(kind, url) {
  const r = await getJson(url);
  other[kind] = r.ok ? { rows: listOf(r.data), missing: false, err: '' } : { rows: [], missing: r.missing, err: r.missing ? '' : r.message };
}

export async function loadHistory() {
  if (!root) return;
  if (!rows.length) { state = 'loading'; draw(); }
  const extra = Promise.all([loadOther('compare', '/api/compare'), loadOther('llm', '/api/llm')]);
  try {
    const r = await fetch(`/api/tests?limit=${LIMIT}&offset=${offset}`);
    if (!r.ok) throw new Error(`server answered ${r.status}`);
    const d = await r.json();
    rows = (d.tests || []).map(normalize); total = d.total || 0; state = 'ready';
  } catch (e) { state = 'error'; errMsg = e.message; }
  await extra;
  draw();
}

function chipsMarkup() {
  const n = { all: total + other.compare.rows.length + other.llm.rows.length, runs: total, compare: other.compare.rows.length, llm: other.llm.rows.length };
  const chip = (k, label) => html`<button class="chip" type="button" data-filter="${k}" aria-pressed="${String(filter === k)}">${label}${k in n ? html`<span class="num">${fmtInt(n[k])}</span>` : ''}</button>`;
  return html`<div class="chips" role="group" aria-label="Show">${chip('all', 'All')}${chip('runs', 'Runs')}${chip('compare', 'Compare')}${chip('llm', 'LLM')}${chip('trends', 'Trends')}</div>`;
}

function otherPanel(kind) {
  const o = other[kind];
  const isCmp = kind === 'compare';
  const title = isCmp ? 'Comparisons' : 'LLM runs';
  if (filter === 'all' && !o.rows.length) return '';
  let body;
  if (o.rows.length) {
    body = html`<div class="tbl-scroll"><table class="tbl hist-tbl tbl-stack">
      <thead><tr><th scope="col"><span class="sr-only">Kind</span></th><th scope="col">${isCmp ? 'Comparison' : 'Model'}</th><th scope="col">When</th><th scope="col">Status</th><th scope="col">Verdict</th><th scope="col" class="r"><span class="sr-only">Actions</span></th></tr></thead>
      <tbody>${o.rows.map((x) => {
        const cfg = x.config || {};
        const name = isCmp ? x.name || `${(x.a && x.a.label) || cfg.labelA || 'A'} vs ${(x.b && x.b.label) || cfg.labelB || 'B'}` : x.name || cfg.model || x.id;
        const sub = isCmp ? [cfg.targetA || (x.a && x.a.target), cfg.targetB || (x.b && x.b.target)].filter(Boolean).map(urlTag) : [cfg.model, cfg.baseUrl].filter(Boolean).map(urlTag);
        return html`<tr>
          <td class="stk-head"><span class="kind-tag">${isCmp ? 'vs' : 'llm'}</span></td>
          <td class="stk-head"><div class="t-name">${name}</div>${sub.length ? html`<div class="t-url">${sub}</div>` : ''}</td>
          <td class="num stk-row" style="white-space:nowrap" data-label="When">${whenTag(x.createdAt, { short: true })}</td>
          <td class="stk-row" data-label="Status">${statusCell(x)}</td>
          <td class="cmp-list-verdict" data-label="Verdict">${x.verdict ? times(x.verdict) : html`<span class="muted">—</span>`}</td>
          <td class="r stk-full"><button class="btn btn-sm" type="button" data-open-${trusted(kind)}="${x.id}">Open</button></td></tr>`;
      })}</tbody></table></div>`;
  } else if (o.err) {
    body = html`<div class="banner banner-warn">${icon('alert')}<p>Could not load ${title.toLowerCase()}: ${o.err}.</p></div>`;
  } else if (o.missing) {
    body = html`<p class="hint">This brench server does not keep ${title.toLowerCase()} yet. Use <code>${isCmp ? 'brench vs A B' : 'brench llm --base-url … --model …'}</code> in the terminal, or <a href="${`?fixture=${kind}`}">see a sample</a>.</p>`;
  } else {
    body = html`<p class="hint">None saved yet. ${isCmp ? 'Start one from the Compare tab.' : html`Run <code>brench llm</code> to add one.`}</p>`;
  }
  return html`<section class="panel" aria-labelledby="${`hist-${kind}-h`}">
    <div class="panel-head"><div class="panel-title"><h2 id="${`hist-${kind}-h`}">${title}</h2>
      <p class="hint">${isCmp ? 'Two targets in alternating rounds, with a significance test.' : 'Streaming chat benchmarks across concurrency levels.'}</p></div></div>
    ${body}</section>`;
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
  const shown = rows.filter(matches);
  const body = shown.map((v) => html`<tr class="${[pick.A === v.id ? 'sel-a' : '', pick.B === v.id ? 'sel-b' : ''].join(' ').trim()}">
      <td class="stk-full"><span class="ab" role="group" aria-label="${`Compare ${v.name || v.target}`}">
        <label><input type="radio" name="pickA" value="${v.id}" ${pick.A === v.id ? trusted('checked') : ''} aria-label="Set as A"><span>Set A</span></label>
        <label><input type="radio" name="pickB" value="${v.id}" ${pick.B === v.id ? trusted('checked') : ''} aria-label="Set as B"><span>Set B</span></label></span></td>
      <td class="stk-head"><div class="t-name">${pick.A === v.id ? html`<span class="ab-tag" title="Set as A">A</span>` : ''}${pick.B === v.id ? html`<span class="ab-tag ab-tag-b" title="Set as B">B</span>` : ''}<span class="kind-tag">run</span> ${v.name || v.target}</div>${v.name ? html`<div class="t-url">${urlTag(v.target)}</div>` : ''}</td>
      <td class="num stk-row" style="white-space:nowrap" data-label="When">${whenTag(v.createdAt, { short: true })}</td>
      <td data-label="Mode">${modeName(v.executor)}${v.schema < 2 ? html` <span class="pill pill-warn" title="Saved by an older brench">v1</span>` : ''}</td>
      <td data-label="Status">${statusCell(v)}${v.assertions ? html` <span class="${v.assertions.passed ? 'pill pill-pass' : 'pill pill-fail'}">${v.assertions.passed ? 'pass' : 'fail'}</span>` : ''}</td>
      <td class="num r" data-label="Throughput">${fmtRate(v.throughput)} <span class="muted">${v.words.rate}</span></td>
      <td class="num r" data-label="p99 ms">${lat(v.latency.p99, { unit: '' })}</td>
      <td class="num r" data-label="Success">${fmtPct(v.successRate, 1)}</td>
      <td class="stk-full"><div class="row" style="justify-content:flex-end">
        <button class="btn btn-sm" type="button" data-open="${v.id}">Open</button>
        ${onRerun ? html`<button class="btn btn-sm" type="button" data-rerun="${v.id}" aria-label="${`Run ${v.name || v.target} again`}" title="Start the same setup again">${icon('play')}Rerun</button>` : ''}
        <a class="btn btn-sm" href="${`/api/tests/${encodeURIComponent(v.id)}/report.html`}" target="_blank" rel="noopener" aria-label="${`HTML report for ${v.name || v.target}`}">${icon('doc')}HTML report</a>
        <button class="btn btn-sm btn-ghost" type="button" data-del="${v.id}" aria-label="${`Delete ${v.name || v.target}`}">${icon('x')}</button></div></td>
    </tr>`);
  const pages = total > LIMIT;
  const showRuns = filter === 'all' || filter === 'runs';
  render(root, html`
    <div class="hist-bar">${chipsMarkup()}<span class="row"><label class="hist-search" ${filter === 'trends' ? trusted('hidden') : ''}><span class="sr-only">Filter saved runs on this page</span><input type="search" id="histQuery" placeholder="Filter by name or URL" value="${query}" autocomplete="off" spellcheck="false"></label>${openFile ? html`<button class="btn btn-sm" type="button" data-openfile title="Open a result someone sent you, or one saved with brench run -o json">${icon('doc')}Open a file…</button><input type="file" accept=".json,application/json" data-file hidden>` : ''}<button class="btn btn-sm" type="button" data-refresh>Refresh</button></span></div>
    ${showRuns ? html`<section class="panel" aria-labelledby="hist-h">
      <div class="panel-head"><div class="panel-title"><h2 id="hist-h">Saved runs</h2><p class="hint">Use <strong>Set A</strong> and <strong>Set B</strong> on two runs to compare them. Compare runs of the same mode, target and setup.</p></div></div>
      ${rows.length && !shown.length ? html`<p class="hint">No run on this page matches “${query}”. <button class="linkish" type="button" data-clearq>Clear the filter</button></p>` : ''}
      ${shown.length ? html`<div class="tbl-scroll"><table class="tbl hist-tbl tbl-stack">
          <thead><tr><th scope="col">Compare</th><th scope="col">Run</th><th scope="col">When</th><th scope="col">Mode</th><th scope="col">Status</th><th scope="col" class="r">Throughput</th><th scope="col" class="r">p99 ms</th><th scope="col" class="r">Success</th><th scope="col" class="r"><span class="sr-only">Actions</span></th></tr></thead>
          <tbody>${body}</tbody></table></div>
          ${pages ? html`<div class="pager"><span class="num">${offset + 1}–${Math.min(offset + LIMIT, total)} of ${total}</span>
            <button class="btn btn-sm" type="button" data-page="-1" ${offset === 0 ? trusted('disabled') : ''}>Newer</button>
            <button class="btn btn-sm" type="button" data-page="1" ${offset + LIMIT >= total ? trusted('disabled') : ''}>Older</button></div>` : ''}`
        : rows.length ? '' : html`<div class="empty" style="padding:var(--s-6) 0"><h3>No saved runs yet</h3><p class="empty-lede">Every finished, stopped or failed run is saved here with its full report. Start one from the Run tab.</p></div>`}
    </section>` : ''}
    ${showRuns ? html`<div id="cmp"></div>` : ''}
    ${filter === 'all' || filter === 'compare' ? otherPanel('compare') : ''}
    ${filter === 'all' || filter === 'llm' ? otherPanel('llm') : ''}
    ${filter === 'trends' ? html`<div id="trends"></div>` : ''}`);
  root.querySelector('[data-refresh]').addEventListener('click', loadHistory);
  const of = root.querySelector('[data-openfile]');
  if (of) {
    const fi = root.querySelector('[data-file]');
    of.addEventListener('click', () => fi.click());
    fi.addEventListener('change', () => { const f = fi.files && fi.files[0]; fi.value = ''; if (f) readResultFile(f); });
  }
  const q = root.querySelector('#histQuery');
  q.addEventListener('input', () => { query = q.value; draw(); const n = root.querySelector('#histQuery'); n.focus(); n.setSelectionRange(n.value.length, n.value.length); });
  const cq = root.querySelector('[data-clearq]'); if (cq) cq.addEventListener('click', () => { query = ''; draw(); root.querySelector('#histQuery').focus(); });
  root.querySelectorAll('[data-filter]').forEach((b) => b.addEventListener('click', () => {
    filter = b.dataset.filter;
    if (filter !== 'trends') leaveTrendsHash();
    draw();
    const f = root.querySelector(`[data-filter="${filter}"]`); if (f) f.focus();
  }));
  root.querySelectorAll('[data-open-compare]').forEach((b) => b.addEventListener('click', () => openCompare(b.dataset.openCompare)));
  root.querySelectorAll('[data-open-llm]').forEach((b) => b.addEventListener('click', () => openLlm(b.dataset.openLlm)));
  root.querySelectorAll('[data-open]').forEach((b) => b.addEventListener('click', () => openRun(b.dataset.open)));
  root.querySelectorAll('[data-del]').forEach((b) => b.addEventListener('click', () => del(b.dataset.del)));
  root.querySelectorAll('[data-rerun]').forEach((b) => b.addEventListener('click', async () => {
    try { onRerun(await fetchRun(b.dataset.rerun)); } catch (e) { toast(`Could not load the run: ${e.message}`, true); }
  }));
  root.querySelectorAll('[data-page]').forEach((b) => b.addEventListener('click', () => { offset = Math.max(0, offset + Number(b.dataset.page) * LIMIT); loadHistory(); }));
  root.querySelectorAll('input[name="pickA"], input[name="pickB"]').forEach((i) => i.addEventListener('change', () => {
    pick[i.name === 'pickA' ? 'A' : 'B'] = i.value; draw();
    const f = root.querySelector(`input[name="${i.name}"][value="${CSS.escape(i.value)}"]`); if (f) f.focus();
  }));
  if (showRuns) compare();
  if (filter === 'trends') {
    showTrends(root.querySelector('#trends'), {
      open: openRun,
      sideBySide: (a, b) => {
        pick = { A: a, B: b }; filter = 'runs'; leaveTrendsHash(); draw();
        const c = root.querySelector('#cmp'); if (c) c.scrollIntoView({ block: 'start' });
      },
    });
  }
}

// A brench JSON file from disk (brench run -o json, the JSON download, brench vs
// -o json, brench llm -o json): parsed here, shown by the caller, never saved.
const MAX_FILE = 16 << 20;
export function resultKind(d) {
  if (!d || typeof d !== 'object') return '';
  if (Array.isArray(d.metrics) && d.a && d.b) return 'compare';
  if (Array.isArray(d.levels)) return 'llm';
  if (d.test && typeof d.test === 'object' && (d.latency || d.metrics)) return 'run';
  return '';
}
async function readResultFile(f) {
  if (f.size > MAX_FILE) { toast('That file is larger than 16 MB: not a brench result.', true); return; }
  let d;
  try { d = JSON.parse(await f.text()); } catch { toast(`${f.name} is not JSON. Open a file saved with brench run -o json or the JSON download.`, true); return; }
  const kind = resultKind(d);
  if (!kind) { toast(`${f.name} is JSON but not a brench result (a run, a comparison or an LLM run).`, true); return; }
  openFile(d, kind, f.name);
}

async function fetchRun(id) {
  const r = await fetch(`/api/tests/${encodeURIComponent(id)}/results`);
  if (!r.ok) throw new Error(r.status === 404 ? 'that run no longer exists' : `server answered ${r.status}`);
  return r.json();
}
export async function openRun(id) {
  try { onOpen(await fetchRun(id)); } catch (e) { toast(`Could not open the run: ${e.message}`, true); }
}
async function del(id) {
  const v = rows.find((x) => x.id === id);
  await deleteWithUndo({
    url: `/api/tests/${encodeURIComponent(id)}`, kind: 'run', id,
    label: named('run', v ? v.name || v.target : id),
    after: async () => { if (pick.A === id) pick.A = ''; if (pick.B === id) pick.B = ''; await loadHistory(); },
    focusAfter: () => root.querySelector('[data-refresh]'),
  });
}
// a restore (Undo here, or the toast after a reload) brings the run back into the list
document.addEventListener(RESTORED, (e) => { if (e.detail && e.detail.kind === 'run' && root && root.isConnected) loadHistory(); });

// B relative to A. Comparable runs get a word: worse in the fail tone, better in plain
// ink with the word spelled out (never green: no assertion said it passed). When a
// blocking warning fired the numbers measure different things, so only the raw delta
// is shown, neutral, with no verdict word.
function deltaCell(a, b, worseWhenUp, unit, comparable) {
  const none = html`<td class="num r delta-same" data-label="Change">—</td><td class="num r delta-same" data-label="%"></td>`;
  if (!isNum(a) || !isNum(b)) return none;
  if (unit === 'ms' && (a === 0 || b === 0)) return none; // a recorded 0 latency is n/a
  const d = b - a; const pct = a ? d / a * 100 : 0;
  const same = Math.abs(pct) < 2;
  const worse = comparable && !same && (worseWhenUp ? d > 0 : d < 0);
  const cls = !comparable || same ? 'delta-same' : worse ? 'delta-up' : 'delta-better';
  const word = !comparable ? '' : same ? 'about the same' : worse ? 'worse' : 'better';
  const ad = Math.abs(d);
  const mag = unit === 'ms' ? fmtMs(ad) : /\/s$|per second/.test(unit) ? fmtRate(ad) : unit === '%' ? fmtPct(ad).replace('%', '') : fmtInt(ad);
  return html`<td class="num r ${cls}" data-label="Change">${d > 0 ? '+' : d < 0 ? '\u2212' : ''}${mag}</td><td class="num r ${cls}" data-label="%">${a ? `${pct > 0 ? '+' : ''}${Math.round(pct)}%` : ''}${word ? html` <span class="delta-word">${word}</span>` : ''}</td>`;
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
  if (a.words.proto !== b.words.proto || a.words.mode !== b.words.mode) warn.push(`A is ${a.words.label}, B is ${b.words.label}: one ${a.words.one} and one ${b.words.one} are different things.`);
  else if (a.target !== b.target) warn.push('The targets differ.');
  // every warning above means the runs measure different things: deltas only, no verdict
  const comparable = warn.length === 0;
  const noise = 'One run against one run says little: differences under run-to-run noise are not real. Repeat each at least 3 times, or use brench vs.';
  const w = a.words.proto === b.words.proto && a.words.mode === b.words.mode ? a.words : { rate: 'per second', many: 'counted' };
  const metrics = [
    ['Throughput', w.rate, a.throughput, b.throughput, false],
    ['p50', 'ms', a.latency.p50, b.latency.p50, true],
    ['p95', 'ms', a.latency.p95, b.latency.p95, true],
    ['p99', 'ms', a.latency.p99, b.latency.p99, true],
    ['p99.9', 'ms', a.latency.p999, b.latency.p999, true],
    ['max', 'ms', a.latency.max, b.latency.max, true],
    ['Success', '%', a.successRate, b.successRate, false],
    ['Failed', w.many, a.failed, b.failed, true],
    ['Dropped', w.many, a.dropped, b.dropped, true],
  ];
  const fmt = (u, x) => (u === 'ms' ? lat(x, { unit: '' }) : u === '%' ? fmtPct(x) : /\/s$|per second/.test(u) ? fmtRate(x) : fmtInt(x));
  render(box, html`<section class="panel" aria-labelledby="cmp-h">
    <div class="panel-head"><div class="panel-title"><h2 id="cmp-h">A vs B</h2><p class="hint">${comparable ? 'Change is B relative to A. Raw numbers always shown next to the change.' : html`<strong>Not comparable: deltas only.</strong> Change is B minus A, with no better or worse, because of the warning below.`}</p></div></div>
    <div class="banner banner-warn hist-callout" style="margin-bottom:var(--s-4)">${icon('alert')}<div><p><strong>Read this with care</strong></p>
      <ul>${[...warn, noise].map((w) => html`<li>${w}</li>`)}</ul></div></div>
    ${comparable ? '' : trusted('<details class="cmp-anyway"><summary class="btn btn-sm">Show deltas anyway</summary>')}
    <div class="tbl-scroll"><table class="tbl tbl-stack">
      <thead><tr><th scope="col">Metric</th><th scope="col" class="r">A · ${a.name || shortRunId(a.id)}</th><th scope="col" class="r">B · ${b.name || shortRunId(b.id)}</th><th scope="col" class="r">Change</th><th scope="col" class="r">%</th></tr></thead>
      <tbody>${metrics.map(([n, u, x, y, wu]) => html`<tr><td class="stk-head">${n} <span class="muted">${u}</span></td><td class="num r" data-label="A">${fmt(u, x)}</td><td class="num r" data-label="B">${fmt(u, y)}</td>${deltaCell(x, y, wu, u, comparable)}</tr>`)}</tbody>
    </table></div>
    ${a.series.length && b.series.length ? html`<div class="chart-grid2" style="margin-top:var(--s-5)">
      <div><div class="panel-head" style="margin-bottom:var(--s-2)"><span class="label">p99 per second, ms${a.cumulative || b.cumulative ? ' (v1: running value)' : ''}</span><span class="legend"><span><i style="color:var(--ink)"></i>A</span><span><i style="color:var(--accent)"></i>B</span></span></div><div class="chart-wrap"><canvas class="chart" id="cmp-lat"></canvas></div></div>
      <div><div class="panel-head" style="margin-bottom:var(--s-2)"><span class="label">Throughput per second${a.cumulative || b.cumulative ? ' (v1: running average)' : ''}</span><span class="legend"><span><i style="color:var(--ink)"></i>A</span><span><i style="color:var(--accent)"></i>B</span></span></div><div class="chart-wrap"><canvas class="chart" id="cmp-rps"></canvas></div></div>
    </div>` : html`<p class="hint" style="margin-top:var(--s-4)">One of the runs has no time series, so there is no overlay chart.</p>`}
    ${comparable ? '' : trusted('</details>')}
  </section>`);
  if (a.series.length && b.series.length) {
    const merged = new Map();
    const put = (s, k, src) => { for (const p of s) { const t = Math.round(p.t); const m = merged.get(t) || { t }; m[k] = p[src]; merged.set(t, m); } };
    put(a.series, 'aP99', 'p99Ms'); put(b.series, 'bP99', 'p99Ms'); put(a.series, 'aRps', 'rps'); put(b.series, 'bRps', 'rps');
    const data = [...merged.values()].sort((x, y) => x.t - y.t);
    const lat = new TimeChart(box.querySelector('#cmp-lat'), [{ key: 'aP99', label: 'A p99', color: '--ink' }, { key: 'bP99', label: 'B p99', color: '--accent' }], { yFmt: fmtMs, unit: '\u202Fms', label: 'p99 per second, A versus B' });
    const rps = new TimeChart(box.querySelector('#cmp-rps'), [{ key: 'aRps', label: 'A', color: '--ink' }, { key: 'bRps', label: 'B', color: '--accent' }], { yFmt: fmtRate, unit: `\u202F${w.rate === 'per second' ? '/s' : w.rate}`, label: 'Throughput per second, A versus B' });
    lat.update(data); rps.update(data); cmpCharts.push(lat, rps);
  }
}
