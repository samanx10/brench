// Final report view for one run (schema 2, with graceful fallbacks for schema 1).
import { html, render, trusted, icon, fmtMs, fmtSecExact, fmtDur, fmtInt, fmtRate, fmtPct, fmtSec, whenTag, fmtLat, lat, NNBSP, isNum, statusClass, statusLabel, download, safeFileName, toast } from './util.js';
import { HINT, TILE } from './hints.js';
import { normalize } from './normalize.js';
import { TimeChart, ScatterChart, HistChart, NinesChart, HeatChart } from './charts.js';
import { heatFor, HEAT_MIN_SAMPLES } from './nines.js';
import { tipMarkup, isDemoUrl, copyCli, needsFile, downloadConfig, collectConfig } from './config.js';
import { reading, whatNext, applyPatch, sloLines } from './summary.js';
import { getJson, runMarkdown, copyText, exportMenuMarkup, wireExportMenu } from './share.js';
import { protoOf, GRPC_CODES, WS_ERRORS, redactedSize } from './proto.js';
import { serverTimingMarkup, tracesMarkup, arrivalText } from './tracing.js';
import { baselineRows, baselineHead, baselinePill, checkRows, checkNotes, extractNotes, resentNote, dataLines, cpuText, agentRows, CPU_WARN_PCT } from './results.js';

const HTTP_WORDS = protoOf({});
// say: a hint written for HTTP, in the words of another protocol (protowords.Words.Say in Go)
export function say(text, w = HTTP_WORDS) {
  if (w.proto === 'http') return text;
  return String(text).replace(/\bRequests\b/g, w.Many).replace(/\brequests\b/g, w.many).replace(/\brequest\b/g, w.one).replace(/\breq\/s\b/g, w.rate)
    .replace(/send to response/g, 'send to reply').replace(/its response/g, 'its reply').replace(/a response/g, 'a reply')
    .replace(/slow responses/g, 'slow replies').replace(/the full response/g, 'the reply');
}

let charts = [];
export function destroyCharts() { charts.forEach((c) => c.destroy()); charts = []; }
export function track(c) { charts.push(c); return c; }

const STATUS_NAMES = { 200: 'OK', 201: 'Created', 202: 'Accepted', 204: 'No Content', 301: 'Moved', 302: 'Found', 304: 'Not Modified', 400: 'Bad Request', 401: 'Unauthorized', 403: 'Forbidden', 404: 'Not Found', 408: 'Request Timeout', 409: 'Conflict', 429: 'Too Many Requests', 500: 'Internal Server Error', 502: 'Bad Gateway', 503: 'Service Unavailable', 504: 'Gateway Timeout' };
const ERROR_HINTS = {
  timeout: 'No full response within the timeout.',
  'connection refused': 'Nothing was listening on that port.',
  'connection reset': 'The other side closed the connection mid-request.',
  'DNS failure': 'The host name could not be resolved.',
  'TLS failure': 'The HTTPS handshake failed (certificate or protocol).',
};
const STATUS_VAR = { ok: '--d-ok', '4xx': '--d-4xx', '5xx': '--d-5xx', net: '--d-net' };

function statusPill(s) {
  const map = { completed: 'pill', cancelled: 'pill pill-warn', failed: 'pill pill-fail', running: 'pill pill-live', starting: 'pill pill-live', stopping: 'pill pill-live' };
  return html`<span class="${map[s] || 'pill'}">${s || 'unknown'}</span>`;
}
export const modeName = (ex) => (ex === 'constant-rate' ? 'Fixed rate' : 'Concurrency');

export function readout(label, value, unit, sub, hint, extra = '') {
  return html`<div class="readout ${extra}">
    <span class="label">${label}</span>
    <span class="val num">${value}${unit ? html`<small>${NNBSP}${unit}</small>` : ''}</span>
    ${sub ? html`<span class="sub">${sub}</span>` : ''}
    ${hint ? html`<span class="hint">${hint}</span>` : ''}
  </div>`;
}

// ---------- per-second charts (shared with the live view) ----------
export function perSecondMarkup(prefix, { cumulative = false, live = false, open = true, words = HTTP_WORDS, workers = false } = {}) {
  const note = cumulative
    ? html`<div class="banner banner-warn" style="margin-bottom:var(--s-4)">${icon('alert')}<p>This run was saved by an older brench: these lines are <strong>running averages since the start</strong>, not per-second values, so slowdowns look smaller than they were.</p></div>`
    : '';
  return html`<section class="panel" aria-labelledby="${prefix}-ps-h">
    <div class="panel-head"><div class="panel-title"><h3 id="${prefix}-ps-h">${live ? 'Live, second by second' : 'Second by second'}</h3><p class="hint">${cumulative ? 'Cumulative values from a schema-1 run.' : HINT.perSecond}</p></div></div>
    ${note}
    <div class="chart-grid2">
      <div><div class="panel-head" style="margin-bottom:var(--s-2)"><span class="label">Throughput, ${words.rate}</span>
        <span class="legend"><span><i style="color:var(--accent)"></i>achieved</span>${open ? html`<span><i class="dash" style="color:var(--d-target)"></i>target</span><span data-leg="${`${prefix}-dropped`}" style="display:none"><i class="sq" style="color:var(--warn-strong)"></i>dropped (right axis)</span>` : ''}</span></div>
        <div class="chart-wrap"><canvas class="chart" id="${prefix}-rps"></canvas></div></div>
      <div><div class="panel-head" style="margin-bottom:var(--s-2)"><span class="label">${words.gap ? 'Gap between messages, ms' : 'Latency, ms'}</span>
        <span class="legend"><span><i style="color:var(--d-p50)"></i>p50</span><span><i style="color:var(--d-p95)"></i>p95</span><span><i style="color:var(--d-p99)"></i>p99</span><span><i class="dash" style="color:var(--d-max)"></i>max</span></span></div>
        <div class="chart-wrap"><canvas class="chart" id="${prefix}-lat"></canvas></div></div>
    </div>
    <div class="chart-grid2" style="margin-top:var(--s-5)">
      <div><div class="panel-head" style="margin-bottom:var(--s-2)"><span class="label">Failed per second</span>
        <span class="legend" data-leg="${`${prefix}-failed`}"><span><i class="sq" style="color:var(--d-5xx)"></i>${cumulative ? 'failed, running total' : 'failed'}</span></span></div>
        <p class="chart-zero" id="${`${prefix}-err-zero`}" hidden>${live ? '0 failed in every second so far.' : '0 failed in every second.'}</p>
        <div class="chart-wrap" id="${`${prefix}-err-wrap`}"><canvas class="chart short" id="${prefix}-err"></canvas></div></div>
      <div><div class="panel-head" style="margin-bottom:var(--s-2)"><span class="label">In flight</span>
        <span class="legend"><span><i style="color:var(--d-inflight)"></i>${words.gap ? 'connections waiting for a message' : say('requests waiting for a response', words)}</span>${workers ? html`<span><i class="dash" style="color:var(--d-max)"></i>workers scheduled</span>` : ''}</span></div>
        <div class="chart-wrap"><canvas class="chart short" id="${prefix}-inf"></canvas></div></div>
    </div>
  </section>`;
}

export function mountPerSecond(prefix, { targetRps, xMax, cumulative, words = HTTP_WORDS, workers = false }) {
  const rps = track(new TimeChart(document.getElementById(`${prefix}-rps`), [
    { key: 'rps', label: 'achieved', color: '--accent', kind: 'area', unit: `\u202F${words.rate}` },
    { key: 'dropped', label: 'dropped', color: '--warn-strong', kind: 'bar', axis: 'right', ghost: true },
  ], { xMax, target: targetRps ? { value: targetRps, label: `target ${fmtRate(targetRps)}` } : null, label: 'Throughput per second', yFmt: fmtRate }));
  const lat = track(new TimeChart(document.getElementById(`${prefix}-lat`), [
    { key: 'p50Ms', label: 'p50', color: '--d-p50', unit: '\u202Fms' },
    { key: 'p95Ms', label: 'p95', color: '--d-p95', unit: '\u202Fms' },
    { key: 'p99Ms', label: 'p99', color: '--d-p99', width: 2, unit: '\u202Fms' },
    { key: 'maxMs', label: 'max', color: '--d-max', dash: [3, 3], width: 1.25, unit: '\u202Fms' },
  ], { xMax, yFmt: fmtMs, label: 'Latency percentiles per second' }));
  const err = track(new TimeChart(document.getElementById(`${prefix}-err`), [
    { key: 'failed', label: cumulative ? 'failed (total)' : 'failed', color: '--d-5xx', kind: cumulative ? 'line' : 'bar' },
  ], { xMax, yFmt: fmtInt, integer: true, label: `Failed ${words.many} per second`, emptyText: 'No per-second data' }));
  const inf = track(new TimeChart(document.getElementById(`${prefix}-inf`), [
    { key: 'inFlight', label: 'in flight', color: '--d-inflight', width: 1.5 },
    // worker stages: the scheduled worker count (the stage plan) beside the measured in flight
    ...(workers ? [{ key: 'workers', label: 'workers', color: '--d-max', dash: [4, 3], width: 1.25, fmt: (v) => String(Math.round(v * 10) / 10) }] : []),
  ], { xMax, yFmt: fmtInt, integer: true, label: say(workers ? 'Requests in flight and scheduled workers per second' : 'Requests in flight at the end of each second', words), emptyText: 'No per-second data' }));
  const zero = document.getElementById(`${prefix}-err-zero`), errWrap = document.getElementById(`${prefix}-err-wrap`);
  const failLeg = document.querySelector(`[data-leg="${prefix}-failed"]`);
  return {
    update(series) {
      // no failure in any second: one plain line instead of an empty chart that reads as data
      const anyFail = series.some((s) => s.failed > 0);
      const showZero = series.length > 0 && !anyFail;
      if (zero) zero.hidden = !showZero;
      if (errWrap) errWrap.hidden = showZero;
      if (failLeg) failLeg.hidden = showZero;
      rps.update(series); lat.update(series); if (!showZero) err.update(series); inf.update(series);
      // the dropped legend (and its right axis) only exist once something was dropped
      const leg = document.querySelector(`[data-leg="${prefix}-dropped"]`);
      if (leg) leg.style.display = series.some((s) => s.dropped > 0) ? '' : 'none';
      const last = series[series.length - 1];
      if (last) {
        rps.canvas.setAttribute('aria-label', `Throughput per second. Latest ${fmtRate(last.rps)} ${words.many} per second${targetRps ? `, target ${fmtRate(targetRps)}` : ''}.`);
        const p99s = series.map((s) => s.p99Ms).filter(isNum);
        lat.canvas.setAttribute('aria-label', `Latency per second. Worst p99 in any second ${fmtMs(Math.max(...p99s, 0))}\u202Fms.`);
      }
    },
  };
}

