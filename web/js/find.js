// Find view: brench find in the browser. The server runs the search
// (internal/find) one fixed-rate step at a time and keeps every step:
//   POST /api/find            start -> {id}
//   GET  /api/find            list  -> {runs: [FindRun], total}
//   GET  /api/find/{id}       one   -> FindRun {id, name, createdAt, status, rate, config, result}
//   POST /api/find/{id}/stop  stop a running search
// result is the same JSON as brench find -o json.
import { html, render, icon, toast, fmtInt, fmtRate, fmtSec, whenTag, urlTag, isNum, escapeHtml, trusted, copyWithFeedback } from './util.js';
import { getJson, times } from './share.js';
import { privateFlag, localState, localMarkup, wireLocal } from './local.js';

// What the rates count: iterations/s for a sequence scenario (result.rateUnit), else req/s.
const unitOf = (res) => (res && res.rateUnit) || 'req/s';

let root, state = 'idle', followTimer = 0;
export function initFind(el) { root = el; }
export function enterFind() { if (state === 'idle') loadFindList(); }

const FIND_FORM_KEY = 'brench.findForm';
const STATUS_WORDS = {
  found: 'found', 'at-max': 'at --max', none: 'no rate passed', 'client-limited': 'brench was the limit',
  failed: 'stopped', cancelled: 'stopped by you', 'step-limit': 'step limit', running: 'running',
};
const STATUS_PILL = { found: 'pill pill-pass', 'at-max': 'pill pill-pass', none: 'pill pill-fail', failed: 'pill pill-fail', 'client-limited': 'pill pill-warn', cancelled: 'pill pill-warn', 'step-limit': 'pill pill-warn', running: 'pill pill-live' };

function setUrl(id) {
  const p = new URLSearchParams(location.search);
  if (p.get('fixture')) return;
  p.set('view', 'find'); if (id) p.set('id', id); else p.delete('id');
  history.replaceState(null, '', `${location.pathname}?${p}`);
}

/** fmtFindMs(v): latency as brench find prints it (0.982 ms, 13.2 ms, 845 ms, 1.20 s). */
export function fmtFindMs(v) {
  if (!isNum(v) || v < 0) return 'n/a';
  if (v === 0) return '0 ms';
  if (v < 1) return `${v.toFixed(3)} ms`;
  if (v < 10) return `${v.toFixed(2)} ms`;
  if (v < 100) return `${v.toFixed(1)} ms`;
  if (v < 1000) return `${Math.round(v)} ms`;
  return `${(v / 1000).toFixed(v < 10000 ? 2 : 1)} s`;
}

/** findCli(cfg): the brench find line for a form config (no header values: they may be secrets). */
export function findCli(cfg) {
  const q = (v) => (/^[\w@%+=:,./-]+$/.test(v) ? v : `'${String(v).replace(/'/g, "'\\''")}'`);
  // a scenario (started through the API) has no flags: it runs from a file
  const a = cfg.scenario ? ['brench find -f brench.json', '--slo', q(cfg.slo || 'p99<200ms')] : ['brench find', q(cfg.url || 'URL'), '--slo', q(cfg.slo || 'p99<200ms')];
  if (cfg.method && cfg.method !== 'GET') a.push('-m', cfg.method);
  if (cfg.headers && Object.keys(cfg.headers).length) Object.keys(cfg.headers).forEach((k) => a.push('-H', q(`${k}: …`)));
  if (cfg.body) a.push('-b', '…');
  if (cfg.start && cfg.start !== 50) a.push('--start', String(cfg.start));
  if (cfg.max) a.push('--max', String(cfg.max));
  if (cfg.stepSeconds && cfg.stepSeconds !== 10) a.push('--step-duration', `${cfg.stepSeconds}s`);
  if (isNum(cfg.warmupSeconds) && cfg.warmupSeconds !== 2) a.push('--warmup', `${cfg.warmupSeconds}s`);
  if (cfg.precision && Math.abs(cfg.precision - 0.05) > 1e-9) a.push('--precision', `${Math.round(cfg.precision * 1000) / 10}%`);
  const pf = privateFlag([cfg.url || '', ...((cfg.scenario && cfg.scenario.steps) || []).map((st) => st.url)]);
  if (pf) a.push(pf);
  return a.join(' ');
}

