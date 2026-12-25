// Inline field help: a small (?) button on every field marked data-help="key".
// It opens a short note (what the field means, and a sensible value) from
// HELP in hints.js. The note is also the field's accessible description, so a
// screen reader hears it without opening anything. One note open at a time;
// Esc or a click elsewhere closes it.
//
// Keyboard: the ? buttons are not tab stops (30-odd of them would double the
// Tab presses through the form). From inside a field, Ctrl+/ (Cmd+/ on a Mac)
// shows or hides that field's note, and Esc closes it and stays in the field.
// The control says so in aria-keyshortcuts; the ? overlay lists the key.
import { HELP } from './hints.js';

let seq = 0;
let openBtn = null;
let returnTo = null; // where Esc puts focus back: the field the note was opened from

/** The help key, as aria-keyshortcuts names it and as the ? overlay shows it. */
export const HELP_KEYS = 'Control+/ Meta+/';

function close() {
  if (!openBtn) return;
  openBtn.setAttribute('aria-expanded', 'false');
  const pop = document.getElementById(openBtn.getAttribute('aria-controls'));
  if (pop) pop.hidden = true;
  openBtn = null; returnTo = null;
}

// Opens (or, when it is open, closes) the note of the field holding el.
function toggleFor(el) {
  const field = el && el.closest && el.closest('.has-help');
  const btn = field && field.querySelector(':scope > .help-btn');
  if (!btn) return false;
  const back = document.activeElement;
  btn.click();
  if (openBtn === btn) returnTo = back;
  return true;
}

function labelOf(field) {
  // the visible label text: the first span or label child
  return field.querySelector(':scope > span:not(.hint):not(.help-pop), :scope > label');
}

/** Adds help buttons to every [data-help] field under root that has none yet. */
export function initHelp(root = document) {
  root.querySelectorAll('[data-help]:not([data-help-ready])').forEach((field) => {
    const h = HELP[field.dataset.help];
    if (!h) return;
    field.dataset.helpReady = '1';
    field.classList.add('has-help');
    const n = ++seq;
    const lbl = labelOf(field);
    if (lbl && !lbl.id) lbl.id = `hl-${n}`;
    const pop = document.createElement('span');
    pop.className = 'help-pop';
    pop.id = `help-${n}`;
    pop.hidden = true;
    const what = document.createElement('span');
    what.textContent = h[0];
    const tryIt = document.createElement('span');
    tryIt.className = 'help-try';
    // "Try:" is real text, not CSS content, so the field's accessible description
    // (this note, read even while hidden) says it too: "...arrive. Try: 50 to 200..."
    const tryLbl = document.createElement('strong');
    tryLbl.textContent = 'Try: ';
    tryIt.append(' ', tryLbl, h[1]);
    pop.append(what, tryIt);
    const btn = document.createElement('button');
    btn.type = 'button';
    btn.className = 'help-btn';
    btn.textContent = '?';
    btn.tabIndex = -1; // reachable with Ctrl+/ from the field; see the top of this file
    btn.title = `Help (${/Mac|iPhone|iPad/.test(navigator.platform || '') ? '⌘' : 'Ctrl'}+/ from the field)`;
    btn.setAttribute('aria-expanded', 'false');
    btn.setAttribute('aria-controls', pop.id);
    const text = () => (lbl ? lbl.textContent : [...field.childNodes].filter((x) => x.nodeType === 3).map((x) => x.textContent).join(' '));
    const name = () => text().replace(/\s*\((optional|one per line)\)\s*/i, '').replace(/\s+/g, ' ').trim() || 'this field';
    btn.setAttribute('aria-label', `What is ${name()}?`);
    btn.addEventListener('click', (e) => {
      e.preventDefault(); e.stopPropagation(); // inside a <label>: do not focus the input
      const wasOpen = openBtn === btn;
      close();
      if (!wasOpen) {
        btn.setAttribute('aria-label', `What is ${name()}?`);
        pop.hidden = false; btn.setAttribute('aria-expanded', 'true'); openBtn = btn;
      }
    });
    field.append(btn, pop);
    // The label names the control (it may change, e.g. "Rate (msg/s)"), the note describes it.
    const ctl = field.querySelector('input:not([type="checkbox"]):not([type="radio"]), select, textarea') || field.querySelector('input');
    if (ctl) {
      if (lbl && !ctl.hasAttribute('aria-label') && !ctl.hasAttribute('aria-labelledby') && field.tagName === 'LABEL') ctl.setAttribute('aria-labelledby', lbl.id);
      const d = (ctl.getAttribute('aria-describedby') || '').split(/\s+/).filter(Boolean);
      // the one-line hint under the field first, then the longer note
      const hint = field.querySelector(':scope > .hint');
      if (hint) { if (!hint.id) hint.id = `hh-${n}`; if (!d.includes(hint.id)) d.push(hint.id); }
      ctl.setAttribute('aria-describedby', [...d, pop.id].join(' '));
      ctl.setAttribute('aria-keyshortcuts', HELP_KEYS);
    }
  });
}

document.addEventListener('keydown', (e) => {
  if (e.key === 'Escape' && openBtn) {
    const back = returnTo && returnTo.isConnected ? returnTo : openBtn;
    close(); back.focus(); e.stopPropagation(); e.preventDefault();
    return;
  }
  if ((e.ctrlKey || e.metaKey) && !e.altKey && (e.key === '/' || e.code === 'Slash')) {
    if (toggleFor(document.activeElement)) { e.preventDefault(); e.stopPropagation(); }
  }
}, true);
document.addEventListener('click', (e) => {
  if (openBtn && !e.target.closest('.help-pop')) close();
});

/** For tests: the help keys used in a document and missing from HELP. */
export function missingHelp(root = document) {
  return [...root.querySelectorAll('[data-help]')].map((f) => f.dataset.help).filter((k) => !HELP[k]);
}
