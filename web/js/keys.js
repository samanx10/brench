// Keyboard shortcuts, a help dialog and a small command palette (Ctrl/Cmd+K).
// Self-contained: it drives the page through the same buttons a mouse would use,
// so it needs no hooks into the other modules. Tabs are found generically by
// [role=tab] with id "tab-<name>", so views added later get shortcuts for free.
import { $, html, render, icon, toast, relTime, shortUrl } from './util.js';
import { copyCli, useDemo, applyPreset, PRESETS, downloadConfig, collectConfig, validate, refreshLocal } from './config.js';
import { normalize } from './normalize.js';
import { openRun } from './history.js';
import { capabilities } from './share.js';
import { allowLocal, blockLocal } from './local.js';
import { DOC_PAGES, feedbackUrl, serverVersion, runUpdateCheck } from './support.js';

const isMac = /Mac|iPhone|iPad/.test(navigator.platform || navigator.userAgent);
const MOD = isMac ? '⌘' : 'Ctrl';

const tabs = () => [...document.querySelectorAll('[role="tablist"] [role="tab"]')].filter((t) => !t.hidden);
const tabName = (t) => t.id.replace(/^tab-/, '');
const visible = (el) => el && !el.hidden && !el.disabled && el.offsetParent !== null;

function goTab(name) {
  const t = $(`tab-${name}`);
  if (!t) return false;
  t.click();
  return true;
}
function startRun() {
  goTab('run');
  const b = $('startBtn');
  if (!b || b.hidden || b.disabled) { toast('A run is already going. Press S to stop it.'); return; }
  $('configForm').requestSubmit();
}
function stopRun() {
  const b = $('stopBtn');
  if (b && !b.hidden && !b.disabled) b.click();
  else toast('Nothing is running.');
}
function focusUrl() {
  goTab('run');
  const form = $('configForm');
  // on small screens the form may be folded into its summary bar
  if (form && form.classList.contains('has-results') && !form.classList.contains('editing')) {
    const edit = form.querySelector('#configBar button');
    if (edit && visible(edit)) edit.click();
  }
  const sect = $('url') && $('url').closest('details');
  if (sect) sect.open = true;
  const u = $('url');
  if (u && !u.disabled) { u.focus(); u.select(); }
}

// Form sections by name, for "Jump to …" in the palette.
const SECTIONS = [['Target', 'url'], ['Load model', 'rate'], ['Advanced', 'maxDialsPerSec'], ['Scenario', 'scenarioOn'], ['Test data', 'dataRows'], ['Checks', 'checks'], ['Pass / fail gates', 'slo'], ['Saved setups', 'profileName']];
function jumpTo(fieldId) {
  goTab('run');
  const form = $('configForm');
  if (form && form.classList.contains('has-results') && !form.classList.contains('editing')) {
    const edit = form.querySelector('#configBar button');
    if (edit && visible(edit)) edit.click();
  }
  const f = $(fieldId);
  if (!f) return;
  const d = f.closest('details');
  if (d) { d.open = true; d.querySelector('summary').scrollIntoView({ block: 'start', behavior: 'auto' }); }
  if (visible(f) && !f.disabled) f.focus({ preventScroll: true });
  else if (d) d.querySelector('summary').focus();
}
const openUrl = (u) => { window.open(u, '_blank', 'noopener'); };

// Recent runs and the server's local-target switch, fetched when the palette opens.
let recent = [];
let localSt = null;
async function loadDynamic() {
  try {
    const r = await fetch('/api/tests?limit=6&offset=0');
    if (r.ok) {
      const d = await r.json();
      recent = (d.tests || []).map(normalize).filter((v) => v.id);
    }
  } catch { /* offline: no recent runs */ }
  try { const c = await capabilities(); localSt = c && c.localTargets; } catch { localSt = null; }
}
function dynamicCommands() {
  const list = recent.map((v) => {
    const when = relTime(v.createdAt);
    return { id: `run-${v.id}`, label: `Open run: ${v.name || shortUrl(v.target)}${when ? ` · ${when}` : ''}`, keys: [], group: 'Recent runs', run: () => openRun(v.id) };
  });
  if (localSt && !localSt.allowed && !localSt.loopback && localSt.toggle) list.push({ id: 'local-allow-loopback', label: 'Allow this machine only (loopback, until brench serve stops)', keys: [], group: 'Actions', run: async () => { if (await allowLocal(null, 'loopback')) refreshLocal(); } });
  if (localSt && !localSt.allowed && localSt.toggle) list.push({ id: 'local-allow', label: 'Allow local and private targets (until brench serve stops)', keys: [], group: 'Actions', run: async () => { if (await allowLocal(null, 'private')) refreshLocal(); } });
  if (localSt && localSt.session) list.push({ id: 'local-block', label: 'Block local targets again', keys: [], group: 'Actions', run: async () => { if (await blockLocal()) refreshLocal(); } });
  return list;
}

