// WebSocket and gRPC fields shared by the run and compare forms, the words a
// report uses for one "request" of each protocol, and the CLI line for them.
// Validation mirrors the API (loadtest.validateProtocol / CheckRemoteConfig).
import { html, render, toast } from './util.js';

export const PROTOCOLS = ['http', 'websocket', 'grpc'];

// ---------- words ----------
// What one unit of load is called, per protocol and mode: the same table as
// internal/protowords (Go), checked by TestWordsMatchWebProtoOf.
export function protoOf(cfg = {}, env = null) {
  let proto = cfg.protocol || 'http';
  let mode = (cfg.websocket && cfg.websocket.mode) || 'echo';
  const ep = env && env.protocol;
  if (ep && proto === 'http') { // config redacted or missing: the environment still says
    if (/^websocket/.test(ep)) { proto = 'websocket'; mode = ep.split(' ')[1] || mode; }
    else if (/^grpc/.test(ep)) proto = 'grpc';
  }
  if (proto === 'websocket') {
    if (mode === 'connect') return { proto, mode, one: 'handshake', many: 'handshakes', rate: 'handshakes/s', Many: 'Handshakes', label: 'WebSocket connect' };
    if (mode === 'subscribe') return { proto, mode, one: 'message', many: 'messages', rate: 'msg/s', Many: 'Messages', label: 'WebSocket subscribe', gap: true };
    return { proto, mode: 'echo', one: 'message', many: 'messages', rate: 'msg/s', Many: 'Messages', label: 'WebSocket echo' };
  }
  if (proto === 'grpc') {
    const kind = (ep && /^grpc (.+)/.exec(ep)) ? ep.slice(5) : 'unary'; // grpc unary|server-streaming|client-streaming|bidi-streaming
    if (kind === 'bidi-streaming') return { proto, mode: kind, one: 'round trip', many: 'round trips', rate: 'round trips/s', Many: 'Round trips', label: `gRPC ${kind}` };
    return { proto, mode: kind, one: 'call', many: 'calls', rate: 'calls/s', Many: 'Calls', label: `gRPC ${kind}` };
  }
  return { proto: 'http', mode: '', one: 'request', many: 'requests', rate: 'req/s', Many: 'Requests', label: 'HTTP' };
}

// gRPC status codes, for the error table.
export const GRPC_CODES = {
  Canceled: 'The call was cancelled (usually by the run ending).',
  Unknown: 'The server failed without a gRPC status.',
  InvalidArgument: 'The server rejected the request data.',
  DeadlineExceeded: 'No reply within the timeout.',
  NotFound: 'The server says the thing asked for does not exist.',
  AlreadyExists: 'The server says it already exists.',
  PermissionDenied: 'Authenticated, but not allowed.',
  ResourceExhausted: 'Rate limited or out of a quota or resource.',
  FailedPrecondition: 'The server is not in a state to do this.',
  Aborted: 'Aborted, often a concurrency conflict.',
  OutOfRange: 'A value was out of range.',
  Unimplemented: 'The server does not implement this method.',
  Internal: 'An internal server error.',
  Unavailable: 'The server could not be reached or is overloaded.',
  DataLoss: 'Unrecoverable data loss or corruption.',
  Unauthenticated: 'Missing or bad credentials (check the metadata).',
};
export const WS_ERRORS = {
  'unexpected response': 'A reply without the expected text.',
  'websocket upgrade refused': 'The server answered the upgrade with an HTTP status instead of 101.',
  'connection closed': 'The server closed the connection.',
  'message over the size limit': 'A reply over the response size limit.',
};

// "[redacted: N bytes]" (history, shared reports) -> N, else null.
export const redactedSize = (s) => { const m = /^\[redacted: (\d+) bytes\]$/.exec(s || ''); return m ? Number(m[1]) : null; };
const unredacted = (s) => (redactedSize(s) === null ? (s || '') : '');

