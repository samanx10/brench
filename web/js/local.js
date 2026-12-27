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

/**
 * Markup for "local targets are blocked here": a switch when the page may use one,
 * else the restart command with a copy button. '' when they are allowed already.
 * `why` is the lead sentence for the place it is shown in.
 */
export function localMarkup(st, why = 'This target is on your machine or private network, and brench serve blocks those unless you allow them.') {
  if (!st || st.allowed) return '';
  const cmd = st.restart || 'brench serve --allow-private';
  if (st.toggle) {
    return html`<div class="local-box" data-local>
      <p>${why}</p>
      <div class="row row-wrap"><button class="btn btn-primary" type="button" data-local-allow>Allow local targets</button>
        <span class="hint">Until brench serve stops. Only this machine can reach this server, so it is the same as <code>--allow-private</code>.</span></div>
    </div>`;
  }
  return html`<div class="local-box" data-local>
    <p>${why}${st.reason ? html` ${st.reason}.` : ''}</p>
    <div class="cmd-line"><code>${cmd}</code><button class="btn btn-sm" type="button" data-local-copy>Copy</button></div>
    <p class="hint">Stop the server (Ctrl-C in its terminal), start it with this command plus your other flags, then reload this page.</p>
  </div>`;
}

/** Wires the buttons localMarkup drew inside root. onAllowed runs after the switch is on. */
export function wireLocal(root, st, onAllowed) {
  const copy = root.querySelector('[data-local-copy]');
  if (copy) copy.addEventListener('click', () => copyWithFeedback(copy, (st && st.restart) || 'brench serve --allow-private'));
  const allow = root.querySelector('[data-local-allow]');
  if (allow) allow.addEventListener('click', async () => { if (await allowLocal(allow)) onAllowed && onAllowed(); });
}

/** Turns local targets on for this server session. Resolves true on success. */
export async function allowLocal(btn) {
  if (btn) btn.disabled = true;
  try {
    const r = await fetch('/api/local-targets', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ allow: true }) });
    const d = await r.json().catch(() => ({}));
    if (!r.ok) {
      toast(`Local targets are still blocked: ${d.error || `server answered ${r.status}`}${d.restart ? `. Restart with: ${d.restart}` : ''}`, true);
      return false;
    }
    await refreshCapabilities();
    toast('Local targets allowed until brench serve stops.');
    return true;
  } catch {
    toast('Could not reach the brench server. Check the terminal where it runs.', true);
    return false;
  } finally { if (btn) btn.disabled = false; }
}

/** Blocks local targets again (only ones the page allowed). */
export async function blockLocal() {
  try {
    const r = await fetch('/api/local-targets', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ allow: false }) });
    const d = await r.json().catch(() => ({}));
    if (!r.ok) { toast(d.error || `server answered ${r.status}`, true); return false; }
    await refreshCapabilities();
    toast('Local targets blocked again.');
    return true;
  } catch { toast('Could not reach the brench server.', true); return false; }
}

/** One short line for the run bar / palette: what the server allows right now. */
export function localNote(st) {
  if (!st) return 'Sends real traffic. Private and local addresses are blocked unless the server allows them.';
  if (st.allowed) return st.session ? 'Sends real traffic. Local targets are allowed until brench serve stops.' : 'Sends real traffic. This server allows private and local targets.';
  return 'Sends real traffic. Local and private addresses are blocked until you allow them.';
}