// ---------- coordinated omission ----------
// One honest line under "Late starts": did leaving late actually move p99? Amber only when
// many requests left late (> 5%) and the hidden p99 is real (> 10% of service p99 and > 0.5 ms).
function lateLine(o, hidden, svc, jitter, w) {
  const r = lateText(o, hidden, svc, jitter);
  return { warn: r.warn, text: say(r.text, w) };
}
function lateText(o, hidden, svc, jitter) {
  const pct = o.lateStartsPct || 0;
  const wait = `${fmtMs(o.maxQueueDelayMs)}\u202Fms`;
  const moved = !jitter && hidden > svc * 0.1 && hidden > 0.5;
  if (pct <= 0) return { warn: false, text: 'Every request left on its slot.' };
  if (jitter) return { warn: false, text: `Some requests left late (longest wait ${wait}): timer jitter, not queueing at the target.` };
  if (moved) return { warn: pct > 5, text: `Requests left late (longest wait ${wait}), enough to add ${fmtMs(hidden)}\u202Fms at p99.` };
  return { warn: false, text: `Some requests left late (longest wait ${wait}), not enough to move p99.` };
}
function omissionMarkup(v) {
  const o = v.omission;
  if (v.executor === 'constant-rate' && o && o.corrected) {
    const svc = o.serviceP99Ms, usr = o.correctedP99Ms;
    const hidden = isNum(o.hiddenP99Ms) ? o.hiddenP99Ms : usr - svc;
    // Until the contract has backloggedPct, the engine's verdict is the only place that says
    // whether the gap came from queueing or from the load generator's own timer jitter.
    const jitter = /no request had to wait/i.test(o.verdict || '');
    const bad = !jitter && hidden > Math.max(1, svc * 0.1);
    // Nothing worth a headline: the two p99s are within 10%, or the gap is a fraction of a ms.
    const same = !bad && (Math.abs(usr - svc) <= svc * 0.1 || hidden < 0.5);
    const scale = Math.max(svc, usr, 0.001) * 1.04;
    const w = (x) => `${Math.max(0.4, (x / scale) * 100).toFixed(2)}%`;
    const wd = v.words;
    const late = lateLine(o, hidden, svc, jitter, wd);
    // The engine says "No hidden queueing" only when nothing waited, nothing was dropped and the
    // target did not stall; otherwise its verdict explains the numbers and is shown under the bars.
    const clean = same && /^No hidden queueing/i.test(o.verdict || '');
    return html`<section class="omission ${bad ? 'is-bad' : ''}" aria-labelledby="om-h">
      <div class="row" style="justify-content:space-between;align-items:baseline;flex-wrap:wrap"><h3 id="om-h">Coordinated omission check</h3><span class="label">p99, measured two ways</span></div>
      ${clean
        ? html`<p class="quote">No hidden queueing: p99 ${lat(usr)} ${fmtMs(usr) === fmtMs(svc) ? 'either way' : html`either way (service time ${lat(svc)})`}.</p>`
        : html`<p class="quote">Service time p99 (send to ${wd.proto === 'http' ? 'response' : 'reply'}) = ${lat(svc)}. Measured from when each ${wd.one} was due, your users waited <span class="${bad ? 'hot' : ''}">${lat(usr)}</span>.</p>`}
      <div class="truth" role="img" aria-label="${`Service time p99 ${fmtLat(svc)}\u202Fms versus user-felt p99 ${fmtLat(usr)}\u202Fms; ${fmtMs(Math.max(0, hidden))}\u202Fms hidden by queueing.`}">
        <span class="t-label"><b>${lat(svc)}</b>send to ${wd.proto === 'http' ? 'response' : 'reply'}</span>
        <div class="t-track"><div class="t-bar" style="${trusted(`width:${w(svc)}`)}"></div></div>
        <span class="t-label"><b>${lat(usr)}</b>what users waited</span>
        <div class="t-track t-stack"><div class="t-bar users" style="${trusted(`width:${w(svc)}`)}"></div>${hidden > 0 ? html`<div class="t-hidden" style="${trusted(`width:max(6px, ${w(Math.max(0, hidden))})`)}" title="hidden queueing"></div><span class="t-delta num">+${fmtMs(hidden)}${NNBSP}ms</span>` : ''}</div>
      </div>
      ${!clean && o.verdict ? html`<p>${say(o.verdict, wd)}</p>` : ''}
      <div class="omission-facts">
        <div class="fact"><span class="label">${jitter ? 'Gap at p99' : 'Hidden at p99'}</span><div class="v">${fmtMs(Math.max(0, hidden))}\u202Fms</div><p class="hint">${say(jitter ? HINT.jitter : HINT.hidden, wd)}</p></div>
        <div class="fact"><span class="label">Longest queue wait</span><div class="v">${fmtMs(o.maxQueueDelayMs)}\u202Fms</div><p class="hint">${say(HINT.maxQueue, wd)}</p></div>
        <div class="fact"><span class="label">Late starts</span><div class="v">${fmtPct(o.lateStartsPct)}</div><p class="${late.warn ? 'fact-line is-warn' : 'fact-line'}">${late.text}</p><p class="hint">${say(HINT.lateStarts, wd)}</p></div>
        <div class="fact"><span class="label">Dropped</span><div class="v">${fmtInt(o.droppedIterations)}</div><p class="hint">${say(HINT.dropped, wd)}</p></div>
      </div>
    </section>`;
  }
  const rate = v.throughput ? Math.max(1, Math.round((v.rateThroughput || v.throughput) * 0.8)) : null;
  const w = v.words;
  if (w.gap) {
    return html`<section class="omission" aria-labelledby="om-h">
      <h3 id="om-h">What this subscribe run measures</h3>
      <p>Subscribe mode sends nothing on a schedule: ${fmtInt(v.cfg.workers)} connection${v.cfg.workers === 1 ? '' : 's'} opened once and counted what the server pushed. Throughput is messages per second over all connections, and the percentiles are the <strong>gaps between consecutive messages on one connection</strong>, so a feed that bunches up or pauses shows in the tail. There is no request to queue, so there is no coordinated omission to correct.</p>
      <p class="hint">The first message on each connection only starts its clock and is not counted.</p>
    </section>`;
  }
  return html`<section class="omission" aria-labelledby="om-h">
    <h3 id="om-h">Queueing is not visible in this run</h3>
    <p>${v.schema < 2 ? 'This run used the concurrency (closed) model of an older brench.' : 'This run used the concurrency (closed) model.'} Each ${w.proto === 'http' ? 'client' : 'connection'} waits for its reply before sending again, so when the target slows down, brench slows down with it and never records the wait a real user would have had. These latencies are <strong>service time</strong>.</p>
    ${o && o.verdict ? html`<p>${say(o.verdict, w)}</p>` : ''}
    <p class="hint">To see what users would wait, run in <strong>Fixed rate</strong> mode${rate ? html` at about <span class="num">${fmtInt(rate)}</span> ${v.rateUnit || w.rate} (80% of what this run achieved)` : ''}.</p>
  </section>`;
}

