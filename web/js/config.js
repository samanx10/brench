// Config panel: speaks TestConfig v2 (executor, warmup, maxInFlight, scenario mode,
// per-step extract and think time), plus curl import, profiles and share links.
import { $, html, render, trusted, icon, toast, fmtInt } from './util.js';
import { MODE_EXPLAIN, SCENARIO_EXPLAIN } from './hints.js';

const METHODS = ['GET', 'POST', 'PUT', 'PATCH', 'DELETE', 'HEAD', 'OPTIONS'];
const numVal = (id, def = 0) => { const v = parseInt($(id).value, 10); return Number.isFinite(v) ? v : def; };
const fltVal = (id) => { const s = $(id).value.trim(); if (s === '') return undefined; const v = parseFloat(s); return Number.isFinite(v) ? v : undefined; };

// ---------- key/value rows (headers, extract) ----------
function kvRow(container, k = '', v = '', ph = ['Header', 'Value'], cls = 'kv') {
  const row = document.createElement('div');
  row.className = `kv-row ${cls}`;
  render(row, html`<input type="text" aria-label="${ph[0]}" placeholder="${ph[0]}" value="${k}" spellcheck="false"><input type="text" aria-label="${ph[1]}" placeholder="${ph[1]}" value="${v}" spellcheck="false"><button class="btn btn-icon btn-ghost" type="button" aria-label="${`Remove ${ph[0].toLowerCase()}`}">${icon('x')}</button>`);
  row.querySelector('button').addEventListener('click', () => { row.remove(); summarize(); });
  container.appendChild(row);
  return row;
}
function readKV(container) {
  const out = {};
  container.querySelectorAll(':scope > .kv-row').forEach((r) => {
    const [a, b] = r.querySelectorAll('input');
    const k = a.value.trim();
    if (k) out[k] = b.value.trim();
  });
  return out;
}

// ---------- steps ----------
function stepCard(data = {}) {
  const el = document.createElement('div');
  el.className = 'step';
  render(el, html`
    <div class="step-head"><span class="step-idx" aria-hidden="true"></span>
      <label class="grow"><span class="sr-only">Step name</span><input type="text" class="s-name" placeholder="step name, e.g. login" value="${data.name || ''}" maxlength="60"></label>
      <button class="btn btn-icon btn-ghost s-del" type="button" aria-label="Remove step">${icon('x')}</button></div>
    <div class="step-method">
      <label class="field"><span class="sr-only">Method</span><select class="s-method">${METHODS.map((m) => html`<option ${m === (data.method || 'GET') ? trusted('selected') : ''}>${m}</option>`)}</select></label>
      <label class="field"><span class="sr-only">URL</span><input type="url" class="s-url" placeholder="https://api.example.com/orders/{{.Vars.id}}" value="${data.url || ''}" spellcheck="false"></label>
    </div>
    <label class="field"><span>Body</span><textarea class="s-body" rows="2" spellcheck="false" placeholder='{"sku":"tea"}'>${data.body || ''}</textarea></label>
    <div class="grid2">
      <label class="field s-weight-f"><span>Weight</span><input type="number" class="s-weight" min="1" value="${data.weight || 1}"><span class="hint">Share of requests.</span></label>
      <label class="field s-think-f"><span>Think time (ms)</span><input type="number" class="s-think" min="0" value="${data.thinkTimeMs || 0}"><span class="hint">Pause after this step.</span></label>
    </div>
    <div class="field"><span>Extract from JSON response</span>
      <div class="extract-list"></div>
      <div><button class="btn btn-sm s-addx" type="button">${icon('plus')}Add variable</button></div>
      <span class="hint">Variable name and dot path, e.g. <code>token</code> ← <code>data.token</code>. Use it later as <code>{{.Vars.token}}</code>.</span>
    </div>`);
  const xl = el.querySelector('.extract-list');
  const ex = { ...(data.extract || {}) };
  if (data.extractor && !Object.keys(ex).length) ex.prev = String(data.extractor).replace(/^\./, '');
  Object.entries(ex).forEach(([k, v]) => kvRow(xl, k, v, ['Variable', 'JSON path'], 'x'));
  el.querySelector('.s-addx').addEventListener('click', () => kvRow(xl, '', '', ['Variable', 'JSON path'], 'x').querySelector('input').focus());
  el.querySelector('.s-del').addEventListener('click', () => { el.remove(); renumber(); summarize(); });
  el.addEventListener('input', summarize);
  $('steps').appendChild(el);
  renumber();
  return el;
}
function renumber() { [...$('steps').children].forEach((s, i) => { s.querySelector('.step-idx').textContent = i + 1; }); }
function scenarioMode() { return document.querySelector('input[name="scMode"]:checked').value; }
function readSteps() {
  return [...$('steps').querySelectorAll('.step')].map((el) => {
    const s = {
      name: el.querySelector('.s-name').value.trim() || undefined,
      method: el.querySelector('.s-method').value,
      url: el.querySelector('.s-url').value.trim(),
      body: el.querySelector('.s-body').value || undefined,
      weight: parseInt(el.querySelector('.s-weight').value, 10) || 1,
    };
    const think = parseInt(el.querySelector('.s-think').value, 10);
    if (think > 0) s.thinkTimeMs = think;
    const ex = readKV(el.querySelector('.extract-list'));
    if (Object.keys(ex).length) s.extract = ex;
    return s;
  }).filter((s) => s.url);
}

