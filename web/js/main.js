// brench web UI entry point.
import { $, html, render, icon, toast } from './util.js';
import { redrawAll } from './charts.js';
import { initConfig, collectConfig, validate, setRunning, applyConfig } from './config.js';
import { renderReport, destroyCharts } from './report.js';
import { LiveRun, errorView } from './live.js';
import { initHistory, loadHistory } from './history.js';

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

// ---------- tabs ----------
const tabs = [$('tab-run'), $('tab-history')];
function selectTab(tab, focus = false) {
  tabs.forEach((t) => {
    const on = t === tab;
    t.setAttribute('aria-selected', String(on)); t.tabIndex = on ? 0 : -1;
    $(t.getAttribute('aria-controls')).hidden = !on;
  });
  if (focus) tab.focus();
  if (tab.id === 'tab-history') loadHistory();
  else requestAnimationFrame(redrawAll);
}
tabs.forEach((t, i) => {
  t.addEventListener('click', () => selectTab(t));
  t.addEventListener('keydown', (e) => {
    if (e.key === 'ArrowRight' || e.key === 'ArrowLeft') { e.preventDefault(); selectTab(tabs[(i + (e.key === 'ArrowRight' ? 1 : tabs.length - 1)) % tabs.length], true); }
  });
});

// ---------- empty state ----------
function emptyState() {
  destroyCharts();
  render(main, html`<section class="panel empty" aria-labelledby="empty-h">
    <div class="stack" style="gap:var(--s-2)"><span class="label">No run yet</span>
      <h2 id="empty-h">Point brench at an endpoint you own and press Start.</h2>
      <p class="empty-lede">You will see every second of the run live, then a full report: what your users waited at p50, p99 and p99.9, where the time went, and whether a slow moment was hidden by the way load was generated.</p></div>
    <div class="principles">
      <div><h3>Every request counts</h3><p>Percentiles come from a histogram of all requests, not a sample. The max is the real max.</p></div>
      <div><h3>Measured from when it was due</h3><p>In fixed-rate mode, time spent waiting in line counts, because your users would have waited too.</p></div>
      <div><h3>Per second, not averaged</h3><p>Charts show each second on its own, so a stall looks like a stall instead of a dip in a running mean.</p></div>
    </div>
  </section>`);
}

function showReport(result, ctx = {}) {
  live = null;
  currentId = result && result.test ? result.test.id : null;
  renderReport(main, result, ctx);
}

// ---------- run lifecycle ----------
async function start() {
  const cfg = collectConfig();
  const problem = validate(cfg);
  if (problem) { toast(problem, true); return; }
  setRunning(true);
  live = new LiveRun(main, cfg, { onFinal: finished, announce });
  announce('Run starting.');
  if (matchMedia('(max-width: 1080px)').matches) main.scrollIntoView({ behavior: 'smooth', block: 'start' });
  try {
    const r = await fetch('/api/tests', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(cfg) });
    const d = await r.json().catch(() => ({}));
    if (!r.ok) throw new Error(d.error || `server answered ${r.status}`);
    currentId = d.id;
    live.connect(d.id);
  } catch (e) {
    setRunning(false); live = null;
    errorView(main, 'The run did not start.', e.message);
    announce(`Run did not start: ${e.message}`);
  }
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
});

// ---------- dev fixtures: ?fixture=report-v2 (add &live=1 to replay it live) ----------
const params = new URLSearchParams(location.search);
const fx = params.get('fixture');
if (fx && /^[a-z0-9-]{1,40}$/.test(fx)) {
  const banner = html`<div class="banner no-print">${icon('info')}<p><strong>Fixture data.</strong> A hand-made sample report (<code>web/fixtures/${fx}.json</code>), not a real run. Remove <code>?fixture</code> from the address to leave.</p></div>`;
  fetch(`fixtures/${fx}.json`).then((r) => { if (!r.ok) throw new Error(`no fixture named "${fx}"`); return r.json(); }).then((d) => {
    applyConfig(d.test && d.test.config);
    if (params.get('live') === '1') {
      live = new LiveRun(main, d.test.config, { onFinal: (res) => { showReport(res, { banner, reportLink: false }); }, announce });
      live.replay(d);
    } else showReport(d, { banner, reportLink: false });
  }).catch((e) => errorView(main, 'Fixture not loaded.', e.message));
} else {
  emptyState();
}
