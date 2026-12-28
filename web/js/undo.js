// Undo for deleting a saved run or a saved setup. The server deletes at once
// and keeps the item for its undo window (GET /api/trash, POST
// /api/trash/restore), so Undo works, and a reload inside the window offers
// it again instead of losing the item silently.
import { toast, toastAction } from './util.js';

/** Fired on document after a restore: detail { kind: 'run'|'setup', id, name }. */
export const RESTORED = 'brench:restored';

/**
 * DELETE url, then offer Undo when the server kept the item. after() redraws
 * the list; focusAfter is where focus goes when the toast closes (the deleted
 * row's button is gone; an element or a function that returns one). Resolves true when deleted.
 */
export async function deleteWithUndo({ url, kind, id, label, after, focusAfter, onRestore }) {
  let d;
  try {
    const r = await fetch(url, { method: 'DELETE' });
    d = await r.json().catch(() => ({}));
    if (!r.ok) throw new Error(d.error || `server answered ${r.status}`);
  } catch (e) {
    toast(`Delete failed: ${e.message}`, true);
    return false;
  }
  if (after) await after();
  if (d && d.undoSeconds) offerUndo({ kind, id, name: label, onRestore }, `Deleted ${label}.`, focusAfter);
  else toast(`Deleted ${label}.`);
  return true;
}

/** POST /api/trash/restore; fires RESTORED. */
export async function restore(kind, id, name, onRestore) {
  try {
    const r = await fetch('/api/trash/restore', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ kind, id }) });
    const d = await r.json().catch(() => ({}));
    if (!r.ok) throw new Error(d.error || `server answered ${r.status}`);
    if (onRestore) await onRestore();
    document.dispatchEvent(new CustomEvent(RESTORED, { detail: { kind, id, name } }));
    toast(`Restored ${name}.`);
    return true;
  } catch (e) {
    toast(`Could not restore ${name}: ${e.message}`, true);
    return false;
  }
}

function offerUndo(item, msg, focusAfter, seconds = 10) {
  const btn = toastAction(msg, 'Undo', () => restore(item.kind, item.id, item.name, item.onRestore), {
    ms: seconds * 1000,
    label: `Undo: restore ${item.name}`,
    // focusAfter may be a function: the list is redrawn after the delete, so the
    // element to return to is looked up when the toast closes
    onClose: (inToast) => {
      if (!inToast) return;
      const el = typeof focusAfter === 'function' ? focusAfter() : focusAfter;
      const to = el && el.isConnected ? el : document.getElementById('main');
      if (to) to.focus({ preventScroll: true });
    },
  });
  btn.focus();
}

const quote = (s) => `“${s}”`;
/** The label for a run or setup in messages. */
export const named = (kind, name) => `${kind === 'setup' ? 'the saved setup' : 'the run'} ${quote(name || 'unnamed')}`;

/**
 * After a reload: the newest item still in the server's undo window gets an Undo
 * toast (without taking focus). Items with under 3 s left are not offered.
 */
export async function offerRecentUndo() {
  let d;
  try {
    const r = await fetch('/api/trash');
    if (!r.ok) return;
    d = await r.json();
  } catch { return; }
  const it = ((d && d.items) || []).find((x) => x && x.undoSeconds >= 3 && (x.kind === 'run' || x.kind === 'setup'));
  if (!it) return;
  const label = named(it.kind, it.name || it.id);
  toastAction(`You deleted ${label} a moment ago.`, 'Undo', () => restore(it.kind, it.id, label), { ms: Math.min(it.undoSeconds, 15) * 1000, label: `Undo: restore ${label}` });
}
