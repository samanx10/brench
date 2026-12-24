// LLM view: `brench llm` results (models.LLMRun), a concurrency sweep against an
// OpenAI-compatible streaming endpoint. Endpoints (may not exist yet):
//   GET /api/llm        list -> [LLMRun] or {runs|items: [...], total}
//   GET /api/llm/{id}   one  -> LLMRun
import { html, render, icon, toast, fmtMs, fmtAxisMs, fmtLat, lat, NNBSP, fmtRate, fmtInt, whenTag, urlTag, fmtSec, isNum, cssVar, download, safeFileName, escapeHtml } from './util.js';
import { getJson, times } from './share.js';

export const LHINT = {
  ttft: 'Time until the first token appears: how long the user stares at a blank reply.',
  itl: 'Gap between one token and the next. Feels like typing speed.',
  e2e: 'From sending the request to the last token: the whole answer.',
  agg: 'Output tokens per second across all streams together: what the server delivers.',
  stream: 'Tokens per second one user sees in their own stream (median request).',
  requests: 'Streams finished at this level.',
  failed: 'Streams that errored, timed out or got a non-2xx status.',
  concurrency: 'Streams kept open at the same time.',
};

let root, state = 'idle', charts = [];
export function initLlm(el) { root = el; }
export function enterLlm() { if (state === 'idle') loadLlmList(); }
const listOf = (d) => (Array.isArray(d) ? d : (d && (d.runs || d.items || d.llm || d.results)) || []);
const host = (u) => { try { return new URL(u).host; } catch { return ''; } };

function setUrl(id) {
  const p = new URLSearchParams(location.search);
  if (p.get('fixture')) return;
  p.set('view', 'llm'); if (id) p.set('id', id); else p.delete('id');
  history.replaceState(null, '', `${location.pathname}?${p}`);
}
function destroy() { charts.forEach((c) => c.destroy()); charts = []; }

function cliBlock() {
  return html`<div class="cli-hint">
    <span class="label">In a terminal</span>
    <pre class="num"><code>brench llm --base-url http://127.0.0.1:11434/v1 --model llama3.1 \\
  --concurrency 1,4,16 --allow-private</code></pre>
    <p class="hint">Streams chat completions at each concurrency level and measures time to first token, the gap between tokens and tokens per second. API keys come from <code>OPENAI_API_KEY</code> and are never saved.</p>
  </div>`;
}