// ---------- tables ----------
function percentileTable(v) {
  const L = v.latency || {}; const S = v.serviceTime;
  const rows = [['p50', 'p50'], ['p90', 'p90'], ['p95', 'p95'], ['p99', 'p99'], ['p99.9', 'p999'], ['max', 'max']];
  const top = Math.max(L.max || 0, 0.001);
  const thin = v.total < 1000;
  const body = rows.map(([lbl, k]) => {
    const val = L[k];
    const isThin = k === 'p999' && thin;
    return html`<tr class="${k === 'p99' ? 'hl' : ''}">
      <td class="pct-k">${lbl}</td>
      <td class="v">${isNum(val) && (val > 0 || k !== 'p999') ? lat(val, { exact: true, unit: '' }) : html`<span class="muted">not recorded</span>`}${isThin && isNum(val) && val > 0 ? html`<span class="flag" title="fewer than 1,000 requests">low n</span>` : ''}</td>
      ${S ? html`<td class="svc">${lat(S[k], { exact: true, unit: '' })}</td>` : ''}
      <td class="bar-cell"><div class="mini-bar"><i style="${trusted(`width:${isNum(val) ? Math.max(0.5, Math.log1p(val) / Math.log1p(top) * 100).toFixed(1) : 0}%;${k === 'p99' ? 'background:var(--d-p99)' : ''}`)}"></i></div>
        <span class="hint">${isThin ? `Only ${fmtInt(v.total)} ${v.words.many}: below 1,000, p99.9 is the max or close to it and not reliable.` : v.words.gap ? GAP_HINT[k] : say(HINT[k], v.words)}</span></td>
    </tr>`;
  });
  return html`<section class="panel" aria-labelledby="pct-h">
    <div class="panel-head"><div class="panel-title"><h3 id="pct-h">${v.words.gap ? 'Gap percentiles' : 'Latency percentiles'}</h3><p class="hint">${v.words.gap ? 'Time between consecutive messages on one connection.' : say(v.corrected ? HINT.latencyOpen : HINT.latencyClosed, v.words)}${v.schema < 2 ? ' Older runs computed these from a sample.' : say(' From every request, via an HDR histogram.', v.words)}</p></div></div>
    <div class="tbl-scroll"><table class="${S ? 'tbl pct-tbl has-svc' : 'tbl pct-tbl'}">
      <thead><tr><th scope="col">Pct</th><th scope="col" class="r">${v.corrected ? 'Users felt, ms' : v.words.gap ? 'Gap, ms' : 'Latency, ms'}</th>${S ? html`<th scope="col" class="r">Service, ms</th>` : ''}<th scope="col" class="th-mean">Meaning</th></tr></thead>
      <tbody>${body}</tbody>
    </table></div>
    <p class="hint" style="margin-top:var(--s-3)">avg ${lat(L.avg, { exact: true })}${isNum(L.stdDev) ? html` · std dev ${lat(L.stdDev, { exact: true })}` : ''} · min ${lat(L.min, { exact: true })} · <span class="num">${fmtInt(L.count || v.total)}</span> ${v.words.many}. ${say(HINT.avg, v.words)}</p>
    <p class="hint" style="margin-top:var(--s-1)">${v.schema < 2 ? 'Precision unknown: older runs sampled latencies.' : say(HINT.precision, v.words)}</p>
  </section>`;
}

const GAP_HINT = {
  p50: 'Half of the gaps were shorter than this: the usual pace of the feed.',
  p90: '9 in 10 gaps were shorter than this.',
  p95: '95 in 100 gaps were shorter than this.',
  p99: '1 in 100 gaps was longer than this: the pauses a client notices.',
  p999: '1 in 1,000 gaps was longer than this. Needs at least 1,000 messages to mean much.',
  max: 'The longest pause between two messages on one connection.',
};
// WebSocket and gRPC: outcomes are "succeeded" plus error classes; HTTP status
// codes appear only when there are some (a refused upgrade, connect mode's 101).
function protoOutcomes(v) {
  const w = v.words;
  const errs = Object.entries(v.errors).sort((a, b) => b[1] - a[1]);
  const total = v.total || 1;
  const grpc = w.proto === 'grpc';
  const hintOf = (k) => (grpc ? GRPC_CODES[k.replace(/^grpc /, '')] : WS_ERRORS[k]) || ERROR_HINTS[k] || '';
  const rows = [html`<tr><td class="c-head"><span class="code-dot" style="${trusted('background:var(--d-ok)')}"></span><span class="mono">${grpc ? 'OK' : 'succeeded'}</span><span class="hint">${grpc ? 'The call returned status OK.' : `The ${w.one} completed${w.mode === 'echo' ? ' and a reply came back' : ''}.`}</span></td><td class="num r" data-label="Count">${fmtInt(v.ok)}</td><td class="num r" data-label="Share">${fmtPct(v.ok / total * 100)}</td></tr>`,
    ...errs.map(([k, n]) => html`<tr><td class="c-head"><span class="code-dot" style="${trusted(`background:var(${/^grpc /.test(k) ? '--d-5xx' : '--d-net'})`)}"></span><span class="mono">${grpc ? k.replace(/^grpc /, '') : k}</span><span class="hint">${hintOf(k)}</span></td><td class="num r" data-label="Count">${fmtInt(n)}</td><td class="num r" data-label="Share">${fmtPct(n / total * 100, 3)}</td></tr>`)];
  const codes = Object.entries(v.statusCodes);
  return html`<div class="${codes.length ? 'two-col' : ''}">
    <section class="panel" aria-labelledby="er-h"><div class="panel-head"><div class="panel-title"><h3 id="er-h">${grpc ? 'gRPC status' : 'Outcomes'}</h3><p class="hint">${grpc ? `Each call by the status it ended with. gRPC calls have no HTTP status code; ${fmtInt(v.failed)} of ${fmtInt(v.total)} failed.` : `Each ${w.one} by how it ended; ${fmtInt(v.failed)} of ${fmtInt(v.total)} failed.`}</p></div></div>
      <div class="tbl-scroll"><table class="tbl tbl-cards"><thead><tr><th scope="col">${grpc ? 'Status' : 'Outcome'}</th><th scope="col" class="r">Count</th><th scope="col" class="r">Share</th></tr></thead><tbody>${rows}</tbody></table></div></section>
    ${codes.length ? html`<section class="panel" aria-labelledby="sc-h"><div class="panel-head"><div class="panel-title"><h3 id="sc-h">HTTP status on the upgrade</h3><p class="hint">The status the server answered the WebSocket upgrade with (101 = switched to WebSocket).</p></div></div>
      <div class="tbl-scroll"><table class="tbl tbl-cards"><thead><tr><th scope="col">Code</th><th scope="col" class="r">Count</th></tr></thead><tbody>${codes.sort((a, b) => b[1] - a[1]).map(([c, n]) => html`<tr><td class="c-head"><span class="num">${statusLabel(c)}</span> <span class="hint">${Number(c) === 101 ? 'Switching Protocols' : (STATUS_NAMES[c] || '')}</span></td><td class="num r" data-label="Count">${fmtInt(n)}</td></tr>`)}</tbody></table></div></section>` : ''}
  </div>`;
}

// gRPC streaming (FinalResult.stream): the main latency is the whole call (or
// one bidi round trip); this panel shows the timings inside a stream.
const STREAM_KIND = {
  'server-streaming': ['Server streaming: the latency above is the whole call. Time to first message is measured from the intended start, so queueing is included.', 'Messages received'],
  'client-streaming': ['Client streaming: the latency above is the whole call, from the first message sent to the reply.', 'Messages sent'],
  'bidi-streaming': ['Bidirectional streaming: each measured call above is one message sent and its reply on a long-lived stream.', 'Round trips'],
};
export function streamPanel(st) {
  if (!st || typeof st !== 'object') return '';
  const [hint, unit] = STREAM_KIND[st.kind] || ['', 'Messages'];
  const row = (name, tip, l) => (l && l.count ? html`<tr><td class="c-head">${name}<span class="hint">${tip}</span></td><td class="num r" data-label="Count">${fmtInt(l.count)}</td><td class="num r" data-label="p50, ms">${fmtMs(l.p50)}</td><td class="num r" data-label="p90, ms">${fmtMs(l.p90)}</td><td class="num r" data-label="p99, ms">${fmtMs(l.p99)}</td><td class="num r" data-label="max, ms">${fmtMs(l.max)}</td></tr>` : '');
  const rows = [row('Time to first message', 'From when the call should have started to the first message back.', st.firstMessage),
    row('Gap between messages', 'Time between consecutive messages of one stream.', st.gap),
    row('Half-close to reply', "From the client closing its side to the server's reply.", st.afterClose)].filter(Boolean);
  return html`<section class="panel" aria-labelledby="st-h"><div class="panel-head"><div class="panel-title"><h3 id="st-h">Streams</h3><p class="hint">${hint}</p></div></div>
    <dl class="env" style="margin:0 0 var(--s-3)"><div><dt>Streams</dt><dd class="num">${fmtInt(st.streams || 0)}</dd></div><div><dt>${unit}</dt><dd class="num">${fmtInt(st.messages || 0)}</dd></div><div><dt>Messages per second</dt><dd class="num">${(st.messagesPerSecond || 0).toFixed(1)}\u202Fmsg/s</dd></div></dl>
    ${rows.length ? html`<div class="tbl-scroll"><table class="tbl tbl-cards"><thead><tr><th scope="col">Timing (ms)</th><th scope="col" class="r">Count</th><th scope="col" class="r">p50</th><th scope="col" class="r">p90</th><th scope="col" class="r">p99</th><th scope="col" class="r">max</th></tr></thead><tbody>${rows}</tbody></table></div>` : ''}
  </section>`;
}

