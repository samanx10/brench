// Share bar: poster, OG card and badge from the share endpoints, plus a Markdown
// summary built here in the browser. Also holds getJson(), the 404-calm fetch
// helper the compare, llm and history views use for endpoints that may not exist yet.
import { html, render, icon, toast, fmtLat, fmtRate, fmtPct, fmtInt, fmtSec, isNum, safeFileName, download } from './util.js';
import { normalize } from './normalize.js';

// Markdown latency: a recorded 0 is below the clock step, so it reads n/a (see ZERO_LAT_HINT)
const msMd = (v) => (v === 0 ? 'n/a' : `${fmtLat(v)} ms`);

/**
 * GET (or POST) JSON without throwing and without noise for expected misses.
 * Resolves { ok: true, data } or { ok: false, status, missing, message }.
 * `missing` is true when the endpoint does not exist on this server: a 404/405/501,
 * or the SPA fallback answering with index.html instead of JSON.
 */
export async function getJson(url, opts) {
  let r;
  try { r = await fetch(url, opts); } catch { return { ok: false, status: 0, missing: false, message: 'could not reach the brench server' }; }
  const ct = r.headers.get('content-type') || '';
  if (!ct.includes('json')) return { ok: false, status: r.status, missing: true, message: 'this brench server does not have that endpoint' };
  const data = await r.json().catch(() => null);
  if (!r.ok) return { ok: false, status: r.status, missing: [404, 405, 501].includes(r.status), message: (data && data.error) || `server answered ${r.status}` };
  return { ok: true, status: r.status, data };
}

/**
 * Can this server draw share images? Asked once per session through /api/capabilities:
 * a server without it answers with the SPA fallback (200, HTML), which reads as "no"
 * without a failed request in the console. A server with share endpoints says
 * {"share": true} or lists "share" in "features". The answer is cached in sessionStorage.
 */
const CAP_KEY = 'brench.share-images';
let capPromise = null;
let capsPromise = null;
/**
 * What this server can do (GET /api/capabilities): { share, allowPrivate, demo: { path, usable },
 * limits }. Older servers have no such endpoint: they resolve to {} and the UI offers less.
 */
export function capabilities() {
  if (!capsPromise) capsPromise = getJson('/api/capabilities').then((r) => (r.ok && r.data && typeof r.data === 'object' ? r.data : {}));
  return capsPromise;
}
/** Forget the cached capabilities (after the page changed what the server allows). */
export function refreshCapabilities() { capsPromise = null; return capabilities(); }
export function shareImagesAvailable() {
  try { const c = sessionStorage.getItem(CAP_KEY); if (c === '1' || c === '0') return Promise.resolve(c === '1'); } catch { /* storage off */ }
  if (!capPromise) {
    capPromise = capabilities().then((d) => {
      const yes = d.share === true || (Array.isArray(d.features) && d.features.includes('share'));
      try { sessionStorage.setItem(CAP_KEY, yes ? '1' : '0'); } catch { /* storage off */ }
      return yes;
    });
  }
  return capPromise;
}

export async function copyText(text) {
  try { await navigator.clipboard.writeText(text); return true; } catch {
    const ta = document.createElement('textarea');
    ta.value = text; ta.setAttribute('readonly', ''); ta.style.position = 'fixed'; ta.style.opacity = '0';
    document.body.appendChild(ta); ta.select();
    let ok = false; try { ok = document.execCommand('copy'); } catch { /* old browser */ }
    ta.remove(); return ok;
  }
}

// ---------- Markdown ----------
const mdEsc = (s) => String(s == null ? '' : s).replace(/[|\\`*_[\]<>]/g, (c) => `\\${c}`);
const modeLine = (cfg) => {
  if ((cfg.executor || '') === 'constant-rate') return `fixed rate ${fmtInt(cfg.requestsPerSecond)} req/s (open model, max ${fmtInt(cfg.maxInFlight || cfg.workers)} in flight)`;
  return `${fmtInt(cfg.workers)} concurrent clients (closed model${cfg.requestsPerSecond ? `, throttled to ${fmtInt(cfg.requestsPerSecond)} req/s` : ''})`;
};

export function runMarkdown(raw) {
  const v = normalize(raw);
  const L = v.latency || {};
  const failedPct = v.total ? v.failed / v.total * 100 : 0;
  const env = v.environment;
  const lines = [
    `### brench: ${mdEsc(v.name || v.target)}`,
    '',
    v.name ? `\`${v.target}\`` : '',
    v.name ? '' : null,
    '| p50 | p95 | p99 | p99.9 | max | throughput | errors |',
    '|---:|---:|---:|---:|---:|---:|---:|',
    `| ${msMd(L.p50)} | ${msMd(L.p95)} | ${msMd(L.p99)} | ${isNum(L.p999) ? `${msMd(L.p999)}` : 'n/a'} | ${msMd(L.max)} | ${fmtRate(v.throughput)} req/s | ${fmtInt(v.failed)} (${fmtPct(failedPct)}) |`,
    '',
    `Method: ${modeLine(v.cfg)}, ${fmtSec(v.durationSec)} measured${v.warmupSec ? ` after ${fmtSec(v.warmupSec)} warmup (not counted)` : ''}. `
      + `Percentiles from an HDR histogram over all ${fmtInt(v.total)} requests; `
      + (v.executor === 'constant-rate' ? 'latency measured from when each request was due, so queueing counts.' : 'latency is service time (closed model).')
      + (env ? ` brench ${env.brenchVersion}, ${env.os}/${env.arch}, ${env.cpus} CPUs.` : ''),
  ];
  if (v.omission && v.omission.verdict) lines.push('', `Coordinated omission: ${mdEsc(v.omission.verdict)}`);
  return lines.filter((l) => l !== null).join('\n').replace(/\n{3,}/g, '\n\n') + '\n';
}