export async function loadLlmList() {
  if (!root) return;
  destroy(); state = 'list'; setUrl('');
  render(root, html`<section class="panel"><p class="chart-empty">Loading LLM runs…</p></section>`);
  const r = await getJson('/api/llm');
  if (state !== 'list') return;
  if (!r.ok) {
    render(root, html`<section class="panel empty" aria-labelledby="llm-na-h">
      <div class="stack" style="gap:var(--s-2)"><span class="label">LLM</span>
        <h2 id="llm-na-h">${r.missing ? 'LLM benchmarks need a brench with brench llm.' : 'Could not load LLM runs.'}</h2>
        <p class="empty-lede">${r.missing ? 'This server does not serve LLM runs yet. Run brench llm in the terminal against vLLM, Ollama, llama.cpp or any OpenAI-compatible endpoint, or open the sample.' : `${r.message}. Is the brench server still running?`}</p></div>
      ${cliBlock()}
      <div class="row row-wrap"><a class="btn" href="?fixture=llm">See a sample LLM run</a>${r.missing ? '' : html`<button class="btn" type="button" data-retry>Try again</button>`}</div>
    </section>`);
    const b = root.querySelector('[data-retry]'); if (b) b.addEventListener('click', loadLlmList);
    return;
  }
  const rows = listOf(r.data);
  render(root, html`<section class="panel" aria-labelledby="llm-list-h">
    <div class="panel-head"><div class="panel-title"><h2 id="llm-list-h">LLM runs</h2>
      <p class="hint">Streaming chat benchmarks: how the first token, the token gap and total tokens per second change as more users stream at once.</p></div>
      <button class="btn btn-sm" type="button" data-refresh>Refresh</button></div>
    ${rows.length ? html`<div class="tbl-scroll"><table class="tbl hist-tbl tbl-stack">
      <thead><tr><th scope="col"><span class="sr-only">Kind</span></th><th scope="col">Model</th><th scope="col">When</th><th scope="col">Levels</th><th scope="col">Verdict</th><th scope="col" class="r"><span class="sr-only">Actions</span></th></tr></thead>
      <tbody>${rows.map((x) => html`<tr>
        <td class="stk-head"><span class="kind-tag">llm</span></td>
        <td class="stk-head"><div class="t-name">${x.name || (x.config && x.config.model) || x.id}</div><div class="t-url">${x.config ? [urlTag(x.config.model), urlTag(x.config.baseUrl)] : ''}</div></td>
        <td class="num stk-row" style="white-space:nowrap" data-label="When">${whenTag(x.createdAt, { short: true })}</td>
        <td class="num stk-row" data-label="Levels">${x.config && x.config.concurrency ? x.config.concurrency.join(', ') : '—'}</td>
        <td class="cmp-list-verdict" data-label="Verdict">${x.verdict ? times(x.verdict) : html`<span class="muted">—</span>`}</td>
        <td class="r stk-full"><button class="btn btn-sm" type="button" data-open="${x.id}">Open</button></td></tr>`)}</tbody></table></div>`
      : html`<p class="hint">No LLM runs saved yet. <a href="?fixture=llm">See a sample</a>.</p>`}
    ${rows.length ? '' : html`<div style="margin-top:var(--s-4)">${cliBlock()}</div>`}
  </section>`);
  root.querySelector('[data-refresh]').addEventListener('click', loadLlmList);
  root.querySelectorAll('[data-open]').forEach((b) => b.addEventListener('click', () => openLlm(b.dataset.open)));
}

export async function openLlm(id) {
  if (!root || !id) return;
  destroy(); state = 'loading';
  render(root, html`<section class="panel"><p class="chart-empty">Loading the LLM run…</p></section>`);
  const r = await getJson(`/api/llm/${encodeURIComponent(id)}`);
  if (state !== 'loading') return;
  if (r.ok) { showLlm(r.data); return; }
  toast(r.missing && r.status === 404 ? 'That LLM run no longer exists' : `Could not open the LLM run: ${r.message}`, true);
  loadLlmList();
}

