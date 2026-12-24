// Compare view: `brench vs A B` results (models.Comparison), the list of saved
// comparisons and a form that starts a new one. Endpoints:
//   GET  /api/compare            list  -> [Comparison] or {comparisons|items: [...], total}
//   GET  /api/compare/{id}       one   -> Comparison
//   POST /api/compare            body = VsConfig -> {id, status}
//   WS   /ws/compare/{id}        progress messages (JSON); falls back to polling GET
// The server may not have these yet: every miss shows a calm "use the CLI" state.
import { html, render, icon, toast, trusted, fmtMs, fmtLat, fmtRate, fmtPct, fmtInt, whenTag, urlTag, isNum, download, safeFileName } from './util.js';
import { HINT } from './hints.js';
import { getJson, mountShare, fmtP, times } from './share.js';
import { dialsVal, dialsError, clearDialsIfValid } from './config.js';

const TERMINAL = ['completed', 'failed', 'cancelled'];
const NAMES = { p50: 'p50', p90: 'p90', p95: 'p95', p99: 'p99', p999: 'p99.9', throughput: 'Throughput', errorRate: 'Error rate', ttft: 'TTFT', itl: 'ITL' };
const MHINT = {
  ...HINT,
  throughput: 'Requests that finished per second. Higher is better.',
  errorRate: 'Share of requests that failed (4xx, 5xx or no response). Lower is better.',
};

let root, announce = () => {}, state = 'idle', current = null, socket = null, pollTimer = null, listRows = [];

export function initCompare(el, opts = {}) { root = el; if (opts.announce) announce = opts.announce; }

/** called when the Compare tab is selected */
export function enterCompare() { if (state === 'idle') loadList(); }

const sideLabel = (c, s) => (c[s] && c[s].label) || (c.config && c.config[s === 'a' ? 'labelA' : 'labelB']) || s.toUpperCase();
const sideTarget = (c, s) => (c[s] && c[s].target) || (c.config && c.config[s === 'a' ? 'targetA' : 'targetB']) || '';
export const listOf = (d) => (Array.isArray(d) ? d : (d && (d.comparisons || d.items || d.results || d.runs)) || []);

function stopFollow() {
  if (socket) { socket.onclose = null; socket.onerror = null; socket.close(); socket = null; }
  clearTimeout(pollTimer); pollTimer = null;
}

function setUrl(id) {
  const p = new URLSearchParams(location.search);
  if (p.get('fixture')) return;
  p.set('view', 'compare'); if (id) p.set('id', id); else p.delete('id');
  history.replaceState(null, '', `${location.pathname}?${p}`);
}

// ---------- list + form ----------
export async function loadList() {
  if (!root) return;
  stopFollow(); state = 'list'; current = null; setUrl('');
  render(root, html`<section class="panel"><p class="chart-empty">Loading comparisons…</p></section>`);
  const r = await getJson('/api/compare');
  if (state !== 'list') return;
  if (!r.ok) { unavailable(r); return; }
  listRows = listOf(r.data);
  drawList();
}

function cliBlock() {
  return html`<div class="cli-hint">
    <span class="label">In a terminal</span>
    <pre class="num"><code>brench vs https://a.example.com/health https://b.example.com/health \\
  --label-a node --label-b rust --rounds 6 --round 10s --rate 500</code></pre>
    <p class="hint">Runs A and B in alternating rounds on this machine, then says which is faster and whether the difference is real.</p>
  </div>`;
}

function unavailable(r) {
  state = 'list';
  const missing = r.missing;
  render(root, html`<section class="panel empty" aria-labelledby="cmp-na-h">
    <div class="stack" style="gap:var(--s-2)"><span class="label">Compare</span>
      <h2 id="cmp-na-h">${missing ? 'Comparisons need a brench with brench vs.' : 'Could not load comparisons.'}</h2>
      <p class="empty-lede">${missing
        ? 'This server does not serve comparisons yet. Run brench vs in the terminal to measure two targets side by side, or open the sample to see what a comparison looks like.'
        : `${r.message}. Is the brench server still running?`}</p></div>
    ${cliBlock()}
    <div class="row row-wrap"><a class="btn" href="?fixture=compare">See a sample comparison</a>${missing ? '' : html`<button class="btn" type="button" data-retry>Try again</button>`}</div>
  </section>`);
  const b = root.querySelector('[data-retry]'); if (b) b.addEventListener('click', loadList);
}

