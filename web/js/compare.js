// Compare view: `brench vs A B` results (models.Comparison), the list of saved
// comparisons and a form that starts a new one. Endpoints:
//   GET  /api/compare            list  -> [Comparison] or {comparisons|items: [...], total}
//   GET  /api/compare/{id}       one   -> Comparison
//   POST /api/compare            body = VsConfig -> {id, status}
//   WS   /ws/compare/{id}        progress messages (JSON); falls back to polling GET
// The server may not have these yet: every miss shows a calm "use the CLI" state.
import { html, render, icon, toast, trusted, fmtMs, fmtLat, fmtRate, fmtPct, fmtInt, whenTag, urlTag, isNum, download, safeFileName } from './util.js';
import { HINT } from './hints.js';
import { sideCpuRows } from './results.js';
import { getJson, mountShare, fmtP, times, capabilities, compareMarkdown, copyText, exportMenuMarkup, wireExportMenu } from './share.js';
import { dialsVal, dialsError, clearDialsIfValid, applyConfig } from './config.js';
import { privateFlag } from './local.js';
import { initHelp } from './help.js';
import { protoOf, wsFieldsMarkup, grpcFieldsMarkup, wireProto, showProto, readProto, protoError, markInvalid, wsUrlError, grpcTargetError } from './proto.js';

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