function statusTable(v) {
  if (v.words.proto !== 'http') return html`${protoOutcomes(v)}${streamPanel(v.raw && v.raw.stream)}`;
  const entries = Object.entries(v.statusCodes).map(([c, n]) => [Number(c), n]).sort((a, b) => b[1] - a[1]);
  const total = entries.reduce((a, [, n]) => a + n, 0) || 1;
  const rows = entries.length ? entries.map(([code, n]) => html`<tr>
      <td class="c-head"><span class="code-dot" style="${trusted(`background:var(${STATUS_VAR[statusClass(code)]})`)}"></span><span class="num">${statusLabel(code)}</span></td>
      <td data-label="Meaning">${code === 0 ? 'Network error, see below' : (STATUS_NAMES[code] || '')}</td>
      <td class="num r" data-label="Count">${fmtInt(n)}</td><td class="num r" data-label="Share">${fmtPct(n / total * 100)}</td></tr>`)
    : html`<tr><td colspan="4" class="muted">No responses recorded.</td></tr>`;
  const errs = Object.entries(v.errors).sort((a, b) => b[1] - a[1]);
  const erows = errs.length ? errs.map(([k, n]) => html`<tr><td class="c-head"><span class="mono">${k}</span><span class="hint">${ERROR_HINTS[k] || ''}</span></td><td class="num r" data-label="Count">${fmtInt(n)}</td><td class="num r" data-label="Of all">${fmtPct(n / (v.total || 1) * 100, 3)}</td></tr>`)
    : html`<tr><td colspan="3" class="muted">No network errors.</td></tr>`;
  return html`<div class="two-col">
    <section class="panel" aria-labelledby="sc-h"><div class="panel-head"><div class="panel-title"><h3 id="sc-h">Status codes</h3><p class="hint">${HINT.successRate}</p></div></div>
      <div class="tbl-scroll"><table class="tbl tbl-cards"><thead><tr><th scope="col">Code</th><th scope="col">Meaning</th><th scope="col" class="r">Count</th><th scope="col" class="r">Share</th></tr></thead><tbody>${rows}</tbody></table></div></section>
    <section class="panel" aria-labelledby="er-h"><div class="panel-head"><div class="panel-title"><h3 id="er-h">Network errors</h3><p class="hint">Requests that got no HTTP response at all.</p></div></div>
      <div class="tbl-scroll"><table class="tbl tbl-cards"><thead><tr><th scope="col">Error</th><th scope="col" class="r">Count</th><th scope="col" class="r">Of all</th></tr></thead><tbody>${erows}</tbody></table></div>
      ${notesMarkup(resentNote(v.raw) ? [resentNote(v.raw)] : [])}</section>
  </div>`;
}

const PHASE_SKIP = {
  dns: 'No lookup happened: the target is an IP address, or every connection was reused.',
  connect: 'No new connection was opened during the measured window.',
  tls: 'No TLS handshake: the target is plain http, or every connection was reused.',
};
// Where the p99 went (phases.tail): the slowest 1% against typical requests,
// part by part; the same parts, order and thresholds as insights.TailBreakdown.
const TAIL_PARTS = [['ttfb', 'server wait', '--accent'], ['queue', 'queued before sending', '--d-hidden'], ['connect', 'new connections', '--d-p50'], ['transfer', 'reading the body', '--d-p99'], ['other', 'before the request was written', '--ink-subtle']];
function tailPart(g, k) {
  if (k === 'ttfb') return g.ttfbMs || 0;
  if (k === 'queue') return g.queueMs || 0;
  if (k === 'connect') return (g.dnsMs || 0) + (g.connectMs || 0) + (g.tlsMs || 0);
  if (k === 'transfer') return g.transferMs || 0;
  return g.otherMs || 0;
}
export function tailBreakdown(tc) {
  if (!tc || !tc.tail || !tc.typical || !tc.tail.requests || !tc.typical.requests) return null;
  const extra = tc.tail.latencyMs - tc.typical.latencyMs;
  if (!(extra >= 0.5) || tc.tail.latencyMs < 1.5 * tc.typical.latencyMs) return null;
  const parts = TAIL_PARTS.map(([k, lbl, c]) => ({ k, lbl, c, tail: tailPart(tc.tail, k), typ: tailPart(tc.typical, k) }));
  parts.sort((a, b) => (b.tail - b.typ) - (a.tail - a.typ)); // stable, like sort.SliceStable
  return { extra, parts };
}
function tailMarkup(tc) {
  const b = tailBreakdown(tc);
  if (!b) return '';
  const scale = tc.tail.latencyMs;
  const said = b.parts.filter((x) => x.tail - x.typ >= 0.05 * b.extra && x.tail - x.typ > 0.001).map((x) => `${x.lbl} +${fmtMs(x.tail - x.typ)}${NNBSP}ms`);
  const row = (name, total, get) => {
    const used = b.parts.reduce((a, x) => a + get(x) / scale, 0);
    return html`<div class="tailrow"><span class="hint">${name}</span>
      <div class="phasebar" role="img" aria-label="${`${name}: ${fmtMs(total)}${NNBSP}ms`}">${b.parts.filter((x) => get(x) > 0).map((x) => html`<div style="${trusted(`flex:${(get(x) / scale).toFixed(4)} 1 0;background:var(${x.c})`)}" title="${`${x.lbl}: ${fmtMs(get(x))}${NNBSP}ms`}"></div>`)}${used < 1 ? html`<div class="tail-rest" style="${trusted(`flex:${(1 - used).toFixed(4)} 1 0`)}"></div>` : ''}</div>
      <span class="num">${fmtMs(total)}${NNBSP}ms</span></div>`;
  };
  return html`<div class="tail-cmp">
    <span class="label phasebar-label">Where the p99 went: the slowest 1% against typical requests (mean)</span>
    ${row('Typical', tc.typical.latencyMs, (x) => x.typ)}
    ${row('Slowest 1%', tc.tail.latencyMs, (x) => x.tail)}
    <p class="hint">${b.parts.filter((x) => x.tail > 0 || x.typ > 0).map((x) => html`<span class="tail-key"><span class="sw" style="${trusted(`background:var(${x.c})`)}"></span>${x.lbl}</span>`)}</p>
    <p class="hint">Slowest ${fmtInt(tc.tail.requests)} requests (${fmtMs(tc.fromMs)}${NNBSP}ms and up) against typical ones (p40-p60): ${said.join(', ')}.</p>
  </div>`;
}

const PHASES = [['dns', 'DNS', '--d-max'], ['connect', 'Connect', '--d-p50'], ['tls', 'TLS', '--neterr'], ['ttfb', 'Waiting (TTFB)', '--accent'], ['transfer', 'Download', '--d-p99']];
function phasesMarkup(v) {
  const p = v.phases;
  if (v.words.proto !== 'http') return ''; // httptrace phases are HTTP only
  if (!p) return html`<section class="panel"><div class="panel-head"><div class="panel-title"><h3>Where the time went</h3></div></div><p class="chart-empty">${v.schema < 2 ? 'Phase timings are not recorded in schema-1 runs.' : 'No phase timings in this run.'}</p></section>`;
  // weight each phase by how many requests paid for it, so the bar shows an average request
  const n = v.total || 1;
  const parts = PHASES.map(([k, lbl, c]) => { const s = p[k] || {}; const share = (s.count || 0) / n; return { k, lbl, c, s, avg: (s.avg || 0) * Math.min(1, share || (k === 'ttfb' || k === 'transfer' ? 1 : 0)) }; });
  const sum = parts.reduce((a, x) => a + x.avg, 0) || 1;
  return html`<section class="panel" aria-labelledby="ph-h">
    <div class="panel-head"><div class="panel-title"><h3 id="ph-h">Where the time went</h3><p class="hint">An average request, split by phase. ${p.newConns ? `DNS, connect and TLS only count for the ${fmtInt(p.newConns)} new connection${p.newConns === 1 ? '' : 's'}; ${fmtPct(p.connReusePct, 1)} of requests reused one.` : 'Every request reused a connection opened before the measured window (during warmup), so no request paid for DNS, connect or TLS.'}</p></div></div>
    <span class="label phasebar-label">share of an average request</span>
    <div class="phasebar" role="img" aria-label="${`Share of an average request: ${parts.map((x) => `${x.lbl} ${fmtMs(x.avg)}\u202Fms`).join(', ')}`}">
      ${parts.filter((x) => x.avg > 0).map((x) => html`<div style="${trusted(`flex:${(x.avg / sum).toFixed(4)} 1 0;background:var(${x.c})`)}" title="${`${x.lbl}: ${fmtMs(x.avg)}\u202Fms`}"></div>`)}
    </div>
    <div class="phase-list">
      ${parts.map((x) => html`<div class="ph"><span class="label"><span class="sw" style="${trusted(`background:var(${x.c})`)}"></span>${x.lbl}</span>
        ${x.k !== 'ttfb' && x.k !== 'transfer' && !x.s.count
          ? html`<span class="v muted">not needed</span><span class="hint">${PHASE_SKIP[x.k]}</span></div>`
          : html`<span class="v">${lat(x.s.p50)} <small class="muted">p50</small> · ${lat(x.s.p99)} <small class="muted">p99</small></span>
        <span class="hint">${HINT[x.k]}${x.k !== 'ttfb' && x.k !== 'transfer' ? ` ${fmtInt(x.s.count)} request${x.s.count === 1 ? '' : 's'}.` : ''}</span></div>`}`)}
    </div>
    ${tailMarkup(p.tail)}
  </section>`;
}