function drawList() {
  const rows = listRows.map((c) => {
    const id = c.id || '';
    return html`<tr>
      <td class="stk-head"><span class="kind-tag">vs</span></td>
      <td class="stk-head"><div class="t-name">${c.name || `${sideLabel(c, 'a')} vs ${sideLabel(c, 'b')}`}</div><div class="t-url">${urlTag(sideTarget(c, 'a'))}${urlTag(sideTarget(c, 'b'))}</div></td>
      <td class="num stk-row" style="white-space:nowrap" data-label="When">${whenTag(c.createdAt, { short: true })}</td>
      <td class="stk-row" data-label="Status">${statusPill(c.status)}</td>
      <td class="cmp-list-verdict" data-label="Verdict">${c.verdict ? times(c.verdict) : html`<span class="muted">—</span>`}</td>
      <td class="r stk-full"><button class="btn btn-sm" type="button" data-open="${id}">Open</button></td>
    </tr>`;
  });
  render(root, html`
    <section class="panel" aria-labelledby="cmp-list-h">
      <div class="panel-head"><div class="panel-title"><h2 id="cmp-list-h">Comparisons</h2>
        <p class="hint">Two targets measured in alternating rounds on the same machine, with a significance test. Start one below or with <code>brench vs</code>.</p></div>
        <button class="btn btn-sm" type="button" data-refresh>Refresh</button></div>
      ${rows.length ? html`<div class="tbl-scroll"><table class="tbl hist-tbl tbl-stack">
        <thead><tr><th scope="col"><span class="sr-only">Kind</span></th><th scope="col">Comparison</th><th scope="col">When</th><th scope="col">Status</th><th scope="col">Verdict</th><th scope="col" class="r"><span class="sr-only">Actions</span></th></tr></thead>
        <tbody>${rows}</tbody></table></div>`
        : html`<p class="hint">No comparisons saved yet. <a href="?fixture=compare">See a sample</a>.</p>`}
    </section>
    ${formMarkup()}`);
  root.querySelector('[data-refresh]').addEventListener('click', loadList);
  root.querySelectorAll('[data-open]').forEach((b) => b.addEventListener('click', () => openComparison(b.dataset.open)));
  wireForm();
}

function formMarkup() {
  return html`<section class="panel" aria-labelledby="cmp-new-h">
    <div class="panel-head"><div class="panel-title"><h2 id="cmp-new-h">New comparison</h2>
      <p class="hint">Both targets get the same load. Rounds alternate A, B, B, A… so drift on this machine hits both. Only test systems you own or may test.</p></div></div>
    <form class="cmp-form" id="cmpForm" novalidate>
      <div class="cmp-sides">
        <fieldset class="cmp-side"><legend class="label">Side A</legend>
          <label class="field"><span>Label</span><input id="cfLabelA" type="text" maxlength="40" value="A" autocomplete="off"></label>
          <label class="field"><span>URL</span><input id="cfTargetA" type="url" inputmode="url" placeholder="https://a.example.com/health" spellcheck="false" autocomplete="off"></label>
        </fieldset>
        <fieldset class="cmp-side"><legend class="label">Side B</legend>
          <label class="field"><span>Label</span><input id="cfLabelB" type="text" maxlength="40" value="B" autocomplete="off"></label>
          <label class="field"><span>URL</span><input id="cfTargetB" type="url" inputmode="url" placeholder="https://b.example.com/health" spellcheck="false" autocomplete="off"></label>
        </fieldset>
      </div>
      <fieldset class="seg" style="margin:0">
        <legend class="sr-only">How load is generated</legend>
        <label><input type="radio" name="cfExec" value="constant-rate" checked><span class="seg-title">Fixed rate</span><span class="seg-sub">open model · like real users</span></label>
        <label><input type="radio" name="cfExec" value="closed"><span class="seg-title">Concurrency</span><span class="seg-sub">closed model · N clients</span></label>
      </fieldset>
      <div class="grid4">
        <label class="field" id="cfRateF"><span>Rate (req/s)</span><input id="cfRate" type="number" min="1" max="10000" value="200"><span class="hint">Sent on schedule, to each side.</span></label>
        <label class="field" id="cfWorkersF" hidden><span>Workers</span><input id="cfWorkers" type="number" min="1" max="1000" value="32"><span class="hint">Clients that wait for each reply.</span></label>
        <label class="field"><span>Rounds</span><input id="cfRounds" type="number" min="3" max="50" value="6"><span class="hint">Per side. At least 3 for a test.</span></label>
        <label class="field"><span>Round (s)</span><input id="cfRoundS" type="number" min="1" max="600" value="10"><span class="hint">Load per side per round.</span></label>
        <label class="field"><span>Warmup (s)</span><input id="cfWarm" type="number" min="0" max="600" value="5"><span class="hint">Once per side, never counted.</span></label>
      </div>
      <details class="sect cmp-adv" id="cfAdvanced">
        <summary><span class="label">Advanced</span><svg class="chev" aria-hidden="true"><use href="#i-chev"/></svg></summary>
        <div class="sect-body">
          <label class="field"><span>New connections per second</span>
            <input id="cfDials" type="number" min="-1" max="1000000" step="1" inputmode="numeric" placeholder="0" aria-describedby="cfDialsHint">
            <span class="hint" id="cfDialsHint">Paces how fast each side opens connections. Empty or 0 = the default (500/s after a burst of 50 when brench runs on Windows, no limit elsewhere), -1 = no limit, any other number = at most that many new connections per second. Waiting for a connection counts in latency, the same way on both sides.</span>
          </label>
        </div>
      </details>
      <div class="row row-wrap">
        <button class="btn btn-primary" type="submit" id="cfStart">${icon('play')}Start comparison</button>
        <span class="hint" id="cfTotal"></span>
      </div>
    </form>
  </section>`;
}