// ---------- mode ----------
export function executor() { return document.querySelector('input[name="executor"]:checked').value; }
function syncMode() {
  const ex = executor();
  render($('modeExplain'), trusted(MODE_EXPLAIN[ex]));
  $('rateFields').hidden = ex !== 'constant-rate';
  $('closedFields').hidden = ex !== 'closed';
  $('rampHint').textContent = ex === 'constant-rate' ? 'Rate climbs from 0 to target.' : 'Workers start gradually.';
  const on = $('scenarioOn').checked;
  $('scenarioBody').hidden = !on;
  const mode = scenarioMode();
  render($('scModeExplain'), trusted(SCENARIO_EXPLAIN[mode]));
  document.querySelectorAll('.s-weight-f').forEach((f) => { f.hidden = mode !== 'weighted'; });
  document.querySelectorAll('.s-think-f').forEach((f) => { f.hidden = mode !== 'sequence'; });
  summarize();
}

function summarize() {
  const url = $('url').value.trim();
  const sc = $('scenarioOn').checked;
  $('sumTarget').textContent = sc ? 'scenario' : (url ? `${$('method').value} ${url.replace(/^https?:\/\//, '')}` : '');
  const ex = executor();
  $('sumLoad').textContent = ex === 'constant-rate'
    ? `${fmtInt(numVal('rate'))}/s · ${numVal('duration')}s`
    : `${fmtInt(numVal('workers'))} workers · ${numVal('duration')}s`;
  const n = $('steps').children.length;
  $('sumScenario').textContent = sc ? `${scenarioMode()} · ${n} step${n === 1 ? '' : 's'}` : 'off';
  const gates = ['aP95', 'aP99', 'aP999', 'aAvg', 'aErr', 'aRps'].filter((id) => $(id).value.trim() !== '').length;
  $('sumAssert').textContent = gates ? `${gates} set` : 'none';
  const dials = dialsVal($('maxDialsPerSec'));
  clearDialsIfValid($('maxDialsPerSec'));
  $('sumAdvanced').textContent = dials === 0 ? 'defaults' : dials === -1 ? 'no connection pacing' : Number.isInteger(dials) && dials > 0 ? `${fmtInt(dials)} new conns/s` : 'check';
  syncBar();
  refreshEmpty();
}