/** sloLatency(steps): the first latency check of the SLO, {metric, ms}, or null. */
export function sloLatency(steps) {
  const s = (steps || []).find((x) => Array.isArray(x.checks) && x.checks.length);
  if (!s) return null;
  const c = s.checks.find((x) => /^(p\d+|avg|max|min)$/.test(x.metric) && (x.op === '<' || x.op === '<=') && !x.step && !x.status);
  if (!c) return null;
  const ms = c.unit === 's' ? c.threshold * 1000 : c.unit === 'us' ? c.threshold / 1000 : c.threshold;
  return { metric: c.metric, ms };
}

/**
 * findChart(steps, slo): an SVG of every step, rate across, p99 up (log
 * scale: a failing step can be 100x a passing one), passing steps as dots,
 * failing ones as crosses, the SLO's latency limit dashed. '' with no steps.
 */
export function findChart(steps, slo, unit = 'req/s') {
  const S = (steps || []).filter((s) => isNum(s.rate) && isNum(s.p99Ms) && s.p99Ms > 0);
  if (!S.length) return '';
  const W = 640, H = 240, L = 56, R = 16, T = 14, B = 36;
  const maxX = Math.max(...S.map((s) => s.rate)) * 1.08;
  let lo = Math.min(...S.map((s) => s.p99Ms)), hi = Math.max(...S.map((s) => s.p99Ms));
  if (slo) { lo = Math.min(lo, slo.ms); hi = Math.max(hi, slo.ms); }
  const y0 = Math.floor(Math.log10(lo)), y1 = Math.max(Math.ceil(Math.log10(hi)), y0 + 1);
  const x = (v) => L + (v / maxX) * (W - L - R);
  const y = (v) => T + (1 - (Math.log10(v) - y0) / (y1 - y0)) * (H - T - B);
  const r1 = (v) => Math.round(v * 10) / 10;
  const out = [`<svg class="find-chart" viewBox="0 0 ${W} ${H}" role="img" aria-label="${escapeHtml(`p99 latency of each step against its rate: ${S.length} steps, ${S.filter((s) => s.pass).length} passed`)}" preserveAspectRatio="xMidYMid meet">`];
  for (let e = y0; e <= y1; e++) {
    const v = 10 ** e, yy = r1(y(v));
    out.push(`<line class="grid" x1="${L}" x2="${W - R}" y1="${yy}" y2="${yy}"/><text class="tick" x="${L - 6}" y="${yy + 4}" text-anchor="end">${escapeHtml(fmtFindMs(v))}</text>`);
  }
  const stepX = maxX > 2000 ? 1000 : maxX > 800 ? 200 : maxX > 200 ? 100 : maxX > 80 ? 20 : maxX > 20 ? 5 : 1;
  for (let v = 0; v <= maxX; v += stepX) {
    const xx = r1(x(v));
    out.push(`<text class="tick" x="${xx}" y="${H - B + 16}" text-anchor="middle">${fmtInt(v)}</text>`);
  }
  out.push(`<text class="axis" x="${r1((L + W - R) / 2)}" y="${H - 4}" text-anchor="middle">rate, ${unit}</text>`);
  out.push(`<line class="base" x1="${L}" x2="${W - R}" y1="${H - B}" y2="${H - B}"/>`);
  if (slo) {
    const yy = r1(y(slo.ms));
    out.push(`<line class="slo" x1="${L}" x2="${W - R}" y1="${yy}" y2="${yy}"/><text class="slo-l" x="${W - R}" y="${yy - 5}" text-anchor="end">SLO ${escapeHtml(slo.metric)} &lt; ${escapeHtml(fmtFindMs(slo.ms))}</text>`);
  }
  S.forEach((s) => {
    const cx = r1(x(s.rate)), cy = r1(y(s.p99Ms));
    const tip = `<title>${escapeHtml(`step ${s.n}: ${fmtInt(s.rate)} ${unit}, p99 ${fmtFindMs(s.p99Ms)}, ${s.repeated ? 'brench itself was the limit, run again' : s.pass ? 'passed' : `failed: ${s.why || ''}`}`)}</title>`;
    out.push(s.repeated
      ? `<g class="pt rep"><circle cx="${cx}" cy="${cy}" r="5"/>${tip}</g>`
      : s.pass
      ? `<g class="pt pass"><circle cx="${cx}" cy="${cy}" r="5"/>${tip}</g>`
      : `<g class="pt fail"><path d="M${cx - 5} ${cy - 5}L${cx + 5} ${cy + 5}M${cx + 5} ${cy - 5}L${cx - 5} ${cy + 5}"/>${tip}</g>`);
    out.push(`<text class="pt-n" x="${cx}" y="${r1(cy - 9)}" text-anchor="middle">${s.n}</text>`);
  });
  out.push('</svg>');
  return out.join('');
}