// ---------- field markup ----------
// p: id prefix ("r" for the run form, "cf" for compare). Ids: <p>WsMode, <p>WsMsg, ...
export function wsFieldsMarkup(p) {
  return html`<div class="proto-fields stack" id="${`${p}WsFields`}" hidden>
    <label class="field"><span>Mode</span>
      <select id="${`${p}WsMode`}"><option value="echo">echo: send, wait for the reply</option><option value="connect">connect: open and close (handshakes)</option><option value="subscribe">subscribe: count what the server sends</option></select>
      <span class="hint" id="${`${p}WsModeHint`}"></span></label>
    <label class="field" id="${`${p}WsMsgF`}"><span>Message</span>
      <textarea id="${`${p}WsMsg`}" rows="2" spellcheck="false" placeholder="ping"></textarea>
      <span class="hint" id="${`${p}WsMsgHint`}"></span></label>
    <label class="check" id="${`${p}WsBinF`}"><input type="checkbox" id="${`${p}WsBin`}"> Send as a binary frame (default: text)</label>
    <label class="field" id="${`${p}WsExpF`}"><span>Expect <span class="muted">(optional)</span></span>
      <input id="${`${p}WsExp`}" type="text" spellcheck="false" autocomplete="off" placeholder="pong">
      <span class="hint">Every reply must contain this text, else it counts as the error "unexpected response". Without it any next message counts as the reply.</span></label>
  </div>`;
}

export function grpcFieldsMarkup(p) {
  return html`<div class="proto-fields stack" id="${`${p}GrpcFields`}" hidden>
    <div class="field"><label for="${`${p}GrpcMethod`}">Method</label>
      <div class="row proto-method">
        <input id="${`${p}GrpcMethod`}" type="text" list="${`${p}GrpcMethods`}" spellcheck="false" autocomplete="off" placeholder="package.Service/Method" aria-describedby="${`${p}GrpcMethodHint`}">
        <button class="btn btn-sm" type="button" id="${`${p}GrpcDiscover`}">Discover</button>
      </div>
      <datalist id="${`${p}GrpcMethods`}"></datalist>
      <span class="hint" id="${`${p}GrpcMethodHint`}">Discover asks the server for its methods by reflection (grpc.reflection.v1), then fills the data below from the request type.</span></div>
    <label class="field"><span>Data <span class="muted">(protobuf JSON)</span></span>
      <textarea id="${`${p}GrpcData`}" rows="4" spellcheck="false" placeholder='{"message":"hi"}'></textarea>
      <span class="hint">The request message, sent the same on every call (on every message of a client or bidi stream). Empty = an empty message.</span></label>
    <div class="grid2" id="${`${p}GrpcStreamF`}">
      <label class="field" id="${`${p}GrpcStreamMsgsF`}"><span>Stream messages <span class="muted">(optional)</span></span>
        <input id="${`${p}GrpcStreamMsgs`}" type="number" min="1" max="1000000" step="1" inputmode="numeric" placeholder="default" aria-describedby="${`${p}GrpcStreamMsgsHint`}">
        <span class="hint" id="${`${p}GrpcStreamMsgsHint`}"></span></label>
      <label class="field" id="${`${p}GrpcStreamRateF`}"><span>Stream rate (msg/s) <span class="muted">(optional)</span></span>
        <input id="${`${p}GrpcStreamRate`}" type="number" min="1" max="10000" step="1" inputmode="numeric" placeholder="off" aria-describedby="${`${p}GrpcStreamRateHint`}">
        <span class="hint" id="${`${p}GrpcStreamRateHint`}"></span></label>
    </div>
    <label class="field" data-help="grpcConns"><span>Connections <span class="muted">(optional)</span></span>
      <input id="${`${p}GrpcConns`}" type="number" min="1" max="64" step="1" inputmode="numeric" placeholder="1">
      <span class="hint">HTTP/2 connections the workers share. Empty = 1, at most 64.</span></label>
    <div class="row row-wrap">
      <label class="check"><input type="checkbox" id="${`${p}GrpcPlain`}"> Plaintext (h2c, no TLS)</label>
      <label class="check"><input type="checkbox" id="${`${p}GrpcInsecure`}"> Skip certificate checks</label>
    </div>
  </div>`;
}