// ---------- CLI equivalent of the form ----------
const shq = (v) => (/^[A-Za-z0-9_./:=@%+,-]+$/.test(v) ? v : `'${String(v).replace(/'/g, `'\\''`)}'`);
const isPrivateHost = (u) => {
  try {
    const h = new URL(u).hostname.replace(/^\[|\]$/g, '');
    return h === 'localhost' || /^127\./.test(h) || /^10\./.test(h) || /^192\.168\./.test(h) || /^172\.(1[6-9]|2\d|3[01])\./.test(h) || h === '::1' || /\.local$/.test(h);
  } catch { return false; }
};
export function cliCommand(cfg = collectConfig()) {
  if (cfg.scenario) return 'brench run -f scenario.yaml   # multi-step scenarios need a config file: see examples/';
  const p = ['brench run', shq(cfg.url || 'https://api.example.com/health')];
  if (cfg.method && cfg.method !== 'GET') p.push('-m', cfg.method);
  Object.entries(cfg.headers || {}).forEach(([k, v]) => p.push('-H', shq(`${k}: ${v}`)));
  if (cfg.body) p.push('-b', shq(cfg.body));
  if (cfg.executor === 'constant-rate') {
    p.push('--rate', cfg.requestsPerSecond);
    if (cfg.maxInFlight) p.push('--max-in-flight', cfg.maxInFlight);
  } else {
    p.push('-c', cfg.workers);
    if (cfg.requestsPerSecond > 0) p.push('--executor', 'closed', '--rate', cfg.requestsPerSecond);
  }
  // The flag has no "default" value: 0 there means no limit (the API's -1).
  if (cfg.maxDialsPerSec === -1) p.push('--max-dials-per-sec', 0);
  else if (cfg.maxDialsPerSec > 0) p.push('--max-dials-per-sec', cfg.maxDialsPerSec);
  p.push('-d', `${cfg.durationSeconds}s`);
  if (cfg.warmupSeconds) p.push('--warmup', `${cfg.warmupSeconds}s`);
  if (cfg.rampUpSeconds) p.push('--ramp', `${cfg.rampUpSeconds}s`);
  if (cfg.timeoutSeconds && cfg.timeoutSeconds !== 10) p.push('--timeout', `${cfg.timeoutSeconds}s`);
  if (cfg.name) p.push('--name', shq(cfg.name));
  if (isPrivateHost(cfg.url)) p.push('--allow-private');
  return p.join(' ');
}

// ---------- onboarding tips: dismissible, remembered per browser ----------
const TIP_KEY = 'brench.tips.dismissed';
const dismissed = () => { try { return JSON.parse(localStorage.getItem(TIP_KEY) || '[]'); } catch { return []; } };
export function tipMarkup(id, body) {
  if (dismissed().includes(id)) return '';
  return html`<div class="tip no-print" data-tip="${id}" role="note">${icon('info')}<p>${body}</p><button class="btn btn-icon btn-ghost btn-sm" type="button" data-tip-close aria-label="Dismiss this tip">${icon('x')}</button></div>`;
}
document.addEventListener('click', (e) => {
  const b = e.target.closest('[data-tip-close]');
  if (!b) return;
  const tip = b.closest('[data-tip]');
  const list = dismissed(); list.push(tip.dataset.tip);
  try { localStorage.setItem(TIP_KEY, JSON.stringify([...new Set(list)])); } catch { /* private mode: dismissed for this page only */ }
  tip.remove();
});

// ---------- first-run panel ----------
export function renderEmpty(root) {
  const cfg = collectConfig();
  const hasUrl = /^https?:\/\//i.test(cfg.url || '');
  render(root, html`<section class="panel empty" aria-labelledby="empty-h">
    ${tipMarkup('keys', html`New here? Press <kbd>?</kbd> for keyboard shortcuts or <kbd>Ctrl</kbd> <kbd>K</kbd> for every command. Hints like this one go away for good when you close them.`)}
    <div class="empty-grid">
      <div class="stack" style="gap:var(--s-3)">
        <span class="label">No run yet</span>
        <h2 id="empty-h">Point brench at an endpoint you own and press Start.</h2>
        <p class="empty-lede">You will see every second of the run live, then a full report: what your users waited at p50, p99 and p99.9, where the time went, and whether a slow moment was hidden by the way load was generated.</p>
        <ol class="quick">
          <li><b>Enter a URL</b> <span class="at-wide">on the left</span><span class="at-narrow">in Target above</span>, or <button class="linkish" type="button" data-empty="curl">paste a curl command</button>.</li>
          <li><b>Pick a load model.</b> Fixed rate is how real users arrive; concurrency answers "how fast can N clients go".</li>
          <li><b>Press Start</b> (or <kbd>R</kbd>). Read the big <i>p99 users felt</i> number first, then the omission check under it.</li>
        </ol>
        <div class="row row-wrap">
          ${hasUrl ? html`<button class="btn btn-primary" type="button" data-empty="quick">${icon('play')}10-second check of ${cfg.url.replace(/^https?:\/\//, '').slice(0, 40)}</button>` : ''}
          <a class="btn" href="?fixture=report-v2">${icon('doc')}Open a sample report</a>
        </div>
      </div>
      <aside class="measures" aria-labelledby="meas-h">
        <h3 id="meas-h" class="label">What brench measures</h3>
        <dl>
          <div><dt>Latency percentiles</dt><dd>p50 to p99.9 and the true max, from an HDR histogram of every request.</dd></div>
          <div><dt>Second by second</dt><dd>Throughput, latency and failures for each one-second window, not running averages.</dd></div>
          <div><dt>Queueing users feel</dt><dd>Fixed-rate runs count time from when a request was due, so stalls show up.</dd></div>
          <div><dt>Where time went</dt><dd>DNS, connect, TLS, server wait and download, plus connection reuse.</dd></div>
        </dl>
      </aside>
    </div>
    <div class="cli-eq">
      <div class="row" style="justify-content:space-between"><span class="label">Same run from a terminal</span><button class="btn btn-sm" type="button" data-empty="copycli">Copy</button></div>
      <pre><code id="cliEq">${cliCommand(cfg)}</code></pre>
      <p class="hint">Updates as you edit the form. Header values are shown here because they are on your screen anyway; they are never written to reports.</p>
    </div>
  </section>`);
  root.querySelectorAll('[data-empty]').forEach((b) => b.addEventListener('click', () => {
    const act = b.dataset.empty;
    if (act === 'curl') $('curlBtn').click();
    else if (act === 'copycli') navigator.clipboard.writeText($('cliEq').textContent).then(() => toast('Command copied'), () => toast('Copy failed: your browser blocked clipboard access', true));
    else if (act === 'quick') {
      $('duration').value = 10; $('warmup').value = 2;
      if (executor() === 'constant-rate' && !(numVal('rate') > 0)) $('rate').value = 50;
      summarize();
      $('configForm').requestSubmit();
    }
  }));
}
// keep the empty state's CLI line and quick-check button in step with the form
function refreshEmpty() {
  const code = $('cliEq');
  if (!code) return;
  const panel = code.closest('.empty');
  const hasQuick = !!panel.querySelector('[data-empty="quick"]');
  const hasUrl = /^https?:\/\//i.test($('url').value.trim());
  if (hasQuick !== hasUrl) { renderEmpty(panel.parentElement); return; }
  code.textContent = cliCommand();
}

// ---------- small screens: collapse the form into one line once there are results ----------
function barText() {
  const sc = $('scenarioOn').checked;
  const url = $('url').value.trim().replace(/^https?:\/\//, '');
  const target = sc ? `${$('steps').children.length}-step ${scenarioMode()} scenario` : (url ? `${$('method').value} ${url}` : 'no target yet');
  const ex = executor();
  const load = ex === 'constant-rate' ? `Fixed rate ${fmtInt(numVal('rate'))}/s` : `Concurrency ${fmtInt(numVal('workers'))} workers`;
  return { target, load, dur: `${numVal('duration')} s` };
}
function syncBar() {
  const b = $('configBar');
  if (!b) return;
  const t = barText();
  b.querySelector('.cb-target').textContent = t.target;
  b.querySelector('.cb-load').textContent = `${t.load} · ${t.dur}`;
}
function initCollapse() {
  const form = $('configForm');
  const bar = document.createElement('div');
  bar.className = 'config-bar'; bar.id = 'configBar';
  render(bar, html`<div class="cb-sum"><span class="label">Run setup</span><span class="cb-target mono"></span><span class="cb-load mono"></span></div>
    <button class="btn btn-sm" type="button" aria-expanded="false" aria-controls="configScroll">Edit run</button>`);
  form.prepend(bar);
  form.querySelector('.config-scroll').id = 'configScroll';
  const btn = bar.querySelector('button');
  const setEditing = (on) => { form.classList.toggle('editing', on); btn.setAttribute('aria-expanded', String(on)); btn.textContent = on ? 'Hide setup' : 'Edit run'; };
  btn.addEventListener('click', () => { setEditing(!form.classList.contains('editing')); if (form.classList.contains('editing')) $('url').focus({ preventScroll: true }); });
  // results present (live run or report) => collapse; a fresh result always collapses again
  const main = $('main');
  let had = null;
  const check = () => {
    const has = !!main.querySelector('.rhead');
    if (has !== had || has) { if (has && had !== has) setEditing(false); form.classList.toggle('has-results', has); }
    had = has;
    syncBar();
  };
  new MutationObserver(check).observe(main, { childList: true });
  check();
}

// ---------- collect / apply ----------
export function collectConfig() {
  const ex = executor();
  const cfg = {
    name: $('name').value.trim() || undefined,
    url: $('url').value.trim(),
    method: $('method').value,
    headers: readKV($('headers')),
    body: $('body').value,
    executor: ex,
    durationSeconds: numVal('duration', 10),
    warmupSeconds: numVal('warmup', 0),
    rampUpSeconds: numVal('rampUp', 0),
    timeoutSeconds: numVal('timeout', 10),
  };
  if (ex === 'constant-rate') {
    cfg.requestsPerSecond = numVal('rate', 100);
    const mif = numVal('maxInFlight', 0);
    if (mif > 0) cfg.maxInFlight = mif;
    cfg.workers = mif > 0 ? mif : Math.min(1000, Math.max(10, cfg.requestsPerSecond));
  } else {
    cfg.workers = numVal('workers', 10);
    cfg.requestsPerSecond = numVal('throttle', 0);
  }
  const dials = dialsVal($('maxDialsPerSec'));
  if (Number.isInteger(dials) && dials !== 0) cfg.maxDialsPerSec = dials;
  const a = {};
  const map = { aP95: 'maxP95Ms', aP99: 'maxP99Ms', aP999: 'maxP999Ms', aAvg: 'maxAvgMs', aErr: 'maxErrorRate', aRps: 'minRps' };
  for (const [id, key] of Object.entries(map)) { const v = fltVal(id); if (v !== undefined) a[key] = v; }
  if (Object.keys(a).length) cfg.assertions = a;
  if ($('scenarioOn').checked) {
    const steps = readSteps();
    if (steps.length) {
      cfg.scenario = { mode: scenarioMode(), steps };
      if (!cfg.url) cfg.url = steps[0].url;
    }
  }
  return cfg;
}

export function applyConfig(cfg) {
  if (!cfg || typeof cfg !== 'object') return;
  $('name').value = cfg.name || '';
  if (cfg.url) $('url').value = cfg.url;
  if (cfg.method && METHODS.includes(String(cfg.method).toUpperCase())) $('method').value = String(cfg.method).toUpperCase();
  if (cfg.headers) { $('headers').replaceChildren(); Object.entries(cfg.headers).forEach(([k, v]) => kvRow($('headers'), k, v)); }
  if (cfg.body !== undefined) $('body').value = cfg.body || '';
  // profiles saved before v2 have no executor: their rate was a closed-model throttle
  const ex = cfg.executor || 'closed';
  document.querySelector(`input[name="executor"][value="${ex === 'closed' ? 'closed' : 'constant-rate'}"]`).checked = true;
  if (ex === 'constant-rate') {
    if (cfg.requestsPerSecond) $('rate').value = cfg.requestsPerSecond;
    $('maxInFlight').value = cfg.maxInFlight || '';
  } else {
    if (cfg.workers) $('workers').value = cfg.workers;
    $('throttle').value = cfg.requestsPerSecond || 0;
  }
  if (cfg.durationSeconds) $('duration').value = cfg.durationSeconds;
  $('warmup').value = cfg.warmupSeconds || 0;
  $('rampUp').value = cfg.rampUpSeconds || 0;
  if (cfg.timeoutSeconds) $('timeout').value = cfg.timeoutSeconds;
  $('maxDialsPerSec').value = cfg.maxDialsPerSec ? cfg.maxDialsPerSec : '';
  if (cfg.maxDialsPerSec) $('advancedSect').open = true;
  const a = cfg.assertions || {};
  $('aP95').value = a.maxP95Ms ?? ''; $('aP99').value = a.maxP99Ms ?? ''; $('aP999').value = a.maxP999Ms ?? '';
  $('aAvg').value = a.maxAvgMs ?? ''; $('aErr').value = a.maxErrorRate ?? ''; $('aRps').value = a.minRps ?? '';
  $('steps').replaceChildren();
  const sc = cfg.scenario;
  $('scenarioOn').checked = !!(sc && sc.steps && sc.steps.length);
  if ($('scenarioOn').checked) {
    document.querySelector(`input[name="scMode"][value="${sc.mode === 'sequence' ? 'sequence' : 'weighted'}"]`).checked = true;
    sc.steps.forEach((s) => stepCard(s));
    $('scenarioSect').open = true;
  }
  syncMode();
}

export function validate(cfg) {
  const scenario = cfg.scenario;
  if ($('scenarioOn').checked && !scenario) return 'Add at least one step with a URL, or turn the scenario off.';
  const urls = scenario ? scenario.steps.map((s) => s.url) : [cfg.url];
  if (!urls[0]) { $('url').setAttribute('aria-invalid', 'true'); return 'Enter the URL to test.'; }
  for (const u of urls) if (!/^https?:\/\//i.test(u)) return `URLs must start with http:// or https:// (got "${u.slice(0, 60)}").`;
  $('url').removeAttribute('aria-invalid');
  if (cfg.executor === 'constant-rate' && !(cfg.requestsPerSecond > 0)) return 'Fixed rate needs a rate above 0.';
  const dialsMsg = dialsError($('maxDialsPerSec'));
  if (dialsMsg) { $('advancedSect').open = true; $('maxDialsPerSec').focus(); return dialsMsg; }
  return '';
}

