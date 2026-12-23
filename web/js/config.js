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
  return '';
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
  syncMode();
}