function readForm(f) {
  const v = (n) => f.elements[n].value.trim();
  const num = (n) => (v(n) === '' ? undefined : Number(v(n)));
  const cfg = { url: v('url'), method: v('method') || 'GET', slo: v('slo') };
  const headers = {};
  v('headers').split('\n').forEach((line) => {
    const i = line.indexOf(':');
    if (i > 0 && line.slice(0, i).trim()) headers[line.slice(0, i).trim()] = line.slice(i + 1).trim();
  });
  if (Object.keys(headers).length) cfg.headers = headers;
  if (v('body')) cfg.body = f.elements.body.value;
  if (num('start')) cfg.start = num('start');
  if (num('max')) cfg.max = num('max');
  if (num('stepSeconds')) cfg.stepSeconds = num('stepSeconds');
  if (num('warmupSeconds') !== undefined) cfg.warmupSeconds = num('warmupSeconds');
  if (num('precision')) cfg.precision = num('precision') / 100;
  if (v('name')) cfg.name = v('name');
  return cfg;
}

function formMarkup(open, running) {
  let saved = {};
  try { saved = JSON.parse(localStorage.getItem(FIND_FORM_KEY) || '{}') || {}; } catch { /* private mode */ }
  const val = (k, d) => (saved[k] !== undefined ? saved[k] : d);
  const methods = ['GET', 'POST', 'PUT', 'PATCH', 'DELETE', 'HEAD'];
  return html`<details class="panel llm-new find-new" ${open || running || saved.open ? 'open' : ''}>
    <summary><span class="label">New search</span><span class="hint">the highest fixed rate the target sustains within an SLO</span></summary>
    ${running ? html`<div class="banner" role="status">${icon('info')}<p>A search is going: <button class="btn btn-sm" type="button" data-follow="${running.id}">follow it</button>. One runs at a time.</p></div>` : ''}
    <form id="findForm" class="stack" novalidate style="gap:var(--s-3);margin-top:var(--s-3)">
      <div class="find-target">
        <label class="field"><span id="find-l-m">Method</span><select name="method" aria-labelledby="find-l-m">${methods.map((m) => html`<option ${val('method', 'GET') === m ? 'selected' : ''}>${m}</option>`)}</select></label>
        <label class="field"><span id="find-l-url">URL</span><input name="url" aria-labelledby="find-l-url" type="url" required placeholder="http://127.0.0.1:8080/api" value="${val('url', '')}" autocomplete="off" spellcheck="false"></label>
      </div>
      <label class="field"><span id="find-l-slo">SLO every step must meet</span><input name="slo" aria-labelledby="find-l-slo" type="text" required value="${val('slo', 'p99<200ms,error-rate<1%')}" autocomplete="off" spellcheck="false" aria-describedby="find-h-slo"><span class="hint" id="find-h-slo">Latency (p50…p999, avg, max), error-rate, success-rate or checks, comma-separated. A step also fails when it reaches under 95% of its rate.</span></label>
      <div class="grid4">
        <label class="field"><span id="find-l-start">Start, req/s</span><input name="start" type="number" min="1" value="${val('start', '50')}" aria-labelledby="find-l-start" aria-describedby="find-h-start"><span class="hint" id="find-h-start">Doubles until a step fails.</span></label>
        <label class="field"><span id="find-l-max">Max, req/s</span><input name="max" type="number" min="1" value="${val('max', '')}" placeholder="server limit" aria-labelledby="find-l-max" aria-describedby="find-h-max"><span class="hint" id="find-h-max">Highest rate tried.</span></label>
        <label class="field"><span id="find-l-step">Step, s</span><input name="stepSeconds" type="number" min="1" value="${val('stepSeconds', '10')}" aria-labelledby="find-l-step" aria-describedby="find-h-step"><span class="hint" id="find-h-step">Measured time per step.</span></label>
        <label class="field"><span id="find-l-warm">Warmup, s</span><input name="warmupSeconds" type="number" min="0" value="${val('warmupSeconds', '2')}" aria-labelledby="find-l-warm" aria-describedby="find-h-warm"><span class="hint" id="find-h-warm">Before each step, not measured.</span></label>
      </div>
      <details class="find-more" ${saved.headers || saved.body ? 'open' : ''}><summary>Request headers, body, precision and name</summary>
        <div class="stack" style="gap:var(--s-3);margin-top:var(--s-3)">
          <label class="field"><span>Headers, one per line</span><textarea name="headers" rows="2" spellcheck="false" placeholder="Authorization: Bearer …">${val('headers', '')}</textarea><span class="hint">Used for the search; auth headers are never stored or shown.</span></label>
          <label class="field"><span>Body</span><textarea name="body" rows="2" spellcheck="false">${val('body', '')}</textarea></label>
          <div class="grid2">
            <label class="field"><span id="find-l-prec">Precision, %</span><input name="precision" type="number" min="1" max="50" value="${val('precision', '5')}" aria-labelledby="find-l-prec" aria-describedby="find-h-prec"><span class="hint" id="find-h-prec">Stop when pass and fail are this close.</span></label>
            <label class="field"><span>Name (optional)</span><input name="name" type="text" value="" placeholder="checkout API on staging"></label>
          </div>
        </div>
      </details>
      <div class="cli-hint"><span class="label">Same search from a terminal</span><pre class="num"><code id="findCliOut"></code></pre></div>
      <p class="banner banner-warn" id="findErr" role="alert" hidden></p>
      <div data-find-local></div>
      <div class="row row-wrap"><button class="btn btn-primary" type="submit" id="findStart">${icon('play')}Start search</button>
        <span class="hint">Usually 8-14 steps: about (warmup + step) each.</span></div>
    </form>
  </details>`;
}