function stepsMarkup(v) {
  if (!v.steps.length) return '';
  const mode = (v.cfg.scenario && v.cfg.scenario.mode) || 'weighted';
  // weighted picks that waited for a value a step uses; the column shows only when a run has any
  const skipped = v.steps.some((s) => s.skipped > 0);
  const renewals = v.steps.reduce((n, s) => n + (s.sessionRenewals || 0), 0);
  const rows = v.steps.map((s, i) => {
    const L = s.latency || {};
    const codes = Object.entries(s.statusCodes || {}).sort((a, b) => b[1] - a[1]).map(([c, n]) => `${statusLabel(c)} ×${fmtInt(n)}`).join(', ');
    return html`<tr><td class="c-head"><span class="num muted">${i + 1}</span> <b>${s.name}</b></td><td class="num r" data-label="Requests">${fmtInt(s.requests)}</td>
      <td class="num r ${s.failed ? 'delta-up' : ''}" data-label="Failed">${fmtInt(s.failed)}</td><td class="num r" data-label="p50 ms">${lat(L.p50, { unit: '' })}</td><td class="num r" data-label="p95 ms">${lat(L.p95, { unit: '' })}</td><td class="num r" data-label="p99 ms"><b>${lat(L.p99, { unit: '' })}</b></td><td class="num r" data-label="Max ms">${lat(L.max, { unit: '' })}</td>${skipped ? html`<td class="num r" data-label="Skipped">${fmtInt(s.skipped || 0)}</td>` : ''}
      <td class="mono c-wide" style="font-size:var(--t-12)" data-label="Statuses">${codes}</td></tr>`;
  });
  return html`<section class="panel" aria-labelledby="st-h">
    <div class="panel-head"><div class="panel-title"><h3 id="st-h">Per step</h3><p class="hint">${mode === 'sequence' ? 'Sequence mode: every iteration ran these steps in order.' : 'Weighted mode: each request picked one step by weight.'}${skipped ? ' Skipped counts picks of a step before a value it uses was set for that user; a ready step ran instead (not failures).' : ''}${renewals ? ` MCP session renewed ${fmtInt(renewals)} ${renewals === 1 ? 'time' : 'times'}: a step got 404 for its Mcp-Session-Id (session expired), so that user ran its once steps again; the 404s count as failed.` : ''}</p></div></div>
    <div class="tbl-scroll"><table class="tbl tbl-cards"><thead><tr><th scope="col">Step</th><th scope="col" class="r">Requests</th><th scope="col" class="r">Failed</th><th scope="col" class="r">p50 ms</th><th scope="col" class="r">p95 ms</th><th scope="col" class="r">p99 ms</th><th scope="col" class="r">Max ms</th>${skipped ? html`<th scope="col" class="r">Skipped</th>` : ''}<th scope="col">Statuses</th></tr></thead><tbody>${rows}</tbody></table></div>
    ${notesMarkup(extractNotes(v.steps, mode))}
  </section>`;
}

// Load changes: a run whose rate or workers were changed while it ran
// (live controls) has one row per load, so the totals that mix loads are
// not the only numbers (the HTML report's "Load changes" table).
function segmentsMarkup(raw) {
  const segs = raw.segments || [];
  if (!segs.length) return '';
  const changes = (raw.controls || []).filter((c) => c.action !== 'stop').length;
  const rows = segs.map((g) => {
    const L = g.latency || {};
    const span = `${fmtInt(g.fromSec)}–${fmtInt(g.toSec)} s`;
    if (!g.windows) return html`<tr><td class="c-head"><b>${span}</b></td><td data-label="Load">${g.label}</td><td class="hint" colspan="6">changed again within a second: not measured</td></tr>`;
    return html`<tr><td class="c-head"><b>${span}</b></td><td data-label="Load">${g.label}</td><td class="num r" data-label="Requests">${fmtInt(g.requests)}</td><td class="num r" data-label="req/s">${fmtRate(g.throughput)}</td>
      <td class="num r ${g.failed ? 'delta-up' : ''}" data-label="Errors">${g.requests ? fmtPct(g.errorRate) : 'n/a'}</td><td class="num r" data-label="p50 ms">${lat(L.p50, { unit: '' })}</td><td class="num r" data-label="p95 ms">${lat(L.p95, { unit: '' })}</td><td class="num r" data-label="p99 ms"><b>${lat(L.p99, { unit: '' })}</b></td></tr>`;
  });
  return html`<section class="panel" aria-labelledby="seg-h">
    <div class="panel-head"><div class="panel-title"><h3 id="seg-h">Load changes</h3><p class="hint">The load was changed ${fmtInt(changes)} ${changes === 1 ? 'time' : 'times'} while the run was measured, so the totals above mix loads. Here each load on its own; the second a change happened in belongs to neither row.</p></div></div>
    <div class="tbl-scroll"><table class="tbl tbl-cards"><thead><tr><th scope="col">Seconds</th><th scope="col">Load</th><th scope="col" class="r">Requests</th><th scope="col" class="r">req/s</th><th scope="col" class="r">Errors</th><th scope="col" class="r">p50 ms</th><th scope="col" class="r">p95 ms</th><th scope="col" class="r">p99 ms</th></tr></thead><tbody>${rows}</tbody></table></div>
  </section>`;
}

// run --baseline: this run against a saved result, metric by metric (also
// History > Trends, for two runs of a trend).
// opts: title, older/newer column names, and noVerdict (no regression pill:
// two runs of a trend have no --fail-on-regression limit to pass).
export function baselineMarkup(raw, opts = {}) {
  const b = raw && raw.baseline;
  const rows = baselineRows(b);
  if (!rows.length) return '';
  const { head, note } = baselineHead(b);
  return html`<section class="panel" aria-labelledby="bl-h">
    <div class="panel-head"><div class="panel-title"><h3 id="bl-h">${opts.title || 'Compared with the baseline'}</h3><p class="hint">${head}. ${note}</p></div>
      ${opts.noVerdict ? '' : html`<span class="${b.regressed ? 'pill pill-fail' : 'pill pill-pass'}">${b.regressed ? 'regression' : 'no regression'}</span>`}</div>
    <div class="tbl-scroll"><table class="tbl tbl-cards"><thead><tr><th scope="col">Metric</th><th scope="col" class="r">${opts.older || 'Baseline'}</th><th scope="col" class="r">${opts.newer || 'This run'}</th><th scope="col" class="r">Change</th><th scope="col">Test</th><th scope="col" class="r">Limit</th><th scope="col">Status</th></tr></thead>
    <tbody>${rows.map((r) => html`<tr><td class="c-head"><b>${r.metric}</b></td><td class="num r" data-label="${opts.older || 'Baseline'}">${r.baseline}</td><td class="num r" data-label="${opts.newer || 'This run'}">${r.current}</td><td class="num r" data-label="Change"><b>${r.change}</b></td><td class="hint" data-label="Test">${r.test}</td><td class="num r" data-label="Limit">${r.limit || '–'}</td><td data-label="Status"><span class="${baselinePill(r.status)}">${r.status}</span></td></tr>`)}</tbody></table></div>
    ${(b.notes || []).map((n) => html`<p class="hint" style="margin-top:var(--s-2)">${n}</p>`)}
  </section>`;
}

// Count notes under a table (results.js checkNotes, ...): what a number
// hides, in one line each.
const notesMarkup = (ns) => (ns.length ? html`<ul class="cnotes">${ns.map((n) => html`<li>${icon('alert')}<span>${n}</span></li>`)}</ul>` : '');

// Response checks (--check, check:) and test data (--data, data:).
function checksMarkup(raw) {
  const rows = checkRows(raw && raw.checks);
  const data = dataLines(raw && raw.data);
  if (!rows.length && !data.length) return '';
  return html`${rows.length ? html`<section class="panel" aria-labelledby="ck-h">
    <div class="panel-head"><div class="panel-title"><h3 id="ck-h">Checks</h3><p class="hint">Response checks counted over the measured window. A failed check is not a failed request; gate on them with an SLO such as checks&gt;99%.</p></div></div>
    <div class="tbl-scroll"><table class="tbl tbl-cards"><thead><tr><th scope="col">Check</th><th scope="col" class="r">Passed</th><th scope="col" class="r">Failed</th><th scope="col" class="r">Pass</th></tr></thead>
    <tbody>${rows.map((r) => html`<tr><td class="c-head"><b>${r.name}</b></td><td class="num r" data-label="Passed">${fmtInt(r.passes)}</td><td class="num r ${r.fails ? 'delta-up' : ''}" data-label="Failed">${fmtInt(r.fails)}</td><td class="num r" data-label="Pass">${r.pct}</td></tr>`)}</tbody></table></div>
    ${notesMarkup(checkNotes(raw && raw.checks))}
  </section>` : ''}${data.length ? html`<section class="panel" aria-labelledby="td-h"><div class="panel-head"><div class="panel-title"><h3 id="td-h">Test data</h3></div></div>${data.map((l) => html`<p class="hint">${l}</p>`)}</section>` : ''}`;
}