function demo() { goTab('run'); useDemo().then((ok) => { if (ok) toast('Demo target set. Press R to start.'); }); }
function saveFile() {
  const cfg = collectConfig();
  const problem = validate(cfg);
  if (problem) toast(problem, true); else downloadConfig(cfg);
}

// what applies right now: a run is going when Stop is showing
const running = () => { const b = $('stopBtn'); return !!b && !b.hidden && !b.disabled; };
const canStart = () => { const b = $('startBtn'); return !!b && !b.hidden && !b.disabled; };
const canLink = () => { const b = $('shareConfig'); return !!b && !b.disabled; };

function commands() {
  const list = [
    { id: 'start', label: 'Start run', keys: ['R'], run: startRun, when: canStart },
    { id: 'stop', label: 'Stop the run', keys: ['S'], run: stopRun, when: running },
    { id: 'url', label: 'Edit the target URL', keys: ['/'], run: focusUrl },
  ];
  tabs().forEach((t, i) => list.push({ id: `tab-${tabName(t)}`, label: `Go to ${t.textContent.trim()}`, keys: [String(i + 1)], run: () => t.click() }));
  list.push(
    { id: 'theme', label: 'Switch theme (light / dark)', keys: ['T'], run: () => $('themeBtn').click() },
    { id: 'curl', label: 'Import a curl command', keys: ['I'], run: () => { goTab('run'); $('curlBtn').click(); } },
    { id: 'cli', label: 'Copy the CLI command for this setup', keys: ['C'], run: () => copyCli() },
    { id: 'file', label: 'Download the setup as a config file', keys: [], run: saveFile },
    { id: 'demo', label: 'Use the built-in demo target', keys: ['D'], run: demo, when: canStart },
    ...PRESETS.map((p) => ({ id: `preset-${p.id}`, label: `Preset: ${p.title} (${p.sub})`, keys: [], run: () => { goTab('run'); applyPreset(p.id); }, when: canStart })),
    { id: 'sample', label: 'Open the sample report', keys: [], run: () => { location.href = '?fixture=report-v2'; } },
    { id: 'link', label: 'Copy config link', keys: [], run: () => { const b = $('shareConfig'); if (b && !b.disabled) b.click(); else toast('The config link is available when no run is going.', true); }, when: canLink },
    { id: 'help', label: 'Keyboard shortcuts', keys: ['?'], run: openHelp },
    ...SECTIONS.map(([name, field]) => ({ id: `jump-${field}`, label: `Jump to: ${name}`, keys: [], group: 'Go to', run: () => jumpTo(field) })),
    { id: 'docs', label: 'Open the docs: the web UI', keys: [], group: 'Help', run: () => openUrl(DOC_PAGES.web) },
    { id: 'docs-reading', label: 'Open the docs: reading a report', keys: [], group: 'Help', run: () => openUrl(DOC_PAGES.reading) },
    { id: 'docs-faq', label: 'Open the docs: FAQ', keys: [], group: 'Help', run: () => openUrl(DOC_PAGES.faq) },
    { id: 'update', label: 'Check for updates', keys: [], group: 'Help', run: () => runUpdateCheck($('footUpdate')) },
    { id: 'feedback', label: 'Report a problem on GitHub', keys: [], group: 'Help', run: async () => openUrl(feedbackUrl(await serverVersion(), (document.querySelector('[role="tab"][aria-selected="true"]') || { id: 'tab-run' }).id.replace(/^tab-/, ''))) },
    ...dynamicCommands(),
  );
  // actions that do not apply in the current state are left out, not shown greyed
  return list.filter((c) => !c.when || c.when());
}