function wireForm() {
  const f = root.querySelector('#findForm');
  if (!f) return;
  const cli = root.querySelector('#findCliOut');
  const err = root.querySelector('#findErr');
  const sync = () => {
    cli.textContent = findCli(readForm(f));
    const keep = {};
    ['url', 'method', 'slo', 'start', 'max', 'stepSeconds', 'warmupSeconds', 'precision'].forEach((n) => { keep[n] = f.elements[n].value; });
    try { localStorage.setItem(FIND_FORM_KEY, JSON.stringify(keep)); } catch { /* private mode */ }
  };
  f.addEventListener('input', sync); f.addEventListener('change', sync); sync();
  const follow = root.querySelector('[data-follow]');
  if (follow) follow.addEventListener('click', () => followFind(follow.dataset.follow));
  f.addEventListener('submit', async (e) => {
    e.preventDefault();
    const cfg = readForm(f);
    f.querySelectorAll('[aria-invalid]').forEach((x) => x.removeAttribute('aria-invalid'));
    err.hidden = true;
    const ls = root.querySelector('[data-find-local]'); if (ls) render(ls, '');
    const bad = (el, msg) => { err.textContent = msg; err.hidden = false; el.setAttribute('aria-invalid', 'true'); el.focus(); };
    if (!/^https?:\/\/./i.test(cfg.url)) return bad(f.elements.url, 'Give the full URL with http:// or https://, for example http://127.0.0.1:8080/api.');
    if (!cfg.slo) return bad(f.elements.slo, 'Give the objective every step must meet, for example p99<200ms,error-rate<1%.');
    const btn = root.querySelector('#findStart'); btn.disabled = true;
    const r = await getJson('/api/find', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(cfg) });
    btn.disabled = false;
    if (!r.ok) {
      // a refused local target: the same switch as the Run tab, when the server offers it
      const slot = root.querySelector('[data-find-local]');
      if (slot && /private|loopback|localhost/i.test(r.message)) {
        const st = await localState();
        if (st && st.toggle) {
          render(slot, localMarkup(st, 'This target is on your machine or private network.', cfg.url));
          wireLocal(slot, st, () => { render(slot, ''); err.hidden = true; f.requestSubmit(); });
        }
      }
      const fix = /private|loopback|localhost/i.test(r.message) ? ` Start brench serve with ${privateFlag([cfg.url]) || '--allow-private'} to test ${privateFlag([cfg.url]) === '--allow-loopback' ? 'a server on this machine' : 'a server on your network'}.` : '';
      err.textContent = `The search did not start: ${r.message}.${fix}`; err.hidden = false;
      return;
    }
    toast('Search started');
    followFind(r.data.id);
  });
}

