// Help, docs, feedback and the update check: the supporting surfaces of the app.
// Nothing here talks to the internet on its own: docs and feedback are plain links
// the user follows, and the update check runs only when asked (the server asks
// GitHub once, like brench version --check, and keeps the answer for an hour).
import { $, html, render, toast } from './util.js';
import { capabilities } from './share.js';

export const REPO = 'https://github.com/samanx10/brench';
export const DOCS = 'https://samanx10.github.io/brench/docs/';
/** Docs pages the app links to, by topic. */
export const DOC_PAGES = {
  home: `${DOCS}index.html`,
  web: `${DOCS}web-ui.html`,
  reading: `${DOCS}reading-results.html`,
  concepts: `${DOCS}concepts.html`,
  compare: `${DOCS}compare.html`,
  trends: `${DOCS}trends.html`,
  faq: `${DOCS}faq.html`,
};

const view = () => {
  const t = document.querySelector('[role="tab"][aria-selected="true"]');
  return t ? t.id.replace(/^tab-/, '') : 'run';
};
/** "Chrome 131 on Windows": browser family and OS only, never the full user agent. */
export function browserLine(ua = (typeof navigator !== 'undefined' ? navigator.userAgent : '')) {
  const b = /Edg\/(\d+)/.exec(ua) ? `Edge ${/Edg\/(\d+)/.exec(ua)[1]}` : /Firefox\/(\d+)/.exec(ua) ? `Firefox ${/Firefox\/(\d+)/.exec(ua)[1]}`
    : /Chrome\/(\d+)/.exec(ua) ? `Chrome ${/Chrome\/(\d+)/.exec(ua)[1]}` : /Version\/(\d+).*Safari/.exec(ua) ? `Safari ${/Version\/(\d+).*Safari/.exec(ua)[1]}` : 'another browser';
  const os = /Windows/.test(ua) ? 'Windows' : /Mac OS X|Macintosh/.test(ua) ? 'macOS' : /Android/.test(ua) ? 'Android' : /iPhone|iPad/.test(ua) ? 'iOS' : /Linux/.test(ua) ? 'Linux' : 'another OS';
  return `${b} on ${os}`;
}
/**
 * feedbackUrl(version, view, ua): a new GitHub issue with the context filled in:
 * the brench version, the view and the browser. No target, header or result is
 * included; the reporter adds what they choose to share.
 */
export function feedbackUrl(version = 'unknown', where = 'run', ua) {
  const body = [
    '**What happened**', '', '', '**What you expected**', '', '', '**Steps to repeat it**', '1. ', '',
    '---', `brench ${version} · web UI, ${where} view · ${browserLine(ua)}`,
    '(Leave out tokens, internal hostnames and anything else private.)',
  ].join('\n');
  return `${REPO}/issues/new?${new URLSearchParams({ title: `web UI: `, body }).toString()}`;
}

let version = '';
export async function serverVersion() {
  if (version) return version;
  const c = await capabilities();
  version = (c && c.version) || 'unknown';
  return version;
}

/** Asks the server whether a newer release exists. Resolves { ok, text, url, update }. */
export async function checkUpdates() {
  try {
    const r = await fetch('/api/version/check');
    const d = await r.json().catch(() => ({}));
    if (r.status === 404) return { ok: false, text: 'This brench server cannot check for updates. Run brench version --check in a terminal.' };
    if (!r.ok) return { ok: false, text: `Could not check: ${d.error || `server answered ${r.status}`}` };
    return { ok: true, text: d.note || (d.updateAvailable ? `A newer release is available: ${d.latest}.` : 'You have the latest release.'), url: d.latestUrl, update: !!d.updateAvailable, latest: d.latest };
  } catch { return { ok: false, text: 'Could not reach the brench server.' }; }
}

/** Runs the check and shows the answer: in the footer line, plus a banner when a release is newer. */
export async function runUpdateCheck(btn) {
  if (btn) { btn.disabled = true; btn.textContent = 'Checking…'; }
  const res = await checkUpdates();
  if (btn) { btn.disabled = false; btn.textContent = 'Check for updates'; }
  const out = $('updateNote');
  if (out) render(out, res.url && res.update ? html`${res.text} <a href="${res.url}" target="_blank" rel="noopener">Release notes</a>` : res.text);
  if (res.update) showUpdateBanner(res);
  else toast(res.text, !res.ok);
  return res;
}

const DISMISS_KEY = 'brench.update.dismissed';
/** The "new version available" banner, until dismissed for that release. */
export function showUpdateBanner(res) {
  try { if (localStorage.getItem(DISMISS_KEY) === res.latest) return; } catch { /* storage off */ }
  let b = $('updateBanner');
  if (!b) {
    b = document.createElement('div');
    b.id = 'updateBanner'; b.className = 'update-banner no-print'; b.setAttribute('role', 'status');
    document.querySelector('.topbar').after(b);
  }
  render(b, html`<p><strong>brench ${res.latest} is out.</strong> ${res.text} <a href="${res.url || `${REPO}/releases`}" target="_blank" rel="noopener">What changed</a> · <a href="${`${DOCS}reference/install.html`}" target="_blank" rel="noopener">How to upgrade</a></p>
    <button class="btn btn-icon btn-ghost btn-sm" type="button" aria-label="Dismiss until the next release"><svg aria-hidden="true"><use href="#i-x"/></svg></button>`);
  b.querySelector('button').addEventListener('click', () => { try { localStorage.setItem(DISMISS_KEY, res.latest); } catch { /* storage off */ } b.remove(); });
}

/** Fills the footer: version, docs, shortcuts, the update check and the feedback link. */
export async function initFooter() {
  const f = document.querySelector('.foot');
  if (!f) return;
  const v = await serverVersion();
  render(f, html`<span>brench <span class="mono">${v}</span> · numbers from every request, measured from when each request was due.</span>
    <nav class="foot-links" aria-label="Help">
      <a href="${DOC_PAGES.web}" target="_blank" rel="noopener">Docs</a>
      <button class="linkish" type="button" data-foot="keys">Shortcuts <kbd>?</kbd></button>
      <button class="linkish" type="button" data-foot="update" id="footUpdate">Check for updates</button>
      <a href="${feedbackUrl(v, view())}" target="_blank" rel="noopener" data-foot="feedback">Report a problem</a>
      <a href="${REPO}" target="_blank" rel="noopener">Source</a>
    </nav>
    <p class="hint foot-note" id="updateNote" aria-live="polite"></p>`);
  f.querySelector('[data-foot="keys"]').addEventListener('click', () => document.dispatchEvent(new KeyboardEvent('keydown', { key: '?', bubbles: true })));
  f.querySelector('[data-foot="update"]').addEventListener('click', (e) => runUpdateCheck(e.currentTarget));
  // the view changes after the footer is drawn: refresh the link when it is used
  const fb = f.querySelector('[data-foot="feedback"]');
  const sync = () => { fb.href = feedbackUrl(v, view()); };
  fb.addEventListener('pointerdown', sync); fb.addEventListener('focus', sync);
}
