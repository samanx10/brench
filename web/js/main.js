// brench web UI entry point.
import { $, html, render, icon, toast } from './util.js';
import { redrawAll } from './charts.js';
import { localAllows, isLoopbackHost } from './local.js';
import { offerRecentUndo } from './undo.js';
import { initConfig, collectConfig, validate, setRunning, applyConfig, renderEmpty, redactedParts, refreshLocal, isPrivateHost } from './config.js';
import { capabilities } from './share.js';
import { renderReport, destroyCharts } from './report.js';
import { LiveRun, errorView } from './live.js';
import { initHistory, loadHistory, openTrends } from './history.js';
import { parseTrendsHash } from './trendmodel.js';
import './keys.js'; // shortcuts, help dialog and command palette (self-contained)
import './help.js';
import { initCompare, enterCompare, openComparison, showComparison } from './compare.js';
import { initLlm, enterLlm, openLlm, showLlm } from './llm.js';
import { initFind, enterFind, openFind, showFind } from './find.js';
import { mountShare } from './share.js';
import { initFooter } from './support.js';

const main = $('main');
let live = null;
let currentId = null;

// ---------- announcements for screen readers ----------
const sr = document.createElement('div');
sr.className = 'sr-only'; sr.setAttribute('role', 'status'); sr.setAttribute('aria-live', 'polite');
document.body.appendChild(sr);
const announce = (msg) => { sr.textContent = ''; setTimeout(() => { sr.textContent = msg; }, 30); };

// ---------- theme ----------
function syncThemeBtn() {
  const dark = document.documentElement.classList.contains('dark');
  const b = $('themeBtn');
  b.setAttribute('aria-label', dark ? 'Switch to light theme' : 'Switch to dark theme');
  render(b, icon(dark ? 'sun' : 'moon'));
}
$('themeBtn').addEventListener('click', () => {
  const dark = document.documentElement.classList.toggle('dark');
  try { localStorage.setItem('theme', dark ? 'dark' : 'light'); } catch { /* private mode */ }
  syncThemeBtn(); redrawAll();
});
syncThemeBtn();
// Until the user picks a theme with the button, follow the system setting live
// (a laptop switching to dark at sunset), not only the one read at page load.
matchMedia('(prefers-color-scheme: dark)').addEventListener('change', (e) => {
  let chosen = null;
  try { chosen = localStorage.getItem('theme'); } catch { /* private mode */ }
  if (chosen) return;
  document.documentElement.classList.toggle('dark', e.matches);
  syncThemeBtn(); redrawAll();
});

// ---------- tabs ----------
const tabs = [$('tab-run'), $('tab-compare'), $('tab-llm'), $('tab-history'), $('tab-find')];
function selectTab(tab, focus = false) {
  tabs.forEach((t) => {
    const on = t === tab;
    t.setAttribute('aria-selected', String(on)); t.tabIndex = on ? 0 : -1;
    $(t.getAttribute('aria-controls')).hidden = !on;
  });
  if (focus) tab.focus();
  syncViewParam(tab);
  // the Trends address belongs to the History tab
  if (tab.id !== 'tab-history' && parseTrendsHash(location.hash)) history.replaceState(null, '', `${location.pathname}${location.search}`);
  if (tab.id === 'tab-history') loadHistory();
  else if (tab.id === 'tab-compare') enterCompare();
  else if (tab.id === 'tab-llm') enterLlm();
  else if (tab.id === 'tab-find') enterFind();
  else requestAnimationFrame(redrawAll);
}
tabs.forEach((t, i) => {
  t.addEventListener('click', () => selectTab(t));
  t.addEventListener('keydown', (e) => {
    if (e.key === 'ArrowRight' || e.key === 'ArrowLeft') { e.preventDefault(); selectTab(tabs[(i + (e.key === 'ArrowRight' ? 1 : tabs.length - 1)) % tabs.length], true); }
  });
});

// The open tab is part of the address (?view=), so a reload or a shared link opens it.
let viewReady = false; // the first selectTab comes from the address itself
function syncViewParam(tab) {
  if (!viewReady) return;
  const p = new URLSearchParams(location.search);
  if (p.has('fixture')) return;
  const name = tab.id.replace(/^tab-/, '');
  const was = p.get('view') || 'run';
  if (name === 'run') p.delete('view'); else p.set('view', name);
  if (was !== name) p.delete('id');
  const q = p.toString();
  const next = `${location.pathname}${q ? `?${q}` : ''}${location.hash}`;
  if (next !== `${location.pathname}${location.search}${location.hash}`) history.replaceState(history.state, '', next);
}
document.addEventListener('brench:local-targets', () => { refreshLocal(); });