const MNAME = { p50: 'p50', p95: 'p95', p99: 'p99', p999: 'p99.9', throughput: 'throughput', errorRate: 'error rate' };
export function compareMarkdown(c) {
  const la = (c.a && c.a.label) || c.config.labelA || 'A', lb = (c.b && c.b.label) || c.config.labelB || 'B';
  const fmt = (m, x) => (m.unit === 'ms' ? `${msMd(x)}` : m.unit === '%' ? fmtPct(x, 3) : m.unit === 'req/s' ? `${fmtRate(x)} req/s` : `${x} ${m.unit}`);
  const rows = (c.metrics || []).map((m) => {
    const better = m.better === 'a' ? la : m.better === 'b' ? lb : 'no clear difference';
    return `| ${MNAME[m.name] || mdEsc(m.name)} | ${fmt(m, m.a)} | ${fmt(m, m.b)} | ${m.ratio.toFixed(2)}× | ${m.ciLow.toFixed(2)}–${m.ciHigh.toFixed(2)} | ${fmtP(m.p)} | ${mdEsc(better)} |`;
  });
  const cfg = c.config || {};
  const env = c.environment;
  return [
    `### brench vs: ${mdEsc(la)} vs ${mdEsc(lb)}`,
    '',
    `**${mdEsc(times(c.verdict || 'No verdict'))}**`,
    '',
    `| metric | ${mdEsc(la)} | ${mdEsc(lb)} | ${mdEsc(lb)}/${mdEsc(la)} | 95% CI | p | better |`,
    '|---|---:|---:|---:|---:|---:|---|',
    ...rows,
    '',
    `Method: ${fmtInt(cfg.rounds)} interleaved rounds of ${fmtInt(cfg.roundSeconds)} s per side (order alternates each round), ${modeLine(cfg.base || {})}. `
      + `Mann–Whitney U on per-round values (alpha ${cfg.alpha}), bootstrap 95% CI of the median ratio; changes under ${fmtPct((cfg.minChange || 0) * 100, 0)} are not called a win.`
      + (env ? ` brench ${env.brenchVersion}, ${env.os}/${env.arch}, ${env.cpus} CPUs.` : ''),
    '',
  ].join('\n');
}
/** display only: "2.9x" in a stored verdict reads as "2.9×" */
export const times = (s) => String(s).replace(/(\d)x\b/g, '$1×');
export const fmtP = (p) => (!isNum(p) ? '—' : p < 0.001 ? '< 0.001' : p < 0.01 ? p.toFixed(3) : p.toFixed(2));

// ---------- the Share or download menu ----------
// One menu on every report (run, comparison, LLM run) so "send this to
// someone" is easy to find. Items: { id, group: 'share' | 'data', label, why,
// file?, href? (a GET download), post? { url } (POST the result back and save
// the answer), off? (why it is not offered) }. 'json' and 'md' are page
// actions. The images (poster, card, badge) join through mountShare.
const xItem = (it) => {
  const body = html`<span class="xitem-label">${it.label}</span><span class="xitem-why">${it.off || it.why}</span>`;
  if (it.off) return html`<li><button class="xitem" type="button" disabled>${body}</button></li>`;
  if (it.href) return html`<li><a class="xitem" href="${it.href}" download="${it.file}" data-x="${it.id}">${body}</a></li>`;
  return html`<li><button class="xitem" type="button" data-x="${it.id}">${body}</button></li>`;
};
export function exportMenuMarkup(items) {
  const group = (g) => items.filter((it) => it.group === g).map(xItem);
  const data = group('data');
  return html`<details class="xmenu no-print" data-export>
    <summary class="btn btn-sm">${icon('share')}Share or download</summary>
    <div class="xmenu-panel">
      <p class="xmenu-head" id="xm-share">Send this result to someone</p>
      <ul class="xmenu-list" aria-labelledby="xm-share">${group('share')}</ul>
      <ul class="xmenu-list xmenu-images" data-share-slot aria-label="Share images" hidden></ul>
      ${data.length ? html`<p class="xmenu-head" id="xm-data">Data files</p>
      <ul class="xmenu-list" aria-labelledby="xm-data">${data}</ul>` : ''}
      <p class="xmenu-foot">Made on this machine. Reports never hold credentials, host names or test data values.</p>
    </div>
  </details>`;
}