export async function loadFindList() {
  if (!root) return;
  clearTimeout(followTimer); state = 'list'; setUrl('');
  render(root, html`<section class="panel"><p class="chart-empty">Loading searches…</p></section>`);
  const r = await getJson('/api/find');
  if (state !== 'list') return;
  if (!r.ok) {
    render(root, html`<section class="panel empty" aria-labelledby="find-na-h">
      <div class="stack" style="gap:var(--s-2)"><span class="label">Find</span>
        <h2 id="find-na-h">${r.missing ? 'This server cannot run brench find.' : 'Could not load searches.'}</h2>
        <p class="empty-lede">${r.missing ? 'Update brench, or run brench find in a terminal.' : `${r.message}. Is the brench server still running?`}</p></div>
      <div class="row row-wrap"><button class="btn" type="button" data-retry>Try again</button></div>
    </section>`);
    root.querySelector('[data-retry]').addEventListener('click', loadFindList);
    return;
  }
  const rows = (r.data && r.data.runs) || [];
  const running = rows.find((x) => x.status === 'running');
  render(root, html`${formMarkup(!rows.length, running)}<section class="panel" aria-labelledby="find-list-h">
    <div class="panel-head"><div class="panel-title"><h2 id="find-list-h">Searches</h2>
      <p class="hint">Each search runs short fixed-rate steps, latency measured from when each request was due, and keeps the highest rate that met the SLO.</p></div>
      <button class="btn btn-sm" type="button" data-refresh>Refresh</button></div>
    ${rows.length ? html`<div class="tbl-scroll"><table class="tbl hist-tbl tbl-stack">
      <thead><tr><th scope="col">Target</th><th scope="col">When</th><th scope="col">SLO</th><th scope="col" class="r">Sustains</th><th scope="col">Result</th><th scope="col" class="r"><span class="sr-only">Actions</span></th></tr></thead>
      <tbody>${rows.map((x) => html`<tr>
        <td class="stk-head"><div class="t-name">${x.name || (x.config && x.config.method) || 'GET'}</div><div class="t-url">${urlTag(x.result && x.result.url)}</div></td>
        <td class="num stk-row" style="white-space:nowrap" data-label="When">${whenTag(x.createdAt, { short: true })}</td>
        <td class="num stk-row" data-label="SLO"><code>${x.result ? x.result.slo : ''}</code></td>
        <td class="num r stk-row" data-label="Sustains">${x.result && x.result.sustainsRps ? html`<span><b>${fmtInt(x.result.sustainsRps)}</b> ${unitOf(x.result)}</span>` : '—'}</td>
        <td class="stk-row" data-label="Result"><span class="${STATUS_PILL[x.status] || 'pill'}">${STATUS_WORDS[x.status] || x.status}</span></td>
        <td class="r stk-full"><button class="btn btn-sm" type="button" data-open="${x.id}">${x.status === 'running' ? 'Follow' : 'Open'}</button></td></tr>`)}</tbody></table></div>`
      : html`<p class="hint">No searches yet. Start one above, or run <code>brench find URL --slo 'p99&lt;200ms'</code> in a terminal.</p>`}
  </section>`);
  root.querySelector('[data-refresh]').addEventListener('click', loadFindList);
  root.querySelectorAll('[data-open]').forEach((b) => b.addEventListener('click', () => openFind(b.dataset.open)));
  wireForm();
}

