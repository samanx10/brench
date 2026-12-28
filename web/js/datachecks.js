// Test data and response checks for the run form: pasted CSV rows to
// TestConfig.data.rows, and --check KEY=VALUE lines to TestConfig.check.
// Pure functions (no DOM), tested under node (internal/server).

/** The API's caps on inline rows (loadtest.CheckRemoteConfig). */
export const MAX_ROWS = 10000;
export const MAX_DATA_BYTES = 1 << 20;

// One CSV record per call: fields with "quotes", "" inside quotes, commas
// and line breaks inside quotes. Returns [fields, nextIndex].
function record(text, i) {
  const out = [];
  let f = '';
  let q = false;
  for (; i < text.length; i++) {
    const c = text[i];
    if (q) {
      if (c === '"' && text[i + 1] === '"') { f += '"'; i++; } else if (c === '"') q = false; else f += c;
    } else if (c === '"' && f === '') q = true;
    else if (c === ',') { out.push(f); f = ''; } else if (c === '\n' || c === '\r') {
      if (c === '\r' && text[i + 1] === '\n') i++;
      out.push(f);
      return [out, i + 1, false];
    } else f += c;
  }
  out.push(f);
  return [out, i, q];
}

/**
 * parseDataRows("user,pw\nada,x") -> { rows: [{user:'ada', pw:'x'}], columns: ['user','pw'] }.
 * Empty text gives no rows and no error; a problem gives { error }.
 */
export function parseDataRows(text) {
  const t = String(text || '');
  if (!t.trim()) return { rows: [], columns: [] };
  if (new TextEncoder().encode(t).length > MAX_DATA_BYTES) return { error: 'more than 1 MiB of rows: use a data file with brench run --data FILE' };
  const recs = [];
  let i = 0;
  while (i < t.length) {
    const [fields, next, open] = record(t, i);
    if (open) return { error: `line ${recs.length + 1}: a quoted value is not closed` };
    i = next;
    if (fields.length === 1 && fields[0].trim() === '') continue; // blank line
    recs.push(fields);
  }
  const columns = recs.shift().map((c) => c.trim());
  const seen = new Set();
  for (const c of columns) {
    if (!c) return { error: 'the header row has an empty column name' };
    if (seen.has(c)) return { error: `column "${c}" appears twice in the header row` };
    seen.add(c);
  }
  if (!recs.length) return { error: 'only a header row: add at least one row of values under it' };
  if (recs.length > MAX_ROWS) return { error: `${recs.length.toLocaleString('en-US')} rows: at most 10,000 here (use brench run --data FILE for more)` };
  const rows = [];
  for (let r = 0; r < recs.length; r++) {
    if (recs[r].length !== columns.length) return { error: `row ${r + 1} has ${recs[r].length} value${recs[r].length === 1 ? '' : 's'}, the header has ${columns.length}` };
    rows.push(Object.fromEntries(columns.map((c, k) => [c, recs[r][k]])));
  }
  return { rows, columns };
}

const csvCell = (v) => (/[",\r\n]/.test(v) || /^\s|\s$/.test(v) ? `"${String(v).replace(/"/g, '""')}"` : String(v));
/** rows back to CSV text, columns in the given order. */
export function dataRowsText(rows, columns) {
  if (!Array.isArray(rows) || !rows.length) return '';
  const cols = Array.isArray(columns) && columns.length ? columns : Object.keys(rows[0]);
  return [cols.join(','), ...rows.map((r) => cols.map((c) => csvCell(r[c] ?? '')).join(','))].join('\n');
}

/** "status=2xx" -> { status: '2xx' }, like loadtest.ParseCheckFlag (the server validates the rest). */
export function parseCheck(line) {
  const s = String(line || '').trim();
  if (s.startsWith('{')) {
    // a check with options --check has no form for (a name, lt/gt, exists: false): its JSON
    try {
      const c = JSON.parse(s);
      if (c && typeof c === 'object' && !Array.isArray(c)) return { check: c };
    } catch { /* fall through */ }
    return { error: `"${s.slice(0, 60)}": not a JSON object such as {"name":"has id","json":"data.id"}` };
  }
  const at = s.indexOf('=');
  if (at < 0 || !s.slice(at + 1).trim()) return { error: `"${s.slice(0, 60)}": write KEY=VALUE, such as status=200, contains=welcome, json=data.id or max-ms=500` };
  const k = s.slice(0, at).trim().toLowerCase();
  const v = s.slice(at + 1);
  switch (k) {
    case 'status': return { check: { status: v.trim() } };
    case 'contains': case 'body': return { check: { contains: v } };
    case 'not-contains': case 'notcontains': return { check: { notContains: v } };
    case 'matches': case 'regex': return { check: { matches: v } };
    case 'not-matches': case 'notmatches': return { check: { notMatches: v } };
    case 'header': {
      const t = v.indexOf('~');
      return { check: t < 0 ? { header: v.trim() } : { header: v.slice(0, t).trim(), contains: v.slice(t + 1) } };
    }
    case 'json': {
      const e = v.indexOf('=');
      return { check: e < 0 ? { json: v.trim() } : { json: v.slice(0, e).trim(), equals: v.slice(e + 1) } };
    }
    case 'max-ms': case 'maxms': case 'latency': {
      const n = Number(v.trim().replace(/ms$/, ''));
      if (!(n > 0)) return { error: `"${s.slice(0, 60)}": max-ms wants a positive number of milliseconds` };
      return { check: { maxMs: n } };
    }
  }
  return { error: `"${s.slice(0, 60)}": unknown key "${k}" (use status, contains, not-contains, matches, not-matches, header, json or max-ms, or a JSON object)` };
}

/** A check as a line of the form: its --check form, else its JSON. */
export const checkText = (c) => checkLine(c) || JSON.stringify(c);

/** One check per non-empty line ("#" starts a comment line). */
export function parseChecks(text) {
  const checks = [];
  const lines = [];
  const all = String(text || '').split(/\r?\n/);
  for (let i = 0; i < all.length; i++) {
    const l = all[i].trim();
    if (!l || l.startsWith('#')) continue;
    const r = parseCheck(l);
    if (r.error) return { checks, lines, error: `line ${i + 1}: ${r.error}` };
    checks.push(r.check);
    lines.push(l);
  }
  return { checks, lines };
}

/** A check back as its --check KEY=VALUE line; '' when it has no flag form (a config file says it). */
export function checkLine(c) {
  if (!c || typeof c !== 'object') return '';
  const keys = Object.keys(c).filter((k) => c[k] !== undefined && c[k] !== null && c[k] !== '');
  const only = (...ks) => keys.every((k) => ks.includes(k));
  if (c.status !== undefined && only('status')) return `status=${Array.isArray(c.status) ? c.status.join(',') : c.status}`;
  if (c.maxMs && only('maxMs')) return `max-ms=${c.maxMs}`;
  if (c.header && only('header')) return `header=${c.header}`;
  if (c.header && only('header', 'contains')) return `header=${c.header}~${c.contains}`;
  if (c.json && only('json')) return `json=${c.json}`;
  if (c.json && only('json', 'equals')) return `json=${c.json}=${c.equals}`;
  if (c.contains !== undefined && only('contains')) return `contains=${c.contains}`;
  if (c.notContains !== undefined && only('notContains')) return `not-contains=${c.notContains}`;
  if (c.matches !== undefined && only('matches')) return `matches=${c.matches}`;
  if (c.notMatches !== undefined && only('notMatches')) return `not-matches=${c.notMatches}`;
  return '';
}