// "A · checkout" when a side has its own label; just "A" when its label is the letter.
const tagged = (tag, label) => (label && label !== tag ? `${tag} · ${label}` : tag);
const named = (label, tag) => (label && label !== tag ? label : '');
// The ratio's name: "pr/main" from the labels when they are set and short
// (as the CLI's ratio column), else B/A.
export const ratioName = (la, lb) => (named(la, 'A') && named(lb, 'B') && `${lb}/${la}`.length <= 24 ? `${lb}/${la}` : 'B/A');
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
      <p class="hint">Both targets get the same load. Rounds alternate A, B, B, A… so drift on this machine hits both. Only test systems you own or may test.</p></div>
      <button class="btn btn-sm" type="button" data-cmp-demo title="Fill both sides with brench's built-in demo target: 5 ms against 10 ms in 5 short rounds">${icon('play')}Try it on the demo target</button></div>
    <form class="cmp-form" id="cmpForm" novalidate>
      <fieldset class="seg seg3" style="margin:0">
        <legend class="sr-only">Protocol</legend>
        <label><input type="radio" name="cfProto" value="http" checked><span class="seg-title">HTTP</span><span class="seg-sub">GET requests</span></label>
        <label><input type="radio" name="cfProto" value="websocket"><span class="seg-title">WebSocket</span><span class="seg-sub">messages</span></label>
        <label><input type="radio" name="cfProto" value="grpc"><span class="seg-title">gRPC</span><span class="seg-sub">calls and streams</span></label>
      </fieldset>
      <div class="cmp-sides">
        <fieldset class="cmp-side"><legend class="label">Side A</legend>
          <label class="field"><span>Label</span><input id="cfLabelA" type="text" maxlength="40" value="A" autocomplete="off"></label>
          <label class="field"><span class="cf-url-lbl">URL</span><input id="cfTargetA" type="url" inputmode="url" placeholder="https://a.example.com/health" spellcheck="false" autocomplete="off"></label>
        </fieldset>
        <fieldset class="cmp-side"><legend class="label">Side B</legend>
          <label class="field"><span>Label</span><input id="cfLabelB" type="text" maxlength="40" value="B" autocomplete="off"></label>
          <label class="field"><span class="cf-url-lbl">URL</span><input id="cfTargetB" type="url" inputmode="url" placeholder="https://b.example.com/health" spellcheck="false" autocomplete="off"></label>
        </fieldset>
      </div>
      ${wsFieldsMarkup('cf')}${grpcFieldsMarkup('cf')}
      <fieldset class="seg" style="margin:0">
        <legend class="sr-only">How load is generated</legend>
        <label><input type="radio" name="cfExec" value="constant-rate" checked><span class="seg-title">Fixed rate</span><span class="seg-sub">open model · like real users</span></label>
        <label><input type="radio" name="cfExec" value="closed"><span class="seg-title">Concurrency</span><span class="seg-sub">closed model · N clients</span></label>
      </fieldset>
      <div class="grid4">
        <label class="field" id="cfRateF"><span>Rate (per second)</span><input id="cfRate" type="number" min="1" max="10000" value="200"><span class="hint">Sent on schedule, to each side.</span></label>
        <label class="field" id="cfWorkersF" hidden><span>Workers</span><input id="cfWorkers" type="number" min="1" max="1000" value="32"><span class="hint">Clients that wait for each reply.</span></label>
        <label class="field"><span id="cfRoundsLbl">Rounds</span><input id="cfRounds" type="number" min="3" max="50" value="6"><span class="hint" id="cfRoundsHint">Per side. At least 3 for a test.</span></label>
        <label class="field"><span>Round (s)</span><input id="cfRoundS" type="number" min="1" max="600" value="10"><span class="hint">Load per side per round.</span></label>
        <label class="field"><span>Warmup (s)</span><input id="cfWarm" type="number" min="0" max="600" value="5"><span class="hint">Once per side, never counted.</span></label>
      </div>
      <div class="cmp-seq">
        <label class="check"><input type="checkbox" id="cfUntil"><span>Stop as soon as the answer is clear</span></label>
        <p class="hint">Runs the rounds above at a time and, after each batch (a look), stops when p99 clearly differs or is within the smallest change either way. Each look tests at its share of alpha, so stopping early does not raise the chance of calling noise a difference (<code>--until-confident</code>).</p>
        <label class="field" id="cfMaxRoundsF" hidden><span>Most rounds per side</span><input id="cfMaxRounds" type="number" min="3" max="100" value="30" inputmode="numeric"><span class="hint">Where it stops without a clear answer. At least the rounds per look.</span></label>
      </div>
      <details class="sect cmp-adv" id="cfAdvanced">
        <summary><span class="label">Advanced</span><svg class="chev" aria-hidden="true"><use href="#i-chev"/></svg></summary>
        <div class="sect-body">
          <div class="grid2" id="cfHttpAdv">
            <label class="field" data-help="method"><span>Method</span>
              <select id="cfMethod"><option>GET</option><option>POST</option><option>PUT</option><option>PATCH</option><option>DELETE</option><option>HEAD</option><option>OPTIONS</option></select></label>
            <label class="field" data-help="timeout"><span>Timeout (s)</span><input id="cfTimeout" type="number" min="1" max="60" value="10"></label>
          </div>
          <label class="field" data-help="headers"><span id="cfHdrLbl">Headers <span class="muted">(one per line)</span></span>
            <textarea id="cfHeaders" rows="2" spellcheck="false" placeholder="Authorization: Bearer …"></textarea>
            <span class="hint">Name: value, one per line, sent to both sides. Values are never written to reports.</span></label>
          <label class="field" id="cfBodyF" data-help="body"><span>Body</span>
            <textarea id="cfBody" rows="2" spellcheck="false" placeholder='{"name":"user-{{.RandInt}}"}'></textarea></label>
          <div class="grid2">
            <label class="field"><span>Significance (alpha)</span><input id="cfAlpha" type="number" min="0.001" max="0.5" step="0.001" value="0.05"><span class="hint">Chance of calling noise a difference. 0.05 is the usual choice.</span></label>
            <label class="field"><span>Smallest change that counts (%)</span><input id="cfMinChange" type="number" min="0" max="99" step="0.5" value="5"><span class="hint">Smaller differences are reported, never called a win.</span></label>
          </div>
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
      <div class="cli-eq">
        <div class="row" style="justify-content:space-between"><span class="label">Same comparison from a terminal</span><button class="btn btn-sm" type="button" id="cfCopyCli">Copy</button></div>
        <pre><code id="cfCli"></code></pre>
      </div>
    </form>
  </section>`;
}

/** "Name: value" lines -> { headers, bad } (bad = the first line without a colon). */
export function readHeaderLines(text) {
  const headers = {};
  for (const line of String(text || '').split(/\r?\n/)) {
    if (!line.trim()) continue;
    const i = line.indexOf(':');
    if (i <= 0) return { headers, bad: line.trim() };
    headers[line.slice(0, i).trim()] = line.slice(i + 1).trim();
  }
  return { headers, bad: '' };
}
const vshq = (v) => (/^[A-Za-z0-9_./:=@%+,-]+$/.test(String(v)) ? String(v) : `'${String(v).replace(/'/g, `'\\''`)}'`);
// brench vs has HTTP flags only: WebSocket and gRPC comparisons run from here or the API.
function vsCli(f, pr) {
  if (pr !== 'http') return '# brench vs compares HTTP targets; WebSocket and gRPC comparisons run from this page or POST /api/compare';
  const v = (id) => f.querySelector(`#${id}`).value.trim();
  const closed = f.querySelector('input[name="cfExec"]:checked').value === 'closed';
  const p = ['brench vs', vshq(v('cfTargetA') || 'https://a.example.com/health'), vshq(v('cfTargetB') || 'https://b.example.com/health')];
  if (v('cfLabelA') && v('cfLabelA') !== 'A') p.push('--label-a', vshq(v('cfLabelA')));
  if (v('cfLabelB') && v('cfLabelB') !== 'B') p.push('--label-b', vshq(v('cfLabelB')));
  p.push('--rounds', v('cfRounds') || 6, '--round', `${v('cfRoundS') || 10}s`);
  if (f.querySelector('#cfUntil').checked) { p.push('--until-confident'); if (v('cfMaxRounds') && Number(v('cfMaxRounds')) !== 30) p.push('--max-rounds', v('cfMaxRounds')); }
  // the same load the form sends: 64 senders and 256 in flight at a fixed rate
  if (closed) p.push('-c', v('cfWorkers') || 32); else p.push('--rate', v('cfRate') || 200, '-c', 64, '--max-in-flight', 256);
  if (v('cfWarm') && v('cfWarm') !== '0') p.push('--warmup', `${v('cfWarm')}s`);
  if (v('cfMethod') !== 'GET') p.push('-m', v('cfMethod'));
  Object.entries(readHeaderLines(f.querySelector('#cfHeaders').value).headers).forEach(([k, x]) => p.push('-H', vshq(`${k}: ${x}`)));
  if (f.querySelector('#cfBody').value) p.push('-b', vshq(f.querySelector('#cfBody').value));
  if (v('cfTimeout') && v('cfTimeout') !== '10') p.push('--timeout', `${v('cfTimeout')}s`);
  if (v('cfAlpha') && Number(v('cfAlpha')) !== 0.05) p.push('--alpha', v('cfAlpha'));
  if (v('cfMinChange') !== '' && Number(v('cfMinChange')) !== 5) p.push('--min-change', `${v('cfMinChange')}%`);
  const d = dialsVal(f.querySelector('#cfDials'));
  if (d === -1) p.push('--max-dials-per-sec', 0); else if (d > 0) p.push('--max-dials-per-sec', d);
  const pf = privateFlag([v('cfTargetA'), v('cfTargetB')]);
  if (pf) p.push(pf);
  return p.join(' ');
}