function envMarkup(v) {
  const e = v.environment; const c = v.cfg;
  const item = (k, val) => html`<div><dt>${k}</dt><dd>${val == null || val === '' ? '—' : val}</dd></div>`;
  const hdrs = Object.keys(c.headers || {});
  const w = v.words;
  const sizeOf = (s) => { const n = redactedSize(s); return n !== null ? `${fmtInt(n)} bytes (text not stored)` : s ? `${fmtInt(s.length)} bytes` : 'none'; };
  const proto = w.proto === 'websocket'
    ? [item('Protocol', w.label), item('Message', sizeOf(c.websocket && c.websocket.message) + (c.websocket && c.websocket.binary ? ', binary' : '')), item('Expect', c.websocket && c.websocket.expect ? sizeOf(c.websocket.expect) : 'none')]
    : w.proto === 'grpc'
      ? [item('Protocol', w.label), item('Method', c.grpc && c.grpc.method), item('Request data', sizeOf(c.grpc && c.grpc.data)), item('Transport', c.grpc && c.grpc.plaintext ? 'plaintext (h2c)' : c.grpc && c.grpc.insecure ? 'TLS, certificate not checked' : 'TLS'), item('Connections', fmtInt((c.grpc && c.grpc.connections) || 1))]
      : [];
  return html`<section class="panel" aria-labelledby="env-h">
    <div class="panel-head"><div class="panel-title"><h3 id="env-h">Setup</h3><p class="hint">Compare runs only when these match. brench never records host names, user names or IPs.</p></div></div>
    <dl class="env" style="margin:0">
      ${proto}
      ${item('Executor', v.executor === 'constant-rate' ? 'constant-rate (open model)' : w.proto === 'http' ? 'closed (fixed workers)' : 'closed (fixed connections)')}
      ${v.executor === 'constant-rate' ? item('Rate', `${fmtInt(c.requestsPerSecond)}\u202F${v.rateUnit || w.rate}`) : item(w.proto === 'http' ? 'Workers' : 'Connections', fmtInt(c.workers))}
      ${v.executor === 'constant-rate' ? item('Max in-flight', fmtInt(c.maxInFlight || c.workers || 1000)) : w.gap ? '' : item('Throttle', c.requestsPerSecond ? `${fmtInt(c.requestsPerSecond)}\u202F${v.rateUnit || w.rate}` : 'none')}
      ${v.count ? item('Stop after', `${fmtInt(v.count)} ${v.count === 1 ? v.slotNoun.replace(/s$/, '') : v.slotNoun} (-n)`) : ''}
      ${arrivalText(c) ? item('Arrivals', arrivalText(c)) : ''}
      ${c.trace ? item('Trace context', 'traceparent on every request') : ''}
      ${item('Measured', v.plannedSec && Math.abs(v.durationSec - v.plannedSec) > 0.05 ? `${fmtSecExact(v.durationSec)} of ${fmtSec(v.plannedSec)} planned` : fmtSecExact(v.durationSec))}
      ${item('Warmup', v.warmupSec ? fmtSec(v.warmupSec) + ' (excluded)' : 'none')}
      ${item('Ramp-up', c.rampUpSeconds ? fmtSec(c.rampUpSeconds) : 'none')}
      ${item('Timeout', c.timeoutSeconds ? fmtSec(c.timeoutSeconds) : '—')}
      ${item(w.proto === 'grpc' ? 'Metadata sent' : w.proto === 'websocket' ? 'Upgrade headers' : 'Headers sent', hdrs.length ? hdrs.join(', ') : 'none')}
      ${item(`${w.Many} in latency`, v.latency.count ? fmtInt(v.latency.count) : '—')}
      ${item('Scatter samples', v.samples.length ? `${fmtInt(v.samples.length)} of ${fmtInt(v.total)}` : 'none')}
      ${item('Histogram', v.schema < 2 ? 'sampled (schema 1)' : `HDR, 1 µs unit, < 0.1% error · ${fmtInt(v.histogram.length)} bars`)}
      ${e ? [item('brench', e.brenchVersion), item('Go', e.goVersion), item('OS / arch', `${e.os}/${e.arch}`), item('CPUs · GOMAXPROCS', `${e.cpus} · ${e.gomaxprocs}`),
    cpuText(e.clientCpuPct) ? item('brench CPU', `${cpuText(e.clientCpuPct)} of the CPUs it may use`) : ''] : item('Environment', v.schema < 2 ? 'not recorded (schema 1)' : 'not recorded')}
      ${item('Run id', v.id)}
    </dl>
    ${agentsMarkup(e)}
  </section>`;
}

// A distributed run's agents: their share, what they measured and how busy each one's brench was.
function agentsMarkup(e) {
  const rows = agentRows(e);
  if (!rows.length) return '';
  return html`<h4 class="env-sub" id="ag-h">Agents</h4>
    <p class="hint">Each agent ran its share of the load. brench CPU is how busy that agent's own brench was; above ${CPU_WARN_PCT}% it may have been the bottleneck. Agents are named by number, never by host.</p>
    <div class="tbl-scroll"><table class="tbl tbl-cards" aria-labelledby="ag-h"><thead><tr><th scope="col">Agent</th><th scope="col">Status</th><th scope="col">Share</th><th scope="col" class="r">Requests</th><th scope="col" class="r">Clock offset</th><th scope="col" class="r">RTT</th><th scope="col" class="r">brench CPU</th></tr></thead>
    <tbody>${rows.map((r) => html`<tr><td class="c-head"><b>${r.label}</b></td><td data-label="Status" class="${r.failed ? 'delta-up' : ''}">${r.status}${r.error ? html`<br><span class="hint">${r.error}</span>` : ''}</td><td class="num" data-label="Share">${r.share}</td><td class="num r" data-label="Requests">${r.requests}</td><td class="num r" data-label="Clock offset">${r.offset}</td><td class="num r" data-label="RTT">${r.rtt}</td><td class="num r ${r.cpuHot ? 'delta-up' : ''}" data-label="brench CPU">${r.cpu}</td></tr>`)}</tbody></table></div>`;
}

export function envLine(e) {
  return `brench ${e.brenchVersion} · ${e.goVersion} · ${e.os}/${e.arch} · ${e.cpus} CPUs`;
}
// hasOutcomes: WebSocket/gRPC samples saved since Sprint 8 carry ok.
const hasOutcomes = (v) => v.samples.some((p) => typeof p.ok === 'boolean');
export function samplesNote(v) {
  const n = v.samples.length;
  const w = v.words || HTTP_WORDS;
  const tbl = w.proto === 'grpc' ? 'gRPC status' : 'outcomes';
  const outcome = w.proto === 'http' ? ''
    : hasOutcomes(v) ? ` Failed ${w.many} are drawn in red; the ${tbl} table counts them by kind.`
      : ` Samples do not record each ${w.one}'s outcome, so dots are not coloured by success; failures are counted in the ${tbl} table.`;
  if (n >= v.total) return `All ${fmtInt(v.total)} ${w.many} shown. Latency axis is logarithmic.${outcome}`;
  return `${fmtInt(n)} of ${fmtInt(v.total)} ${w.many}, picked uniformly at random, so the single slowest ${w.one} (${fmtDur(v.latency.max)}) may not be among them. Latency axis is logarithmic.${outcome}`;
}
function runBanners(v) {
  const out = [];
  if (v.status === 'cancelled') {
    out.push(html`<div class="banner banner-warn">${icon('alert')}<p><strong>Stopped early.</strong> The measured window ran <span class="num">${fmtSecExact(v.durationSec)}</span>${v.count ? html`, before the planned <span class="num">${fmtInt(v.count)}</span> ${v.count === 1 ? v.slotNoun.replace(/s$/, '') : v.slotNoun} were done` : v.plannedSec ? html` of the planned <span class="num">${fmtSec(v.plannedSec)}</span>` : ''}. Every number below covers only that part.</p></div>`);
  }
  const w = v.words;
  if (v.total && v.failed === v.total) {
    const codes = w.proto === 'http' ? Object.keys(v.statusCodes).map(statusLabel).join(', ') : Object.keys(v.errors).join(', ');
    out.push(html`<div class="banner banner-fail">${icon('alert')}<p><strong>Every ${w.one} failed</strong>${codes ? html` (${codes})` : ''}. The latencies below describe errors, not your service working.</p></div>`);
  } else if (v.total && v.failed / v.total > 0.01) {
    out.push(html`<div class="banner banner-warn">${icon('alert')}<p><strong>${fmtPct(v.failed / v.total * 100)} of ${w.many} failed.</strong> Fast errors pull percentiles down, so check ${w.proto === 'grpc' ? 'the gRPC status table' : w.proto === 'websocket' ? 'the outcomes' : 'status codes'} before trusting the latency.</p></div>`);
  }
  return out;
}

// ---------- plain-English reading (internal/insights) and what next ----------
const TRUST = { solid: 'Trust: high', caveats: 'Trust: medium', weak: 'Trust: low' };
const SEV = { critical: 'Critical', warning: 'Warning', info: 'Note' };
function summaryMarkup(v, ctx, rep, state = 'ready') {
  const s = reading(rep, { demo: isDemoUrl(v.cfg && v.cfg.url) });
  const next = whatNext(v, rep);
  const canAct = !!(ctx.onApply || ctx.onRerun);
  const main = s ? html`<div class="plain-main">
        <h3 id="plain-h" class="label">In plain words</h3>
        <p class="plain-lede">${s.verdict}</p>
        <div class="trust">
          <p class="${`trust-level trust-${s.trust.level}`}">${icon(s.trust.level === 'solid' ? 'info' : 'alert')}<strong>${TRUST[s.trust.level]}</strong>${s.trust.why ? html`<span class="trust-why">(${s.trust.why})</span>` : ''}</p>
          <ul class="finding-list">
            ${s.findings.map((f) => html`<li class="${`finding sev-${f.severity}`}"><span class="${`sev-tag sev-${f.severity}`}">${SEV[f.severity] || f.severity}</span><div><p class="f-title">${f.title}</p>${f.detail ? html`<p class="f-detail">${f.detail}</p>` : ''}${f.next ? html`<p class="f-next"><strong>Next:</strong> ${f.next}</p>` : ''}</div></li>`)}
            ${s.notes.map((n) => html`<li class="finding sev-info"><span class="sev-tag sev-info">Note</span><div><p class="f-detail">${n}</p></div></li>`)}
          </ul>
        </div>
      </div>`
    : html`<div class="plain-main">
        <h3 id="plain-h" class="label">In plain words</h3>
        <p class="hint">${state === 'loading' ? 'Reading the result…' : 'The reading of this result is not available here (brench serve could not be reached). The numbers below are complete.'}</p>
      </div>`;
  return html`<section class="${`panel plain plain-${s ? s.tone : 'good'}`}" aria-labelledby="plain-h" aria-busy="${state === 'loading' ? 'true' : 'false'}">
    <div class="plain-grid">
      ${main}
      ${next.length ? html`<div class="plain-next">
        <h3 class="label">What next</h3>
        <ul class="next-list">${next.map((n) => html`<li>${(n.patch && ctx.onApply) || (n.id === 'rerun' && ctx.onRerun) || n.id === 'compare'
          ? html`<button class="next-btn" type="button" data-next="${n.id}"><span class="n-label">${n.label}</span><span class="n-why">${n.why}</span></button>`
          : html`<div class="next-btn is-static"><span class="n-label">${n.label}</span><span class="n-why">${n.why}</span></div>`}</li>`)}</ul>
        ${canAct ? html`<p class="hint">Suggestions fill the form; nothing starts until you press Start run (Run again starts at once).</p>` : ''}
      </div>` : ''}
    </div>
  </section>`;
}