// ---------- dialogs ----------
function dialog(id, title) {
  let d = $(id);
  if (d) return d;
  d = document.createElement('dialog');
  d.id = id; d.className = 'kdialog'; d.setAttribute('aria-labelledby', `${id}-h`);
  document.body.appendChild(d);
  d.addEventListener('click', (e) => { if (e.target === d) d.close(); }); // backdrop click
  d.dataset.title = title;
  return d;
}
const keyCaps = (keys) => keys.map((k) => html`<kbd>${k}</kbd>`);

function openHelp() {
  const d = dialog('keysDialog', 'Keyboard shortcuts');
  const rows = [
    [['R'], 'Start a run with the current setup'],
    [['S'], 'Stop the running test'],
    [['/'], 'Jump to the URL field'],
    [[MOD, '/'], 'In a form field: show or hide its help note (the ? buttons are skipped by Tab; Esc closes the note)'],
    [tabs().map((_, i) => String(i + 1)), `Switch view: ${tabs().map((t) => t.textContent.trim()).join(', ')}`],
    [['G', 'R'], 'Go to Run (then H History, C Compare, L LLM)'],
    [['T'], 'Switch light / dark theme'],
    [['I'], 'Import a curl command'],
    [['C'], 'Copy the CLI command for the current setup'],
    [['D'], 'Use the built-in demo target'],
    [[MOD, 'K'], 'Command palette'],
    [['?'], 'This list'],
    [['Esc'], 'Close a dialog'],
  ];
  render(d, html`<div class="stack">
    <div class="row" style="justify-content:space-between"><h2 id="keysDialog-h">Keyboard shortcuts</h2>
      <button class="btn btn-icon btn-ghost" type="button" data-close aria-label="Close">${icon('x')}</button></div>
    <table class="tbl keys-tbl"><tbody>${rows.map(([k, what]) => html`<tr><td>${keyCaps(k)}</td><td>${what}</td></tr>`)}</tbody></table>
    <p class="hint">More in the docs: <a href="${DOC_PAGES.web}" target="_blank" rel="noopener">the web UI</a> · <a href="${DOC_PAGES.reading}" target="_blank" rel="noopener">reading a report</a>.</p>
    <p class="hint">Single-key shortcuts are ignored while you type in a field (press <kbd>Esc</kbd> first to leave it); <kbd>${MOD}</kbd> <kbd>K</kbd> works anywhere, <kbd>${MOD}</kbd> <kbd>/</kbd> inside a field.</p>
  </div>`);
  d.querySelector('[data-close]').addEventListener('click', () => d.close());
  if (!d.open) d.showModal();
  d.querySelector('[data-close]').focus();
}

