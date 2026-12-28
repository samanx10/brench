// Small shared helpers. Every string that reaches innerHTML goes through html``,
// which escapes interpolated values unless they are already Safe (built by html``).

export const $ = (id) => document.getElementById(id);

export function escapeHtml(s) {
  return String(s)
    .replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;').replace(/'/g, '&#39;');
}

class Safe { constructor(s) { this.s = s; } toString() { return this.s; } }
export const isSafe = (v) => v instanceof Safe;
/** trusted markup: only for constant strings written in this codebase */
export const trusted = (s) => new Safe(String(s));

function part(v) {
  if (v == null || v === false) return '';
  if (v instanceof Safe) return v.s;
  if (Array.isArray(v)) return v.map(part).join('');
  return escapeHtml(v);
}
export function html(strings, ...vals) {
  let out = '';
  strings.forEach((s, i) => { out += s; if (i < vals.length) out += part(vals[i]); });
  return new Safe(out);
}
export function render(node, markup) { node.innerHTML = part(markup); }

export const icon = (name) => trusted(`<svg aria-hidden="true"><use href="#i-${name}"/></svg>`);

// ---------- number formatting ----------
const nf0 = new Intl.NumberFormat('en-US', { maximumFractionDigits: 0 });
export const isNum = (v) => typeof v === 'number' && Number.isFinite(v);
export function fmtInt(v) { return isNum(v) ? nf0.format(Math.round(v)) : '—'; }
/** narrow no-break space (U+202F): joins a number to its unit without a wide mono gap */
export const NNBSP = '\u202F';
/**
 * The one precision rule for every latency in the UI, the HTML report and Markdown:
 * 4 significant figures at 1 ms and above (486.4, 14.86, 5.851; whole numbers with
 * separators from 1,000 up, never rounded further), 3 below 1 ms (0.711, 0.0371) with no
 * padding zeros past 1 µs (0.003, not 0.00300).
 * A bad number is never rounded away. Bare 0 only for exactly 0.
 */
export function fmtMs(v) {
  if (!isNum(v)) return '\u2014';
  if (v === 0) return '0';
  const a = Math.abs(v);
  if (a >= 1000) return nf0.format(v);
  if (a >= 1) return v.toFixed(3 - Math.floor(Math.log10(a)));
  if (a < 0.001) return v < 0 ? '> -0.001' : '< 0.001';
  // Past the third decimal (1 µs, the engine's unit) a trailing zero is padding,
  // not a measured digit: 0.003 rather than 0.00300, 0.0035, but 0.040 and 0.500.
  let s = v.toPrecision(3);
  while (s.length - s.indexOf('.') - 1 > 3 && s.endsWith('0')) s = s.slice(0, -1);
  return s;
}
/** kept as an alias: tables and tiles now share one rule */
export const fmtMsExact = fmtMs;
/** axis ticks: round numbers without trailing zeros (2.5, 250, 1,000) */
export function fmtAxisMs(v) {
  if (!isNum(v)) return '';
  if (Math.abs(v) >= 1000) return nf0.format(v);
  return String(Number(v.toPrecision(4)));
}
/**
 * A recorded latency of exactly 0 is not a measurement: the engine rounds to 1 µs and the
 * clock on some machines (Windows) only steps every ~0.5 ms, so a request that finished
 * inside one step reads 0. Show n/a with this hint instead of a number that looks real.
 */