// ---------- connection pacing (maxDialsPerSec) ----------
// Same rule as the API (loadtest.ValidateConfig): 0 = default pacing,
// -1 = no limit, > 0 = new connections per second. Empty means 0.
export function dialsVal(input) {
  const s = input.value.trim();
  return s === '' ? 0 : Number(s);
}
// clearDialsIfValid drops the error mark as soon as the value is fixed; a
// bad value is only marked on submit, not while it is being typed.
export function clearDialsIfValid(input) {
  const v = dialsVal(input);
  if (!(input.validity && input.validity.badInput) && Number.isInteger(v) && v >= -1) input.removeAttribute('aria-invalid');
}
export function dialsError(input) {
  const v = dialsVal(input);
  const ok = !(input.validity && input.validity.badInput) && Number.isInteger(v) && v >= -1;
  if (ok) { input.removeAttribute('aria-invalid'); return ''; }
  input.setAttribute('aria-invalid', 'true');
  return 'New connections per second must be a whole number: 0 for the default pacing, -1 for no limit, or a positive limit.';
}

export function setRunning(running) {
  document.querySelectorAll('#configForm .config-scroll input, #configForm .config-scroll select, #configForm .config-scroll textarea, #configForm .config-scroll button')
    .forEach((e) => { e.disabled = running; });
  $('startBtn').hidden = running;
  $('stopBtn').hidden = !running;
}