function wireForm() {
  const f = root.querySelector('#cmpForm'); if (!f) return;
  const $f = (id) => f.querySelector(`#${id}`);
  const sync = () => {
    const closed = f.querySelector('input[name="cfExec"]:checked').value === 'closed';
    $f('cfRateF').hidden = closed; $f('cfWorkersF').hidden = !closed;
    const rounds = Number($f('cfRounds').value) || 0, rs = Number($f('cfRoundS').value) || 0, w = Number($f('cfWarm').value) || 0;
    const total = rounds * rs * 2 + w * 2;
    $f('cfTotal').textContent = total ? `Takes about ${total >= 120 ? `${Math.round(total / 60)} min` : `${total}\u202Fs`} (${rounds} rounds × ${rs}\u202Fs × 2 sides${w ? ` + ${w}\u202Fs warmup each` : ''}).` : '';
  };
  f.addEventListener('input', sync); sync();
  $f('cfDials').addEventListener('input', () => clearDialsIfValid($f('cfDials')));
  f.addEventListener('submit', async (e) => {
    e.preventDefault();
    const closed = f.querySelector('input[name="cfExec"]:checked').value === 'closed';
    const num = (id) => Number($f(id).value);
    const tA = $f('cfTargetA').value.trim(), tB = $f('cfTargetB').value.trim();
    const bad = [['cfTargetA', tA], ['cfTargetB', tB]].find(([, u]) => !/^https?:\/\/[^\s]+$/i.test(u));
    f.querySelectorAll('[aria-invalid]').forEach((x) => x.removeAttribute('aria-invalid'));
    if (bad) { $f(bad[0]).setAttribute('aria-invalid', 'true'); $f(bad[0]).focus(); toast('Both sides need an http:// or https:// URL', true); return; }
    const dialsMsg = dialsError($f('cfDials'));
    if (dialsMsg) { $f('cfAdvanced').open = true; $f('cfDials').focus(); toast(dialsMsg, true); return; }
    if (num('cfRounds') < 3) { toast('Use at least 3 rounds, or the significance test cannot say anything', true); return; }
    const roundSeconds = num('cfRoundS') || 10;
    const dials = dialsVal($f('cfDials'));
    const cfg = {
      base: {
        url: tA, method: 'GET', headers: {}, body: '', durationSeconds: roundSeconds,
        executor: closed ? 'closed' : 'constant-rate',
        workers: closed ? num('cfWorkers') || 32 : 64,
        requestsPerSecond: closed ? 0 : num('cfRate') || 200,
        maxInFlight: closed ? 0 : 256,
        rampUpSeconds: 0, timeoutSeconds: 10, warmupSeconds: num('cfWarm') || 0,
        ...(dials ? { maxDialsPerSec: dials } : {}),
      },
      targetA: tA, targetB: tB,
      labelA: $f('cfLabelA').value.trim() || 'A', labelB: $f('cfLabelB').value.trim() || 'B',
      rounds: num('cfRounds') || 6, roundSeconds, alpha: 0.05, minChange: 0.05,
    };
    const btn = $f('cfStart'); btn.disabled = true;
    const r = await getJson('/api/compare', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(cfg) });
    btn.disabled = false;
    if (!r.ok) {
      toast(r.missing ? 'This server cannot run comparisons yet. Use brench vs in the terminal.' : `The comparison did not start: ${r.message}`, true);
      return;
    }
    const id = r.data && (r.data.id || (r.data.comparison && r.data.comparison.id));
    if (!id) { toast('The server did not return a comparison id', true); return; }
    follow(id, cfg);
  });
}