export const ZERO_LAT_HINT = 'Recorded as 0: the request finished inside one tick of the clock on the machine that ran brench (about 0.5 ms on Windows), so the true value is above 0 but unknown.';
/** latency statistic as text: n/a for a recorded 0 */
export function fmtLat(v) { return v === 0 ? 'n/a' : fmtMs(v); }
export function fmtLatExact(v) { return v === 0 ? 'n/a' : fmtMsExact(v); }
/** latency statistic as markup with its unit: "0.548 ms", or a hinted n/a for a recorded 0 */
export function lat(v, { exact = false, unit = 'ms' } = {}) {
  if (v === 0) return html`<span class="num na" title="${ZERO_LAT_HINT}">n/a</span>`;
  const t = exact ? fmtMsExact(v) : fmtMs(v);
  return html`<span class="num">${t}${isNum(v) && unit ? NNBSP + unit : ''}</span>`;
}
/** number and unit as one mono span: "10 s", "200 req/s" */
export const nu = (num, unit) => html`<span class="num">${num}${unit ? NNBSP + unit : ''}</span>`;
/** seconds with the precision the engine reports (2.997 s stays 2.997 s, not 3.0) */
export function fmtSecExact(v) {
  if (!isNum(v)) return '—';
  if (v >= 120) return fmtSec(v);
  return `${Number.isInteger(v) ? v : Number(v.toFixed(3))}${NNBSP}s`;
}
/** latency with unit, switches to seconds past 10 s */
/** latency with its unit. Stays in ms at any size, so a slow max keeps every digit. */
export function fmtDur(v) {
  if (!isNum(v)) return '—';
  return fmtMs(v) + NNBSP + 'ms';
}
export function fmtRate(v) {
  if (!isNum(v)) return '—';
  if (v === 0) return '0';
  if (Math.abs(v) >= 1000) return nf0.format(v);
  if (Math.abs(v) >= 100) return v.toFixed(0);
  return v.toFixed(1);
}
export function fmtPct(v, d = 2) {
  if (!isNum(v)) return '—';
  if (v === 100 || v === 0) return v.toFixed(0) + '%';
  return v.toFixed(d) + '%';
}
export function fmtSec(v) {
  if (!isNum(v)) return '—';
  if (v >= 3600) return `${Math.floor(v / 3600)}h ${Math.round((v % 3600) / 60)}m`;
  if (v >= 120) return `${Math.floor(v / 60)}m ${Math.round(v % 60)}s`;
  return `${v % 1 === 0 ? v : v.toFixed(1)}${NNBSP}s`;
}
// ---------- time ----------
// One rule everywhere, web and HTML report alike: local time with a numeric GMT offset,
// then UTC in brackets: "23 Dec 2026, 20:25 GMT+5:30 (14:55 UTC)". The UTC part repeats
// the date only when it falls on another day.
const MONTHS = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'];
const p2 = (n) => String(n).padStart(2, '0');
/** "GMT+5:30", "GMT-4", "GMT" from minutes east of UTC */
export function gmtOffset(min) {
  if (!min) return 'GMT';
  const a = Math.abs(min), h = Math.floor(a / 60), m = a % 60;
  return `GMT${min < 0 ? '-' : '+'}${h}${m ? `:${p2(m)}` : ''}`;
}
function parts(d, utc) {
  return utc
    ? { day: d.getUTCDate(), mon: d.getUTCMonth(), yr: d.getUTCFullYear(), hh: d.getUTCHours(), mm: d.getUTCMinutes() }
    : { day: d.getDate(), mon: d.getMonth(), yr: d.getFullYear(), hh: d.getHours(), mm: d.getMinutes() };
}
const dateStr = (x) => `${x.day} ${MONTHS[x.mon]} ${x.yr}`;
const timeStr = (x) => `${p2(x.hh)}:${p2(x.mm)}`;
/** local part only: "23 Dec 2026, 20:25 GMT+5:30" (tables, where width is tight) */
export function fmtWhenShort(iso) {
  if (!iso) return '\u2014';
  const d = new Date(iso);
  if (isNaN(d)) return '\u2014';
  const l = parts(d, false);
  return `${dateStr(l)}, ${timeStr(l)} ${gmtOffset(-d.getTimezoneOffset())}`;
}
/** "23 Dec 2026, 20:25 GMT+5:30 (14:55 UTC)" */
export function fmtWhen(iso) {
  const short = fmtWhenShort(iso);
  if (short === '\u2014') return short;
  const d = new Date(iso);
  const l = parts(d, false), u = parts(d, true);
  const sameDay = l.day === u.day && l.mon === u.mon && l.yr === u.yr;
  if (!d.getTimezoneOffset()) return `${dateStr(u)}, ${timeStr(u)} UTC`;
  return `${short} (${sameDay ? '' : `${dateStr(u)}, `}${timeStr(u)} UTC)`;
}
/** UTC only: "2 Jan 2006, 15:04 UTC" */
export function fmtWhenUTC(iso) {
  if (!iso) return '\u2014';
  const d = new Date(iso);
  if (isNaN(d)) return '\u2014';
  const u = parts(d, true);
  return `${dateStr(u)}, ${timeStr(u)} UTC`;
}
/**
 * relTime(iso, now): "just now", "5 min ago", "3 h ago", "yesterday", "4 days ago";
 * '' when the time is a week or more away (or in the future by more than a minute),
 * so callers fall back to the date.
 */