function wireForm() {
  const f = root.querySelector('#cmpForm'); if (!f) return;
  const $f = (id) => f.querySelector(`#${id}`);
  const proto = () => f.querySelector('input[name="cfProto"]:checked').value;
  const PH = { http: ['https://a.example.com/health', 'https://b.example.com/health'], websocket: ['wss://a.example.com/socket', 'wss://b.example.com/socket'], grpc: ['a.example.com:443', 'b.example.com:443'] };
  const sync = () => {
    const pr = proto();
    showProto(f, 'cf', pr);
    f.querySelectorAll('.cf-url-lbl').forEach((l) => { l.textContent = pr === 'grpc' ? 'Target (host:port)' : 'URL'; });
    [['cfTargetA', 0], ['cfTargetB', 1]].forEach(([id, i]) => { $f(id).placeholder = PH[pr][i]; $f(id).type = pr === 'grpc' ? 'text' : 'url'; });
    const sub = pr === 'websocket' && $f('cfWsMode').value === 'subscribe';
    const fixed = f.querySelector('input[name="cfExec"][value="constant-rate"]');
    fixed.disabled = sub;
    if (sub && fixed.checked) f.querySelector('input[name="cfExec"][value="closed"]').checked = true;
    const closed = f.querySelector('input[name="cfExec"]:checked').value === 'closed';
    $f('cfRateF').hidden = closed; $f('cfWorkersF').hidden = !closed;
    const until = $f('cfUntil').checked;
    $f('cfMaxRoundsF').hidden = !until;
    $f('cfRoundsLbl').textContent = until ? 'Rounds per look' : 'Rounds';
    $f('cfRoundsHint').textContent = until ? 'Per side, between looks. At least 3.' : 'Per side. At least 3 for a test.';
    const perLook = Number($f('cfRounds').value) || 0;
    const rounds = until ? Math.max(perLook, Number($f('cfMaxRounds').value) || 30) : perLook;
    const rs = Number($f('cfRoundS').value) || 0, w = Number($f('cfWarm').value) || 0;
    const total = rounds * rs * 2 + w * 2;
    $f('cfHttpAdv').querySelector('#cfMethod').closest('.field').hidden = pr !== 'http';
    $f('cfBodyF').hidden = pr !== 'http';
    render($f('cfHdrLbl'), html`${pr === 'grpc' ? 'Metadata' : pr === 'websocket' ? 'Upgrade headers' : 'Headers'} <span class="muted">(one per line)</span>`);
    $f('cfCli').textContent = vsCli(f, pr);
    const dur = (x) => (x >= 120 ? `${Math.round(x / 60)} min` : `${x}\u202Fs`);
    $f('cfTotal').textContent = !total ? '' : until
      ? `Takes at most ${dur(total)} (up to ${rounds} rounds × ${rs}\u202Fs × 2 sides${w ? ` + ${w}\u202Fs warmup each` : ''}); often less, when an early look is clear.`
      : `Takes about ${dur(total)} (${rounds} rounds × ${rs}\u202Fs × 2 sides${w ? ` + ${w}\u202Fs warmup each` : ''}).`;
  };
  wireProto(f, 'cf', { onChange: () => sync(), target: () => $f('cfTargetA').value, headers: () => readHeaderLines($f('cfHeaders').value).headers });
  initHelp(f);
  $f('cfCopyCli').addEventListener('click', () => navigator.clipboard.writeText($f('cfCli').textContent).then(() => toast('Command copied'), () => toast('Copy failed: your browser blocked clipboard access', true)));
  f.querySelectorAll('input[name="cfProto"]').forEach((r) => r.addEventListener('change', sync));
  f.addEventListener('input', sync); sync();
  const demoBtn = root.querySelector('[data-cmp-demo]');
  if (demoBtn) demoBtn.addEventListener('click', async () => {
    const caps = await capabilities();
    if (!caps.demo || !caps.demo.url) { toast('This brench server has no demo target. Enter two URLs instead.', true); return; }
    if (!caps.demo.usable) { toast('The demo runs on this machine, so the server must allow it: restart with brench serve --allow-loopback.', true); return; }
    f.querySelector('input[name="cfProto"][value="http"]').checked = true;
    f.querySelector('input[name="cfExec"][value="constant-rate"]').checked = true;
    const set = { cfLabelA: 'fast', cfTargetA: `${caps.demo.url}?ms=5&jitter=2`, cfLabelB: 'slower', cfTargetB: `${caps.demo.url}?ms=10&jitter=2`, cfRate: 50, cfRounds: 5, cfRoundS: 3, cfWarm: 1 };
    Object.entries(set).forEach(([id, v]) => { $f(id).value = v; });
    f.dispatchEvent(new Event('input'));
    toast('Both sides use the demo target (5 ms vs 10 ms, 5 short rounds). Press Start comparison.');
    $f('cfStart').focus();
  });
  $f('cfDials').addEventListener('input', () => clearDialsIfValid($f('cfDials')));
  f.addEventListener('submit', async (e) => {
    e.preventDefault();
    const closed = f.querySelector('input[name="cfExec"]:checked').value === 'closed';
    const num = (id) => Number($f(id).value);
    const tA = $f('cfTargetA').value.trim(), tB = $f('cfTargetB').value.trim();
    const pr = proto();
    const targetErr = (u) => (pr === 'websocket' ? wsUrlError(u) : pr === 'grpc' ? grpcTargetError(u) : (/^https?:\/\/[^\s]+$/i.test(u) ? '' : 'Both sides need an http:// or https:// URL'));
    const bad = [['cfTargetA', tA], ['cfTargetB', tB]].find(([, u]) => targetErr(u));
    f.querySelectorAll('[aria-invalid]').forEach((x) => x.removeAttribute('aria-invalid'));
    if (bad) { $f(bad[0]).setAttribute('aria-invalid', 'true'); $f(bad[0]).focus(); toast(targetErr(bad[1]), true); return; }
    const protoPart = readProto(f, 'cf', pr);
    const pe = protoError('cf', { ...protoPart, requestsPerSecond: closed ? 0 : num('cfRate') || 200 });
    if (pe) { markInvalid(f, pe[1]); toast(pe[0], true); return; }
    const dialsMsg = dialsError($f('cfDials'));
    if (dialsMsg) { $f('cfAdvanced').open = true; $f('cfDials').focus(); toast(dialsMsg, true); return; }
    if (num('cfRounds') < 3) { $f('cfRounds').focus(); toast('Use at least 3 rounds, or the significance test cannot say anything', true); return; }
    const until = $f('cfUntil').checked;
    const maxRounds = until ? (num('cfMaxRounds') || 30) : 0;
    if (until && (maxRounds < num('cfRounds') || maxRounds > 100)) { $f('cfMaxRounds').setAttribute('aria-invalid', 'true'); $f('cfMaxRounds').focus(); toast(`Most rounds per side must be from ${num('cfRounds')} (the rounds per look) to 100`, true); return; }
    const hl = readHeaderLines($f('cfHeaders').value);
    if (hl.bad) { $f('cfAdvanced').open = true; $f('cfHeaders').setAttribute('aria-invalid', 'true'); $f('cfHeaders').focus(); toast(`Headers: "${hl.bad.slice(0, 40)}" is not Name: value`, true); return; }
    const alpha = num('cfAlpha'), minPct = $f('cfMinChange').value.trim() === '' ? 5 : num('cfMinChange');
    if (!(alpha > 0 && alpha < 1)) { $f('cfAdvanced').open = true; $f('cfAlpha').focus(); toast('Significance (alpha) must be between 0 and 1, for example 0.05', true); return; }
    if (!(minPct >= 0 && minPct < 100)) { $f('cfAdvanced').open = true; $f('cfMinChange').focus(); toast('Smallest change must be a percentage from 0 to 99', true); return; }
    const roundSeconds = num('cfRoundS') || 10;
    const dials = dialsVal($f('cfDials'));
    const cfg = {
      base: {
        url: tA, method: pr === 'http' ? $f('cfMethod').value : 'GET', headers: hl.headers, body: pr === 'http' ? $f('cfBody').value : '', durationSeconds: roundSeconds,
        executor: closed ? 'closed' : 'constant-rate',
        workers: closed ? num('cfWorkers') || 32 : 64,
        requestsPerSecond: closed ? 0 : num('cfRate') || 200,
        maxInFlight: closed ? 0 : 256,
        rampUpSeconds: 0, timeoutSeconds: num('cfTimeout') || 10, warmupSeconds: num('cfWarm') || 0,
        ...(dials ? { maxDialsPerSec: dials } : {}),
        ...protoPart,
      },
      targetA: tA, targetB: tB,
      labelA: $f('cfLabelA').value.trim() || 'A', labelB: $f('cfLabelB').value.trim() || 'B',
      rounds: num('cfRounds') || 6, roundSeconds, alpha, minChange: minPct / 100,
      ...(until ? { untilConfident: true, maxRounds } : {}),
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
/**
 * progressLine(frame, cfg) -> { text, pct } | null for one /ws/compare frame
 * ({ type: 'progress', progress: compare.Progress }) or a polled comparison
 * ({ status }). Round is 1-based (0 before the first), step counts finished
 * side-rounds out of 2 x rounds.
 */
export function progressLine(frame, cfg) {
  if (!frame || typeof frame !== 'object') return null;
  const m = frame.type === 'progress' && frame.progress ? frame.progress : frame;
  const rounds = m.rounds || (cfg && cfg.rounds) || 0;
  const steps = m.steps || rounds * 2;
  const pct = steps && isNum(m.step) ? Math.min(100, (m.step / steps) * 100) : null;
  const who = m.label || (m.side === 'a' ? cfg && cfg.labelA : m.side === 'b' ? cfg && cfg.labelB : '') || '';
  if (m.status === 'stopping') return { text: 'Stopping after the current side…', pct };
  if (m.warmup || (m.snapshot && m.snapshot.phase === 'warmup')) return { text: who ? `Warming up ${who} (not counted)…` : 'Warming up (not counted)…', pct };
  const looks = m.looks ? ` · look ${Math.min(m.look || 1, m.looks)} of up to ${m.looks}` : '';
  if (isNum(m.round) && m.round > 0 && rounds) return { text: `Round ${Math.min(m.round, rounds)} of ${m.looks ? 'up to ' : ''}${rounds}${looks}${who ? ` · measuring ${who}` : ''}`, pct };
  if (m.status === 'running') return { text: who ? `Warming up ${who}…` : 'Starting…', pct };
  return m.status ? { text: m.status, pct } : null;
}

function follow(id, cfg) {
  stopFollow(); state = 'running'; setUrl(id);
  announce('Comparison started.');
  const totalRounds = cfg ? cfg.rounds : 0;
  render(root, html`<section class="panel" aria-labelledby="cmp-run-h">
    <div class="rhead"><div class="rhead-top"><span class="pill pill-live">running</span><span class="pill">brench vs</span></div>
      <h2 id="cmp-run-h">${cfg ? `${cfg.labelA} vs ${cfg.labelB}` : 'Comparison'}</h2>
      <p class="rhead-meta" id="cmpProg" role="status" aria-live="polite">Starting…</p></div>
    <div class="progress" style="margin-top:var(--s-4)"><i id="cmpBar"></i></div>
    <p class="hint" style="margin-top:var(--s-3)">${cfg && cfg.untilConfident ? 'Rounds alternate between the two sides. After each look it stops if the answer is clear, so it may end well before the last round.' : 'Rounds alternate between the two sides. The verdict appears when every round is done.'}</p>
    <p style="margin-top:var(--s-4)"><button class="btn btn-stop btn-sm" type="button" data-cmp-stop>${icon('stop')}Stop</button></p>
  </section>`);
  const prog = root.querySelector('#cmpProg'), bar = root.querySelector('#cmpBar');
  const stopBtn = root.querySelector('[data-cmp-stop]');
  stopBtn.addEventListener('click', async () => {
    stopBtn.disabled = true;
    const r = await getJson(`/api/compare/${encodeURIComponent(id)}/stop`, { method: 'POST' });
    if (!r.ok) { stopBtn.disabled = false; toast(`Could not stop: ${r.message}`, true); return; }
    prog.textContent = 'Stopping after the current side…';
  });
  const meta = { ...(cfg || {}), rounds: (cfg && cfg.rounds) || totalRounds };
  let lastText = '';
  const onMsg = (m) => {
    if (!m || typeof m !== 'object') return;
    if (m.type === 'result' && m.comparison) { stopFollow(); showComparison(m.comparison); announce('Comparison finished. Verdict ready.'); return; }
    const line = progressLine(m, meta);
    if (line) {
      // the status region speaks only when the words change, not every 500 ms
      if (line.text !== lastText) { lastText = line.text; prog.textContent = line.text; }
      if (isNum(line.pct)) bar.style.width = `${line.pct}%`;
    }
    const st = m.type === 'progress' && m.progress ? m.progress.status : m.status;
    if (TERMINAL.includes(st)) { stopFollow(); fetchDone(id); }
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
// Protocol words of the comparison on screen (set by showComparison): metric
// rows say msg/s or calls/s, not req/s, for WebSocket and gRPC.
let cw = protoOf({});
const unitTxt = (m) => (m.unit === '%' ? '' : m.unit === 'req/s' ? cw.rate : m.unit);
function mhint(name) {
  if (cw.proto === 'http') return MHINT[name] || '';
  if (name === 'throughput') return `${cw.Many} that finished per second. Higher is better.`;
  if (name === 'errorRate') return cw.proto === 'grpc' ? 'Share of calls that ended with a status other than OK. Lower is better.' : `Share of ${cw.many} that failed. Lower is better.`;
  return (MHINT[name] || '').replace(/\brequests?\b/g, (x) => (x.endsWith('s') ? cw.many : cw.one));
}
export const fmtX = (r) => (!isNum(r) || r <= 0 ? '—' : `${r < 0.1 || (r > 0.95 && r < 1.05) ? r.toFixed(3) : r >= 10 ? r.toFixed(1) : r.toFixed(2)}×`);

/**
 * noWinnerHint(c): why a comparison has no winner. It said "no metric
 * differed" even when the table below marks p50 significant: until-confident
 * decides on p99 alone, and sides that each win a metric are no winner either.
 */
export function noWinnerHint(c) {
  const sig = (Array.isArray(c && c.metrics) ? c.metrics : []).filter((m) => m.significant && m.better);
  if (!sig.length) return 'Neither side won: no metric differed by more than run-to-run noise and the minimum change. That is a real result, not a failure.';
  const names = sig.map((m) => NAMES[m.name] || m.name).join(', ');
  if (c.sequential || c.untilConfident || (c.config && c.config.untilConfident)) return `No winner on p99, the one metric --until-confident decides on. ${names} differed significantly: see the rows marked below.`;
  return `No overall winner: ${names} differed significantly, but not all in one side's favour. See the rows marked below.`;
}

/** "rust 2.9× faster", or "no significant difference" */
function phrase(m, la, lb) {
  if (!m.significant || !m.better) return 'no significant difference';
  const r = m.ratio;
  if (!isNum(r) || r <= 0) return `${m.better === 'a' ? la : lb} better`;
  const who = m.better === 'a' ? la : lb;
  const f = r >= 1 ? r : 1 / r;
  const mag = f >= 1.5 ? `${f.toFixed(1)}×` : `${((f - 1) * 100).toFixed(0)}%`;
  if (m.unit === 'ms') return `${who} ${mag} faster`;
  if (m.unit === 'req/s') return `${who} ${mag} more ${cw.rate}`;
  if (m.name === 'errorRate') return `${who} ${mag} fewer errors`;
  return `${who} ${mag} ${m.lowerIsBetter ? 'lower' : 'higher'}`;
}

/**
 * compareNext(c) -> [{ id, label, why, patch? }]: what to try after a comparison.
 * 'more' and 'again' fill the Compare form (patch on the VsConfig), 'load'
 * fills the Run form with one side at the comparison's load.
 */
export function compareNext(c) {
  const cfg = c.config || {};
  const rounds = cfg.rounds || 0;
  const la = sideLabel(c, 'a'), lb = sideLabel(c, 'b');
  const out = [];
  const seq = c.sequential;
  if (seq && (!c.winner || c.winner === 'none' || c.winner === 'tie')) {
    if (seq.stopped === 'max-rounds' && (seq.maxRounds || 0) < 100) {
      const r = Math.min(100, Math.max((seq.maxRounds || 30) * 2, rounds));
      out.push({ id: 'more', label: `Run again with up to ${r} rounds`, why: 'No clear answer by the last look. More rounds per side let a smaller difference show, or show there is none.', patch: { untilConfident: true, maxRounds: r } });
    } else {
      out.push({ id: 'again', label: 'Run it again', why: seq.stopped === 'equivalent' ? 'p99 was shown to be within the smallest change either way. A second run that agrees settles it.' : 'A second comparison that agrees is stronger evidence than one.', patch: {} });
    }
  } else if (!c.winner || c.winner === 'none' || c.winner === 'tie') {
    if (rounds < 10) {
      const r = Math.min(50, Math.max(rounds * 2, 6));
      out.push({ id: 'more', label: `Run again with ${r} rounds`, why: 'No clear winner yet. More rounds narrow the confidence interval, so a real difference smaller than the noise can show.', patch: { rounds: r } });
    } else {
      out.push({ id: 'again', label: 'Run it again', why: 'With this many rounds, no difference usually means none worth having. A second run that agrees settles it.', patch: {} });
    }
  } else {
    out.push({ id: 'again', label: 'Run it again to confirm', why: 'A second comparison that agrees is stronger evidence than one small p.', patch: {} });
  }
  const side = c.winner === 'b' ? 'b' : 'a';
  const label = side === 'a' ? la : lb;
  if (sideTarget(c, side)) out.push({ id: 'load', side, label: `Load-test ${label} on its own`, why: 'The Run tab gives the full report for one side: latency second by second, the omission check and where the time went.' });
  return out;
}

/**
 * cmpExportItems(c, served): the Share or download menu of a comparison (images
 * join through mountShare). A comparison this server holds downloads by GET
 * (/api/compare/{id}/report.html, /csv); an opened file or the sample posts
 * itself back (POST /api/report.html, /api/csv).
 */
export function cmpExportItems(c, served) {
  const id = encodeURIComponent(c.id || '');
  const name = safeFileName(c.name || `${sideLabel(c, 'a')}-vs-${sideLabel(c, 'b')}`);
  const noMetrics = (c.metrics || []).length ? '' : 'No round finished, so nothing was compared';
  const noRounds = ((c.a && c.a.rounds) || []).length + ((c.b && c.b.rounds) || []).length ? '' : 'No round finished';
  const get = (path) => (served ? `/api/compare/${id}/${path}` : '');
  const post = (url) => (served ? null : { url });
  return [
    { id: 'html', group: 'share', label: 'HTML report', why: 'One file with the verdict, every metric and the rounds. Anyone can open it in a browser; nothing is uploaded.', file: `brench-vs-${name}.html`,
      href: get('report.html?download=1'), post: post('/api/report.html?download=1') },
    { id: 'md', group: 'share', label: 'Copy Markdown', why: 'The verdict and the metric table, for a pull request, an issue or a chat.' },
    { id: 'json', group: 'data', label: 'JSON', why: 'The whole comparison, every round included. History > Open a file reads it back.', file: `brench-vs-${name}.json` },
    { id: 'csv', group: 'data', label: 'CSV', why: 'One row per metric: both sides, B/A, the 95% CI and p (brench vs -o csv).', file: `brench-vs-${name}-metrics.csv`,
      href: get('csv?kind=metrics'), post: post('/api/csv?kind=metrics'), off: noMetrics },
    { id: 'rounds', group: 'data', label: 'Rounds CSV', why: 'One row per round of each side (brench vs -o csv:rounds).', file: `brench-vs-${name}-rounds.csv`,
      href: get('csv?kind=rounds'), post: post('/api/csv?kind=rounds'), off: noRounds },
  ];
}

// fill the Compare form from a comparison's config (HTTP fields; ws/gRPC keep the form's own)
function fillCompareForm(cfg, patch = {}) {
  const f = root.querySelector('#cmpForm');
  if (!f) return;
  const c = { ...cfg, ...patch };
  const base = c.base || {};
  const set = (id, v) => { const e = f.querySelector(`#${id}`); if (e && v !== undefined && v !== null && v !== '') e.value = v; };
  set('cfTargetA', c.targetA); set('cfTargetB', c.targetB); set('cfLabelA', c.labelA); set('cfLabelB', c.labelB);
  set('cfRounds', c.rounds); set('cfRoundS', c.roundSeconds); set('cfWarm', base.warmupSeconds ?? 0);
  const until = f.querySelector('#cfUntil'); if (until && !('untilConfident' in patch)) until.checked = !!c.untilConfident;
  if (c.untilConfident) set('cfMaxRounds', c.maxRounds);
  const closed = base.executor === 'closed';
  const ex = f.querySelector(`input[name="cfExec"][value="${closed ? 'closed' : 'constant-rate'}"]`); if (ex) ex.checked = true;
  if (closed) set('cfWorkers', base.workers); else set('cfRate', base.requestsPerSecond);
  f.dispatchEvent(new Event('input'));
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
  const words = protoOf(base, env || c.a?.result?.environment);
  const next = ctx.fixture ? [] : compareNext(c);
  const served = !ctx.fixture && !!c.id && c.status !== 'running';
  cw = words;
  // --until-confident: the rounds that really ran, and why it stopped
  const seq = c.sequential || null;
  const roundsRun = seq ? seq.roundsUsed : cfg.rounds;
  // an API config without an executor and without a rate runs as a closed loop
  const load = base.executor === 'closed' || (!base.executor && !base.requestsPerSecond)
    ? `${fmtInt(base.workers)} concurrent ${words.proto === 'http' ? 'clients' : 'connections'}${base.requestsPerSecond ? `, throttled to ${fmtInt(base.requestsPerSecond)}\u202F${words.rate}` : ''}`
    : `${fmtInt(base.requestsPerSecond)}\u202F${words.rate} fixed rate${words.proto === 'http' ? '' : ` · ${words.label}${base.grpc && base.grpc.method ? ` ${base.grpc.method}` : ''}`}`;

  render(root, html`
    ${ctx.banner || ''}
    <header class="rhead">
      <div class="rhead-top">
        ${statusPill(c.status)}<span class="pill">brench vs</span>
        <div class="rhead-actions no-print">
          <button class="btn btn-sm" type="button" data-act="back">All comparisons</button>
          ${served ? html`<a class="btn btn-sm" href="${`/api/compare/${encodeURIComponent(c.id)}/report.html`}" target="_blank" rel="noopener" title="The HTML report in a new tab">${icon('doc')}Open report</a>` : ''}
          ${exportMenuMarkup(cmpExportItems(c, served))}
        </div>
      </div>
      <h2>${c.name || `${la} vs ${lb}`}</h2>
      <dl class="cmp-targets">
        <div><dt><span class="ab-tag">A</span>${named(la, 'A')}</dt><dd>${sideTarget(c, 'a')}</dd></div>
        <div><dt><span class="ab-tag ab-tag-b">B</span>${named(lb, 'B')}</dt><dd>${sideTarget(c, 'b')}</dd></div>
      </dl>
      <p class="rhead-meta">
        <span>${whenTag(c.createdAt)}</span>
        <span><span class="num">${fmtInt(roundsRun)}</span> rounds × <span class="num">${fmtInt(cfg.roundSeconds)}\u202Fs</span> per side${seq ? html` <span class="muted">(stopped at look ${fmtInt(seq.looks)} of ${fmtInt(seq.looksPlanned)})</span>` : ''}</span>
        <span>${load}</span>
        ${env ? html`<span>brench ${env.brenchVersion} · ${env.os}/${env.arch}</span>` : ''}
      </p>
      ${c.error ? html`<div class="banner banner-warn">${icon('alert')}<p>${c.error}</p></div>` : ''}
    </header>

    <section class="cmp-verdict" aria-labelledby="cmp-v-h">
      <span class="label" id="cmp-v-h">Verdict</span>
      <p class="quote">${c.verdict ? times(c.verdict) : (winner ? `${winner} is better.` : 'No significant difference.')}</p>
      <p class="hint">${winner
        ? `Winner: ${tagged(c.winner.toUpperCase(), winner)}. Based on the metrics marked significant below; the ratio is always shown next to the raw numbers.`
        : noWinnerHint(c)}</p>
    </section>

    ${next.length ? html`<section class="panel" aria-labelledby="cmp-n-h">
      <div class="panel-head"><div class="panel-title"><h2 id="cmp-n-h">What next</h2><p class="hint">Suggestions fill a form; nothing starts until you press Start.</p></div></div>
      <ul class="next-list cmp-next">${next.map((n) => html`<li><button class="next-btn" type="button" data-cnext="${n.id}"><span class="n-label">${n.label}</span><span class="n-why">${n.why}</span></button></li>`)}</ul>
    </section>` : ''}

    <section class="panel" aria-labelledby="cmp-t-h">
      <div class="panel-head"><div class="panel-title"><h2 id="cmp-t-h">Side by side</h2>
        <p class="hint">A and B are all rounds merged. ${ratioName(la, lb)} is the median of per-round ratios, with its 95% confidence interval. p is the chance of a difference this big if the two were really the same.</p></div></div>
      <div class="tbl-scroll"><table class="tbl cmp-tbl">
        <thead><tr><th scope="col">Metric</th><th scope="col" class="r">${tagged('A', la)}</th><th scope="col" class="r">${tagged('B', lb)}</th><th scope="col" class="r">${ratioName(la, lb)}</th><th scope="col" class="r">95% CI</th><th scope="col" class="r">p</th><th scope="col">Significant</th><th scope="col">Result</th></tr></thead>
        <tbody>${metrics.map((m) => html`<tr>
          <td><b>${NAMES[m.name] || m.name}</b> <span class="muted">${unitTxt(m)}</span><span class="hint">${mhint(m.name)}</span></td>
          <td class="num r" data-label="${tagged('A', la)}">${emptyA ? 'n/a' : fmtVal(m, m.a)}</td>
          <td class="num r" data-label="${tagged('B', lb)}">${emptyB ? 'n/a' : fmtVal(m, m.b)}</td>
          <td class="num r" data-label="${ratioName(la, lb)}"><b>${emptyA || emptyB ? 'n/a' : fmtX(m.ratio)}</b></td>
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
          <p class="explain"><strong>Mann–Whitney U</strong> compares the ${fmtInt(roundsRun)} per-round values of each side without assuming a bell curve. <strong>Bootstrap CI</strong>: the per-round values are resampled thousands of times to get a 95% range for the ratio ${ratioName(la, lb)}.</p>
          <p class="explain">A metric counts as different only if p is below ${cfg.alpha ?? '—'} <em>and</em> the change is at least ${isNum(cfg.minChange) ? fmtPct(cfg.minChange * 100, 0) : '—'}. A ratio is always shown with the raw numbers next to it.</p>
        </div>
        <dl class="env">
          <div><dt>Rounds</dt><dd>${fmtInt(roundsRun)} × ${fmtInt(cfg.roundSeconds)}\u202Fs per side${seq ? ` (up to ${fmtInt(seq.maxRounds)}, ${fmtInt(seq.batch)} per look)` : ''}</dd></div>
          ${seq ? html`<div><dt>Looks</dt><dd>${fmtInt(seq.looks)} of ${fmtInt(seq.looksPlanned)}; this look tested p99 at alpha ${seq.nominalAlpha}</dd></div>` : ''}
          <div><dt>Load</dt><dd>${load}</dd></div>
          ${base.executor !== 'closed' && base.maxInFlight ? html`<div><dt>Max in-flight</dt><dd>${fmtInt(base.maxInFlight)}</dd></div>` : ''}
          <div><dt>Warmup</dt><dd>${fmtInt(base.warmupSeconds || 0)}\u202Fs per side</dd></div>
          <div><dt>Timeout</dt><dd>${fmtInt(base.timeoutSeconds)}\u202Fs</dd></div>
          <div><dt>Alpha</dt><dd>${cfg.alpha ?? '—'}</dd></div>
          <div><dt>Min change</dt><dd>${isNum(cfg.minChange) ? fmtPct(cfg.minChange * 100, 0) : '—'}</dd></div>
          ${words.proto === 'websocket' ? html`<div><dt>Mode</dt><dd>${words.mode}</dd></div>`
            : words.proto === 'grpc' ? html`<div><dt>Method</dt><dd>${(base.grpc && base.grpc.method) || '—'}</dd></div>`
              : html`<div><dt>Method</dt><dd>${base.method || 'GET'}</dd></div>`}
          ${env ? html`<div><dt>brench</dt><dd>${env.brenchVersion}</dd></div><div><dt>Go</dt><dd>${env.goVersion}</dd></div>
            <div><dt>OS / arch</dt><dd>${env.os}/${env.arch}</dd></div><div><dt>CPUs</dt><dd>${fmtInt(env.cpus)} (GOMAXPROCS ${fmtInt(env.gomaxprocs)})</dd></div>` : ''}
          ${sideCpuRows(c, la, lb).map((r) => html`<div><dt>${r.k}</dt><dd>${r.v}</dd></div>`)}
        </dl>
      </div>
    </section>`);

  root.querySelector('[data-act="back"]').addEventListener('click', () => {
    if (ctx.fixture) { location.href = `${location.pathname}?view=compare`; return; }
    loadList();
  });
  wireExportMenu(root, cmpExportItems(c, served), c, { md: async () => toast(await copyText(compareMarkdown(c)) ? 'Markdown summary copied' : 'Could not copy. Your browser blocked the clipboard.', false) });
  mountShare(root.querySelector('.rhead-actions'), c, 'compare', { fixture: !!ctx.fixture });
  root.querySelectorAll('[data-cnext]').forEach((b) => b.addEventListener('click', async () => {
    const n = next.find((x) => x.id === b.dataset.cnext);
    if (!n) return;
    if (n.id === 'load') {
      applyConfig({ ...base, url: sideTarget(c, n.side), name: `${sideLabel(c, n.side)} on its own`, durationSeconds: Math.max(30, cfg.roundSeconds || 0) });
      const t = document.getElementById('tab-run'); if (t) t.click();
      toast(`The Run form is set for ${sideLabel(c, n.side)}. Press Start run (R) when ready.`);
      const s = document.getElementById('startBtn'); if (s) s.focus();
      return;
    }
    await loadList();
    fillCompareForm(cfg, n.patch);
    const f = root.querySelector('#cmpForm');
    if (f) { f.scrollIntoView({ block: 'start' }); const s = root.querySelector('#cfStart'); if (s) s.focus({ preventScroll: true }); }
    toast(`${n.label}: the form is set. Press Start comparison when ready.`);
  }));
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
    const label = `${NAMES[m.name] || m.name}: ${ratioName(la, lb)} ${fmtX(m.ratio)}, 95% CI ${fmtX(m.ciLow)} to ${fmtX(m.ciHigh)}. ${phrase(m, la, lb)}.`;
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
    <div class="panel-head"><div class="panel-title"><h2 id="cmp-r-h">Ratio ${ratioName(la, lb)}, log scale</h2>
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
      <span class="legend"><span><span class="ab-tag">A</span> ${named(la, 'A')}</span><span><span class="ab-tag ab-tag-b">B</span> ${named(lb, 'B')}</span></span></div>
    <div class="rd-grid">${usable.map(cell)}</div>
  </section>`;
}