// ---------- progress ----------
function follow(id, cfg) {
  stopFollow(); state = 'running'; setUrl(id);
  announce('Comparison started.');
  const totalRounds = cfg ? cfg.rounds : 0;
  render(root, html`<section class="panel" aria-labelledby="cmp-run-h">
    <div class="rhead"><div class="rhead-top"><span class="pill pill-live">running</span><span class="pill">brench vs</span></div>
      <h2 id="cmp-run-h">${cfg ? `${cfg.labelA} vs ${cfg.labelB}` : 'Comparison'}</h2>
      <p class="rhead-meta" id="cmpProg" role="status" aria-live="polite">Starting…</p></div>
    <div class="progress" style="margin-top:var(--s-4)"><i id="cmpBar"></i></div>
    <p class="hint" style="margin-top:var(--s-3)">Rounds alternate between the two sides. The verdict appears when every round is done.</p>
  </section>`);
  const prog = root.querySelector('#cmpProg'), bar = root.querySelector('#cmpBar');
  const onMsg = (m) => {
    if (!m || typeof m !== 'object') return;
    const round = m.round ?? m.roundIndex, rounds = m.rounds || m.totalRounds || totalRounds;
    const side = m.side ? (m.side === 'a' ? cfg && cfg.labelA : m.side === 'b' ? cfg && cfg.labelB : m.side) : '';
    if (isNum(round) && rounds) {
      prog.textContent = `Round ${Math.min(round + 1, rounds)} of ${rounds}${side ? ` · measuring ${side}` : ''}`;
      bar.style.width = `${Math.min(100, ((round + (m.side === 'b' ? 0.5 : 0)) / rounds) * 100)}%`;
    } else if (m.phase || m.status) prog.textContent = `${m.phase || m.status}${side ? ` · ${side}` : ''}`;
    if (TERMINAL.includes(m.status)) { stopFollow(); fetchDone(id); }
  };
  try {
    const proto = location.protocol === 'https:' ? 'wss' : 'ws';
    socket = new WebSocket(`${proto}://${location.host}/ws/compare/${encodeURIComponent(id)}`);
    socket.onmessage = (e) => { try { onMsg(JSON.parse(e.data)); } catch { /* not JSON */ } };
    socket.onerror = () => { socket = null; poll(id, onMsg); };
    socket.onclose = () => { if (socket) { socket = null; poll(id, onMsg); } };
  } catch { poll(id, onMsg); }
}

function poll(id, onMsg) {
  if (state !== 'running') return;
  clearTimeout(pollTimer);
  pollTimer = setTimeout(async () => {
    const r = await getJson(`/api/compare/${encodeURIComponent(id)}`);
    if (state !== 'running') return;
    if (r.ok && r.data) {
      if (TERMINAL.includes(r.data.status)) { stopFollow(); showComparison(r.data); announce('Comparison finished.'); return; }
      onMsg({ status: r.data.status });
    }
    poll(id, onMsg);
  }, 2000);
}

async function fetchDone(id) {
  const r = await getJson(`/api/compare/${encodeURIComponent(id)}`);
  if (r.ok) { showComparison(r.data); announce('Comparison finished. Verdict ready.'); } else unavailable(r);
}

export async function openComparison(id) {
  if (!root || !id) return;
  stopFollow(); state = 'loading';
  render(root, html`<section class="panel"><p class="chart-empty">Loading the comparison…</p></section>`);
  const r = await getJson(`/api/compare/${encodeURIComponent(id)}`);
  if (state !== 'loading') return;
  if (r.ok && r.data && !TERMINAL.includes(r.data.status) && r.data.status) { follow(id, r.data.config); return; }
  if (r.ok) { showComparison(r.data); return; }
  if (r.missing && r.status === 404 && r.message !== 'this brench server does not have that endpoint') {
    toast('That comparison no longer exists', true); loadList(); return;
  }
  unavailable(r);
}

