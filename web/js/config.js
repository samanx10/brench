// Config panel: speaks TestConfig v2 (executor, warmup, maxInFlight, scenario mode,
// per-step extract and think time), plus curl import, profiles and share links.
import { $, html, render, trusted, icon, toast, fmtInt, download, copyWithFeedback } from './util.js';
import { MODE_EXPLAIN, SCENARIO_EXPLAIN } from './hints.js';
import { initHelp } from './help.js';
import { capabilities, refreshCapabilities } from './share.js';
import { localMarkup, wireLocal, localNote, isPrivateHost, privateFlag } from './local.js';

export { isPrivateHost };
import { deleteWithUndo, named, RESTORED } from './undo.js';
import { parseDataRows, dataRowsText, parseChecks, checkLine, checkText } from './datachecks.js';
import { wsFieldsMarkup, grpcFieldsMarkup, wireProto, showProto, readProto, applyProto, protoError, markInvalid, protoCli, wsUrlError, grpcTargetError, protoOf } from './proto.js';

const METHODS = ['GET', 'POST', 'PUT', 'PATCH', 'DELETE', 'HEAD', 'OPTIONS'];
const numVal = (id, def = 0) => { const v = parseInt($(id).value, 10); return Number.isFinite(v) ? v : def; };
const fltVal = (id) => { const s = $(id).value.trim(); if (s === '') return undefined; const v = parseFloat(s); return Number.isFinite(v) ? v : undefined; };
/** The in-flight cap brench picks when the field is empty: the rate, between 10 and 1,000. */
export const autoInFlight = (rate) => Math.min(1000, Math.max(10, rate || 0));
const GATE_MAP = { aP95: 'maxP95Ms', aP99: 'maxP99Ms', aP999: 'maxP999Ms', aAvg: 'maxAvgMs', aErr: 'maxErrorRate', aRps: 'minRps', aSucc: 'minSuccessRate' };
const GATE_IDS = [...Object.keys(GATE_MAP), 'aStatus'];
/** "200, 201 204" -> { codes: [200, 201, 204] }; the first bad token in bad. */
export function parseStatusList(text) {
  const codes = [];
  for (const tok of String(text || '').split(/[\s,;]+/).filter(Boolean)) {
    const n = Number(tok);
    if (!/^\d{3}$/.test(tok) || n < 100 || n > 599) return { codes, bad: tok };
    if (!codes.includes(n)) codes.push(n);
  }
  return { codes, bad: '' };
}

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
    <div class="field" data-help="stepHeaders"><span>Step headers <span class="muted">(optional)</span></span>
      <div class="s-headers stack" style="gap:4px"></div>
      <div><button class="btn btn-sm s-addh" type="button">${icon('plus')}Add header</button></div>
    </div>
    <div class="field" data-help="extract"><span>Extract from the response</span>
      <div class="extract-list"></div>
      <div><button class="btn btn-sm s-addx" type="button">${icon('plus')}Add variable</button></div>
      <span class="hint">Variable name and where to find it: a JSON path (<code>data.token</code>), <code>header:Location</code>, <code>cookie:session</code> or <code>regex:id=(\\d+)</code>. Use it later as <code>{{.Vars.token}}</code>.</span>
    </div>`);
  const hl = el.querySelector('.s-headers');
  Object.entries(data.headers || {}).forEach(([k, v]) => kvRow(hl, k, v));
  el.querySelector('.s-addh').addEventListener('click', () => kvRow(hl).querySelector('input').focus());
  const xl = el.querySelector('.extract-list');
  const ex = { ...(data.extract || {}) };
  if (data.extractor && !Object.keys(ex).length) ex.prev = String(data.extractor).replace(/^\./, '');
  Object.entries(ex).forEach(([k, v]) => kvRow(xl, k, v, ['Variable', 'JSON path'], 'x'));
  el.querySelector('.s-addx').addEventListener('click', () => kvRow(xl, '', '', ['Variable', 'JSON path'], 'x').querySelector('input').focus());
  el.querySelector('.s-del').addEventListener('click', () => { el.remove(); renumber(); summarize(); });
  el.addEventListener('input', summarize);
  $('steps').appendChild(el);
  renumber();
  initHelp(el);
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
    const hs = readKV(el.querySelector('.s-headers'));
    if (Object.keys(hs).length) s.headers = hs;
    return s;
  }).filter((s) => s.url);
}

// ---------- mode ----------
export function executor() { return document.querySelector('input[name="executor"]:checked').value; }
export function protocol() { const r = document.querySelector('input[name="protocol"]:checked'); return r ? r.value : 'http'; }
const PROTO_EXPLAIN = {
  http: 'One HTTP request per iteration.',
  websocket: 'WebSocket load: echo round trips, connection handshakes, or a subscribed feed. Headers go on the upgrade request.',
  grpc: 'gRPC calls to one method: unary, or server, client or bidi streaming. Message types come from server reflection; headers are sent as metadata.',
};
const URL_PH = { http: 'https://api.example.com/health', websocket: 'wss://example.com/socket', grpc: 'api.example.com:443' };
let lastProto = 'http';
// ws echo with a fixed rate can set the rate per connection instead
function perConn() {
  if (protocol() !== 'websocket' || $('rWsMode').value !== 'echo' || executor() !== 'constant-rate') return 0;
  const v = parseInt($('wsPerConn').value, 10);
  return v > 0 ? v : 0;
}
const perConnConns = () => numVal('maxInFlight', 0) || 10;
function syncProto() {
  const pr = protocol();
  const http = pr === 'http';
  $('methodField').hidden = !http;
  $('targetRow').classList.toggle('no-method', !http);
  $('bodyField').hidden = !http;
  $('scenarioSect').hidden = !http;
  $('urlLbl').textContent = pr === 'grpc' ? 'Target (host:port)' : 'URL';
  $('url').type = pr === 'grpc' ? 'text' : 'url';
  $('url').placeholder = URL_PH[pr];
  $('hdrLbl').textContent = pr === 'grpc' ? 'Metadata' : pr === 'websocket' ? 'Headers (on the upgrade request)' : 'Headers';
  $('protoExplain').textContent = PROTO_EXPLAIN[pr];
  const unit = protoOf({ protocol: pr, websocket: { mode: $('rWsMode').value } }).rate;
  $('rateLbl').textContent = `Rate (${unit})`;
  $('throttleLbl').textContent = `Throttle (${unit})`;
  showProto(document, 'r', pr);
  // a URL typed for one protocol is no use for another: swap the scheme when it is obvious
  const u = $('url').value.trim();
  if (pr !== lastProto && u) {
    if (pr === 'websocket' && /^https?:\/\//i.test(u)) $('url').value = u.replace(/^http/i, 'ws');
    else if (pr === 'http' && /^wss?:\/\//i.test(u)) $('url').value = u.replace(/^ws/i, 'http');
  }
  // the default JSON content type means nothing to WebSocket or gRPC
  if (pr !== lastProto && pr !== 'http') {
    const rows = [...$('headers').querySelectorAll(':scope > .kv-row')];
    rows.forEach((r) => { const [a, b] = r.querySelectorAll('input'); if (/^content-type$/i.test(a.value.trim()) && b.value.trim() === 'application/json') r.remove(); });
  }
  lastProto = pr;
  // subscribe: the server sets the pace, so no rate (the API refuses one)
  const sub = pr === 'websocket' && $('rWsMode').value === 'subscribe';
  const fixed = document.querySelector('input[name="executor"][value="constant-rate"]');
  fixed.disabled = sub;
  fixed.closest('label').title = sub ? 'Subscribe mode has no rate: the server sets the pace' : '';
  if (sub && fixed.checked) { document.querySelector('input[name="executor"][value="closed"]').checked = true; $('throttle').value = 0; }
  $('throttle').closest('label').hidden = sub;
  const ex = executor();
  $('wsPerConnF').hidden = !(pr === 'websocket' && $('rWsMode').value === 'echo' && ex === 'constant-rate');
  const pc = perConn();
  $('rate').disabled = pc > 0;
  if (pc > 0) $('rate').value = pc * perConnConns();
}
function syncMode() {
  syncProto();
  const ex = executor();
  render($('modeExplain'), trusted(MODE_EXPLAIN[ex]));
  $('rateFields').hidden = ex !== 'constant-rate';
  $('stagesF').hidden = ex !== 'constant-rate';
  $('closedFields').hidden = ex !== 'closed';
  $('arrivalFields').hidden = ex !== 'constant-rate' || protocol() !== 'http';
  $('burstF').hidden = $('arrival').value !== 'burst';
  $('traceUrlF').hidden = !$('trace').checked || protocol() !== 'http';
  $('trace').closest('label').hidden = protocol() !== 'http';
  $('rampHint').textContent = ex === 'constant-rate' ? 'Rate climbs from 0 to target.' : 'Workers start gradually.';
  const on = $('scenarioOn').checked && protocol() === 'http';
  $('scenarioBody').hidden = !on;
  const mode = scenarioMode();
  render($('scModeExplain'), trusted(SCENARIO_EXPLAIN[mode]));
  document.querySelectorAll('.s-weight-f').forEach((f) => { f.hidden = mode !== 'weighted'; });
  document.querySelectorAll('.s-think-f').forEach((f) => { f.hidden = mode !== 'sequence'; });
  summarize();
}

// Stop after N (brench run -n): a WebSocket subscribe run has nothing to
// count. At a fixed rate the schedule sets the duration; in a closed loop
// the duration is the most the run may last.
const countable = () => !(protocol() === 'websocket' && $('rWsMode').value === 'subscribe');
function countVal() {
  const n = countable() ? numVal('requests', 0) : 0;
  return Number.isInteger(n) && n > 0 ? n : 0;
}
function syncCount() {
  $('requests').closest('label').hidden = !countable();
  const n = countVal();
  const seq = $('scenarioOn').checked && protocol() === 'http' && scenarioMode() === 'sequence';
  $('requestsHint').textContent = seq ? 'Iterations, then stop.' : 'Requests, then stop.';
  const staged = executor() === 'constant-rate' && parseStages($('stages').value).stages.length > 0;
  $('durationHint').textContent = !n || staged ? 'Measured window.' : executor() === 'constant-rate' ? 'Set by Stop after at this rate.' : 'At most this long.';
}

function targetText() {
  const url = $('url').value.trim();
  const pr = protocol();
  if (pr === 'websocket') return url ? `WS ${$('rWsMode').value} ${url.replace(/^wss?:\/\//, '')}` : '';
  if (pr === 'grpc') return url ? `gRPC ${url}${$('rGrpcMethod').value.trim() ? ` ${$('rGrpcMethod').value.trim().split('/').pop()}` : ''}` : '';
  if ($('scenarioOn').checked) return 'scenario';
  return url ? `${$('method').value} ${url.replace(/^https?:\/\//, '')}` : '';
}
function summarize() {
  syncCount();
  const sc = $('scenarioOn').checked && protocol() === 'http';
  $('sumTarget').textContent = targetText();
  const ex = executor();
  if (perConn()) $('rate').value = perConn() * perConnConns();
  const stg = ex === 'constant-rate' ? parseStages($('stages').value).stages : [];
  $('sumLoad').textContent = stg.length
    ? `${stg.length} stage${stg.length === 1 ? '' : 's'} · peak ${fmtInt(Math.max(...stg.map((x) => x.rate)))}/s · ${stg.reduce((n, x) => n + x.durationSeconds, 0)}s`
    : ex === 'constant-rate'
    ? `${fmtInt(numVal('rate'))}/s · ${countVal() ? `${fmtInt(countVal())} then stop` : `${numVal('duration')}s`}`
    : `${fmtInt(numVal('workers'))} workers · ${countVal() ? `${fmtInt(countVal())} then stop` : `${numVal('duration')}s`}`;
  const n = $('steps').children.length;
  $('sumScenario').textContent = sc ? `${scenarioMode()} · ${n} step${n === 1 ? '' : 's'}` : 'off';
  const gates = GATE_IDS.filter((id) => $(id).value.trim() !== '').length + ($('slo').value.trim() ? 1 : 0);
  const unit = protoOf({ protocol: protocol(), websocket: { mode: $('rWsMode').value } }).rate;
  $('aRpsLbl').textContent = `Min ${unit}`;
  $('aStatusF').hidden = protocol() !== 'http';
  const nProf = Object.keys(($('profileSelect') || {})._map || {}).length;
  $('sumProfiles').textContent = nProf ? `${nProf} saved` : '';
  $('sumAssert').textContent = gates ? `${gates} set` : 'none';
  const dr = parseDataRows($('dataRows').value);
  $('sumData').textContent = dr.error ? 'check' : dr.rows.length ? `${fmtInt(dr.rows.length)} row${dr.rows.length === 1 ? '' : 's'} · ${$('dataMode').value || 'sequential'}` : 'none';
  if (!dr.error && dr.rows.length) $('dataInfo').textContent = `${fmtInt(dr.rows.length)} row${dr.rows.length === 1 ? '' : 's'}, columns ${dr.columns.join(', ')}: use {{.Data.${dr.columns[0]}}}. Values are never stored in history.`;
  const ck = parseChecks($('checks').value);
  $('sumChecks').textContent = ck.error ? 'check' : ck.checks.length ? `${ck.checks.length} set` : 'none';
  const dials = dialsVal($('maxDialsPerSec'));
  clearDialsIfValid($('maxDialsPerSec'));
  const dialsText = dials === 0 ? '' : dials === -1 ? 'no connection pacing' : Number.isInteger(dials) && dials > 0 ? `${fmtInt(dials)} new conns/s` : 'check';
  syncClientForm();
  const arr = arrivalVal();
  const traceText = protocol() === 'http' && $('trace').checked ? 'trace context' : '';
  const adv = [arr && executor() === 'constant-rate' && protocol() === 'http' ? `${arr} arrivals` : '', traceText, dialsText, ...clientSummary(clientOptions(readClientForm(), protocol()))].filter(Boolean);
  $('sumAdvanced').textContent = adv.length ? adv.join(' · ') : 'defaults';
  syncBar();
  refreshEmpty();
  $('maxInFlight').placeholder = `auto: ${fmtInt(autoInFlight(numVal('rate', 0)))}`;
  scheduleDraft();
}

// ---------- Content-Type follows the body ----------
// A fresh form has no headers: a GET sends none (S16 W4). Typing a JSON body adds
// Content-Type: application/json once, marked as automatic; clearing the body takes
// that row away again unless you edited it. Other bodies (CSV, form data, text)
// get no guess: add the header that fits.
const looksJson = (b) => /^\s*[[{]/.test(b || '');
function syncContentType() {
  const body = $('body').value;
  const rows = [...$('headers').querySelectorAll(':scope > .kv-row')];
  const ct = rows.find((r) => /^content-type$/i.test(r.querySelector('input').value.trim()));
  if (!ct && looksJson(body)) {
    const row = kvRow($('headers'), 'Content-Type', 'application/json');
    row.dataset.auto = 'application/json';
  } else if (ct && ct.dataset.auto && !body.trim() && ct.querySelectorAll('input')[1].value.trim() === ct.dataset.auto) {
    ct.remove();
  }
}

// ---------- the form lives in the address (deep link) and survives a reload ----------
// The address gets ?config= (the same format as "Copy config link") with secrets
// left out: Authorization, Cookie and other credential headers, URL logins, test
// data rows and an inline CA. The whole form, secrets included, is kept for this
// tab only (sessionStorage) and comes back on reload when the address still matches.
const DRAFT_KEY = 'brench.draft';
const SECRET_HEADER = /^(authorization|proxy-authorization|cookie|x-api-key|api-key|apikey)$|token|secret|passw|session|signature|credential|[-_]key$/i;
const SECRET_QUERY = /^(access_token|token|api_?key|key|secret|password|passwd|sig|signature|auth|session)$/i;
const hideUrl = (u) => {
  if (!u) return u;
  let out = String(u).replace(/^([a-z][a-z0-9+.-]*:\/\/)[^/@?#]+@/i, '$1redacted@');
  out = out.replace(/([?&])([^=&#]+)=([^&#]*)/g, (m, sep, k, v) => (SECRET_QUERY.test(decodeURIComponent(k)) && v ? `${sep}${k}=redacted` : m));
  return out;
};
const hideHeaders = (h) => (h ? Object.fromEntries(Object.entries(h).map(([k, v]) => [k, SECRET_HEADER.test(k) && v ? '[redacted]' : v])) : h);
/** linkableConfig(cfg): a copy fit for an address bar or a link, with secrets marked "[redacted]" / "redacted". */
export function linkableConfig(cfg) {
  const out = JSON.parse(JSON.stringify(cfg));
  out.headers = hideHeaders(out.headers);
  out.url = hideUrl(out.url);
  if (out.data) delete out.data;
  if (out.tls && out.tls.caPem) { delete out.tls.caPem; if (!Object.keys(out.tls).length) delete out.tls; }
  if (out.connection && out.connection.proxy) out.connection.proxy = hideUrl(/:\/\//.test(out.connection.proxy) ? out.connection.proxy : `http://${out.connection.proxy}`);
  if (out.scenario && Array.isArray(out.scenario.steps)) out.scenario.steps = out.scenario.steps.map((st) => ({ ...st, headers: hideHeaders(st.headers), url: hideUrl(st.url) }));
  return out;
}
export const encodeConfig = (cfg) => btoa(unescape(encodeURIComponent(JSON.stringify(cfg))));
const MAX_URL_CONFIG = 6000; // characters of base64; a bigger form (a long body) stays out of the address
let baseline = null; // the untouched form, set by initConfig: no ?config while the form equals it
let draftTimer = 0;
let draftPaused = false; // while the page itself fills the form from a link or a draft
function scheduleDraft() {
  if (baseline === null || draftPaused) return;
  clearTimeout(draftTimer);
  draftTimer = setTimeout(saveDraft, 300);
}
function saveDraft() {
  const params = new URLSearchParams(location.search);
  if (params.has('fixture')) return; // sample data never rewrites the address
  const cfg = collectConfig();
  const full = JSON.stringify(cfg);
  if (full === baseline) params.delete('config');
  else {
    const enc = encodeConfig(linkableConfig(cfg));
    if (enc.length <= MAX_URL_CONFIG) params.set('config', enc); else params.delete('config');
  }
  const q = params.toString();
  const search = q ? `?${q}` : '';
  if (search !== location.search) history.replaceState(history.state, '', `${location.pathname}${search}${location.hash}`);
  try {
    if (full === baseline) sessionStorage.removeItem(DRAFT_KEY);
    else sessionStorage.setItem(DRAFT_KEY, JSON.stringify({ config: params.get('config') || '', cfg }));
  } catch { /* storage off or full: the address still has the setup */ }
}

// ---------- CLI equivalent of the form ----------
const shq = (v) => (/^[A-Za-z0-9_./:=@%+,-]+$/.test(v) ? v : `'${String(v).replace(/'/g, `'\\''`)}'`);
// ---------- stages: "30s:100,1m:100,30s:0" <-> [{ durationSeconds, rate }] ----------
// The same syntax as brench run --stages: each stage moves the rate linearly
// from the previous stage's rate (0 first) to its own over its duration.
const STAGE_DUR = /^(?:(\d+)h)?(?:(\d+)m)?(?:(\d+)s?)?$/;
export function parseStages(text) {
  const t = String(text || '').trim();
  if (!t) return { stages: [] };
  const stages = [];
  for (const part of t.split(',').map((x) => x.trim()).filter(Boolean)) {
    const [d, r, extra] = part.split(':').map((x) => x.trim());
    const m = STAGE_DUR.exec(d || '');
    const sec = m ? (+(m[1] || 0)) * 3600 + (+(m[2] || 0)) * 60 + (+(m[3] || 0)) : 0;
    if (extra !== undefined || !m || !d || sec < 1 || !/^\d+$/.test(r || '')) return { stages: [], error: `"${part.slice(0, 40)}" is not a stage: write DURATION:RATE, for example 30s:100 (stages are separated by commas).` };
    stages.push({ durationSeconds: sec, rate: Number(r) });
  }
  if (stages.length > 50) return { stages: [], error: `${stages.length} stages: at most 50.` };
  if (!stages.some((x) => x.rate > 0)) return { stages: [], error: 'Every stage has rate 0: nothing would be sent.' };
  return { stages };
}
export const stagesText = (stages) => (Array.isArray(stages) ? stages.map((x) => `${x.durationSeconds}s:${x.rate}`).join(',') : '');

// ---------- gates as --slo ----------
// brench run has no gate flags, but every gate except "allowed status codes"
// is an slo check with the same meaning (a gate fails when the value passes
// its limit, so the check is <= or >=).
const GATE_SLO = { maxP95Ms: ['p95', '<=', 'ms'], maxP99Ms: ['p99', '<=', 'ms'], maxP999Ms: ['p999', '<=', 'ms'], maxAvgMs: ['avg', '<=', 'ms'],
  maxErrorRate: ['error-rate', '<=', '%'], minRps: ['rps', '>=', ''], minSuccessRate: ['success-rate', '>=', '%'] };
export function gatesAsSlo(a) {
  if (!a) return '';
  const out = [];
  for (const [k, v] of Object.entries(a)) {
    if (v === undefined || v === null) continue;
    const g = GATE_SLO[k];
    if (!g) return null; // requireStatus and anything newer: only a config file says it
    out.push(`${g[0]}${g[1]}${v}${g[2]}`);
  }
  return out.join(',');
}
// Scenarios, and gates with no slo form, have no flags on brench run: such a
// setup runs from a config file (the JSON the form sends), and the command says so.
const checksWithoutFlag = (cfg) => Array.isArray(cfg.check) && cfg.check.some((c) => !checkLine(c));
export const needsFile = (cfg) => !!(cfg && (cfg.scenario || (cfg.assertions && gatesAsSlo(cfg.assertions) === null) || (cfg.tls && cfg.tls.caPem) || cfg.data || checksWithoutFlag(cfg)));
export const CONFIG_FILE = 'brench.json';
/** The setup as a config file for brench run -f: exactly the fields the API takes. */
export function configFileText(cfg = collectConfig()) {
  return `${JSON.stringify(cfg, (k, v) => (v === undefined || v === '' && k === 'body' ? undefined : v), 2)}\n`;
}
export function cliCommand(cfg = collectConfig(), { fromForm = true } = {}) {
  const urls = cfg.scenario ? cfg.scenario.steps.map((s) => s.url) : [cfg.url];
  if (needsFile(cfg)) {
    const why = cfg.scenario && cfg.assertions ? 'scenario and gates' : cfg.scenario ? 'multi-step scenario' : cfg.data ? 'inline test data (or save the rows as a CSV file and add --data FILE)' : checksWithoutFlag(cfg) ? 'checks with no --check form' : cfg.tls && cfg.tls.caPem && !cfg.assertions ? 'inline CA certificate' : 'allowed status codes';
    return `brench run -f ${CONFIG_FILE}${privateFlag(urls) ? ` ${privateFlag(urls)}` : ''}   # ${why}: save the setup with "Download config file"`;
  }
  const pc = fromForm ? perConn() : 0;
  const proto = cfg.protocol === 'websocket' || cfg.protocol === 'grpc';
  const p = proto ? protoCli(cfg) : ['brench run', shq(cfg.url || 'https://api.example.com/health')];
  if (!proto && cfg.method && cfg.method !== 'GET') p.push('-m', cfg.method);
  Object.entries(cfg.headers || {}).forEach(([k, v]) => p.push('-H', shq(`${k}: ${v}`)));
  if (!proto && cfg.body) p.push('-b', shq(cfg.body));
  const staged = Array.isArray(cfg.stages) && cfg.stages.length > 0;
  if (cfg.protocol === 'websocket' && pc) {
    p.push('--rate-per-conn', pc, '--max-in-flight', cfg.maxInFlight);
  } else if (staged) {
    p.push('--stages', stagesText(cfg.stages));
    if (cfg.maxInFlight) p.push('--max-in-flight', cfg.maxInFlight);
  } else if (cfg.executor === 'constant-rate') {
    p.push('--rate', cfg.requestsPerSecond);
    if (cfg.maxInFlight) p.push('--max-in-flight', cfg.maxInFlight);
  } else {
    p.push('-c', cfg.workers);
    if (cfg.requestsPerSecond > 0) p.push('--executor', 'closed', '--rate', cfg.requestsPerSecond);
  }
  // The flag has no "default" value: 0 there means no limit (the API's -1).
  if (cfg.maxDialsPerSec === -1) p.push('--max-dials-per-sec', 0);
  else if (cfg.maxDialsPerSec > 0) p.push('--max-dials-per-sec', cfg.maxDialsPerSec);
  // -n N (a stored -n run keeps it in requests): at a fixed rate brench works
  // out the length, and a closed loop's stored length is only the safety cap.
  const n = cfg.requests > 0 ? cfg.requests : 0;
  if (n) p.push('-n', n);
  if (!staged && !(n && (cfg.executor === 'constant-rate' || cfg.durationSeconds >= 3600))) p.push('-d', `${cfg.durationSeconds}s`);
  if (cfg.warmupSeconds && !staged) p.push('--warmup', `${cfg.warmupSeconds}s`);
  if (cfg.rampUpSeconds && !staged) p.push('--ramp', `${cfg.rampUpSeconds}s`);
  if (cfg.timeoutSeconds && cfg.timeoutSeconds !== 10) p.push('--timeout', `${cfg.timeoutSeconds}s`);
  if (cfg.arrival && cfg.arrival !== 'uniform' && cfg.executor === 'constant-rate') p.push('--arrival', shq(cfg.arrival));
  if (cfg.traceUrl) p.push('--trace-url', shq(cfg.traceUrl));
  else if (cfg.trace) p.push('--trace');
  p.push(...clientCli(cfg));
  if (cfg.name) p.push('--name', shq(cfg.name));
  const slo = [cfg.slo, gatesAsSlo(cfg.assertions)].filter(Boolean).join(',');
  (cfg.check || []).forEach((c) => p.push('--check', shq(checkLine(c))));
  if (slo) p.push('--slo', shq(slo));
  if (slo && cfg.abortOnFail) p.push(...(cfg.abortAfterSeconds ? ['--abort-after', `${cfg.abortAfterSeconds}s`] : ['--abort-on-fail']));
  const proxy = cfg.connection && cfg.connection.proxy;
  const pf = privateFlag([...urls, ...(proxy ? [/:\/\//.test(proxy) ? proxy : `http://${proxy}`] : [])]);
  if (pf) p.push(pf);
  return p.join(' ');
}

// ---------- TLS & connection (Advanced) ----------
// The subset of tls, http and connection the API takes from the form
// (loadtest.CheckRemoteConfig): no file paths, and a proxy only as a URL
// (the server's proxy guard keeps the private-address rule). HTTP-only
// options are left out for WebSocket and gRPC runs.
const H1 = ['1.1', '1', 'http1', 'h1', 'http/1.1'];
const H2 = ['2', '2.0', 'http2', 'h2', 'http/2'];
/** clientOptions({insecure, sni, tlsMin, httpVersion, connectTimeoutMs, maxConns, keepAlive, proxy}, protocol) -> {tls?, http?, connection?} */
export function clientOptions(v, proto = 'http') {
  const out = {};
  const http = proto === 'http';
  const tls = {};
  if (v.insecure) tls.insecure = true;
  if (v.sni) tls.sni = v.sni;
  if (v.tlsMin) tls.minVersion = v.tlsMin;
  if (Object.keys(tls).length) out.tls = tls;
  if (http && v.httpVersion) out.http = { version: v.httpVersion };
  const conn = {};
  if (v.connectTimeoutMs > 0) conn.connectTimeoutMs = v.connectTimeoutMs;
  if (http && v.maxConns > 0) conn.maxConns = v.maxConns;
  if (http && v.keepAlive === false) conn.disableKeepAlive = true;
  if (http && v.proxy) conn.proxy = v.proxy;
  if (Object.keys(conn).length) out.connection = conn;
  return out;
}
/** clientCli(cfg) -> the brench run flags for cfg's tls, http and connection options. */
export function clientCli(cfg) {
  const p = [];
  const t = (cfg && cfg.tls) || {};
  if (t.insecure) p.push('-k');
  if (t.sni) p.push('--sni', shq(t.sni));
  if (t.minVersion) p.push('--tls-min', t.minVersion);
  const v = String((cfg && cfg.http && cfg.http.version) || '').toLowerCase();
  if (H1.includes(v)) p.push('--http1');
  else if (H2.includes(v)) p.push('--http2');
  const n = (cfg && cfg.connection) || {};
  (n.resolve || []).forEach((r) => p.push('--resolve', shq(r)));
  (n.connectTo || []).forEach((r) => p.push('--connect-to', shq(r)));
  if (n.connectTimeoutMs > 0) p.push('--connect-timeout', `${n.connectTimeoutMs}ms`);
  if (n.maxConns > 0) p.push('--max-conns', n.maxConns);
  if (n.disableKeepAlive) p.push('--disable-keepalive');
  if (n.proxy) p.push('--proxy', shq(n.proxy));
  return p;
}
/** clientSummary(cfg) -> short labels for the Advanced summary line. */
export function clientSummary(cfg) {
  const out = [];
  const t = cfg.tls || {};
  if (t.insecure) out.push('skip cert checks');
  if (t.minVersion) out.push(`TLS ${t.minVersion}+`);
  if (t.sni) out.push(`SNI ${t.sni}`);
  const v = String((cfg.http && cfg.http.version) || '').toLowerCase();
  if (H1.includes(v)) out.push('HTTP/1.1'); else if (H2.includes(v)) out.push('HTTP/2');
  const n = cfg.connection || {};
  if (n.maxConns > 0) out.push(`${n.maxConns} conns max`);
  if (n.disableKeepAlive) out.push('no keep-alive');
  if (n.connectTimeoutMs > 0) out.push(`connect ${n.connectTimeoutMs} ms`);
  if (n.proxy) out.push(`via ${proxyHost(n.proxy)}`);
  return out;
}
// proxyHost(p) -> the proxy's host:port, never its login (for the summary line).
export function proxyHost(p) {
  try { return new URL(/:\/\//.test(p) ? p : `http://${p}`).host || 'proxy'; } catch { return 'proxy'; }
}
// Options a saved setup carries that the form has no field for (resolve,
// connectTo, an inline CA): kept as they were for the rerun.
let clientExtra = {};
function readClientForm() {
  const num = (id) => { const x = parseInt($(id).value, 10); return Number.isFinite(x) ? x : 0; };
  return { insecure: $('tlsInsecure').checked, sni: $('tlsSni').value.trim(), tlsMin: $('tlsMin').value, httpVersion: $('httpVersion').value,
    connectTimeoutMs: num('connectTimeoutMs'), maxConns: num('maxConns'), keepAlive: $('keepAlive').checked, proxy: $('proxy').value.trim() };
}
function withClientOptions(cfg, proto) {
  const o = clientOptions(readClientForm(), proto);
  const ex = clientExtra;
  if (ex.caPem) o.tls = { ...(o.tls || {}), caPem: ex.caPem };
  if (ex.resolve || ex.connectTo) o.connection = { ...(o.connection || {}), ...(ex.resolve ? { resolve: ex.resolve } : {}), ...(ex.connectTo ? { connectTo: ex.connectTo } : {}) };
  return Object.assign(cfg, o);
}
function applyClientForm(cfg) {
  const t = cfg.tls || {};
  const n = cfg.connection || {};
  const v = String((cfg.http && cfg.http.version) || '').toLowerCase();
  $('tlsInsecure').checked = !!t.insecure;
  $('tlsSni').value = t.sni || '';
  $('tlsMin').value = ['1.0', '1.1', '1.2', '1.3'].includes(t.minVersion) ? t.minVersion : '';
  $('httpVersion').value = H1.includes(v) ? '1.1' : H2.includes(v) ? '2' : '';
  $('connectTimeoutMs').value = n.connectTimeoutMs > 0 ? n.connectTimeoutMs : '';
  $('maxConns').value = n.maxConns > 0 ? n.maxConns : '';
  $('keepAlive').checked = !n.disableKeepAlive;
  $('proxy').value = typeof n.proxy === 'string' ? n.proxy : '';
  clientExtra = {
    ...(t.caPem ? { caPem: t.caPem } : {}),
    ...(Array.isArray(n.resolve) && n.resolve.length ? { resolve: n.resolve } : {}),
    ...(Array.isArray(n.connectTo) && n.connectTo.length ? { connectTo: n.connectTo } : {}),
  };
  if (cfg.tls || cfg.http || cfg.connection) $('advancedSect').open = true;
}
function syncClientForm() {
  const http = protocol() === 'http';
  $('httpVersionF').hidden = !http;
  $('maxConnsF').hidden = !http;
  $('keepAliveF').hidden = !http;
  $('proxyF').hidden = !http;
  $('tlsInsecureWarn').hidden = !$('tlsInsecure').checked;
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

// ---------- presets: one click sets the load model for a common question ----------
// They change only the load section; the target, headers and body stay.
export const PRESETS = [
  { id: 'quick', title: 'Quick check', sub: '10 s at 20/s', q: 'Is it up, and how fast is a normal request?',
    set: { executor: 'constant-rate', rate: 20, maxInFlight: '', duration: 10, warmup: 2, rampUp: 0, stages: '' } },
  { id: 'steady', title: 'Steady load', sub: '30 s at 100/s', q: 'What do users feel at a realistic rate?',
    set: { executor: 'constant-rate', rate: 100, maxInFlight: '', duration: 30, warmup: 5, rampUp: 0, stages: '' } },
  { id: 'limit', title: 'Find the limit', sub: '50 clients, flat out, 20 s', q: 'How much can it take before it slows down?',
    set: { executor: 'closed', workers: 50, throttle: 0, duration: 20, warmup: 5, rampUp: 0, stages: '' } },
  { id: 'ramp', title: 'Ramp up', sub: '0 to 200/s over 20 s, hold 20 s', q: 'At what rate does latency start to climb?',
    set: { executor: 'constant-rate', rate: 200, maxInFlight: '', duration: 40, warmup: 0, rampUp: 0, stages: '20s:200,20s:200' } },
];
export function applyPreset(id, { quiet = false } = {}) {
  const p = PRESETS.find((x) => x.id === id);
  if (!p) return false;
  const v = p.set;
  const r = document.querySelector(`input[name="executor"][value="${v.executor}"]`);
  if (r && !r.disabled) r.checked = true;
  for (const [k, val] of Object.entries(v)) if (k !== 'executor' && $(k)) $(k).value = val;
  syncMode();
  if (!quiet) toast(`${p.title}: ${p.sub}. Press Start run when the target is set.`);
  return true;
}

// ---------- the built-in demo target (brench serve's own /demo) ----------
let caps = null;
// The server names the demo's URL on its own listener (loopback, or its own
// address): the demo answers this machine only, and the page's origin may be
// a proxy's name.
const demoUrl = (d) => `${(d && d.url) || `${location.origin}${(d && d.path) || '/demo'}`}?ms=5&jitter=20`;
export const isDemoUrl = (u) => typeof u === 'string' && /^https?:\/\/[^/]+\/demo(\/|\?|$)/.test(u)
  && (u.startsWith(location.origin) || /^http:\/\/(127\.0\.0\.1|localhost|\[::1\]):\d+\/demo/.test(u) || (!!caps && !!caps.demo && !!caps.demo.url && u.startsWith(caps.demo.url)));
/** Fills the form with the demo target. Resolves false (and says why) when the server refuses local targets. */
export async function useDemo() {
  caps = await capabilities();
  if (!caps.demo) { toast('This brench server has no demo target. Update brench, or enter your own URL.', true); return false; }
  if (!caps.demo.usable) {
    const lt = caps.localTargets;
    toast(lt && lt.toggle ? 'The demo runs on this machine, and local targets are blocked: press "Allow this machine" in the first-run guide, then try again.'
      : `The demo runs on this machine, so the server must allow it: restart with ${(lt && (lt.restartLoopback || lt.restart)) || 'brench serve --allow-loopback'}.`, true);
    return false;
  }
  document.querySelector('input[name="protocol"][value="http"]').checked = true; lastProto = 'http';
  $('url').value = demoUrl(caps.demo); $('method').value = 'GET'; $('body').value = '';
  $('scenarioOn').checked = false;
  [...$('headers').querySelectorAll(':scope > .kv-row')].forEach((r) => r.remove());
  if (!$('name').value.trim()) $('name').value = 'demo';
  syncMode();
  return true;
}

const targetOk = (cfg) => (cfg.protocol === 'websocket' ? !wsUrlError(cfg.url) : cfg.protocol === 'grpc' ? !grpcTargetError(cfg.url) : /^https?:\/\//i.test(cfg.url || ''));

// ---------- first-run panel ----------
function demoMarkup() {
  if (caps && caps.demo && !caps.demo.usable) {
    if (caps.localTargets) return localMarkup(caps.localTargets, 'No server of your own yet? Try the built-in demo target, or a service on this machine. Both are local, and this brench server blocks local targets until you allow them.', caps.demo.url || 'http://127.0.0.1/');
    return html`<p class="hint demo-off">No server of your own yet? brench has a built-in demo target, but it runs on this machine, so it needs local targets allowed: restart with <code>brench serve --allow-loopback</code>.</p>`;
  }
  return '';
}
export function renderEmpty(root) {
  const cfg = collectConfig();
  const hasUrl = targetOk(cfg);
  const demoOk = !caps || !caps.demo || caps.demo.usable; // unknown yet: offer it, useDemo explains
  const short = (cfg.url || '').replace(/^[a-z]+:\/\//i, '');
  render(root, html`<section class="panel empty" aria-labelledby="empty-h">
    ${tipMarkup('keys', html`New here? Press <kbd>?</kbd> for keyboard shortcuts or <kbd>Ctrl</kbd> <kbd>K</kbd> for every command. Hints like this one go away for good when you close them.`)}
    <div class="empty-grid">
      <div class="stack" style="gap:var(--s-4)">
        <span class="label">No run yet</span>
        <h2 id="empty-h">Your first benchmark in three steps.</h2>
        <ol class="guide">
          <li class="${hasUrl ? 'done' : ''}"><div class="g-head"><b>Choose a target.</b>${hasUrl ? html` <span class="g-done mono" title="${cfg.url}">${short.length > 46 ? `${short.slice(0, 45)}…` : short}</span>` : ''}</div>
            <p class="hint">${hasUrl ? 'Change it any time in the Target section.' : html`Type a URL <span class="at-wide">on the left</span><span class="at-narrow">in Target above</span>, <button class="linkish" type="button" data-empty="curl">paste a curl command</button>, or try brench on its own demo target.`}</p>
            ${hasUrl ? '' : html`<div class="row row-wrap">${demoOk ? html`<button class="btn" type="button" data-empty="demo">${icon('play')}Use the demo target</button>` : ''}<a class="btn btn-ghost" href="?fixture=report-v2">${icon('doc')}See a sample report</a></div>${demoMarkup()}`}</li>
          <li><div class="g-head"><b>Pick what you want to learn.</b></div>
            <div class="presets" role="group" aria-label="Presets">
              ${PRESETS.map((p) => html`<button class="preset" type="button" data-preset="${p.id}"><span class="p-title">${p.title}</span><span class="p-q">${p.q}</span><span class="p-sub mono">${p.sub}</span></button>`)}
              <button class="preset" type="button" data-empty="compare"><span class="p-title">Compare two URLs</span><span class="p-q">Is B really faster than A, or is it noise?</span><span class="p-sub mono">Compare tab</span></button>
            </div>
            <p class="hint">Presets set the load section only. Every field has a <span class="help-btn help-demo" aria-hidden="true">?</span> with what it means and a good first value (<kbd>Ctrl</kbd> <kbd>/</kbd> from inside a field opens it from the keyboard).</p></li>
          <li><div class="g-head"><b>Press Start.</b> <span class="hint">or <kbd>R</kbd></span></div>
            <p class="hint">You will see each second live, then a report that starts with a plain-English summary: how fast, how many failed, and whether the numbers can be trusted.</p>
            ${hasUrl ? html`<div class="row row-wrap"><button class="btn btn-primary" type="button" data-empty="start">${icon('play')}Start run</button><span class="hint mono">${barText().load} · ${barText().dur}</span></div>` : ''}</li>
        </ol>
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
      <div class="row" style="justify-content:space-between"><span class="label">Same run from a terminal</span><span class="row"><button class="btn btn-sm" type="button" data-empty="file" ${needsFile(cfg) ? '' : trusted('hidden')}>${icon('down')}Config file</button><button class="btn btn-sm" type="button" data-empty="copycli">Copy</button></span></div>
      <pre><code id="cliEq">${cliCommand(cfg)}</code></pre>
      <p class="hint">Updates as you edit the form. Header values are shown here because they are on your screen anyway; they are never written to reports.</p>
    </div>
  </section>`);
  root.querySelectorAll('[data-empty]').forEach((b) => b.addEventListener('click', async () => {
    const act = b.dataset.empty;
    if (act === 'curl') $('curlBtn').click();
    else if (act === 'copycli') copyCli(undefined, b);
    else if (act === 'file') downloadConfig();
    else if (act === 'compare') { const t = $('tab-compare'); if (t) t.click(); }
    else if (act === 'start') $('configForm').requestSubmit();
    else if (act === 'demo') { if (await useDemo()) { toast('Demo target set. Pick a preset, or press Start run.'); const f = document.querySelector('#main [data-preset]'); if (f) f.focus(); } else renderEmpty(root); }
  }));
  if (caps && caps.localTargets) {
    wireLocal(root, caps.localTargets, async () => {
      caps = await refreshCapabilities();
      syncRunHint();
      renderEmpty(root);
      const d = root.querySelector('[data-empty="demo"]'); if (d) d.focus();
    });
  }
  root.querySelectorAll('[data-preset]').forEach((b) => b.addEventListener('click', () => {
    applyPreset(b.dataset.preset);
    const st = document.querySelector('#main [data-empty="start"]');
    if (st) st.focus(); else { const u = $('url'); if (u && !u.disabled) u.focus(); }
  }));
}
/** The line under Start run says what this server allows right now. */
export function syncRunHint() {
  const h = $('runHint');
  if (h && caps) h.textContent = localNote(caps.localTargets);
}
/** The server's local-target answer changed (the page allowed them elsewhere). */
export async function refreshLocal() {
  caps = await refreshCapabilities();
  syncRunHint();
  const code = $('cliEq'); if (code) renderEmpty(code.closest('.empty').parentElement);
}
export function copyCli(cfg, btn) {
  const text = cfg ? cliCommand(cfg, { fromForm: false }) : cliCommand();
  if (btn) { copyWithFeedback(btn, text); return; }
  navigator.clipboard.writeText(text).then(() => toast('Command copied'), () => toast('Copy failed: your browser blocked clipboard access', true));
}
export function downloadConfig(cfg = collectConfig()) {
  download(CONFIG_FILE, configFileText(cfg), 'application/json');
  toast(`Saved ${CONFIG_FILE}: run it with brench run -f ${CONFIG_FILE}`);
}
// keep the empty state's CLI line, target step and start button in step with the form
function refreshEmpty() {
  const code = $('cliEq');
  if (!code) return;
  const panel = code.closest('.empty');
  const cfg = collectConfig();
  const hasUrl = targetOk(cfg);
  const shown = panel.querySelector('.guide li.done') !== null;
  if (shown !== hasUrl) { const f = document.activeElement; renderEmpty(panel.parentElement); if (f && f.isConnected) f.focus(); return; }
  code.textContent = cliCommand(cfg);
  const file = panel.querySelector('[data-empty="file"]'); if (file) file.hidden = !needsFile(cfg);
  const g = panel.querySelector('.g-done'); if (g) { const short = cfg.url.replace(/^[a-z]+:\/\//i, ''); g.textContent = short.length > 46 ? `${short.slice(0, 45)}…` : short; g.title = cfg.url; }
  const ld = panel.querySelector('[data-empty="start"] + .hint'); if (ld) ld.textContent = `${barText().load} · ${barText().dur}`;
}

// ---------- small screens: collapse the form into one line once there are results ----------
function barText() {
  const sc = $('scenarioOn').checked && protocol() === 'http';
  const target = sc ? `${$('steps').children.length}-step ${scenarioMode()} scenario` : (targetText() || 'no target yet');
  const ex = executor();
  const load = ex === 'constant-rate' ? `Fixed rate ${fmtInt(numVal('rate'))} ${protoOf({ protocol: protocol(), websocket: { mode: $('rWsMode').value } }).rate}` : `Concurrency ${fmtInt(numVal('workers'))} workers`;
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
// Content-Type describes a body: the form's default row must not ride along
// on GETs and other requests with no body.
export function bodyHeaders(headers, body) {
  if (body) return headers;
  return Object.fromEntries(Object.entries(headers).filter(([k]) => k.toLowerCase() !== 'content-type'));
}

// ---------- arrivals: "" (uniform) | "poisson" | "burst:N" ----------
// The form keeps the kind and the burst size apart; the config has one
// string, as brench run --arrival takes it.
export function arrivalVal() {
  const kind = $('arrival').value;
  if (kind !== 'burst') return kind;
  const n = numVal('burst', 0);
  return `burst:${n >= 2 ? n : 10}`;
}
function applyArrival(a) {
  const m = /^burst(?::(\d+))?$/.exec(String(a || ''));
  $('arrival').value = m ? 'burst' : a === 'poisson' ? 'poisson' : '';
  $('burst').value = m && m[1] ? m[1] : '';
}

export function collectConfig() {
  const ex = executor();
  const pr = protocol();
  const cfg = {
    name: $('name').value.trim() || undefined,
    url: $('url').value.trim(),
    method: pr === 'http' ? $('method').value : 'GET',
    headers: bodyHeaders(readKV($('headers')), pr === 'http' ? $('body').value : ''),
    body: pr === 'http' ? $('body').value : '',
    ...readProto(document, 'r', pr),
    executor: ex,
    durationSeconds: numVal('duration', 10),
    warmupSeconds: numVal('warmup', 0),
    rampUpSeconds: numVal('rampUp', 0),
    timeoutSeconds: numVal('timeout', 10),
  };
  if (ex === 'constant-rate' && perConn()) {
    cfg.maxInFlight = perConnConns();
    cfg.requestsPerSecond = perConn() * cfg.maxInFlight;
    cfg.workers = cfg.maxInFlight;
  } else if (ex === 'constant-rate') {
    cfg.requestsPerSecond = numVal('rate', 100);
    const st = parseStages($('stages').value);
    if (st.stages.length) {
      // stages set the duration and the peak rate, and replace ramp and warmup
      cfg.stages = st.stages;
      cfg.durationSeconds = st.stages.reduce((n, x) => n + x.durationSeconds, 0);
      cfg.requestsPerSecond = Math.max(...st.stages.map((x) => x.rate));
      cfg.warmupSeconds = 0;
      cfg.rampUpSeconds = 0;
    }
    const mif = numVal('maxInFlight', 0);
    if (mif > 0) cfg.maxInFlight = mif;
    cfg.workers = mif > 0 ? mif : autoInFlight(cfg.requestsPerSecond);
  } else {
    cfg.workers = numVal('workers', 10);
    cfg.requestsPerSecond = numVal('throttle', 0);
  }
  const dials = dialsVal($('maxDialsPerSec'));
  if (Number.isInteger(dials) && dials !== 0) cfg.maxDialsPerSec = dials;
  if (countVal()) cfg.requests = countVal();
  if (pr === 'http') {
    const arr = arrivalVal();
    if (arr && ex === 'constant-rate') cfg.arrival = arr;
    if ($('trace').checked) {
      cfg.trace = true;
      const tu = $('traceUrl').value.trim();
      if (tu) cfg.traceUrl = tu;
    }
  }
  const a = {};
  for (const [id, key] of Object.entries(GATE_MAP)) { const v = fltVal(id); if (v !== undefined) a[key] = v; }
  const codes = parseStatusList($('aStatus').value);
  if (pr === 'http' && codes.codes.length) a.requireStatus = Object.fromEntries(codes.codes.map((c) => [c, true]));
  if (Object.keys(a).length) cfg.assertions = a;
  const slo = $('slo').value.trim();
  if (slo) cfg.slo = slo;
  const dr = parseDataRows($('dataRows').value);
  if (!dr.error && dr.rows.length) {
    cfg.data = { rows: dr.rows };
    if ($('dataMode').value) cfg.data.mode = $('dataMode').value;
    if ($('dataOnEnd').value) cfg.data.onEnd = $('dataOnEnd').value;
    const pub = $('dataPublic').value.split(',').map((x) => x.trim()).filter(Boolean);
    if (pub.length) cfg.data.public = pub;
  }
  const ck = parseChecks($('checks').value);
  if (!ck.error && ck.checks.length) cfg.check = ck.checks;
  if ($('scenarioOn').checked && pr === 'http') {
    const steps = readSteps();
    if (steps.length) {
      cfg.scenario = { mode: scenarioMode(), steps };
      if ($('scCookies').checked) cfg.scenario.cookies = true;
      if (!cfg.url) cfg.url = steps[0].url;
    }
  }
  return withClientOptions(cfg, pr);
}

// ---------- credentials hidden in saved setups ----------
// brench never stores secrets (AGENTS.md principle 5): history and the API show
// Authorization, Cookie, token headers as "[redacted]", URL userinfo as
// "redacted@" and secret query values as "redacted". A rerun must not send
// those placeholders as if they were real values.
const isRedacted = (v) => /^\[redacted/.test(String(v));
/** redactedParts(cfg) -> what a saved setup hid: [{ kind: 'header'|'url', name }] */
export function redactedParts(cfg) {
  const out = [];
  if (!cfg || typeof cfg !== 'object') return out;
  const check = (headers, where) => Object.entries(headers || {}).forEach(([k, v]) => { if (isRedacted(v)) out.push({ kind: 'header', name: where ? `${k} (${where})` : k }); });
  const url = (u, where) => {
    if (!u) return;
    if (/^[a-z]+:\/\/redacted@/i.test(u)) out.push({ kind: 'url', name: `${where || 'URL'} login` });
    if (/[?&][^=&#]+=redacted(?=&|#|$)/.test(u)) out.push({ kind: 'url', name: `${where || 'URL'} secret query value` });
  };
  check(cfg.headers);
  url(cfg.url);
  if (dataHidden(cfg.data)) out.push({ kind: 'data', name: 'test data values' });
  if (cfg.tls && isRedacted(cfg.tls.caPem)) out.push({ kind: 'ca', name: 'the inline CA certificate' });
  if (cfg.connection && /^([a-z0-9]+:\/\/)?redacted@/i.test(cfg.connection.proxy || '')) out.push({ kind: 'url', name: 'proxy login' });
  ((cfg.scenario && cfg.scenario.steps) || []).forEach((st, i) => { check(st.headers, `step ${i + 1}`); url(st.url, `step ${i + 1} URL`); });
  return out;
}
// A saved run keeps only the row count and column names of inline test data
// (and the values of its public columns): the rows are not there to send again.
const dataHidden = (d) => !!(d && typeof d === 'object' && (d.file || (d.rowCount > 0 && (!Array.isArray(d.rows) || d.rows.length !== d.rowCount
  || (Array.isArray(d.columns) && d.columns.some((c) => !(c in (d.rows[0] || {}))))))));
/** withoutRedacted(cfg): a copy with placeholder headers, URL logins, hidden test data and a stored CA's size line removed. */
export function withoutRedacted(cfg) {
  if (!cfg || typeof cfg !== 'object') return cfg;
  const strip = (h) => Object.fromEntries(Object.entries(h || {}).filter(([, v]) => !isRedacted(v)));
  const url = (u) => (u ? String(u).replace(/^([a-z]+:\/\/)redacted@/i, '$1') : u);
  const out = { ...cfg, headers: strip(cfg.headers), url: url(cfg.url) };
  if (dataHidden(cfg.data)) delete out.data;
  if (cfg.tls && isRedacted(cfg.tls.caPem)) {
    const tls = { ...cfg.tls };
    delete tls.caPem;
    if (Object.keys(tls).length) out.tls = tls; else delete out.tls;
  }
  if (cfg.connection && /^([a-z0-9]+:\/\/)?redacted@/i.test(cfg.connection.proxy || '')) out.connection = { ...cfg.connection, proxy: cfg.connection.proxy.replace(/redacted@/i, '') };
  if (cfg.scenario && Array.isArray(cfg.scenario.steps)) out.scenario = { ...cfg.scenario, steps: cfg.scenario.steps.map((st) => ({ ...st, headers: st.headers ? strip(st.headers) : st.headers, url: url(st.url) })) };
  return out;
}

export function applyConfig(cfg) {
  if (!cfg || typeof cfg !== 'object') return;
  const savedData = cfg.data;
  cfg = withoutRedacted(cfg);
  applyDataChecks(cfg, savedData);
  $('name').value = cfg.name || '';
  const pr = ['websocket', 'grpc'].includes(cfg.protocol) ? cfg.protocol : 'http';
  document.querySelector(`input[name="protocol"][value="${pr}"]`).checked = true;
  lastProto = pr;
  applyProto(document, 'r', cfg);
  $('wsPerConn').value = '';
  if (cfg.url) $('url').value = cfg.url;
  if (cfg.method && METHODS.includes(String(cfg.method).toUpperCase())) $('method').value = String(cfg.method).toUpperCase();
  if (cfg.headers) { $('headers').replaceChildren(); Object.entries(cfg.headers).forEach(([k, v]) => kvRow($('headers'), k, v)); }
  if (cfg.body !== undefined) $('body').value = cfg.body || '';
  // profiles saved before v2 have no executor: their rate was a closed-model throttle
  const ex = cfg.executor || 'closed';
  document.querySelector(`input[name="executor"][value="${ex === 'closed' ? 'closed' : 'constant-rate'}"]`).checked = true;
  if (ex === 'constant-rate') {
    if (cfg.requestsPerSecond) $('rate').value = cfg.requestsPerSecond;
    // the server stores the cap it picked for an empty field: show it empty again, so a
    // changed rate gets a matching cap instead of the old one
    const auto = cfg.maxInFlight === autoInFlight(cfg.requestsPerSecond) && (!cfg.workers || cfg.workers === cfg.maxInFlight);
    $('maxInFlight').value = cfg.maxInFlight && !auto ? cfg.maxInFlight : '';
  } else {
    if (cfg.workers) $('workers').value = cfg.workers;
    $('throttle').value = cfg.requestsPerSecond || 0;
  }
  if (cfg.durationSeconds) $('duration').value = cfg.durationSeconds;
  $('requests').value = cfg.requests > 0 ? cfg.requests : '';
  $('warmup').value = cfg.warmupSeconds || 0;
  $('rampUp').value = cfg.rampUpSeconds || 0;
  $('stages').value = ex === 'constant-rate' ? stagesText(cfg.stages) : '';
  $('slo').value = cfg.slo || '';
  if (cfg.timeoutSeconds) $('timeout').value = cfg.timeoutSeconds;
  $('maxDialsPerSec').value = cfg.maxDialsPerSec ? cfg.maxDialsPerSec : '';
  if (cfg.maxDialsPerSec) $('advancedSect').open = true;
  applyArrival(cfg.arrival);
  $('trace').checked = !!(cfg.trace || cfg.traceUrl);
  $('traceUrl').value = cfg.traceUrl || '';
  if (cfg.arrival || cfg.trace || cfg.traceUrl) $('advancedSect').open = true;
  applyClientForm(cfg);
  const a = cfg.assertions || {};
  $('aP95').value = a.maxP95Ms ?? ''; $('aP99').value = a.maxP99Ms ?? ''; $('aP999').value = a.maxP999Ms ?? '';
  $('aAvg').value = a.maxAvgMs ?? ''; $('aErr').value = a.maxErrorRate ?? ''; $('aRps').value = a.minRps ?? '';
  $('aSucc').value = a.minSuccessRate ?? '';
  $('aStatus').value = a.requireStatus ? Object.entries(a.requireStatus).filter(([, on]) => on).map(([c]) => c).join(', ') : '';
  $('scCookies').checked = !!(cfg.scenario && cfg.scenario.cookies);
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

function applyDataChecks(cfg, saved) {
  const d = cfg.data;
  $('dataRows').value = d && Array.isArray(d.rows) ? dataRowsText(d.rows, d.columns) : '';
  $('dataMode').value = (d || saved || {}).mode && ['random', 'unique', 'per-worker'].includes((d || saved).mode) ? (d || saved).mode : '';
  $('dataOnEnd').value = (d || saved || {}).onEnd === 'stop' ? 'stop' : '';
  $('dataPublic').value = Array.isArray((d || saved || {}).public) ? (d || saved).public.join(', ') : '';
  const info = $('dataInfo');
  if (!d && saved && typeof saved === 'object') {
    const what = saved.file ? `the file ${saved.file}` : `${fmtInt(saved.rowCount || 0)} inline rows`;
    info.textContent = `The saved run used ${what}${Array.isArray(saved.columns) && saved.columns.length ? ` (columns ${saved.columns.join(', ')})` : ''}. Its values were not stored: paste the rows again.`;
    $('dataSect').open = true;
  } else info.textContent = 'Up to 10,000 rows and 1 MiB. Values are never stored in history: only the row count and column names.';
  if (d) $('dataSect').open = true;
  const lines = (Array.isArray(cfg.check) ? cfg.check : []).map(checkText);
  $('checks').value = lines.join('\n');
  if (lines.length) $('checksSect').open = true;
}

// openField shows a field that failed validation: its section opens, the
// phone layout's folded form unfolds, and the field gets focus.
function openField(el) {
  const form = $('configForm');
  const edit = form && form.querySelector('#configBar button');
  if (form && form.classList.contains('has-results') && !form.classList.contains('editing') && edit && edit.offsetParent) edit.click();
  const sect = el.closest('details'); if (sect) sect.open = true;
  el.focus();
}
export function validate(cfg) {
  const stErr = executor() === 'constant-rate' && !perConn() ? parseStages($('stages').value).error : '';
  if (stErr) { $('stages').setAttribute('aria-invalid', 'true'); openField($('stages')); return `Stages: ${stErr}`; }
  $('stages').removeAttribute('aria-invalid');
  if (cfg.protocol === 'websocket' || cfg.protocol === 'grpc') {
    const uErr = cfg.protocol === 'websocket' ? wsUrlError(cfg.url) : grpcTargetError(cfg.url);
    if (uErr) { $('url').setAttribute('aria-invalid', 'true'); $('url').focus(); return uErr; }
    $('url').removeAttribute('aria-invalid');
    const pe = protoError('r', cfg);
    if (pe) { markInvalid(document, pe[1]); return pe[0]; }
    if (cfg.executor === 'constant-rate' && !(cfg.requestsPerSecond > 0)) return 'Fixed rate needs a rate above 0.';
    const dm = dialsError($('maxDialsPerSec'));
    if (dm) { $('advancedSect').open = true; $('maxDialsPerSec').focus(); return dm; }
    if ($('arrival').value === 'burst' && $('burst').value.trim() !== '' && !(numVal('burst', 0) >= 2)) { $('burst').setAttribute('aria-invalid', 'true'); openField($('burst')); return 'Burst size must be a whole number of at least 2 (empty = 10).'; }
    $('burst').removeAttribute('aria-invalid');
    return '';
  }
  const scenario = cfg.scenario;
  if ($('scenarioOn').checked && !scenario) return 'Add at least one step with a URL, or turn the scenario off.';
  const urls = scenario ? scenario.steps.map((s) => s.url) : [cfg.url];
  const bad = (msg) => { if (!scenario) { $('url').setAttribute('aria-invalid', 'true'); openField($('url')); } return msg; };
  if (!urls[0]) return bad('Enter the URL to test, for example https://api.example.com/health, or press D for the demo target.');
  for (const u of urls) if (!/^https?:\/\//i.test(u)) return bad(`URLs start with http:// or https:// (got "${u.slice(0, 60)}"). Add the scheme, for example https://${u.replace(/^[a-z]*:?\/*/i, '').slice(0, 40)}.`);
  $('url').removeAttribute('aria-invalid');
  if (cfg.executor === 'constant-rate' && !(cfg.requestsPerSecond > 0)) return 'Fixed rate needs a rate above 0.';
  const st = parseStatusList($('aStatus').value);
  if (st.bad) { $('aStatus').setAttribute('aria-invalid', 'true'); openField($('aStatus')); return `Allowed status codes: "${st.bad}" is not a status code. Use numbers from 100 to 599, separated by commas.`; }
  $('aStatus').removeAttribute('aria-invalid');
  const dr = parseDataRows($('dataRows').value);
  if (dr.error) { $('dataRows').setAttribute('aria-invalid', 'true'); openField($('dataRows')); return `Test data: ${dr.error}.`; }
  $('dataRows').removeAttribute('aria-invalid');
  const ck = parseChecks($('checks').value);
  if (ck.error) { $('checks').setAttribute('aria-invalid', 'true'); openField($('checks')); return `Checks: ${ck.error}.`; }
  $('checks').removeAttribute('aria-invalid');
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
  if (!running) syncProto();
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
function localProfiles(store = globalThis.localStorage) { try { return JSON.parse(store.getItem('profiles') || '[]'); } catch { return []; } }

/**
 * saveProfile(name, config, { fetch, storage }) -> { ok, local, message }.
 * The server is asked first. A refusal (a 4xx/5xx such as 409 "200 saved
 * setups already" or 413 too large) is shown with the server's own words and
 * the setup is not kept in this browser either, so the list never shows a
 * setup the server refused. Only when the server cannot be reached at all is
 * the setup kept in this browser alone.
 */
export async function saveProfile(name, config, deps = {}) {
  const f = deps.fetch || globalThis.fetch;
  const store = deps.storage || globalThis.localStorage;
  const keep = () => {
    const list = localProfiles(store).filter((p) => p.name !== name); list.push({ name, config });
    try { store.setItem('profiles', JSON.stringify(list)); return true; } catch { return false; }
  };
  let r;
  try {
    r = await f('/api/profiles', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ name, config }) });
  } catch {
    return keep() ? { ok: true, local: true, message: `Saved "${name}" in this browser only: the brench server could not be reached.` }
      : { ok: false, local: false, message: `Not saved: the brench server could not be reached and this browser blocks local storage.` };
  }
  if (!r.ok) {
    const d = await r.json().catch(() => null);
    const why = d && d.error ? d.error : `the server answered ${r.status}`;
    return { ok: false, local: false, message: `Not saved: ${why}.` };
  }
  keep();
  return { ok: true, local: false, message: `Saved "${name}"` };
}
async function refreshProfiles() {
  const map = {};
  localProfiles().forEach((p) => { map[p.name] = p; });
  try { const r = await fetch('/api/profiles'); if (r.ok) { const d = await r.json(); (d.profiles || []).forEach((p) => { map[p.name] = p; }); } } catch { /* offline is fine */ }
  const sel = $('profileSelect');
  render(sel, html`<option value="">${Object.keys(map).length ? 'Saved setups' : 'No saved setups yet'}</option>${Object.keys(map).sort().map((n) => html`<option value="${n}">${n}</option>`)}`);
  sel._map = map;
  const n = Object.keys(map).length;
  $('sumProfiles').textContent = n ? `${n} saved` : '';
}

export function initConfig({ onSubmit, onStop }) {
  render($('protoSlot'), html`${wsFieldsMarkup('r')}${grpcFieldsMarkup('r')}`);
  wireProto(document, 'r', { onChange: () => syncMode(), target: () => $('url').value, headers: () => readKV($('headers')) });
  $('addHeader').addEventListener('click', () => kvRow($('headers')).querySelector('input').focus());
  $('addStep').addEventListener('click', () => { stepCard().querySelector('.s-name').focus(); syncMode(); });
  document.querySelectorAll('input[name="executor"], input[name="scMode"], #scenarioOn, input[name="protocol"]').forEach((e) => e.addEventListener('change', () => {
    if (e.id === 'scenarioOn' && e.checked && !$('steps').children.length) {
      stepCard({ name: 'login', method: 'POST', url: '', extract: { token: 'data.token' } });
      stepCard({ name: 'fetch profile', method: 'GET', url: '' });
    }
    syncMode();
  }));
  // a body file is read here in the browser and sent inline: the API never takes a path
  $('bodyFileBtn').addEventListener('click', (e) => { e.preventDefault(); $('bodyFile').click(); });
  $('bodyFile').addEventListener('change', async () => {
    const f = $('bodyFile').files[0];
    $('bodyFile').value = '';
    if (!f) return;
    const max = (caps && caps.limits && caps.limits.maxBodyBytes) || 1 << 20;
    if (f.size > max) { toast(`${f.name} is ${fmtInt(f.size)} bytes; request bodies are limited to ${fmtInt(max)} bytes on this server.`, true); return; }
    $('body').value = await f.text();
    $('bodyInfo').textContent = `${f.name}, ${fmtInt(f.size)} bytes`;
    if (/json$/i.test(f.type) || /\.json$/i.test(f.name)) {
      const rows = [...$('headers').querySelectorAll(':scope > .kv-row')];
      if (!rows.some((r) => /^content-type$/i.test(r.querySelector('input').value.trim()))) kvRow($('headers'), 'Content-Type', 'application/json');
    }
    summarize();
    toast(`Body loaded from ${f.name}`);
  });
  $('body').addEventListener('input', () => { $('bodyInfo').textContent = ''; syncContentType(); });
  $('wsPerConn').addEventListener('input', syncMode);
  $('arrival').addEventListener('change', syncMode);
  $('trace').addEventListener('change', syncMode);
  $('maxInFlight').addEventListener('input', () => { if (perConn()) syncMode(); });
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
      $('scenarioOn').checked = false;
      document.querySelector('input[name="protocol"][value="http"]').checked = true; lastProto = 'http';
      syncMode();
      dlg.close(); toast('Form filled from curl');
    } catch (err) { toast(`Could not read that curl command: ${err.message}`, true); }
  });

  // profiles
  $('saveProfile').addEventListener('click', async () => {
    const name = $('profileName').value.trim();
    if (!name) { toast('Give the setup a name first', true); $('profileName').focus(); return; }
    const res = await saveProfile(name, collectConfig());
    toast(res.message, !res.ok);
    if (res.ok) refreshProfiles();
  });
  $('loadProfile').addEventListener('click', () => {
    const sel = $('profileSelect'); const p = sel._map && sel._map[sel.value];
    if (!p) { toast('Pick a saved setup first', true); return; }
    applyConfig(p.config); toast(`Loaded "${p.name}"`);
  });
  $('deleteProfile').addEventListener('click', async () => {
    const sel = $('profileSelect'); const p = sel._map && sel._map[sel.value];
    if (!p) { toast('Pick a saved setup first', true); return; }
    // the copy in this browser goes too, and comes back with Undo
    const local = localProfiles().find((x) => x.name === p.name);
    const setLocal = (list) => { try { localStorage.setItem('profiles', JSON.stringify(list)); } catch { /* storage blocked */ } };
    setLocal(localProfiles().filter((x) => x.name !== p.name));
    const putBack = () => { if (local && !localProfiles().some((x) => x.name === p.name)) setLocal([...localProfiles(), local]); };
    const ok = await deleteWithUndo({
      url: `/api/profiles/${encodeURIComponent(p.name)}`, kind: 'setup', id: p.name, label: named('setup', p.name),
      after: refreshProfiles, focusAfter: () => $('profileSelect'), onRestore: putBack,
    });
    if (!ok && local) { putBack(); refreshProfiles(); }
  });
  document.addEventListener(RESTORED, (e) => { if (e.detail && e.detail.kind === 'setup') refreshProfiles(); });
  $('downloadConfig').addEventListener('click', () => {
    const cfg = collectConfig();
    const problem = validate(cfg);
    if (problem) { toast(problem, true); return; }
    downloadConfig(cfg);
  });
  $('shareConfig').addEventListener('click', () => {
    const url = `${location.origin}${location.pathname}?config=${encodeURIComponent(encodeConfig(collectConfig()))}`;
    copyWithFeedback($('shareConfig'), url);
  });
  baseline = JSON.stringify(collectConfig());
  draftPaused = true;
  try {
    const q = new URLSearchParams(location.search).get('config');
    let draft = null;
    try { draft = JSON.parse(sessionStorage.getItem(DRAFT_KEY) || 'null'); } catch { /* storage off */ }
    if (draft && draft.cfg && (draft.config || '') === (q || '') && (q || !new URLSearchParams(location.search).has('fixture'))) {
      // a reload of this tab: the whole form comes back, credentials included
      applyConfig(draft.cfg);
      syncContentType();
    } else if (q) { applyConfig(JSON.parse(decodeURIComponent(escape(atob(q))))); toast('Loaded config from the link'); }
  } catch { toast('The config link could not be read', true); }
  draftPaused = false;
  refreshProfiles();
  initCollapse();
  initHelp(document);
  syncMode();
  // the demo target and limits come from the server; redraw the first-run panel once known
  capabilities().then((c) => {
    caps = c;
    syncRunHint();
    const l = c.limits || {};
    const cap = (id, v) => { if (v > 0 && $(id)) $(id).max = v; };
    cap('rate', l.maxRps); cap('throttle', l.maxRps); cap('workers', l.maxWorkers); cap('maxInFlight', l.maxWorkers); cap('duration', l.maxDurationSeconds);
    const code = $('cliEq'); if (code) renderEmpty(code.closest('.empty').parentElement);
  });
}