export function relTime(iso, now = Date.now()) {
  const t = new Date(iso).getTime();
  if (!Number.isFinite(t)) return '';
  const s = Math.round((now - t) / 1000);
  if (s < -60) return '';
  if (s < 45) return 'just now';
  const m = Math.round(s / 60);
  if (m < 60) return `${m} min ago`;
  const h = Math.round(s / 3600);
  if (h < 24) return `${h} h ago`;
  const d = Math.round(s / 86400);
  if (d === 1) return 'yesterday';
  if (d < 7) return `${d} days ago`;
  return '';
}
/**
 * <time> for a moment. Default: the full local + UTC text, then how long ago.
 * { short: true } (tables): how long ago when within a week, else the local date;
 * the exact local and UTC time is in the tooltip either way. Relative text is kept
 * fresh by a minute timer (refreshTimes).
 */
export function whenTag(iso, { short = false } = {}) {
  if (!iso) return '\u2014';
  const rel = relTime(iso);
  if (short) return html`<time datetime="${iso}" title="${fmtWhen(iso)}" data-rel="short">${rel || fmtWhenShort(iso)}</time>`;
  return html`<time datetime="${iso}" title="${fmtWhen(iso)}" data-rel="long">${fmtWhen(iso)}${rel ? ` \u00b7 ${rel}` : ''}</time>`;
}
/** Re-renders the relative part of every <time data-rel> under root. */
export function refreshTimes(root = document) {
  root.querySelectorAll('time[data-rel]').forEach((t) => {
    const iso = t.getAttribute('datetime');
    const rel = relTime(iso);
    t.textContent = t.dataset.rel === 'short' ? (rel || fmtWhenShort(iso)) : `${fmtWhen(iso)}${rel ? ` \u00b7 ${rel}` : ''}`;
  });
}
if (typeof setInterval === 'function' && typeof document !== 'undefined' && document.querySelectorAll) {
  const tm = setInterval(() => refreshTimes(), 60000);
  if (tm && tm.unref) tm.unref(); // node (tests): never keep the process alive
}
// ---------- urls ----------
/** host + path, no scheme or query: "api.example.com/v1/orders". Keeps a leading method. */
export function shortUrl(u) {
  const s = String(u || '').trim();
  const m = /^([A-Z]+ )?(\S+)$/.exec(s);
  if (!m) return s;
  try { const x = new URL(m[2]); return (m[1] || '') + x.host + (x.pathname === '/' ? '' : x.pathname); } catch { return s; }
}
/** one line, ellipsis at the end, the full URL in the tooltip; never breaks mid-word */
export const urlTag = (u) => (u ? html`<span class="u-trunc" title="${u}">${shortUrl(u)}</span>` : '');

export const statusClass = (code) => {
  code = Number(code);
  if (code === 0) return 'net';
  if (code >= 500) return '5xx';
  if (code >= 400) return '4xx';
  return 'ok';
};
export const statusLabel = (code) => (Number(code) === 0 ? 'no response' : String(code));

// ---------- misc ----------
/**
 * Copies text and confirms in place: the button reads "Copied ✓" for 1.6 s, then its
 * own label again (a polite live region repeats it for screen readers). On failure it
 * says so in a toast instead.
 */