// ---------- detail ----------
function statusPill(s) {
  const map = { completed: 'pill', cancelled: 'pill pill-warn', failed: 'pill pill-fail' };
  return html`<span class="${map[s] || 'pill pill-live'}">${s || 'unknown'}</span>`;
}
const fmtVal = (m, x) => (!isNum(x) ? '—' : m.unit === 'ms' ? fmtLat(x) : m.unit === '%' ? fmtPct(x, x && x < 0.1 ? 3 : 2) : m.unit === 'req/s' ? fmtRate(x) : x.toFixed(2));
const unitTxt = (m) => (m.unit === '%' ? '' : m.unit);
export const fmtX = (r) => (!isNum(r) || r <= 0 ? '—' : `${r < 0.1 || (r > 0.95 && r < 1.05) ? r.toFixed(3) : r >= 10 ? r.toFixed(1) : r.toFixed(2)}×`);

/** "rust 2.9× faster", or "no significant difference" */
function phrase(m, la, lb) {
  if (!m.significant || !m.better) return 'no significant difference';
  const r = m.ratio;
  if (!isNum(r) || r <= 0) return `${m.better === 'a' ? la : lb} better`;
  const who = m.better === 'a' ? la : lb;
  const f = r >= 1 ? r : 1 / r;
  const mag = f >= 1.5 ? `${f.toFixed(1)}×` : `${((f - 1) * 100).toFixed(0)}%`;
  if (m.unit === 'ms') return `${who} ${mag} faster`;
  if (m.unit === 'req/s') return `${who} ${mag} more req/s`;
  if (m.name === 'errorRate') return `${who} ${mag} fewer errors`;
  return `${who} ${mag} ${m.lowerIsBetter ? 'lower' : 'higher'}`;
}