let palSel = 0;
function openPalette() {
  const d = dialog('paletteDialog', 'Command palette');
  render(d, html`<div class="palette">
    <h2 id="paletteDialog-h" class="sr-only">Command palette</h2>
    <input type="text" id="palInput" aria-label="Command" role="combobox" aria-expanded="true" aria-controls="palList" aria-autocomplete="list" placeholder="Type a command…" autocomplete="off" spellcheck="false">
    <ul id="palList" role="listbox" aria-label="Commands"></ul>
    <p class="hint pal-foot"><kbd>↑</kbd> <kbd>↓</kbd> to move · <kbd>Enter</kbd> to run · <kbd>Esc</kbd> to close</p>
  </div>`);
  const input = d.querySelector('#palInput');
  const list = d.querySelector('#palList');
  let all = commands();
  let shown = all;
  loadDynamic().then(() => { if (d.open) { all = commands(); draw(); } });
  const draw = () => {
    const q = input.value.trim().toLowerCase();
    // every word must match, in any order: "run check" finds "Open run: checkout"
    const words = q.split(/\s+/).filter(Boolean);
    shown = words.length ? all.filter((c) => words.every((w) => c.label.toLowerCase().includes(w) || c.id.includes(w))) : all;
    palSel = Math.min(palSel, Math.max(0, shown.length - 1));
    render(list, shown.length
      ? shown.map((c, i) => html`<li role="option" id="${`pal-${c.id}`}" aria-selected="${String(i === palSel)}" data-i="${i}"><span>${c.label}</span><span class="pal-keys">${c.group ? html`<span class="pal-group">${c.group}</span>` : ''}${keyCaps(c.keys)}</span></li>`)
      : html`<li class="pal-empty" role="option" aria-disabled="true">No command matches “${input.value}”.</li>`);
    if (shown[palSel]) { input.setAttribute('aria-activedescendant', `pal-${shown[palSel].id}`); list.children[palSel].scrollIntoView({ block: 'nearest' }); } else input.removeAttribute('aria-activedescendant');
  };
  const run = (c) => { if (!c) return; d.close(); setTimeout(c.run, 0); };
  input.addEventListener('input', () => { palSel = 0; draw(); });
  input.addEventListener('keydown', (e) => {
    if (e.key === 'ArrowDown') { e.preventDefault(); palSel = (palSel + 1) % Math.max(1, shown.length); draw(); }
    else if (e.key === 'ArrowUp') { e.preventDefault(); palSel = (palSel - 1 + shown.length) % Math.max(1, shown.length); draw(); }
    else if (e.key === 'Enter') { e.preventDefault(); run(shown[palSel]); }
  });
  list.addEventListener('mousemove', (e) => { const li = e.target.closest('li[data-i]'); if (li && Number(li.dataset.i) !== palSel) { palSel = Number(li.dataset.i); draw(); } });
  list.addEventListener('click', (e) => { const li = e.target.closest('li[data-i]'); if (li) run(shown[Number(li.dataset.i)]); });
  palSel = 0; draw();
  if (!d.open) d.showModal();
  input.focus();
}

// ---------- key handling ----------
const typing = (el) => el && (el.isContentEditable || /^(INPUT|TEXTAREA|SELECT)$/.test(el.tagName));
let gPending = 0;
const G_TARGETS = { r: 'run', h: 'history', c: 'compare', l: 'llm', f: 'find' };

document.addEventListener('keydown', (e) => {
  if ((e.ctrlKey || e.metaKey) && !e.altKey && e.key.toLowerCase() === 'k') {
    e.preventDefault();
    const p = $('paletteDialog');
    if (p && p.open) p.close(); else { document.querySelectorAll('dialog[open]').forEach((x) => x.close()); openPalette(); }
    return;
  }
  if (e.defaultPrevented || e.ctrlKey || e.metaKey || e.altKey) return;
  if (e.key === 'Escape') {
    const open = document.querySelector('dialog[open]');
    if (open) { open.close(); e.preventDefault(); } else if (typing(e.target)) e.target.blur();
    return;
  }
  if (typing(e.target) || document.querySelector('dialog[open]')) return;
  const k = e.key;
  if (gPending && Date.now() - gPending < 1200) {
    gPending = 0;
    const name = G_TARGETS[k.toLowerCase()];
    if (name && goTab(name)) e.preventDefault();
    return;
  }
  gPending = 0;
  if (k === 'g' || k === 'G') { gPending = Date.now(); return; }
  if (k === '?') { e.preventDefault(); openHelp(); return; }
  if (k === '/') { e.preventDefault(); focusUrl(); return; }
  if (/^[1-9]$/.test(k)) { const t = tabs()[Number(k) - 1]; if (t) { e.preventDefault(); t.click(); t.focus(); } return; }
  switch (k.toLowerCase()) {
    case 'r': e.preventDefault(); startRun(); break;
    case 's': e.preventDefault(); stopRun(); break;
    case 't': e.preventDefault(); $('themeBtn').click(); break;
    case 'i': e.preventDefault(); goTab('run'); $('curlBtn').click(); break;
    case 'c': e.preventDefault(); copyCli(); break;
    case 'd': e.preventDefault(); if (canStart()) demo(); else toast('A run is going: the form is locked until it ends.'); break;
    default:
  }
});