function sloMarkup(v) {
  const s = v.slo;
  if (!s || !Array.isArray(s.checks) || !s.checks.length) return '';
  return html`<div class="${s.pass ? 'verdict pass' : 'verdict fail'}" role="status" aria-label="Service-level objective">
    <div class="verdict-head">${icon(s.pass ? 'info' : 'alert')}${s.pass ? 'SLO met' : 'SLO missed'} <code class="slo-spec">${s.spec || ''}</code></div>
    <ul class="slo-list">${sloLines(s).map((c) => html`<li><span class="${c.pass ? 'pill pill-pass' : 'pill pill-fail'}">${c.pass ? 'ok' : 'miss'}</span> ${c.text}</li>`)}</ul>
  </div>`;
}

// mountSummary renders the reading into its slot and wires the suggestions.
// A result without one (a sample report, an older saved file) is read by the
// server on POST /api/insights.
function mountSummary(root, v, ctx) {
  const slot = root.querySelector('[data-slot="plain"]');
  if (!slot) return;
  const draw = (rep, state) => {
    render(slot, summaryMarkup(v, ctx, rep, state));
    slot.querySelectorAll('[data-next]').forEach((b) => b.addEventListener('click', () => {
      const n = whatNext(v, rep).find((x) => x.id === b.dataset.next);
      if (!n) return;
      if (n.id === 'rerun') { if (ctx.onRerun) ctx.onRerun(v.cfg); return; }
      if (n.id === 'compare') { const t = document.getElementById('tab-compare'); if (t) t.click(); return; }
      // suggestions add up: each one changes the form as it is now, not the run as it was
      if (n.patch && ctx.onApply) ctx.onApply(applyPatch(collectConfig(), n.patch), n.label);
    }));
  };
  if (v.insights) { draw(v.insights, 'ready'); return; }
  draw(null, 'loading');
  const body = { ...v.raw };
  delete body.insights;
  getJson('/api/insights', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) })
    .then((r) => { if (slot.isConnected) draw(r.ok ? r.data : null, 'ready'); });
}

// ---------- main entry ----------
// Share and download, in one menu so a first-time user finds "send this to
// someone" without reading ten buttons. Every file comes from the server's
// writers (internal/render CSV, the HTML report), the same ones the CLI uses:
// a saved run by id (GET /api/tests/{id}/csv, /report.html), anything else
// (the sample, an opened file) by posting the result back (POST /api/csv,
// /api/report.html). Nothing leaves this machine.
export const csvHref = (id, kind) => `/api/tests/${encodeURIComponent(id)}/csv?kind=${kind}`;

/**
 * exportItems(v, served) -> [{ id, group, label, why, file?, href?, post?, off? }]
 * served: the server holds this run (it has an id and is not a fixture/opened file).
 * href: a GET download; post: { url } to POST the result to; off: why it is not offered.
 */
export function exportItems(v, served) {
  const id = encodeURIComponent(v.id || '');
  const base = safeFileName(v.name || v.id || 'result');
  const noWindows = v.cumulative ? 'Older runs (schema 1) have no per-second windows' : !v.series.length ? 'This run has no per-second data' : '';
  const items = [
    { id: 'html', group: 'share', label: 'HTML report', why: 'One file with the charts and the reading. Anyone can open it in a browser; nothing is uploaded.', file: `brench-${base}.html`,
      href: served ? `/api/tests/${id}/report.html?download=1` : '', post: served ? null : { url: '/api/report.html?download=1' } },
    { id: 'md', group: 'share', label: 'Copy Markdown', why: 'A short summary table for a pull request, an issue or a chat.' },
    { id: 'json', group: 'data', label: 'JSON', why: 'The whole result. brench report and History > Open a file read it back.', file: `brench-${base}.json` },
    { id: 'csv', group: 'data', label: 'CSV', why: 'One row per measured second, the same columns as brench run --csv.', file: `brench-${base}-windows.csv`,
      href: served ? csvHref(v.id, 'windows') : '', post: served ? null : { url: '/api/csv?kind=windows' }, off: noWindows },
  ];
  if (v.steps && v.steps.length) {
    items.push({ id: 'steps', group: 'data', label: 'Steps CSV', why: 'One row per scenario step (brench run -o csv:steps).', file: `brench-${base}-steps.csv`,
      href: served ? csvHref(v.id, 'steps') : '', post: served ? null : { url: '/api/csv?kind=steps' } });
  }
  return items;
}

// ---------- latency by percentile + heatmap (S16 concept 10) ----------
// the time axis of the report's charts: the measured window, or the last second if later
const reportXMax = (v) => Math.max(v.durationSec || 0, v.series.length ? v.series[v.series.length - 1].t : 0);
function ninesMarkup(v) {
  const w = v.words;
  const heat = heatFor(v.series, v.samples, reportXMax(v));
  return html`<div class="two-col nines-row">
    <section class="panel" aria-labelledby="nines-h">
      <div class="panel-head"><div class="panel-title"><h3 id="nines-h">${w.gap ? 'Gap by percentile' : 'Latency by percentile'}</h3><p class="hint">Read it left to right: how slow the typical ${w.one} was, then the slowest 1 in 10, 1 in 100, 1 in 1,000. A line that bends up sharply on the right is a tail problem the average hides.</p></div></div>
      ${v.histogram.length ? html`<div class="chart-wrap"><canvas class="chart" id="rep-nines"></canvas></div><p class="hint" style="margin-top:var(--s-2)">Each step is a histogram bucket's upper bound; the dots are the exact percentiles. The axis ends at the last nine this many ${w.many} can show.</p>`
        : html`<p class="chart-empty">${v.schema < 2 ? 'No histogram in schema-1 runs.' : 'No histogram was recorded for this run.'}</p>`}
    </section>
    <section class="panel" aria-labelledby="heat-h">
      <div class="panel-head"><div class="panel-title"><h3 id="heat-h">Latency heatmap</h3><p class="hint">Each column is a second, each row a latency band; darker means more ${w.many}. Bands that come and go show stalls or a second mode the percentiles blur.</p></div></div>
      ${heat ? html`<div class="chart-wrap"><canvas class="chart" id="rep-heat"></canvas></div><p class="hint" style="margin-top:var(--s-2)">${heat.exact
        ? `Every one of the ${fmtInt(heat.plotted)} ${w.many}, counted by second from the engine's histograms${heat.colSec > 1 ? `, ${heat.colSec}\u202Fs per column` : ''}.`
        : `Drawn from the ${fmtInt(heat.plotted)} sampled ${w.many}${heat.colSec > 1 ? `, ${heat.colSec}\u202Fs per column` : ''}, so it shows shape, not totals.`}</p>`
        : html`<p class="chart-empty">${v.samples.length ? `Too few sampled ${w.many} for a heatmap (${fmtInt(v.samples.length)}; it needs ${HEAT_MIN_SAMPLES}).` : 'No sampled requests in this run.'}</p>`}
    </section>
  </div>`;
}
function mountNines(v) {
  const L = v.latency;
  const cn = document.getElementById('rep-nines');
  if (cn) {
    const markers = [[0.5, L.p50, 'p50', '--d-p50'], [0.9, L.p90, 'p90', '--ink-muted'], [0.99, L.p99, 'p99', '--d-p99'], [0.999, L.p999, 'p99.9', '--ink']]
      .filter(([, x]) => isNum(x) && x > 0).map(([f, x, label, color]) => ({ f, v: x, label, color }));
    track(new NinesChart(cn, { markers, label: `Latency by percentile: p50 ${fmtMs(L.p50)} ms, p99 ${fmtMs(L.p99)} ms${L.p999 ? `, p99.9 ${fmtMs(L.p999)} ms` : ''}.` })).update(v.histogram);
  }
  const ch = document.getElementById('rep-heat');
  if (ch) {
    const heat = heatFor(v.series, v.samples, reportXMax(v));
    const label = heat && heat.exact ? `Latency heatmap of all ${heat.plotted} ${v.words.many} by second and latency band.` : `Latency heatmap of ${v.samples.length} sampled ${v.words.many} by second and latency band.`;
    track(new HeatChart(ch, { xMax: reportXMax(v), label, one: v.words.one, many: v.words.many })).update(heat);
  }
}