// What one call is for each gRPC method kind, and what the stream fields mean there.
// '' = kind not known yet (typed by hand, not discovered).
export const GRPC_KIND = {
  unary: { what: 'Unary: one call is one request and its reply.' },
  'server-streaming': { what: 'Server streaming: one call runs from the request to the end of the stream; the report adds a Streams panel.',
    msgs: 'Stop reading after this many messages. Empty = until the server ends the stream.' },
  'client-streaming': { what: 'Client streaming: one call sends the stream messages, half-closes and waits for the reply.',
    msgs: 'Messages per call. Empty = 10.', rate: 'Messages per second inside one call. Empty = as fast as possible.' },
  'bidi-streaming': { what: 'Bidirectional streaming: one measured call is one message sent and its reply, on a stream each worker keeps open.',
    msgs: 'Close and reopen the stream after this many round trips. Empty = one stream for the whole run.',
    rate: 'Round trips per second on each stream: the schedule becomes this × workers. Use Concurrency with throttle 0.' },
  '': { msgs: 'Streaming methods only. Client streaming: messages per call (default 10); server streaming: stop after N; bidi: reopen the stream after N round trips.',
    rate: 'Client streaming: messages per second inside a call. Bidi: round trips per second on each stream (use Concurrency with throttle 0).' },
};
// Method kinds found by Discover, per form prefix, so validation can use them.
const knownKinds = {};
export const grpcKind = (p, method) => ((knownKinds[p] || {})[String(method || '').trim().replace(/^\//, '')] || '');

const WS_MODE_HINT = {
  echo: 'Each connection sends the message and waits for the next message back. Latency is the round trip.',
  connect: 'Each iteration opens a connection (TCP, TLS, upgrade) and closes it. Latency is the handshake.',
  subscribe: 'Connections open once and count what arrives. Throughput is messages per second; latency is the gap between messages. No rate: the server sets the pace, so it runs in Concurrency mode.',
};

// ---------- wiring ----------
// headers() is the form's headers: sent as metadata on discovery, for servers
// that list their methods only to authenticated clients.
export function wireProto(root, p, { onChange = () => {}, target = () => '', headers = () => ({}) } = {}) {
  const $p = (id) => root.querySelector(`#${p}${id}`);
  const sync = () => {
    const mode = $p('WsMode').value;
    $p('WsModeHint').textContent = WS_MODE_HINT[mode];
    $p('WsMsgF').hidden = mode === 'connect';
    $p('WsBinF').hidden = mode === 'connect';
    $p('WsExpF').hidden = mode !== 'echo';
    $p('WsMsgHint').textContent = mode === 'subscribe' ? 'Optional: sent once after connecting (a subscribe request).' : 'Sent on every iteration.';
    $p('GrpcInsecure').disabled = $p('GrpcPlain').checked;
    if ($p('GrpcPlain').checked) $p('GrpcInsecure').checked = false;
    onChange();
  };
  ['WsMode', 'GrpcPlain'].forEach((id) => $p(id).addEventListener('change', sync));
  root.querySelectorAll(`#${p}WsFields, #${p}GrpcFields`).forEach((el) => el.addEventListener('input', () => {
    el.querySelectorAll('[aria-invalid]').forEach((x) => x.removeAttribute('aria-invalid'));
  }));
  let found = {};
  const kindOf = (m) => m.kind || (m.streaming ? '' : 'unary');
  // Show only the stream fields the method kind uses (all of them while the kind is unknown).
  const streamFields = () => {
    const kind = grpcKind(p, $p('GrpcMethod').value);
    const k = GRPC_KIND[kind] || GRPC_KIND[''];
    $p('GrpcStreamF').hidden = kind === 'unary';
    $p('GrpcStreamMsgsF').hidden = !k.msgs;
    $p('GrpcStreamRateF').hidden = !k.rate;
    $p('GrpcStreamMsgsHint').textContent = k.msgs || '';
    $p('GrpcStreamRateHint').textContent = k.rate || '';
  };
  const pick = () => {
    const m = found[$p('GrpcMethod').value.trim()];
    streamFields();
    if (!m) { onChange(); return; }
    const data = $p('GrpcData');
    if (!data.value.trim() || data.dataset.tpl === data.value) { data.value = m.template; data.dataset.tpl = m.template; }
    const k = GRPC_KIND[kindOf(m)];
    $p('GrpcMethodHint').textContent = `${m.input} → ${m.output}.${k && k.what ? ` ${k.what}` : ''}`;
    onChange();
  };
  $p('GrpcMethod').addEventListener('change', pick);
  $p('GrpcMethod').addEventListener('input', streamFields);
  $p('GrpcDiscover').addEventListener('click', async () => {
    const t = target().trim();
    const tErr = grpcTargetError(t);
    if (tErr) { toast(tErr, true); return; }
    const btn = $p('GrpcDiscover'); btn.disabled = true; btn.textContent = 'Asking…';
    // POST: the headers go in the body, never in the URL.
    const body = { target: t, plaintext: $p('GrpcPlain').checked, insecure: $p('GrpcInsecure').checked };
    const h = headers() || {};
    if (Object.keys(h).length) body.headers = h;
    try {
      const r = await fetch('/api/grpc/methods', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) });
      const d = await r.json().catch(() => ({}));
      if (!r.ok) throw new Error(d.error || `server answered ${r.status}`);
      const list = d.methods || [];
      found = Object.fromEntries(list.map((m) => [m.name, m]));
      knownKinds[p] = Object.fromEntries(list.map((m) => [m.name, kindOf(m)]));
      render($p('GrpcMethods'), html`${list.map((m) => html`<option value="${m.name}">${kindOf(m) || 'streaming'} · ${m.input}</option>`)}`);
      const unary = list.filter((m) => !m.streaming);
      if (!list.length) toast('The server lists no methods', true);
      else {
        if (!$p('GrpcMethod').value.trim() || !found[$p('GrpcMethod').value.trim()]) $p('GrpcMethod').value = (unary[0] || list[0]).name;
        pick();
        toast(`Found ${list.length} method${list.length === 1 ? '' : 's'}${unary.length < list.length ? ` (${list.length - unary.length} streaming)` : ''}`);
      }
    } catch (e) { toast(`Discover failed: ${e.message}`, true); }
    btn.disabled = false; btn.textContent = 'Discover';
  });
  sync();
  streamFields();
  return { sync, streamFields };
}

export function showProto(root, p, proto) {
  root.querySelector(`#${p}WsFields`).hidden = proto !== 'websocket';
  root.querySelector(`#${p}GrpcFields`).hidden = proto !== 'grpc';
}

// The protocol part of a TestConfig.
export function readProto(root, p, proto) {
  const $p = (id) => root.querySelector(`#${p}${id}`);
  if (proto === 'websocket') {
    const mode = $p('WsMode').value;
    const ws = { mode };
    if (mode !== 'connect' && $p('WsMsg').value) ws.message = $p('WsMsg').value;
    if (mode !== 'connect' && $p('WsBin').checked) ws.binary = true;
    if (mode === 'echo' && $p('WsExp').value) ws.expect = $p('WsExp').value;
    return { protocol: 'websocket', websocket: ws };
  }
  if (proto === 'grpc') {
    const g = { method: $p('GrpcMethod').value.trim() };
    if ($p('GrpcData').value.trim()) g.data = $p('GrpcData').value.trim();
    if ($p('GrpcPlain').checked) g.plaintext = true;
    if ($p('GrpcInsecure').checked) g.insecure = true;
    const n = (id) => { const el = $p(id); if (!el || el.closest('[hidden]') || el.value.trim() === '') return 0; return Number(el.value); };
    if (n('GrpcStreamMsgs')) g.streamMessages = n('GrpcStreamMsgs');
    if (n('GrpcStreamRate')) g.streamRate = n('GrpcStreamRate');
    if (n('GrpcConns')) g.connections = n('GrpcConns');
    return { protocol: 'grpc', grpc: g };
  }
  return {};
}

// Fills the fields from a config. Redacted payloads (history) come back empty,
// with a hint that says so.
export function applyProto(root, p, cfg) {
  const $p = (id) => root.querySelector(`#${p}${id}`);
  const ws = cfg.websocket || {}, g = cfg.grpc || {};
  $p('WsMode').value = ['echo', 'connect', 'subscribe'].includes(ws.mode) ? ws.mode : 'echo';
  $p('WsMsg').value = unredacted(ws.message);
  $p('WsBin').checked = !!ws.binary;
  $p('WsExp').value = unredacted(ws.expect);
  $p('GrpcMethod').value = g.method || '';
  $p('GrpcData').value = unredacted(g.data);
  $p('GrpcPlain').checked = !!g.plaintext;
  $p('GrpcInsecure').checked = !!g.insecure;
  $p('GrpcStreamMsgs').value = g.streamMessages > 0 ? g.streamMessages : '';
  $p('GrpcStreamRate').value = g.streamRate > 0 ? g.streamRate : '';
  if ($p('GrpcConns')) $p('GrpcConns').value = g.connections > 0 ? g.connections : '';
  $p('GrpcMethod').dispatchEvent(new Event('input'));
  const hidden = [redactedSize(ws.message), redactedSize(ws.expect), redactedSize(g.data)].filter((n) => n !== null);
  if (hidden.length) toast(`The saved ${cfg.protocol === 'grpc' ? 'request data' : 'message'} is not stored (only its size, ${hidden[0]} bytes): enter it again`, true);
  $p('WsMode').dispatchEvent(new Event('change'));
}

export function wsUrlError(u) {
  if (!u) return 'Enter the WebSocket URL, for example wss://example.com/socket.';
  try { const x = new URL(u); if ((x.protocol === 'ws:' || x.protocol === 'wss:') && x.hostname) return ''; } catch { /* below */ }
  return `A WebSocket URL must start with ws:// or wss:// and name a host (got "${u.slice(0, 60)}").`;
}
export function grpcTargetError(t) {
  if (!t) return 'Enter the gRPC target as host:port, for example api.example.com:443.';
  if (/\//.test(t) || !/^(\[[0-9a-fA-F:.]+\]|[^:\s]+):\d{1,5}$/.test(t)) return `A gRPC target is host:port without a scheme or path (got "${t.slice(0, 60)}").`;
  return '';
}

// Mirrors loadtest.validateWS / validateGRPC. Returns [message, field id] or ''.
export function protoError(p, cfg) {
  if (cfg.protocol === 'websocket') {
    const ws = cfg.websocket;
    if (ws.mode === 'echo' && !ws.message) return ['Echo mode needs a message to send.', `${p}WsMsg`];
    if (ws.mode === 'subscribe' && cfg.requestsPerSecond > 0) return ['Subscribe mode counts what the server sends: use Concurrency with throttle 0 (the number of workers is the number of connections).', ''];
  }
  if (cfg.protocol === 'grpc') {
    const g = cfg.grpc;
    if (!g.method) return ['Enter the method as package.Service/Method, or press Discover.', `${p}GrpcMethod`];
    const m = g.method.replace(/^\//, '');
    const i = Math.max(m.lastIndexOf('/'), m.lastIndexOf('.'));
    if (i <= 0 || i === m.length - 1) return [`The method "${g.method.slice(0, 60)}" must be package.Service/Method.`, `${p}GrpcMethod`];
    if (g.plaintext && g.insecure) return ['Plaintext turns TLS off, so skipping certificate checks has nothing to do: use one of them.', `${p}GrpcInsecure`];
    if (g.data) { try { JSON.parse(g.data); } catch (e) { return [`The data is not valid JSON: ${e.message}`, `${p}GrpcData`]; } }
    for (const [k, id, hi] of [['streamMessages', 'GrpcStreamMsgs', 1000000], ['streamRate', 'GrpcStreamRate', 10000], ['connections', 'GrpcConns', 64]]) {
      const v = g[k];
      if (v !== undefined && !(Number.isInteger(v) && v >= 1 && v <= hi)) return [`${{ streamMessages: 'Stream messages', streamRate: 'Stream rate', connections: 'Connections' }[k]} must be a whole number from 1 to ${hi.toLocaleString('en-US')}, or empty.`, `${p}${id}`];
    }
    const kind = grpcKind(p, g.method);
    if (kind === 'unary' && (g.streamMessages || g.streamRate)) return [`${m} is a unary method: stream messages and stream rate are for streaming methods.`, `${p}GrpcStreamMsgs`];
    if (kind === 'server-streaming' && g.streamRate) return ['On a server-streaming method the server sets the pace: clear Stream rate (Stream messages stops after N).', `${p}GrpcStreamRate`];
    if (kind === 'bidi-streaming' && g.streamRate && cfg.requestsPerSecond > 0) return ['Stream rate sets the bidi schedule per stream: switch to Concurrency with throttle 0, or clear Stream rate and give the total rate.', `${p}GrpcStreamRate`];
  }
  return '';
}

export function markInvalid(root, id) {
  if (!id) return;
  const el = root.querySelector(`#${id}`);
  if (el) { el.setAttribute('aria-invalid', 'true'); el.focus(); }
}

// ---------- CLI ----------
const shq = (v) => (/^[A-Za-z0-9_./:=@%+,-]+$/.test(String(v)) ? String(v) : `'${String(v).replace(/'/g, `'\\''`)}'`);
/**
 * compactJSON drops the whitespace between JSON tokens (a Discover template is
 * pretty-printed) so the CLI line stays on one line. Strings are copied as they
 * are and numbers are never re-parsed, so big int64 values keep every digit.
 * Text that is not JSON comes back unchanged.
 */
export function compactJSON(text) {
  const src = String(text);
  try { JSON.parse(src); } catch { return src; }
  let out = '';
  let inStr = false;
  for (let i = 0; i < src.length; i++) {
    const c = src[i];
    if (inStr) {
      out += c;
      if (c === '\\') { out += src[++i] ?? ''; continue; }
      if (c === '"') inStr = false;
      continue;
    }
    if (c === '"') inStr = true;
    if (c === ' ' || c === '\n' || c === '\r' || c === '\t') continue;
    out += c;
  }
  return out;
}

export function protoCli(cfg) {
  if (cfg.protocol === 'websocket') {
    const ws = cfg.websocket || {};
    const p = ['brench ws', shq(cfg.url || 'wss://example.com/socket')];
    if (ws.mode && ws.mode !== 'echo') p.push('--mode', ws.mode);
    if (ws.message) p.push('--message', shq(ws.message));
    if (ws.binary) p.push('--binary');
    if (ws.expect) p.push('--expect', shq(ws.expect));
    return p;
  }
  const g = cfg.grpc || {};
  const p = ['brench grpc', shq(cfg.url || 'api.example.com:443'), '--method', shq(g.method || 'package.Service/Method')];
  // gRPC data is JSON: whitespace between tokens does not change the message.
  if (g.data) p.push('--data', shq(compactJSON(g.data)));
  if (g.plaintext) p.push('--plaintext');
  if (g.insecure) p.push('--insecure');
  if (g.streamMessages) p.push('--stream-messages', g.streamMessages);
  if (g.streamRate) p.push('--stream-rate', g.streamRate);
  if (g.connections) p.push('--connections', g.connections);
  return p;
}