// ---------- empty state ----------
function emptyState() {
  destroyCharts();
  renderEmpty(main);
}

function showReport(result, ctx = {}) {
  live = null;
  currentId = result && result.test ? result.test.id : null;
  renderReport(main, result, { onRerun: rerun, onApply: applyFromReport, ...ctx });
  mountShareBar(result, ctx);
}
// share buttons join the report header's action row
function mountShareBar(result, ctx) {
  const slot = main.querySelector('.rhead-actions');
  if (slot) mountShare(slot, result, 'run', { fixture: ctx.reportLink === false });
}

// ---------- run lifecycle ----------
const smooth = () => (matchMedia('(prefers-reduced-motion: reduce)').matches ? 'auto' : 'smooth');
function rerun(cfg) {
  if (!$('startBtn') || $('startBtn').hidden) { toast('A run is already going. Stop it first.', true); return; }
  const hidden = redactedParts(cfg);
  if (hidden.length) {
    // brench never stored the secrets: fill the form without them and let the user re-enter them
    applyFromReport(cfg, 'Run again');
    const names = [...new Set(hidden.map((h) => h.name))].join(', ');
    const ca = hidden.some((h) => h.kind === 'ca') ? ' The form has no CA field: use Copy CLI and add --cacert FILE, or send tls.caPem through the API.' : '';
    toast(`Not started: the saved setup hid ${names} (brench never stores credentials, test data values or CA certificates). Re-enter ${hidden.length === 1 ? 'it' : 'them'}, then press Start run.${ca}`, true);
    announce(`Rerun needs credentials re-entered: ${names}.`);
    return;
  }
  applyConfig(cfg);
  start();
}
// a "what next" suggestion: fill the form, show it, and leave Start to the user
function applyFromReport(cfg, label) {
  applyConfig(cfg);
  const form = $('configForm');
  const edit = form.querySelector('#configBar button');
  if (form.classList.contains('has-results') && !form.classList.contains('editing') && edit && edit.offsetParent) edit.click();
  toast(`${label}: the form is set. Press Start run (R) when ready.`);
  announce(`Form updated: ${label}.`);
  form.scrollIntoView({ behavior: smooth(), block: 'start' });
  $('startBtn').focus({ preventScroll: true });
}
async function start() {
  const cfg = collectConfig();
  const problem = validate(cfg);
  if (problem) { toast(problem, true); return; }
  if (live && !live.done) { toast('A run is already going. Stop it first.', true); return; }
  // A local target on a server that blocks them: say so here, with the way to allow
  // them, instead of sending a request the server will refuse.
  const caps = await capabilities();
  const lt = caps && caps.localTargets;
  const local = [cfg.url, ...((cfg.scenario && cfg.scenario.steps) || []).map((st) => st.url)].find((u) => u && isPrivateHost(u) && !localAllows(lt, u));
  if (lt && local) {
    let host = local; try { host = new URL(/^[a-z]+:\/\//i.test(local) ? local : `grpc://${local}`).host; } catch { /* keep the text */ }
    live = null;
    errorView(main, 'The run did not start.', `${host} is ${isLoopbackHost(local) ? 'on this machine' : 'on a private network'}, and this brench server blocks ${isLoopbackHost(local) ? 'it' : 'those'} until you allow ${isLoopbackHost(local) ? 'it' : 'them'}.`, { onRetry: start, target: local });
    announce('Run did not start: local targets are blocked.');
    reveal(main.querySelector('#err-alert'));
    return;
  }
  setRunning(true);
  live = new LiveRun(main, cfg, { onFinal: finished, announce });
  announce('Run starting.');
  reveal(main.querySelector('.rhead h2'));
  try {
    const r = await fetch('/api/tests', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(cfg) });
    const d = await r.json().catch(() => ({}));
    if (!r.ok) throw new Error(d.error || `server answered ${r.status}`);
    currentId = d.id;
    live.connect(d.id);
  } catch (e) {
    setRunning(false); live = null;
    errorView(main, 'The run did not start.', e.message, { onRetry: start });
    announce(`Run did not start: ${e.message}`);
    reveal(main.querySelector('#err-alert'));
  }
}
// After Start the live view or the error appears at the top of the results column,
// which may be far above the viewport when the form was scrolled (S16 W2): bring it
// into view and move focus to it, so nothing happens off-screen.
function reveal(el) {
  const r = main.getBoundingClientRect();
  const offscreen = r.top < 0 || r.top > window.innerHeight * 0.5;
  if (offscreen) main.scrollIntoView({ behavior: smooth(), block: 'start' });
  if (el) { if (!el.hasAttribute('tabindex')) el.setAttribute('tabindex', '-1'); el.focus({ preventScroll: true }); }
}
function finished(result) {
  setRunning(false);
  showReport(result);
  const st = result && result.test ? result.test.status : 'finished';
  announce(`Run ${st}. Report ready.`);
  main.focus({ preventScroll: true });
}
async function stop() {
  if (!currentId || !live) return;
  $('stopBtn').disabled = true;
  try { await fetch(`/api/tests/${encodeURIComponent(currentId)}/stop`, { method: 'POST' }); } catch { toast('Could not reach the server to stop the run', true); }
  $('stopBtn').disabled = false;
}

initConfig({ onSubmit: start, onStop: stop });
initHistory($('history'), (result) => {
  selectTab($('tab-run'));
  showReport(result);
  if (result.test && result.test.config) applyConfig(result.test.config);
  main.focus({ preventScroll: true });
  window.scrollTo({ top: 0 });
}, {
  openCompare: (id) => { selectTab($('tab-compare')); openComparison(id); window.scrollTo({ top: 0 }); },
  openLlm: (id) => { selectTab($('tab-llm')); openLlm(id); window.scrollTo({ top: 0 }); },
  rerun: (result) => { selectTab($('tab-run')); window.scrollTo({ top: 0 }); rerun(result.test.config); },
  openFile: (d, kind, name) => {
    const banner = html`<div class="banner no-print">${icon('info')}<p><strong>Opened from a file:</strong> <code>${name}</code>. Shown here only, not added to history.${kind === 'run' ? ' Share or download still gives you its HTML report and CSV.' : ''}</p></div>`;
    if (kind === 'compare') { selectTab($('tab-compare')); showComparison(d, { banner, fixture: true }); }
    else if (kind === 'llm') { selectTab($('tab-llm')); showLlm(d, { banner, fixture: true }); }
    else { selectTab($('tab-run')); showReport(d, { banner, reportLink: false }); }
    announce(`Opened ${name}.`);
    main.focus({ preventScroll: true });
    window.scrollTo({ top: 0 });
  },
});
initCompare($('compare'), { announce });
offerRecentUndo();
initFooter();
initLlm($('llm'));
initFind($('find'));

// ---------- dev fixtures: ?fixture=report-v2 (add &live=1 to replay it live) ----------
const params = new URLSearchParams(location.search);
const fx = params.get('fixture');
if (fx && /^[a-z0-9-]{1,40}$/.test(fx)) {
  const banner = html`<div class="banner no-print">${icon('info')}<p><strong>Fixture data.</strong> A hand-made sample report (<code>web/fixtures/${fx}.json</code>), not a real run. Remove <code>?fixture</code> from the address to leave.</p></div>`;
  fetch(`fixtures/${fx}.json`).then((r) => { if (!r.ok) throw new Error(`no fixture named "${fx}"`); return r.json(); }).then((d) => {
    // comparison and llm fixtures open in their own views
    if (Array.isArray(d.metrics) && d.a && d.b) { emptyState(); selectTab($('tab-compare')); showComparison(d, { banner, fixture: true }); return; }
    if (Array.isArray(d.levels)) { emptyState(); selectTab($('tab-llm')); showLlm(d, { banner, fixture: true }); return; }
    if (d.result && Array.isArray(d.result.steps)) { emptyState(); selectTab($('tab-find')); showFind(d, { fixture: true }); return; }
    applyConfig(d.test && d.test.config);
    if (params.get('live') === '1') {
      live = new LiveRun(main, d.test.config, { onFinal: (res) => { showReport(res, { banner, reportLink: false, onRerun: null }); }, announce });
      live.replay(d);
    } else showReport(d, { banner, reportLink: false, onRerun: null });
  }).catch((e) => errorView(main, 'Fixture not loaded.', e.message));
} else {
  emptyState();
  // deep links: ?view=compare|find|llm|history, with &id= for one comparison, search or llm run
  const view = params.get('view'), vid = params.get('id');
  const trendLink = parseTrendsHash(location.hash);
  if (trendLink) { openTrends(trendLink); selectTab($('tab-history')); }
  else if (view === 'compare') { selectTab($('tab-compare')); if (vid) openComparison(vid); }
  else if (view === 'llm') { selectTab($('tab-llm')); if (vid) openLlm(vid); }
  else if (view === 'find') { selectTab($('tab-find')); if (vid) openFind(vid); }
  else if (view === 'history') selectTab($('tab-history'));
}
viewReady = true;