export function renderReport(root, raw, ctx = {}) {
  destroyCharts();
  const v = normalize(raw);
  const a = v.assertions;
  const isOpen = v.executor === 'constant-rate';
  const p99 = v.latency.p99;
  const w = v.words;
  const keyLabel = isOpen && v.corrected ? 'p99 users felt' : w.gap ? 'p99 gap' : 'p99 latency';
  const failedPct = v.total ? v.failed / v.total * 100 : 0;
  const served = ctx.reportLink !== false && !!v.id;
  const tputSub = v.targetRps ? `target ${fmtRate(v.targetRps)} · ${fmtPct(v.throughput / v.targetRps * 100, 1)}` : (v.executor === 'closed' ? `${fmtInt(v.cfg.workers)} ${v.words.proto === 'http' ? 'workers' : 'connections'}` : '');

  const markup = html`
    ${ctx.banner || ''}
    <header class="rhead">
      <div class="rhead-top">
        ${statusPill(v.status)}
        ${w.proto !== 'http' ? html`<span class="pill">${w.label}</span>` : ''}
        <span class="pill">${modeName(v.executor)}</span>
        ${v.schema < 2 ? html`<span class="pill pill-warn" title="Saved by an older brench">schema 1</span>` : ''}
        ${a ? html`<span class="${a.passed ? 'pill pill-pass' : 'pill pill-fail'}">${a.passed ? 'gates passed' : 'gates failed'}</span>` : ''}
        <div class="rhead-actions no-print">
          ${ctx.onRerun && v.cfg && v.cfg.url ? html`<button class="btn btn-sm btn-primary" type="button" data-act="rerun" title="Start the same run again (fills the form with this setup)">${icon('play')}Run again</button>` : ''}
          ${v.cfg && v.cfg.url ? html`<button class="btn btn-sm" type="button" data-act="cli" title="${needsFile(v.cfg) ? 'Gates and scenarios run from a config file: this saves brench.json' : 'Copy the brench command that repeats this run'}">${icon('term')}${needsFile(v.cfg) ? 'Config file' : 'Copy CLI'}</button>` : ''}
          ${served ? html`<a class="btn btn-sm" href="${`/api/tests/${encodeURIComponent(v.id)}/report.html`}" target="_blank" rel="noopener" title="The HTML report in a new tab">${icon('doc')}Open report</a>` : ''}
          ${exportMenuMarkup(exportItems(v, served))}
        </div>
      </div>
      <h2>${v.name || v.target}</h2>
      ${v.name ? html`<p class="target">${v.target}</p>` : ''}
      <p class="rhead-meta">
        ${whenTag(v.startedAt || v.createdAt)}
        <span>measured <span class="num">${fmtSecExact(v.durationSec)}</span>${v.warmupSec ? html` after <span class="num">${fmtSecExact(v.warmupSec)}</span> warmup (excluded)` : ''}</span>
        ${v.environment ? html`<span>${envLine(v.environment)}</span>` : ''}
      </p>
      ${v.error ? html`<div class="banner banner-warn">${icon('alert')}<p>${v.error}</p></div>` : ''}
    </header>
    ${runBanners(v)}

    ${v.schema < 2 ? html`<div class="banner banner-warn">${icon('alert')}<p>Saved by an older brench (schema 1). Its percentiles came from a sample and its time series is cumulative. Histogram, scatter, phases and the omission check were not recorded. Re-run to get the full report.</p></div>` : ''}

    ${a ? html`<div class="${a.passed ? 'verdict pass' : 'verdict fail'}" role="status">
      <div class="verdict-head">${icon(a.passed ? 'info' : 'alert')}${a.passed ? 'Every gate held.' : `${(a.failures || []).length} gate${(a.failures || []).length === 1 ? '' : 's'} failed.`}</div>
      ${!a.passed && a.failures && a.failures.length ? html`<ul>${a.failures.map((f) => html`<li>${f}</li>`)}</ul>` : ''}
    </div>` : ''}

    ${sloMarkup(v)}
    <div data-slot="plain"></div>
    ${ctx.banner ? '' : tipMarkup('first-report', html`<strong>Reading a report:</strong> start with the plain-words reading above, then the big p99 below and the omission check under it, which says whether that p99 includes the time ${v.words.many} spent waiting in line. Every number has a one-line explanation under it.`)}
    <div class="readouts" role="group" aria-label="Summary">
      ${readout(keyLabel, fmtLat(p99), p99 === 0 ? '' : 'ms', html`p50 ${lat(v.latency.p50)} · max ${lat(v.latency.max)}`, w.gap ? 'Longest 1 in 100 gaps.' : say(isOpen && v.corrected ? TILE.p99Due : TILE.p99, w), 'is-key')}
      ${readout('Throughput', fmtRate(v.throughput), w.rate, tputSub, w.gap ? 'Received per second, on average.' : TILE.throughput)}
      ${readout('Success', fmtPct(v.successRate), '', `${fmtInt(v.failed)} failed`, w.proto === 'grpc' ? 'Returned status OK.' : w.proto === 'websocket' ? (w.gap ? 'Received without an error.' : 'Completed without an error.') : TILE.success, v.total && v.successRate < 99 ? 'is-bad' : '')}
      ${readout(w.Many, fmtInt(v.total), '', v.warmupSec ? 'warmup excluded' : '', TILE.requests)}
      ${readout('Dropped', isOpen ? fmtInt(v.dropped) : 'n/a', '', isOpen ? `of ${fmtInt(v.total + v.dropped)} scheduled` : '', say(isOpen ? TILE.dropped : TILE.droppedClosed, w))}
    </div>

    ${baselineMarkup(v.raw)}
    ${omissionMarkup(v)}

    ${v.series.length ? perSecondMarkup('rep', { cumulative: v.cumulative, open: isOpen, words: w, workers: v.hasWorkers }) : html`<section class="panel"><div class="panel-head"><h3>Second by second</h3></div><p class="chart-empty">No time series was saved for this run.</p></section>`}

    <section class="panel" aria-labelledby="sc-plot-h">
      <div class="panel-head"><div class="panel-title"><h3 id="sc-plot-h">Every ${w.one}, over time</h3><p class="hint">${w.gap ? 'Each dot is one message: when it arrived (x) and the gap since the one before (y). Up to 5,000 picked at random.' : say(HINT.scatter, w)}</p></div>
        ${w.proto === 'http' ? html`<span class="legend"><span><i class="dot" style="color:var(--d-ok)"></i>2xx/3xx</span><span><i class="dot" style="color:var(--d-4xx)"></i>4xx</span><span><i class="dot" style="color:var(--d-5xx)"></i>5xx</span><span><i class="dot" style="color:var(--d-net)"></i>no response</span><span><i class="dash" style="color:var(--d-p99)"></i>p99</span></span>`
          : html`<span class="legend"><span><i class="dot" style="color:var(--d-ok)"></i>${hasOutcomes(v) ? 'succeeded' : w.one}</span>${hasOutcomes(v) ? html`<span><i class="dot" style="color:var(--d-5xx)"></i>failed</span>` : ''}<span><i class="dash" style="color:var(--d-p99)"></i>p99</span></span>`}</div>
      ${v.samples.length ? html`<div class="chart-wrap"><canvas class="chart tall" id="rep-scatter"></canvas></div><p class="hint" style="margin-top:var(--s-2)">${samplesNote(v)}</p>`
        : html`<p class="chart-empty">${v.schema < 2 ? 'Per-request samples are not recorded in schema-1 runs.' : 'No samples in this run.'}</p>`}
    </section>

    <div class="two-col">
      ${percentileTable(v)}
      <section class="panel dist-panel" aria-labelledby="hist-h">
        <div class="panel-head"><div class="panel-title"><h3 id="hist-h">Distribution</h3><p class="hint">${w.gap ? 'How many gaps lasted each amount of time. A long tail to the right is where the feed pauses.' : say(HINT.histogram, w)}</p></div></div>
        ${v.histogram.length ? html`<div class="chart-wrap"><canvas class="chart" id="rep-hist"></canvas></div><p class="hint" style="margin-top:var(--s-2)">Latency axis is logarithmic, so each bar covers a wider range than the one before.</p>`
          : html`<p class="chart-empty">${v.schema < 2 ? 'No histogram in schema-1 runs.' : 'No histogram in this run.'}</p>`}
      </section>
    </div>

    ${ninesMarkup(v)}
    ${phasesMarkup(v)}
    ${serverTimingMarkup(v.raw)}
    ${tracesMarkup(v.raw)}
    ${stepsMarkup(v)}
    ${segmentsMarkup(v.raw)}
    ${checksMarkup(v.raw)}
    ${statusTable(v)}
    ${envMarkup(v)}
  `;
  render(root, markup);

  const xMax = Math.max(v.durationSec || 0, v.series.length ? v.series[v.series.length - 1].t : 0);
  if (v.series.length) mountPerSecond('rep', { targetRps: v.targetRps, xMax, cumulative: v.cumulative, words: w, workers: v.hasWorkers }).update(v.series);
  if (v.samples.length) {
    track(new ScatterChart(document.getElementById('rep-scatter'), { xMax, label: `Scatter of ${v.samples.length} sampled requests by time and latency. p99 line at ${fmtMs(p99)}\u202Fms.`, lines: [{ value: p99, label: `p99 ${fmtMs(p99)}\u202Fms`, color: '--d-p99' }] })).update(v.samples);
  }
  if (v.histogram.length) {
    track(new HistChart(document.getElementById('rep-hist'), {
      label: `Latency histogram. p50 ${fmtMs(v.latency.p50)}\u202Fms, p99 ${fmtMs(p99)}\u202Fms.`,
      markers: [{ v: v.latency.p50, label: 'p50', color: '--d-p50' }, { v: p99, label: 'p99', color: '--d-p99' }, ...(v.latency.p999 ? [{ v: v.latency.p999, label: 'p99.9', color: '--ink' }] : [])],
    })).update(v.histogram);
  }

  mountNines(v);
  const rr = root.querySelector('[data-act="rerun"]');
  if (rr) rr.addEventListener('click', () => ctx.onRerun(v.cfg));
  const cli = root.querySelector('[data-act="cli"]');
  if (cli) cli.addEventListener('click', () => (needsFile(v.cfg) ? downloadConfig(v.cfg) : copyCli(v.cfg, cli)));
  mountSummary(root, v, ctx);
  wireExportMenu(root, exportItems(v, served), raw, { md: async () => toast(await copyText(runMarkdown(raw)) ? 'Markdown summary copied' : 'Could not copy. Your browser blocked the clipboard.', false) });
  return v;
}