export function showComparison(c, ctx = {}) {
  if (!root || !c) return;
  stopFollow(); state = 'detail'; current = c;
  if (!ctx.fixture) setUrl(c.id);
  const la = sideLabel(c, 'a'), lb = sideLabel(c, 'b');
  const cfg = c.config || {}, base = cfg.base || {};
  const metrics = (c.metrics || []).filter((m) => m && m.name);
  // A side that sent no requests (an interrupted comparison) has no metrics.
  const emptyA = !(c.a?.result?.metrics?.totalRequests), emptyB = !(c.b?.result?.metrics?.totalRequests);
  const winner = c.winner === 'a' ? la : c.winner === 'b' ? lb : '';
  const env = c.environment;
  const load = base.executor === 'closed'
    ? `${fmtInt(base.workers)} concurrent clients${base.requestsPerSecond ? `, throttled to ${fmtInt(base.requestsPerSecond)}\u202Freq/s` : ''}`
    : `${fmtInt(base.requestsPerSecond)}\u202Freq/s fixed rate`;

  render(root, html`
    ${ctx.banner || ''}
    <header class="rhead">
      <div class="rhead-top">
        ${statusPill(c.status)}<span class="pill">brench vs</span>
        <div class="rhead-actions no-print">
          <button class="btn btn-sm" type="button" data-act="back">All comparisons</button>
          <button class="btn btn-sm" type="button" data-act="json">${icon('down')}JSON</button>
        </div>
      </div>
      <h2>${c.name || `${la} vs ${lb}`}</h2>
      <dl class="cmp-targets">
        <div><dt><span class="ab-tag">A</span>${la}</dt><dd>${sideTarget(c, 'a')}</dd></div>
        <div><dt><span class="ab-tag ab-tag-b">B</span>${lb}</dt><dd>${sideTarget(c, 'b')}</dd></div>
      </dl>
      <p class="rhead-meta">
        <span>${whenTag(c.createdAt)}</span>
        <span><span class="num">${fmtInt(cfg.rounds)}</span> rounds × <span class="num">${fmtInt(cfg.roundSeconds)}\u202Fs</span> per side</span>
        <span>${load}</span>
        ${env ? html`<span>brench ${env.brenchVersion} · ${env.os}/${env.arch}</span>` : ''}
      </p>
      ${c.error ? html`<div class="banner banner-warn">${icon('alert')}<p>${c.error}</p></div>` : ''}
    </header>

    <section class="cmp-verdict" aria-labelledby="cmp-v-h">
      <span class="label" id="cmp-v-h">Verdict</span>
      <p class="quote">${c.verdict ? times(c.verdict) : (winner ? `${winner} is better.` : 'No significant difference.')}</p>
      <p class="hint">${winner
        ? `Winner: ${winner} (${c.winner.toUpperCase()}). Based on the metrics marked significant below; the ratio is always shown next to the raw numbers.`
        : 'Neither side won: no metric differed by more than run-to-run noise and the minimum change. That is a real result, not a failure.'}</p>
    </section>

    <section class="panel" aria-labelledby="cmp-t-h">
      <div class="panel-head"><div class="panel-title"><h2 id="cmp-t-h">Side by side</h2>
        <p class="hint">A and B are all rounds merged. B/A is the median of per-round ratios, with its 95% confidence interval. p is the chance of a difference this big if the two were really the same.</p></div></div>
      <div class="tbl-scroll"><table class="tbl cmp-tbl">
        <thead><tr><th scope="col">Metric</th><th scope="col" class="r">A · ${la}</th><th scope="col" class="r">B · ${lb}</th><th scope="col" class="r">B/A</th><th scope="col" class="r">95% CI</th><th scope="col" class="r">p</th><th scope="col">Significant</th><th scope="col">Result</th></tr></thead>
        <tbody>${metrics.map((m) => html`<tr>
          <td><b>${NAMES[m.name] || m.name}</b> <span class="muted">${unitTxt(m)}</span><span class="hint">${MHINT[m.name] || ''}</span></td>
          <td class="num r" data-label="${`A · ${la}`}">${emptyA ? 'n/a' : fmtVal(m, m.a)}</td>
          <td class="num r" data-label="${`B · ${lb}`}">${emptyB ? 'n/a' : fmtVal(m, m.b)}</td>
          <td class="num r" data-label="B/A"><b>${emptyA || emptyB ? 'n/a' : fmtX(m.ratio)}</b></td>
          <td class="num r" data-label="95% CI">${fmtX(m.ciLow)}–${fmtX(m.ciHigh)}</td>
          <td class="num r" data-label="p">${fmtP(m.p)}</td>
          <td data-label="Significant">${m.significant ? html`<span class="sig-yes">yes</span>` : html`<span class="sig-no">no</span>`}</td>
          <td class="${m.significant ? 'cmp-res' : 'cmp-res muted'}" data-label="Result">${phrase(m, la, lb)}</td>
        </tr>`)}</tbody>
      </table></div>
    </section>

    ${ratioPanel(metrics, la, lb)}
    ${roundsPanel(metrics, la, lb)}

    <section class="panel" aria-labelledby="cmp-m-h">
      <div class="panel-head"><div class="panel-title"><h2 id="cmp-m-h">How this was measured</h2></div></div>
      <div class="two-col">
        <div class="stack">
          <p class="explain"><strong>Interleaved rounds.</strong> Each round runs ${fmtInt(cfg.roundSeconds)}\u202Fs of the same load on A and then B, and the order flips every round (A B, B A, …), so a warming cache or a noisy neighbour hits both sides.</p>
          <p class="explain"><strong>Mann–Whitney U</strong> compares the ${fmtInt(cfg.rounds)} per-round values of each side without assuming a bell curve. <strong>Bootstrap CI</strong>: the per-round values are resampled thousands of times to get a 95% range for the ratio B/A.</p>
          <p class="explain">A metric counts as different only if p is below ${cfg.alpha ?? '—'} <em>and</em> the change is at least ${isNum(cfg.minChange) ? fmtPct(cfg.minChange * 100, 0) : '—'}. A ratio is always shown with the raw numbers next to it.</p>
        </div>
        <dl class="env">
          <div><dt>Rounds</dt><dd>${fmtInt(cfg.rounds)} × ${fmtInt(cfg.roundSeconds)}\u202Fs per side</dd></div>
          <div><dt>Load</dt><dd>${load}</dd></div>
          ${base.executor !== 'closed' && base.maxInFlight ? html`<div><dt>Max in-flight</dt><dd>${fmtInt(base.maxInFlight)}</dd></div>` : ''}
          <div><dt>Warmup</dt><dd>${fmtInt(base.warmupSeconds || 0)}\u202Fs per side</dd></div>
          <div><dt>Timeout</dt><dd>${fmtInt(base.timeoutSeconds)}\u202Fs</dd></div>
          <div><dt>Alpha</dt><dd>${cfg.alpha ?? '—'}</dd></div>
          <div><dt>Min change</dt><dd>${isNum(cfg.minChange) ? fmtPct(cfg.minChange * 100, 0) : '—'}</dd></div>
          <div><dt>Method</dt><dd>${base.method || 'GET'}</dd></div>
          ${env ? html`<div><dt>brench</dt><dd>${env.brenchVersion}</dd></div><div><dt>Go</dt><dd>${env.goVersion}</dd></div>
            <div><dt>OS / arch</dt><dd>${env.os}/${env.arch}</dd></div><div><dt>CPUs</dt><dd>${fmtInt(env.cpus)} (GOMAXPROCS ${fmtInt(env.gomaxprocs)})</dd></div>` : ''}
        </dl>
      </div>
    </section>`);

  root.querySelector('[data-act="back"]').addEventListener('click', () => {
    if (ctx.fixture) { location.href = `${location.pathname}?view=compare`; return; }
    loadList();
  });
  root.querySelector('[data-act="json"]').addEventListener('click', () => download(`brench-vs-${safeFileName(c.name || `${la}-vs-${lb}`)}.json`, JSON.stringify(c, null, 2), 'application/json'));
  mountShare(root.querySelector('.rhead-actions'), c, 'compare', { fixture: !!ctx.fixture });
}