export async function openFind(id) {
  if (!root || !id) return;
  clearTimeout(followTimer); state = 'loading';
  render(root, html`<section class="panel"><p class="chart-empty">Loading the search…</p></section>`);
  const r = await getJson(`/api/find/${encodeURIComponent(id)}`);
  if (state !== 'loading') return;
  if (r.ok) { if (r.data.status === 'running') followFind(id); else showFind(r.data); return; }
  toast(r.status === 404 ? 'That search no longer exists' : `Could not open the search: ${r.message}`, true);
  loadFindList();
}

// A running search: the steps so far, refreshed every second, and a Stop button.
export async function followFind(id) {
  if (!root || !id) return;
  clearTimeout(followTimer); state = 'follow'; setUrl(id);
  let first = true;
  const tick = async () => {
    if (state !== 'follow') return;
    const r = await getJson(`/api/find/${encodeURIComponent(id)}`);
    if (state !== 'follow') return;
    if (!r.ok) { toast(`Could not follow the search: ${r.message}`, true); loadFindList(); return; }
    if (r.data.status !== 'running') { showFind(r.data); return; }
    showFind(r.data, { live: true, focus: first });
    first = false;
    followTimer = setTimeout(tick, 1000);
  };
  tick();
}

const stepRow = (s, best) => html`<tr class="${s === best ? 'hl' : ''}">
  <td class="num r c-head"><span class="c-only">Step </span><b>${s.n}</b></td>
  <td class="num r c-key" data-label="Rate"><b>${fmtInt(s.rate)}</b></td>
  <td class="num r" data-label="Reached">${fmtRate(s.achievedRps)}</td>
  <td class="num r" data-label="p50">${fmtFindMs(s.p50Ms)}</td>
  <td class="num r c-key" data-label="p99">${fmtFindMs(s.p99Ms)}</td>
  <td class="${s.errorPct ? 'num r delta-up' : 'num r'}" data-label="Errors">${s.errorPct ? `${s.errorPct}%` : '0%'}</td>
  <td class="num r" data-label="In flight">${isNum(s.inFlight) ? s.inFlight.toFixed(1) : '—'}</td>
  <td class="num r" data-label="brench CPU">${!s.clientCpuPct ? '—' : s.clientCpuPct < 1 ? '<1%' : `${Math.round(s.clientCpuPct)}%`}</td>
  <td class="c-full c-wide" data-label="Result">${s.repeated ? html`<span class="pill pill-warn">run again</span> <span class="find-why">brench itself was the limit here<span class="hint">${s.cause || ''}</span></span>` : s.pass ? html`<span class="pill pill-pass">pass</span>` : html`<span class="pill pill-fail">fail</span> <span class="find-why">${s.why || ''}${s.cause ? html`<span class="hint">${s.cause}</span>` : ''}</span>`}</td></tr>`;