// ---------- curl ----------
function tokenize(cmd) {
  const out = []; let cur = '', q = null, has = false;
  cmd = cmd.replace(/\\\r?\n/g, ' ');
  for (let i = 0; i < cmd.length; i++) {
    const ch = cmd[i];
    if (q) { if (ch === q) q = null; else if (ch === '\\' && q === '"' && i + 1 < cmd.length) cur += cmd[++i]; else cur += ch; continue; }
    if (ch === '"' || ch === "'") { q = ch; has = true; continue; }
    if (/\s/.test(ch)) { if (cur || has) { out.push(cur); cur = ''; has = false; } continue; }
    if (ch === '\\' && i + 1 < cmd.length) { cur += cmd[++i]; continue; }
    cur += ch;
  }
  if (cur || has) out.push(cur);
  return out;
}
export function parseCurl(cmd) {
  const t = tokenize(cmd.trim());
  if (!t.length || t[0] !== 'curl') throw new Error('it should start with "curl"');
  let url = '', method = '', body = ''; const headers = {};
  for (let i = 1; i < t.length; i++) {
    const a = t[i];
    if (a === '-X' || a === '--request') method = (t[++i] || '').toUpperCase();
    else if (a === '-H' || a === '--header') { const h = t[++i] || ''; const k = h.indexOf(':'); if (k > 0) headers[h.slice(0, k).trim()] = h.slice(k + 1).trim(); }
    else if (['-d', '--data', '--data-raw', '--data-binary', '--json'].includes(a)) { body = t[++i] || ''; if (a === '--json') headers['Content-Type'] = headers['Content-Type'] || 'application/json'; }
    else if (a === '--url') url = t[++i] || '';
    else if (/^https?:\/\//i.test(a)) url = a;
  }
  if (!url) throw new Error('no http(s) URL found');
  if (!method) method = body ? 'POST' : 'GET';
  return { url, method, headers, body };
}

// ---------- profiles & share ----------
function localProfiles() { try { return JSON.parse(localStorage.getItem('profiles') || '[]'); } catch { return []; } }
async function refreshProfiles() {
  const map = {};
  localProfiles().forEach((p) => { map[p.name] = p; });
  try { const r = await fetch('/api/profiles'); if (r.ok) { const d = await r.json(); (d.profiles || []).forEach((p) => { map[p.name] = p; }); } } catch { /* offline is fine */ }
  const sel = $('profileSelect');
  render(sel, html`<option value="">${Object.keys(map).length ? 'Saved profiles' : 'No saved profiles yet'}</option>${Object.keys(map).sort().map((n) => html`<option value="${n}">${n}</option>`)}`);
  sel._map = map;
}

export function initConfig({ onSubmit, onStop }) {
  kvRow($('headers'), 'Content-Type', 'application/json');
  $('addHeader').addEventListener('click', () => kvRow($('headers')).querySelector('input').focus());
  $('addStep').addEventListener('click', () => { stepCard().querySelector('.s-name').focus(); syncMode(); });
  document.querySelectorAll('input[name="executor"], input[name="scMode"], #scenarioOn').forEach((e) => e.addEventListener('change', () => {
    if (e.id === 'scenarioOn' && e.checked && !$('steps').children.length) {
      stepCard({ name: 'login', method: 'POST', url: '', extract: { token: 'data.token' } });
      stepCard({ name: 'fetch profile', method: 'GET', url: '' });
    }
    syncMode();
  }));
  $('configForm').addEventListener('input', summarize);
  $('configForm').addEventListener('change', summarize);
  $('configForm').addEventListener('submit', (e) => { e.preventDefault(); onSubmit(); });
  $('stopBtn').addEventListener('click', onStop);

  // curl dialog
  const dlg = $('curlDialog');
  $('curlBtn').addEventListener('click', () => { dlg.showModal(); $('curlInput').focus(); });
  $('curlParse').addEventListener('click', () => {
    try {
      const c = parseCurl($('curlInput').value);
      $('url').value = c.url; $('method').value = METHODS.includes(c.method) ? c.method : 'GET'; $('body').value = c.body;
      if (Object.keys(c.headers).length) { $('headers').replaceChildren(); Object.entries(c.headers).forEach(([k, v]) => kvRow($('headers'), k, v)); }
      $('scenarioOn').checked = false; syncMode();
      dlg.close(); toast('Form filled from curl');
    } catch (err) { toast(`Could not read that curl command: ${err.message}`, true); }
  });

  // profiles
  $('saveProfile').addEventListener('click', async () => {
    const name = $('profileName').value.trim();
    if (!name) { toast('Give the profile a name first', true); $('profileName').focus(); return; }
    const config = collectConfig();
    const list = localProfiles().filter((p) => p.name !== name); list.push({ name, config });
    try { localStorage.setItem('profiles', JSON.stringify(list)); } catch { /* storage full or blocked */ }
    try { await fetch('/api/profiles', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ name, config }) }); } catch { /* kept locally */ }
    toast(`Saved profile "${name}"`);
    refreshProfiles();
  });
  $('loadProfile').addEventListener('click', () => {
    const sel = $('profileSelect'); const p = sel._map && sel._map[sel.value];
    if (!p) { toast('Pick a saved profile first', true); return; }
    applyConfig(p.config); toast(`Loaded "${p.name}"`);
  });
  $('shareConfig').addEventListener('click', () => {
    const b64 = btoa(unescape(encodeURIComponent(JSON.stringify(collectConfig()))));
    const url = `${location.origin}${location.pathname}?config=${encodeURIComponent(b64)}`;
    navigator.clipboard.writeText(url).then(() => toast('Config link copied'), () => toast('Copy failed: your browser blocked clipboard access', true));
  });
  try {
    const q = new URLSearchParams(location.search).get('config');
    if (q) { applyConfig(JSON.parse(decodeURIComponent(escape(atob(q))))); toast('Loaded config from the link'); }
  } catch { toast('The config link could not be read', true); }
  refreshProfiles();
  initCollapse();
  syncMode();
}