// ---------- detail ----------
export function showLlm(run, ctx = {}) {
  if (!root || !run) return;
  destroy(); state = 'detail';
  if (!ctx.fixture) setUrl(run.id);
  const cfg = run.config || {};
  const L = (run.levels || []).slice().sort((a, b) => a.concurrency - b.concurrency);
  const estimated = L.some((l) => l.tokensEstimated);
  const best = L.reduce((b, l) => (!b || l.outputTokensPerSec > b.outputTokensPerSec ? l : b), null);
  const first = L[0];
  const failed = L.reduce((s, l) => s + (l.failed || 0), 0);
  const statusMap = { completed: 'pill', cancelled: 'pill pill-warn', failed: 'pill pill-fail' };
  const ro = (label, value, unit, sub, hint, extra = '') => html`<div class="${`readout ${extra}`}"><span class="label">${label}</span>
    <span class="val num">${value}${unit ? html`<small>${NNBSP}${unit}</small>` : ''}</span>${sub ? html`<span class="sub">${sub}</span>` : ''}<span class="hint">${hint}</span></div>`;

  render(root, html`
    ${ctx.banner || ''}
    <header class="rhead">
      <div class="rhead-top">
        <span class="${statusMap[run.status] || 'pill pill-live'}">${run.status || 'unknown'}</span><span class="pill">brench llm</span>
        ${estimated ? html`<span class="pill pill-warn">tokens estimated</span>` : ''}
        <div class="rhead-actions no-print">
          <button class="btn btn-sm" type="button" data-act="back">All LLM runs</button>
          <button class="btn btn-sm" type="button" data-act="json">${icon('down')}JSON</button>
        </div>
      </div>
      <h2>${run.name || cfg.model || 'LLM run'}</h2>
      <p class="target">${cfg.model || ''}${host(cfg.baseUrl) ? ` · ${host(cfg.baseUrl)}` : ''}</p>
      <p class="rhead-meta">
        <span>${whenTag(run.createdAt)}</span>
        <span>concurrency <span class="num">${(cfg.concurrency || L.map((l) => l.concurrency)).join(', ')}</span></span>
        <span>${cfg.requestsPerLevel ? html`<span class="num">${fmtInt(cfg.requestsPerLevel)}</span> requests per level` : html`<span class="num">${fmtSec(cfg.durationSeconds)}</span> per level`}</span>
        ${run.environment ? html`<span>brench ${run.environment.brenchVersion} · ${run.environment.os}/${run.environment.arch}</span>` : ''}
      </p>
      ${run.error ? html`<div class="banner banner-warn">${icon('alert')}<p>${run.error}</p></div>` : ''}
    </header>

    ${run.verdict ? html`<section class="cmp-verdict" aria-labelledby="llm-v-h"><span class="label" id="llm-v-h">Verdict</span><p class="quote">${times(run.verdict)}</p></section>` : ''}
    ${estimated ? html`<div class="banner banner-warn">${icon('alert')}<p><strong>Tokens estimated.</strong> The server did not report token usage for some levels, so tokens were counted from streamed chunks. A chunk can hold more than one token, so tok/s may be low and ITL high.</p></div>` : ''}

    ${L.length ? html`<div class="readouts" role="group" aria-label="Summary">
      ${ro('TTFT p50 · 1 stream', fmtLat(first.ttft.p50), first.ttft.p50 === 0 ? '' : 'ms', html`p99 ${lat(first.ttft.p99)} at concurrency ${first.concurrency}`, LHINT.ttft, 'is-key')}
      ${ro('ITL p50 · 1 stream', fmtLat(first.itl.p50), first.itl.p50 === 0 ? '' : 'ms', html`p99 ${lat(first.itl.p99)}`, LHINT.itl)}
      ${ro('Peak output', fmtRate(best.outputTokensPerSec), 'tok/s', `at concurrency ${best.concurrency}`, LHINT.agg)}
      ${ro('Per stream · 1 user', fmtRate(first.perStreamTokensPerSec.p50), 'tok/s', 'median request', LHINT.stream)}
      ${ro('Failed streams', fmtInt(failed), '', `of ${fmtInt(L.reduce((s, l) => s + l.requests, 0))}`, LHINT.failed)}
    </div>` : html`<p class="chart-empty">No levels finished.</p>`}

    ${L.length ? html`<section class="panel" aria-labelledby="llm-c-h">
      <div class="panel-head"><div class="panel-title"><h2 id="llm-c-h">As more users stream at once</h2>
        <p class="hint">x is the number of streams open at the same time. Look for the knee: where tokens per second stop growing but waiting keeps rising.</p></div></div>
      <div class="llm-charts">
        <div><div class="panel-head" style="margin-bottom:var(--s-2)"><span class="label">Time to first token, ms</span><span class="legend"><span><i style="color:var(--d-p50)"></i>p50</span><span><i style="color:var(--d-p99)"></i>p99</span></span></div>
          <div class="chart-wrap"><canvas class="chart" id="llm-ttft"></canvas></div><p class="hint">${LHINT.ttft}</p></div>
        <div><div class="panel-head" style="margin-bottom:var(--s-2)"><span class="label">Inter-token latency, ms</span><span class="legend"><span><i style="color:var(--d-p50)"></i>p50</span><span><i style="color:var(--d-p99)"></i>p99</span></span></div>
          <div class="chart-wrap"><canvas class="chart" id="llm-itl"></canvas></div><p class="hint">${LHINT.itl}</p></div>
        <div><div class="panel-head" style="margin-bottom:var(--s-2)"><span class="label">Output tokens per second</span><span class="legend"><span><i style="color:var(--accent)"></i>all streams</span><span><i class="dash" style="color:var(--ink-subtle)"></i>one stream p50 ×N</span></span></div>
          <div class="chart-wrap"><canvas class="chart" id="llm-tps"></canvas></div><p class="hint">${LHINT.agg} The dashed line is what N perfectly parallel streams would give.</p></div>
      </div>
    </section>` : ''}

    ${L.length ? html`<section class="panel" aria-labelledby="llm-t-h">
      <div class="panel-head"><div class="panel-title"><h2 id="llm-t-h">Per concurrency level</h2>
        <p class="hint">The highlighted row has the highest total output. Raw counts are shown so a small level is easy to spot.</p></div></div>
      <div class="tbl-scroll"><table class="tbl llm-tbl tbl-cards">
        <thead><tr><th scope="col" class="r">Streams</th><th scope="col" class="r">Requests</th><th scope="col" class="r">Failed</th><th scope="col" class="r">TTFT p50 ms</th><th scope="col" class="r">TTFT p99 ms</th><th scope="col" class="r">ITL p50 ms</th><th scope="col" class="r">ITL p99 ms</th><th scope="col" class="r">E2E p50 ms</th><th scope="col" class="r">E2E p99 ms</th><th scope="col" class="r">Total tok/s</th><th scope="col" class="r">Stream tok/s p50</th></tr></thead>
        <tbody>${L.map((l) => html`<tr class="${l === best ? 'hl' : ''}">
          <td class="num r c-head"><span class="c-only">Concurrency </span><b>${fmtInt(l.concurrency)}</b>${l === best ? html`<span class="c-only hint">highest total output</span>` : ''}${l.tokensEstimated ? html`<span class="hint">estimated</span>` : ''}</td>
          <td class="num r" data-label="Requests">${fmtInt(l.requests)}</td>
          <td class="${l.failed ? 'num r delta-up' : 'num r'}" data-label="Failed">${fmtInt(l.failed)}</td>
          <td class="num r c-full" data-label="TTFT p50 ms">${lat(l.ttft.p50, { unit: '' })}</td><td class="num r c-key" data-label="TTFT p99 ms">${lat(l.ttft.p99, { unit: '' })}</td>
          <td class="num r" data-label="ITL p50 ms">${lat(l.itl.p50, { unit: '' })}</td><td class="num r" data-label="ITL p99 ms">${lat(l.itl.p99, { unit: '' })}</td>
          <td class="num r" data-label="E2E p50 ms">${lat(l.e2e.p50, { unit: '' })}</td><td class="num r" data-label="E2E p99 ms">${lat(l.e2e.p99, { unit: '' })}</td>
          <td class="num r c-key" data-label="Total tok/s"><b>${fmtRate(l.outputTokensPerSec)}</b></td>
          <td class="num r c-full" data-label="Stream tok/s p50">${fmtRate(l.perStreamTokensPerSec.p50)}</td></tr>`)}</tbody>
      </table></div>
      <dl class="llm-glossary">
        <div><dt>TTFT</dt><dd>${LHINT.ttft}</dd></div>
        <div><dt>ITL</dt><dd>${LHINT.itl}</dd></div>
        <div><dt>E2E</dt><dd>${LHINT.e2e}</dd></div>
        <div><dt>Total tok/s</dt><dd>${LHINT.agg}</dd></div>
        <div><dt>Stream tok/s</dt><dd>${LHINT.stream}</dd></div>
        <div><dt>Times</dt><dd>All times in ms, measured from when each request was sent.</dd></div>
      </dl>
    </section>` : ''}

    <section class="panel" aria-labelledby="llm-s-h">
      <div class="panel-head"><div class="panel-title"><h2 id="llm-s-h">Setup</h2><p class="hint">Only the host of the endpoint is shown. API keys are never stored.</p></div></div>
      <dl class="env">
        <div><dt>Model</dt><dd>${cfg.model || '—'}</dd></div>
        <div><dt>Endpoint host</dt><dd>${host(cfg.baseUrl) || '—'}</dd></div>
        <div><dt>Prompt set</dt><dd>${cfg.promptSet || (cfg.prompt ? 'custom prompt' : '—')}</dd></div>
        <div><dt>Max tokens</dt><dd>${fmtInt(cfg.maxTokens)}</dd></div>
        <div><dt>Temperature</dt><dd>${isNum(cfg.temperature) ? cfg.temperature : '—'}</dd></div>
        <div><dt>Per level</dt><dd>${cfg.requestsPerLevel ? `${fmtInt(cfg.requestsPerLevel)} requests` : fmtSec(cfg.durationSeconds)}</dd></div>
        <div><dt>Timeout</dt><dd>${fmtSec(cfg.timeoutSeconds)}</dd></div>
        ${run.environment ? html`<div><dt>brench</dt><dd>${run.environment.brenchVersion}</dd></div><div><dt>OS / arch</dt><dd>${run.environment.os}/${run.environment.arch}</dd></div><div><dt>CPUs</dt><dd>${fmtInt(run.environment.cpus)}</dd></div>` : ''}
      </dl>
    </section>`);

  root.querySelector('[data-act="back"]').addEventListener('click', () => {
    if (ctx.fixture) { location.href = `${location.pathname}?view=llm`; return; }
    loadLlmList();
  });
  root.querySelector('[data-act="json"]').addEventListener('click', () => download(`brench-llm-${safeFileName(run.name || cfg.model)}.json`, JSON.stringify(run, null, 2), 'application/json'));
  if (!L.length) return;
  const xs = L.map((l) => l.concurrency);
  charts.push(
    new XYChart(root.querySelector('#llm-ttft'), xs, [
      { label: 'p50', color: '--d-p50', values: L.map((l) => l.ttft.p50) },
      { label: 'p99', color: '--d-p99', values: L.map((l) => l.ttft.p99) }], { yFmt: fmtMs, unit: '\u202Fms', label: 'Time to first token by concurrency' }),
    new XYChart(root.querySelector('#llm-itl'), xs, [
      { label: 'p50', color: '--d-p50', values: L.map((l) => l.itl.p50) },
      { label: 'p99', color: '--d-p99', values: L.map((l) => l.itl.p99) }], { yFmt: fmtMs, unit: '\u202Fms', label: 'Inter-token latency by concurrency' }),
    new XYChart(root.querySelector('#llm-tps'), xs, [
      { label: 'all streams', color: '--accent', values: L.map((l) => l.outputTokensPerSec) },
      { label: 'ideal', color: '--ink-subtle', dash: true, values: L.map((l) => first.perStreamTokensPerSec.p50 * l.concurrency), ref: true }], { yFmt: fmtRate, unit: '\u202Ftok/s', label: 'Output tokens per second by concurrency' }),
  );
}