export function showFind(run, ctx = {}) {
  if (!root || !run) return;
  state = ctx.live ? 'follow' : 'detail';
  if (!ctx.fixture && !ctx.live) setUrl(run.id);
  const res = run.result || {};
  const steps = res.steps || [];
  const cfg = run.config || {};
  const slo = sloLatency(steps);
  const best = steps.find((s) => res.best && s.n === res.best.n) || null;
  const fail = steps.find((s) => res.fail && s.n === res.fail.n) || null;
  const live = !!ctx.live;
  const unit = unitOf(res);
  const chart = findChart(steps, slo, unit);
  const sus = res.sustainsRps;
  render(root, html`
    <header class="rhead">
      <div class="rhead-top">
        <span class="${STATUS_PILL[run.status] || 'pill'}">${STATUS_WORDS[run.status] || run.status}</span><span class="pill">brench find</span>
        <div class="rhead-actions no-print">
          <button class="btn btn-sm" type="button" data-act="back">All searches</button>
          ${live ? html`<button class="btn btn-sm" type="button" data-act="stop">Stop the search</button>` : ''}
          ${!live && !ctx.fixture ? html`<button class="btn btn-sm" type="button" data-act="again">Search again…</button>` : ''}
          ${!live ? html`<button class="btn btn-sm" type="button" data-act="cli">${icon('term')}Copy CLI</button>` : ''}
        </div>
      </div>
      <h2 id="find-h" tabindex="-1">${run.name || `${cfg.method || 'GET'} ${res.url || ''}`}</h2>
      <p class="target">${urlTag(res.url)}</p>
      <p class="rhead-meta">
        <span>${whenTag(run.createdAt)}</span>
        <span>SLO <code>${res.slo || ''}</code></span>
        <span><span class="num">${fmtSec(res.stepSeconds)}</span> per step after <span class="num">${fmtSec(res.warmupSeconds)}</span> warmup</span>
        <span>start <span class="num">${fmtInt(res.start)}</span>, max <span class="num">${fmtInt(res.max)}</span> ${unit}</span>
      </p>
    </header>
    ${live ? html`<p class="banner" role="status">${icon('info')}<span>Step ${steps.length + 1}: sending <b class="num">${fmtInt(run.rate)}</b> ${unit}. ${steps.length ? `${steps.filter((s) => s.pass).length} of ${steps.length} steps passed so far.` : 'The first step is warming up.'} The verdict appears here when the search ends.</span></p>`
      : html`<section class="cmp-verdict" aria-labelledby="find-v-h"><span class="label" id="find-v-h">Verdict</span><p class="quote">${times(res.verdict || '')}</p></section>`}
    ${!live && steps.length ? html`<div class="readouts" role="group" aria-label="Summary">
      <div class="readout is-key"><span class="label">Sustains</span><span class="val num">${sus ? fmtInt(sus) : '—'}${sus ? html`<small> ${unit}</small>` : ''}</span><span class="sub">${best ? `p99 ${fmtFindMs(best.p99Ms)}` : 'no rate met the SLO'}</span><span class="hint">The highest rate whose step met the SLO and reached 95% of its rate.</span></div>
      <div class="readout"><span class="label">First failing rate</span><span class="val num">${fail ? fmtInt(fail.rate) : '—'}${fail ? html`<small> ${unit}</small>` : ''}</span><span class="sub">${fail ? fail.why : ''}</span><span class="hint">The lowest rate above it that missed.</span></div>
      <div class="readout"><span class="label">Steps</span><span class="val num">${fmtInt(steps.length)}</span><span class="sub">${steps.filter((s) => s.pass).length} passed</span><span class="hint">Each a short fixed-rate run.</span></div>
    </div>` : ''}
    ${chart ? html`<section class="panel" aria-labelledby="find-c-h">
      <div class="panel-head"><div class="panel-title"><h2 id="find-c-h">p99 at each rate</h2>
        <p class="hint">Dots passed, crosses failed, hollow rings were run again because brench itself was the limit; numbers are the step order. The scale is logarithmic: past the limit, queueing makes latency jump.</p></div></div>
      <div class="find-chart-wrap">${trusted(chart)}</div>
    </section>` : ''}
    ${steps.length ? html`<section class="panel" aria-labelledby="find-t-h">
      <div class="panel-head"><div class="panel-title"><h2 id="find-t-h">Steps</h2>
        <p class="hint">${unit === 'req/s' ? 'Rate: requests per second sent on a fixed schedule' : `Rate: ${unit} sent on a fixed schedule (each iteration runs every step)`}; reached: the rate measured. p50/p99 from each request's scheduled send time, so queueing counts. In flight: reached × mean service time (Little's law).</p></div></div>
      <div class="tbl-scroll"><table class="tbl llm-tbl find-tbl tbl-cards">
        <thead><tr><th scope="col" class="r">Step</th><th scope="col" class="r">Rate</th><th scope="col" class="r">Reached</th><th scope="col" class="r">p50</th><th scope="col" class="r">p99</th><th scope="col" class="r">Errors</th><th scope="col" class="r">In flight</th><th scope="col" class="r">brench CPU</th><th scope="col">Result</th></tr></thead>
        <tbody>${steps.map((s) => stepRow(s, best))}</tbody></table></div>
    </section>` : ''}
    ${!live && res.capacity ? html`<section class="panel" aria-labelledby="find-cap-h"><div class="panel-head"><div class="panel-title"><h2 id="find-cap-h">${res.capacity.title}</h2><p class="hint">${res.capacity.detail}</p></div></div></section>` : ''}
    ${!live && (res.caveats || []).length ? html`<section class="panel" aria-labelledby="find-n-h"><div class="panel-head"><div class="panel-title"><h2 id="find-n-h">Limits of this answer</h2></div></div>
      <ul class="find-notes">${res.caveats.map((c) => html`<li>${c}</li>`)}</ul></section>` : ''}`);
  if (ctx.focus || (!live && !ctx.fixture)) root.querySelector('#find-h').focus({ preventScroll: true });
  root.querySelector('[data-act="back"]').addEventListener('click', () => {
    if (ctx.fixture) { location.href = `${location.pathname}?view=find`; return; }
    loadFindList();
  });
  const stop = root.querySelector('[data-act="stop"]');
  if (stop) stop.addEventListener('click', async () => {
    stop.disabled = true;
    const s = await getJson(`/api/find/${encodeURIComponent(run.id)}/stop`, { method: 'POST' });
    if (!s.ok) { toast(`Could not stop it: ${s.message}`, true); stop.disabled = false; }
  });
  const formCfg = { url: res.url, method: cfg.method, slo: res.slo, start: res.start, max: res.max, stepSeconds: res.stepSeconds, warmupSeconds: res.warmupSeconds, precision: res.precision };
  const again = root.querySelector('[data-act="again"]');
  if (again) again.addEventListener('click', () => {
    const keep = { ...formCfg, open: true, precision: res.precision ? String(Math.round(res.precision * 1000) / 10) : '5' };
    try { localStorage.setItem(FIND_FORM_KEY, JSON.stringify(keep)); } catch { /* private mode */ }
    loadFindList();
  });
  const cliBtn = root.querySelector('[data-act="cli"]');
  if (cliBtn) cliBtn.addEventListener('click', () => copyWithFeedback(cliBtn, findCli({ ...formCfg, headers: cfg.headers, body: cfg.body, scenario: cfg.scenario })));
}