// POST the result back and save what the server writes (an opened file or the sample).
async function postDownload(url, raw, file) {
  const body = { ...raw };
  delete body.insights;
  try {
    const r = await fetch(url, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) });
    if (!r.ok) {
      const d = await r.json().catch(() => null);
      toast(d && d.error ? `Not downloaded: ${d.error}` : `Not downloaded: the server answered ${r.status}`, true);
      return;
    }
    const a = document.createElement('a');
    a.href = URL.createObjectURL(await r.blob());
    a.download = file;
    document.body.appendChild(a); a.click(); a.remove();
    setTimeout(() => URL.revokeObjectURL(a.href), 1000);
  } catch { toast('Not downloaded: could not reach the brench server.', true); }
}

/** wireExportMenu(root, items, raw, { md }): Esc and focus leaving close it; items act. */
export function wireExportMenu(root, items, raw, actions = {}) {
  const menu = root.querySelector('[data-export]');
  if (!menu) return;
  const byId = Object.fromEntries(items.map((it) => [it.id, it]));
  const close = (focus) => { if (!menu.open) return; menu.open = false; if (focus) menu.querySelector('summary').focus(); };
  menu.addEventListener('keydown', (e) => { if (e.key === 'Escape') { e.preventDefault(); close(true); } });
  menu.addEventListener('focusout', (e) => { if (e.relatedTarget && !menu.contains(e.relatedTarget)) close(false); });
  document.addEventListener('click', function outside(e) {
    if (!menu.isConnected) { document.removeEventListener('click', outside); return; }
    if (!menu.contains(e.target)) close(false);
  });
  menu.addEventListener('click', (e) => {
    const b = e.target.closest('[data-x]');
    if (!b) return;
    const it = byId[b.dataset.x];
    if (!it) return;
    if (it.id === 'json') download(it.file, JSON.stringify(raw, null, 2), 'application/json');
    else if (actions[it.id]) actions[it.id]();
    else if (it.post) postDownload(it.post.url, raw, it.file);
    else return; // a GET link downloads by itself
    if (!it.href) e.preventDefault();
    close(true);
  });
}

// ---------- the bar ----------
/**
 * Mount a share bar into `container`.
 * kind: 'run' (FinalResult) or 'compare' (Comparison). opts.fixture disables it.
 */
export function mountShare(container, data, kind = 'run', opts = {}) {
  if (!container || !data) return null;
  const id = kind === 'run' ? data.test && data.test.id : data.id;
  const base = `${{ run: '/api/tests', compare: '/api/compare', llm: '/api/llm' }[kind]}/${encodeURIComponent(id || '')}`;
  const name = safeFileName(kind === 'run' ? (data.test && data.test.config && data.test.config.name) || id
    : kind === 'llm' ? data.name || (data.config && data.config.model) || id
      : data.name || `${data.config && data.config.labelA}-vs-${data.config && data.config.labelB}`);
  const files = [
    ['poster', 'Poster', 'poster.svg', 'Tall image for posts and slides'],
    ['og', 'OG card', 'og.svg', '1200×630 link preview'],
    ['badge', 'Badge', 'badge.svg', 'Small README badge'],
  ];
  // A report with a Share or download menu: the images join it as items.
  const slot = container.querySelector('[data-share-slot]');
  if (slot) {
    if (opts.fixture || !id) return null;
    shareImagesAvailable().then((yes) => {
      if (!yes || !slot.isConnected) return;
      render(slot, html`${files.map(([k, label, file, sub]) => html`<li><a class="xitem" data-share="${k}" href="${`${base}/${file}`}" download="${`brench-${name}-${k}.svg`}"><span class="xitem-label">${label} (SVG)</span><span class="xitem-why">${sub}.</span></a></li>`)}`);
      slot.hidden = false;
    });
    return slot;
  }
  // Buttons join the header's action row (JSON / CSV / HTML) as one row: no card.
  const bar = document.createElement('span');
  bar.className = 'share-inline no-print';
  bar.setAttribute('role', 'group');
  bar.setAttribute('aria-label', 'Share this result');
  const off = !!opts.fixture || !id;
  // image buttons only appear once the server says it can draw them
  const draw = (images) => {
    render(bar, html`<button class="btn btn-sm" type="button" data-md title="A short Markdown summary for a PR or issue">${icon('doc')}Copy Markdown</button>
      ${images ? files.map(([k, label, file, sub]) => html`<a class="btn btn-sm" data-share="${k}" href="${`${base}/${file}`}" download="${`brench-${name}-${k}.svg`}" title="${`${sub}. SVG made on this machine, nothing is uploaded.`}">${icon('down')}${label}</a>`) : ''}`);
    bar.querySelector('[data-md]').addEventListener('click', async () => {
      const md = kind === 'run' ? runMarkdown(data) : compareMarkdown(data);
      toast(await copyText(md) ? 'Markdown summary copied' : 'Could not copy. Your browser blocked the clipboard.', false);
    });
  };
  draw(false);
  container.appendChild(bar);
  if (!off) shareImagesAvailable().then((yes) => { if (yes && bar.isConnected) draw(true); });
  return bar;
}
