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
/** milliseconds with sensible precision: 0.42, 4.21, 42.1, 421, 4,210 */
export function fmtMs(v) {
  if (!isNum(v)) return '—';
  if (v === 0) return '0';
  const a = Math.abs(v);
  if (a >= 1000) return nf0.format(v);
  if (a >= 100) return v.toFixed(0);
  if (a >= 10) return v.toFixed(1);
  return v.toFixed(2);
}
/** latency with unit, switches to seconds past 10 s */
export function fmtDur(v) {
  if (!isNum(v)) return '—';
  if (Math.abs(v) >= 10000) return (v / 1000).toFixed(1) + ' s';
  return fmtMs(v) + ' ms';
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
  return `${v % 1 === 0 ? v : v.toFixed(1)} s`;
}
export function fmtWhen(iso) {
  if (!iso) return '—';
  const d = new Date(iso);
  if (isNaN(d)) return '—';
  return d.toLocaleString(undefined, { year: 'numeric', month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit', timeZoneName: 'short' });
}
export const statusClass = (code) => {
  code = Number(code);
  if (code === 0) return 'net';
  if (code >= 500) return '5xx';
  if (code >= 400) return '4xx';
  return 'ok';
};
export const statusLabel = (code) => (Number(code) === 0 ? 'no response' : String(code));

// ---------- misc ----------
let toastTimer;
export function toast(msg, isError = false) {
  const t = $('toast');
  t.textContent = msg;
  t.classList.toggle('err', isError);
  t.hidden = false;
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => { t.hidden = true; }, isError ? 5000 : 3000);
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

export function safeFileName(s) {
  return String(s || 'run').replace(/[^a-z0-9._-]+/gi, '-').replace(/^-+|-+$/g, '').slice(0, 60) || 'run';
}