// ---------- ratio bars on a log scale centred at 1× ----------
const TICKS = [0.1, 0.2, 0.25, 1 / 3, 0.5, 2 / 3, 1, 1.5, 2, 3, 4, 5, 10];
const MAJOR = [0.1, 0.2, 0.5, 1, 2, 5, 10];
function ratioPanel(metrics, la, lb) {
  const usable = metrics.filter((m) => isNum(m.ratio) && m.ratio > 0);
  if (!usable.length) return '';
  let M = Math.log(1.25);
  for (const m of usable) for (const x of [m.ratio, m.ciLow, m.ciHigh]) if (isNum(x) && x > 0) M = Math.max(M, Math.abs(Math.log(x)));
  M *= 1.12;
  const pos = (x) => Math.max(0, Math.min(100, 50 + (Math.log(x) / M) * 50));
  const ticks = TICKS.filter((t) => Math.abs(Math.log(t)) <= M * 0.98);
  const tickLbl = (t) => `${+t.toFixed(2)}×`;
  const rows = usable.map((m) => {
    const p = pos(m.ratio), lo = isNum(m.ciLow) && m.ciLow > 0 ? pos(m.ciLow) : p, hi = isNum(m.ciHigh) && m.ciHigh > 0 ? pos(m.ciHigh) : p;
    const left = Math.min(50, p), width = Math.abs(p - 50);
    const label = `${NAMES[m.name] || m.name}: B/A ${fmtX(m.ratio)}, 95% CI ${fmtX(m.ciLow)} to ${fmtX(m.ciHigh)}. ${phrase(m, la, lb)}.`;
    return html`<div class="rb-row">
      <div class="rb-name"><b>${NAMES[m.name] || m.name}</b><span class="num">${fmtX(m.ratio)}</span><span class="${m.significant ? 'rb-word' : 'rb-word muted'}">${phrase(m, la, lb)}</span></div>
      <div class="rb-track" role="img" aria-label="${label}">
        ${ticks.map((t) => html`<i class="${t === 1 ? 'rb-grid rb-one' : 'rb-grid'}" style="${trusted(`left:${pos(t).toFixed(2)}%`)}"></i>`)}
        <i class="${m.significant ? 'rb-bar sig' : 'rb-bar'}" style="${trusted(`left:${left.toFixed(2)}%;width:${width.toFixed(2)}%`)}"></i>
        <i class="rb-ci" style="${trusted(`left:${lo.toFixed(2)}%;width:${Math.max(0.3, hi - lo).toFixed(2)}%`)}"></i>
        <i class="${m.significant ? 'rb-dot sig' : 'rb-dot'}" style="${trusted(`left:${p.toFixed(2)}%`)}"></i>
      </div>
    </div>`;
  });
  return html`<section class="panel" aria-labelledby="cmp-r-h">
    <div class="panel-head"><div class="panel-title"><h2 id="cmp-r-h">Ratio B/A, log scale</h2>
      <p class="hint">The centre line is 1×: no change. Left means ${lb} measured lower than ${la}, right means higher. For latency and errors lower is better; for throughput higher is better. The line with end caps above each bar is the 95% confidence interval: if it crosses 1×, the difference may be noise.</p></div>
      <span class="legend"><span><i style="color:var(--accent)"></i>significant</span><span><i style="color:var(--ink-subtle)"></i>not significant</span><span><i style="color:var(--ink)"></i>95% CI</span></span></div>
    <div class="rb">
      ${rows}
      <div class="rb-row rb-axis-row" aria-hidden="true"><div class="rb-name"></div>
        <div class="rb-axis">${ticks.map((t) => html`<span class="${MAJOR.includes(t) ? '' : 'minor'}" style="${trusted(`left:${pos(t).toFixed(2)}%`)}">${tickLbl(t)}</span>`)}</div></div>
      <div class="rb-row rb-axis-row" aria-hidden="true"><div class="rb-name"></div>
        <div class="rb-dir"><span>← ${lb} lower</span><span>${lb} higher →</span></div></div>
    </div>
  </section>`;
}

