// Local targets (S16 W3): brench serve blocks private and local addresses unless
// started with --allow-private. When only this machine can reach the server (a
// loopback listener, no --allowed-hosts, no --cors), the page may turn local
// targets on until the server stops (POST /api/local-targets); that is the same
// switch --allow-private sets, and serve's safety model already allows it on
// loopback. Anywhere else the page shows the exact restart command instead.
import { html, toast, copyWithFeedback } from './util.js';
import { capabilities, refreshCapabilities } from './share.js';

/** The server's local-target state, or null on an older server. */
export async function localState() {
  const c = await capabilities();
  return c && c.localTargets && typeof c.localTargets === 'object' ? c.localTargets : null;
}

/** The host of a URL or HOST:PORT, without brackets; '' when it does not parse. */
export function hostOf(u) {
  try {
    const t = String(u || '').trim();
    return new URL(/^[a-z][a-z0-9+.-]*:\/\//i.test(t) ? t : `grpc://${t}`).hostname.replace(/^\[|\]$/g, '').toLowerCase();
  } catch { return ''; }
}
/** A loopback, private, link-local, shared or unspecified host: what brench blocks by default. */
export const isPrivateHost = (u) => {
  try {
    if (!/^[a-z]+:\/\//i.test(u)) u = `grpc://${u}`; // host:port
    const h = new URL(u).hostname.replace(/^\[|\]$/g, '');
    return h === 'localhost' || /\.localhost\.?$/.test(h) || /^127\./.test(h) || /^10\./.test(h) || /^192\.168\./.test(h) || /^172\.(1[6-9]|2\d|3[01])\./.test(h)
      || /^169\.254\./.test(h) || /^100\.(6[4-9]|[7-9]\d|1[01]\d|12[0-7])\./.test(h) || /^0\./.test(h) || h === '::' || h === '::1' || /^f[cd][0-9a-f]{2}:/i.test(h) || /^fe[89ab][0-9a-f]:/i.test(h) || /\.local$/.test(h);
  } catch { return false; }
};
/** This machine: 127.0.0.0/8, ::1 or a localhost name (what --allow-loopback allows). */
export function isLoopbackHost(u) {
  const h = hostOf(u).replace(/\.$/, '');
  return h === 'localhost' || h.endsWith('.localhost') || /^127\.\d+\.\d+\.\d+$/.test(h) || h === '::1' || h === '::ffff:127.0.0.1' || /^::ffff:7f/.test(h);
}
/**
 * The narrowest flag a terminal run of urls needs: '' (all public), '--allow-loopback'
 * (only this machine) or '--allow-private'.
 */
export function privateFlag(urls) {
  const priv = (urls || []).filter((u) => u && isPrivateHost(u));
  if (!priv.length) return '';
  return priv.every(isLoopbackHost) ? '--allow-loopback' : '--allow-private';
}
/** Whether the server's current state lets a run reach url (null st: unknown, say yes). */
export function localAllows(st, url) {
  if (!st || st.allowed) return true;
  return !!st.loopback && isLoopbackHost(url);
}

/**
 * Markup for "local targets are blocked here": switches when the page may use them,
 * else the restart command with a copy button. '' when the target is allowed already.
 * `why` is the lead sentence for the place it is shown in; `target` is the blocked URL
 * or host when known: a loopback target is offered "this machine only" first, a
 * private-network target only the wider switch (the narrow one would not help).
 */
export function localMarkup(st, why = 'This target is on your machine or private network, and brench serve blocks those unless you allow them.', target = '') {
  if (!st || st.allowed) return '';
  const known = !!hostOf(target);
  const loop = !known || isLoopbackHost(target);
  if (known && localAllows(st, target)) return '';
  const offerLoop = loop && !st.loopback;
  const cmd = offerLoop ? (st.restartLoopback || 'brench serve --allow-loopback') : (st.restart || 'brench serve --allow-private');
  if (st.toggle) {
    return html`<div class="local-box" data-local>
      <p>${why}</p>
      <div class="row row-wrap">${offerLoop
        ? html`<button class="btn btn-primary" type="button" data-local-allow="loopback">Allow this machine</button><button class="btn" type="button" data-local-allow="private">Allow private networks too</button>`
        : html`<button class="btn btn-primary" type="button" data-local-allow="private">Allow private networks</button>`}</div>
      <p class="hint">Until brench serve stops. ${offerLoop
        ? html`<b>This machine</b> allows 127.0.0.1, ::1 and localhost only, as <code>--allow-loopback</code>; <b>private networks</b> also allows addresses such as 10.x and 192.168.x, as <code>--allow-private</code>.`
        : html`Only this machine can reach this server, so it is the same as <code>--allow-private</code>.`}</p>
    </div>`;
  }
  return html`<div class="local-box" data-local>
    <p>${why}${st.reason ? html` ${st.reason}.` : ''}</p>
    <div class="cmd-line"><code>${cmd}</code><button class="btn btn-sm" type="button" data-local-copy="${cmd}">Copy</button></div>
    <p class="hint">Stop the server (Ctrl-C in its terminal), start it with this command plus your other flags, then reload this page.</p>
  </div>`;
}

/** Wires the buttons localMarkup drew inside root. onAllowed runs after a switch is on. */
export function wireLocal(root, st, onAllowed) {
  const copy = root.querySelector('[data-local-copy]');
  if (copy) copy.addEventListener('click', () => copyWithFeedback(copy, copy.dataset.localCopy || (st && st.restart) || 'brench serve --allow-private'));
  root.querySelectorAll('[data-local-allow]').forEach((allow) => allow.addEventListener('click', async () => {
    if (await allowLocal(allow, allow.dataset.localAllow || 'private')) onAllowed && onAllowed(allow.dataset.localAllow || 'private');
  }));
}

/**
 * Turns local targets on for this server session. scope: 'loopback' (this machine
 * only, as --allow-loopback) or 'private' (every private address). Resolves true on success.
 */
export async function allowLocal(btn, scope = 'private') {
  const boxBtns = btn && btn.closest('[data-local]') ? [...btn.closest('[data-local]').querySelectorAll('[data-local-allow]')] : (btn ? [btn] : []);
  boxBtns.forEach((b) => { b.disabled = true; });
  try {
    const r = await fetch('/api/local-targets', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ allow: true, scope }) });
    const d = await r.json().catch(() => ({}));
    if (!r.ok) {
      toast(`Local targets are still blocked: ${d.error || `server answered ${r.status}`}${d.restart ? `. Restart with: ${d.restart}` : ''}`, true);
      return false;
    }
    await refreshCapabilities();
    toast(scope === 'loopback' ? 'This machine (loopback) allowed until brench serve stops. Other private addresses stay blocked.' : 'Local and private targets allowed until brench serve stops.');
    return true;
  } catch {
    toast('Could not reach the brench server. Check the terminal where it runs.', true);
    return false;
  } finally { boxBtns.forEach((b) => { b.disabled = false; }); }
}

/** Blocks local targets again (only ones the page allowed). */
export async function blockLocal() {
  try {
    const r = await fetch('/api/local-targets', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ allow: false }) });
    const d = await r.json().catch(() => ({}));
    if (!r.ok) { toast(d.error || `server answered ${r.status}`, true); return false; }
    await refreshCapabilities();
    toast(d.loopback ? 'Private targets blocked again. This server still allows this machine (--allow-loopback).' : 'Local targets blocked again.');
    return true;
  } catch { toast('Could not reach the brench server.', true); return false; }
}

/** One short line for the run bar / palette: what the server allows right now. */
export function localNote(st) {
  if (!st) return 'Sends real traffic. Private and local addresses are blocked unless the server allows them.';
  if (st.allowed) return st.session ? 'Sends real traffic. Local targets are allowed until brench serve stops.' : 'Sends real traffic. This server allows private and local targets.';
  if (st.loopback) return st.session ? 'Sends real traffic. This machine is allowed until brench serve stops; other private addresses are blocked.' : 'Sends real traffic. This server allows this machine only; other private addresses are blocked.';
  return 'Sends real traffic. Local and private addresses are blocked until you allow them.';
}