// ---------- small categorical line chart (canvas), same look as charts.js ----------
const live = new Set();
new MutationObserver(() => live.forEach((c) => c.draw())).observe(document.documentElement, { attributes: true, attributeFilter: ['class'] });
function niceAxis(v, n = 4) {
  if (!(v > 0)) v = 1;
  const raw = v / n, p = Math.pow(10, Math.floor(Math.log10(raw))), f = raw / p;
  const st = (f <= 1 ? 1 : f <= 2 ? 2 : f <= 2.5 ? 2.5 : f <= 5 ? 5 : 10) * p;
  const max = Math.ceil(v / st - 1e-9) * st; const ticks = [];
  for (let x = 0; x <= max + st / 2; x += st) ticks.push(x);
  return { max, ticks };
}
class XYChart {
  constructor(canvas, xs, series, opts) {
    this.canvas = canvas; this.ctx = canvas.getContext('2d'); this.xs = xs; this.series = series; this.opts = opts; this.hi = null;
    canvas.setAttribute('role', 'img');
    canvas.setAttribute('aria-label', `${opts.label}. ${series.map((s) => `${s.label}: ${xs.map((x, i) => `${x} → ${opts.yFmt(s.values[i])}`).join(', ')}`).join('. ')}${opts.unit}.`);
    this.tip = document.createElement('div'); this.tip.className = 'chart-tip'; this.tip.hidden = true; canvas.parentElement.appendChild(this.tip);
    this.ro = new ResizeObserver(() => this.draw()); this.ro.observe(canvas);
    canvas.addEventListener('pointermove', (e) => this.hover(e));
    canvas.addEventListener('pointerleave', () => { this.hi = null; this.tip.hidden = true; this.draw(); });
    live.add(this);
  }
  destroy() { this.ro.disconnect(); live.delete(this); this.tip.remove(); }
  draw() {
    const dpr = window.devicePixelRatio || 1, r = this.canvas.getBoundingClientRect();
    const W = Math.max(10, r.width), H = Math.max(10, r.height);
    this.canvas.width = Math.round(W * dpr); this.canvas.height = Math.round(H * dpr);
    const c = this.ctx; c.setTransform(dpr, 0, 0, dpr, 0, 0); c.clearRect(0, 0, W, H);
    c.font = `11px ${cssVar('--font-mono')}`; c.textBaseline = 'middle';
    // The axis always covers every measured series. A reference line (ref: true)
    // is included too unless it would squash the real data below a third of the
    // height; then it runs off the top with an arrow and its true value, never
    // a silent flat cap.
    const top = (list) => Math.max(...list.flatMap((s) => s.values.filter(isNum)), 0);
    const vmax = top(this.series.filter((s) => !s.ref)), rmax = top(this.series.filter((s) => s.ref));
    const capped = rmax > vmax * 3 && vmax > 0;
    const A = niceAxis((capped ? vmax : Math.max(vmax, rmax)) * 1.05, 4);
    const P = { l: 50, r: 14, t: capped ? 14 : 10, b: 34 }, pw = W - P.l - P.r, ph = H - P.t - P.b;
    const n = this.xs.length;
    const X = (i) => P.l + (n === 1 ? pw / 2 : (i / (n - 1)) * pw * 0.92 + pw * 0.04);
    const Y = (v) => P.t + ph - (v / A.max) * ph;
    this.geom = { X, n, P };
    c.strokeStyle = cssVar('--grid'); c.lineWidth = 1; c.fillStyle = cssVar('--ink-muted'); c.textAlign = 'right';
    for (const t of A.ticks) { const y = Math.round(Y(t)) + 0.5; c.beginPath(); c.moveTo(P.l, y); c.lineTo(W - P.r, y); c.stroke(); c.fillText(this.opts.yFmt === fmtMs ? fmtAxisMs(t) : this.opts.yFmt(t), P.l - 6, y); }
    c.textAlign = 'center'; c.textBaseline = 'top';
    this.xs.forEach((x, i) => c.fillText(String(x), X(i), H - P.b + 6));
    c.fillText('concurrent streams', P.l + pw / 2, H - P.b + 19);
    c.strokeStyle = cssVar('--line-strong'); c.beginPath(); c.moveTo(P.l, H - P.b + 0.5); c.lineTo(W - P.r, H - P.b + 0.5); c.stroke();
    if (this.hi != null) { c.strokeStyle = cssVar('--line-strong'); c.beginPath(); c.moveTo(Math.round(X(this.hi)) + 0.5, P.t); c.lineTo(Math.round(X(this.hi)) + 0.5, H - P.b); c.stroke(); }
    const exits = [];
    c.save(); c.beginPath(); c.rect(P.l, P.t - 2, pw, ph + 4); c.clip();
    for (const s of this.series) {
      if (s.ref) {
        // where the line leaves the top edge: an arrow there, labelled with the highest value
        const i = s.values.findIndex((v) => isNum(v) && v > A.max);
        if (i >= 0) {
          let ex = X(i);
          const pv = s.values[i - 1];
          if (i > 0 && isNum(pv) && pv <= A.max) ex = X(i - 1) + (X(i) - X(i - 1)) * ((A.max - pv) / (s.values[i] - pv));
          exits.push({ x: ex, s, v: Math.max(...s.values.filter(isNum)) });
        }
      }
      const col = cssVar(s.color);
      c.strokeStyle = col; c.lineWidth = s.dash ? 1.25 : 2; c.setLineDash(s.dash ? [4, 4] : []);
      c.beginPath(); s.values.forEach((v, i) => { if (!isNum(v)) return; const x = X(i), y = Y(v); if (i === 0) c.moveTo(x, y); else c.lineTo(x, y); }); c.stroke();
      c.setLineDash([]);
      if (!s.dash) {
        c.fillStyle = cssVar('--surface');
        s.values.forEach((v, i) => { if (!isNum(v)) return; c.beginPath(); c.arc(X(i), Y(v), this.hi === i ? 4.5 : 3.5, 0, Math.PI * 2); c.fill(); c.lineWidth = 2; c.stroke(); });
      }
    }
    c.restore();
    // the arrow sits on the plot's top edge pointing up, its label just inside the plot
    // on a knocked-out background, so neither is clipped by the canvas edge
    for (const e of exits) {
      const col = cssVar(e.s.color), y = P.t;
      c.fillStyle = col; c.beginPath(); c.moveTo(e.x, y); c.lineTo(e.x - 4, y + 7); c.lineTo(e.x + 4, y + 7); c.closePath(); c.fill();
      c.textBaseline = 'middle';
      const label = `${this.opts.yFmt(e.v)} ${e.s.label}`, tw = c.measureText(label).width;
      const right = e.x - 8 - tw >= P.l;
      const lx = right ? e.x - 8 - tw : Math.min(e.x + 8, W - P.r - tw), ly = y + 9;
      c.fillStyle = cssVar('--surface'); c.fillRect(lx - 3, ly - 8, tw + 6, 16);
      c.fillStyle = cssVar('--ink-muted'); c.textAlign = 'left'; c.fillText(label, lx, ly);
    }
  }
  hover(e) {
    if (!this.geom) return;
    const r = this.canvas.getBoundingClientRect(), x = e.clientX - r.left;
    let best = 0, d = Infinity;
    for (let i = 0; i < this.geom.n; i++) { const dd = Math.abs(this.geom.X(i) - x); if (dd < d) { d = dd; best = i; } }
    this.hi = best; this.draw();
    const rows = this.series.map((s) => `<div><i style="background:${escapeHtml(cssVar(s.color))}"></i>${escapeHtml(s.label)} <b>${escapeHtml(this.opts.yFmt(s.values[best]))}</b>${escapeHtml(this.opts.unit)}</div>`).join('');
    this.tip.innerHTML = `<div><b>${escapeHtml(this.xs[best])}</b> streams</div>${rows}`;
    this.tip.hidden = false;
    const tw = this.tip.offsetWidth, th = this.tip.offsetHeight, px = this.geom.X(best);
    let left = px + 14; if (left + tw > r.width) left = px - tw - 14; if (left < 0) left = 0;
    this.tip.style.left = `${left}px`; this.tip.style.top = `${Math.max(0, (r.height - th) / 3)}px`;
  }
}