// ---------- per-round dots ----------
function roundsPanel(metrics, la, lb) {
  const usable = metrics.filter((m) => (m.roundsA || []).length || (m.roundsB || []).length);
  if (!usable.length) return '';
  const med = (a) => { const s = [...a].sort((x, y) => x - y); const k = s.length >> 1; return s.length ? (s.length % 2 ? s[k] : (s[k - 1] + s[k]) / 2) : NaN; };
  const cell = (m) => {
    const A = (m.roundsA || []).filter(isNum), B = (m.roundsB || []).filter(isNum);
    const all = [...A, ...B];
    let lo = Math.min(...all), hi = Math.max(...all);
    if (!(hi > lo)) { lo -= 1; hi += 1; }
    const pad = (hi - lo) * 0.08; lo -= pad; hi += pad;
    if (lo < 0 && Math.min(...all) >= 0) lo = 0;
    const X = (v) => ((v - lo) / (hi - lo)) * 100;
    const line = (vals, side, lbl) => html`<div class="rd-line">
      <span class="${side === 'b' ? 'ab-tag ab-tag-b' : 'ab-tag'}" title="${lbl}">${side.toUpperCase()}</span>
      <div class="rd-track">
        ${vals.map((v) => html`<i class="${side === 'b' ? 'rd-dot b' : 'rd-dot'}" style="${trusted(`left:${X(v).toFixed(2)}%`)}"></i>`)}
        ${vals.length ? html`<i class="rd-med" style="${trusted(`left:${X(med(vals)).toFixed(2)}%`)}"></i>` : ''}
      </div></div>`;
    const aria = `${NAMES[m.name] || m.name} per round. ${la}: ${A.map((v) => fmtVal(m, v)).join(', ')}. ${lb}: ${B.map((v) => fmtVal(m, v)).join(', ')}.`;
    return html`<div class="rd-cell">
      <div class="rd-head"><b>${NAMES[m.name] || m.name}</b> <span class="muted">${unitTxt(m)}</span><span class="hint">medians ${fmtVal(m, med(A))} vs ${fmtVal(m, med(B))}</span></div>
      <div role="img" aria-label="${aria}">${line(A, 'a', la)}${line(B, 'b', lb)}</div>
      <div class="rd-scale num" aria-hidden="true"><span>${fmtVal(m, lo)}</span><span>${fmtVal(m, hi)}</span></div>
    </div>`;
  };
  return html`<section class="panel" aria-labelledby="cmp-d-h">
    <div class="panel-head"><div class="panel-title"><h2 id="cmp-d-h">Every round</h2>
      <p class="hint">One dot per round. The tick is the median. If the two rows overlap a lot, the sides are hard to tell apart; if they sit apart, the difference is steady.</p></div>
      <span class="legend"><span><span class="ab-tag">A</span> ${la}</span><span><span class="ab-tag ab-tag-b">B</span> ${lb}</span></span></div>
    <div class="rd-grid">${usable.map(cell)}</div>
  </section>`;
}