export async function copyWithFeedback(btn, text) {
  let ok = false;
  try { await navigator.clipboard.writeText(text); ok = true; } catch {
    const ta = document.createElement('textarea');
    ta.value = text; ta.setAttribute('readonly', ''); ta.style.position = 'fixed'; ta.style.opacity = '0';
    document.body.appendChild(ta); ta.select();
    try { ok = document.execCommand('copy'); } catch { /* old browser */ }
    ta.remove();
  }
  if (!ok) { toast('Could not copy: your browser blocked clipboard access. Select the text and copy it yourself.', true); return false; }
  if (btn) {
    if (!btn.dataset.label) btn.dataset.label = btn.innerHTML;
    clearTimeout(btn._copied);
    btn.classList.add('is-copied');
    btn.innerHTML = 'Copied \u2713';
    btn._copied = setTimeout(() => { btn.innerHTML = btn.dataset.label; btn.classList.remove('is-copied'); }, 1600);
  }
  const sr = document.getElementById('srCopy');
  if (sr) { sr.textContent = ''; setTimeout(() => { sr.textContent = 'Copied to the clipboard.'; }, 30); }
  return true;
}

let toastTimer;
let toastClose = null; // the action toast's close, when one is showing
export function toast(msg, isError = false) {
  const t = $('toast');
  if (toastClose) toastClose(false);
  t.textContent = msg;
  t.classList.toggle('err', isError);
  t.hidden = false;
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => { t.hidden = true; }, isError ? 5000 : 3000);
}

/**
 * A toast with one button (Undo). It stays ms milliseconds, longer while the
 * pointer or focus is on it; Esc on the button closes it. onClose(hadFocus) runs
 * when it goes, with whether focus was inside it. Returns the button.
 */
export function toastAction(msg, actionText, onAction, { ms = 10000, label = '', onClose = null } = {}) {
  const t = $('toast');
  if (toastClose) toastClose(false);
  clearTimeout(toastTimer);
  const text = document.createElement('span');
  text.textContent = msg;
  const b = document.createElement('button');
  b.type = 'button'; b.className = 'toast-act'; b.textContent = actionText;
  if (label) b.setAttribute('aria-label', label);
  t.replaceChildren(text, b);
  t.classList.remove('err'); t.classList.add('has-act');
  t.hidden = false;
  let left = ms, since = Date.now(), done = false;
  const close = (byUser) => {
    if (done) return;
    done = true; toastClose = null;
    clearTimeout(toastTimer);
    const hadFocus = t.contains(document.activeElement);
    t.hidden = true; t.classList.remove('has-act');
    t.onmouseenter = t.onmouseleave = t.onfocusin = t.onfocusout = null;
    if (onClose) onClose(hadFocus || byUser);
  };
  toastClose = close;
  const arm = () => { since = Date.now(); clearTimeout(toastTimer); toastTimer = setTimeout(() => close(false), Math.max(1000, left)); };
  const hold = () => { clearTimeout(toastTimer); left -= Date.now() - since; };
  t.onmouseenter = hold; t.onfocusin = hold;
  t.onmouseleave = () => { if (!t.contains(document.activeElement)) arm(); };
  t.onfocusout = (e) => { if (!t.contains(e.relatedTarget)) arm(); };
  b.addEventListener('click', () => { close(true); onAction(); });
  b.addEventListener('keydown', (e) => { if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); close(true); } });
  arm();
  return b;
}

export function download(name, text, type) {
  const blob = new Blob([text], { type });
  const a = document.createElement('a');
  a.href = URL.createObjectURL(blob);
  a.download = name;
  document.body.appendChild(a);
  a.click();
  a.remove();
  setTimeout(() => URL.revokeObjectURL(a.href), 1000);
}

export function cssVar(name) {
  return getComputedStyle(document.documentElement).getPropertyValue(name).trim();
}

// One rule with safeFileName in internal/server/csv.go (server downloads):
// runs of anything else become '-', cut to 60, dashes and dots at the ends go.
export function safeFileName(s) {
  return String(s || 'run').replace(/[^a-z0-9._-]+/gi, '-').slice(0, 60).replace(/^[-.]+|[-.]+$/g, '') || 'run';
}
