// Final report view for one run (schema 2, with graceful fallbacks for schema 1).
import { html, render, trusted, icon, fmtMs, fmtSecExact, fmtDur, fmtInt, fmtRate, fmtPct, fmtSec, whenTag, fmtLat, lat, NNBSP, isNum, statusClass, statusLabel, download, safeFileName, toast } from './util.js';
import { HINT, TILE } from './hints.js';
import { normalize, intervalsCsv } from './normalize.js';
import { TimeChart, ScatterChart, HistChart } from './charts.js';
import { tipMarkup } from './config.js';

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
export function perSecondMarkup(prefix, { cumulative = false, live = false, open = true } = {}) {
  const note = cumulative
    ? html`<div class="banner banner-warn" style="margin-bottom:var(--s-4)">${icon('alert')}<p>This run was saved by an older brench: these lines are <strong>running averages since the start</strong>, not per-second values, so slowdowns look smaller than they were.</p></div>`
    : '';
  return html`<section class="panel" aria-labelledby="${prefix}-ps-h">
    <div class="panel-head"><div class="panel-title"><h3 id="${prefix}-ps-h">${live ? 'Live, second by second' : 'Second by second'}</h3><p class="hint">${cumulative ? 'Cumulative values from a schema-1 run.' : HINT.perSecond}</p></div></div>
    ${note}
    <div class="chart-grid2">
      <div><div class="panel-head" style="margin-bottom:var(--s-2)"><span class="label">Throughput, req/s</span>
        <span class="legend"><span><i style="color:var(--accent)"></i>achieved</span>${open ? html`<span><i class="dash" style="color:var(--d-target)"></i>target</span><span data-leg="${`${prefix}-dropped`}" style="display:none"><i class="sq" style="color:var(--warn-strong)"></i>dropped (right axis)</span>` : ''}</span></div>
        <div class="chart-wrap"><canvas class="chart" id="${prefix}-rps"></canvas></div></div>
      <div><div class="panel-head" style="margin-bottom:var(--s-2)"><span class="label">Latency, ms</span>
        <span class="legend"><span><i style="color:var(--d-p50)"></i>p50</span><span><i style="color:var(--d-p95)"></i>p95</span><span><i style="color:var(--d-p99)"></i>p99</span><span><i class="dash" style="color:var(--d-max)"></i>max</span></span></div>
        <div class="chart-wrap"><canvas class="chart" id="${prefix}-lat"></canvas></div></div>
    </div>
    <div class="chart-grid2" style="margin-top:var(--s-5)">
      <div><div class="panel-head" style="margin-bottom:var(--s-2)"><span class="label">Failed per second</span>
        <span class="legend" data-leg="${`${prefix}-failed`}"><span><i class="sq" style="color:var(--d-5xx)"></i>${cumulative ? 'failed, running total' : 'failed'}</span></span></div>
        <p class="chart-zero" id="${`${prefix}-err-zero`}" hidden>${live ? '0 failed in every second so far.' : '0 failed in every second.'}</p>
        <div class="chart-wrap" id="${`${prefix}-err-wrap`}"><canvas class="chart short" id="${prefix}-err"></canvas></div></div>
      <div><div class="panel-head" style="margin-bottom:var(--s-2)"><span class="label">In flight</span>
        <span class="legend"><span><i style="color:var(--d-inflight)"></i>requests waiting for a response</span></span></div>
        <div class="chart-wrap"><canvas class="chart short" id="${prefix}-inf"></canvas></div></div>
    </div>
  </section>`;
}

export function mountPerSecond(prefix, { targetRps, xMax, cumulative }) {
  const rps = track(new TimeChart(document.getElementById(`${prefix}-rps`), [
    { key: 'rps', label: 'achieved', color: '--accent', kind: 'area', unit: '\u202Freq/s' },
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
  ], { xMax, yFmt: fmtInt, integer: true, label: 'Failed requests per second', emptyText: 'No per-second data' }));
  const inf = track(new TimeChart(document.getElementById(`${prefix}-inf`), [
    { key: 'inFlight', label: 'in flight', color: '--d-inflight', width: 1.5 },
  ], { xMax, yFmt: fmtInt, integer: true, label: 'Requests in flight at the end of each second', emptyText: 'No per-second data' }));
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
        rps.canvas.setAttribute('aria-label', `Throughput per second. Latest ${fmtRate(last.rps)} requests per second${targetRps ? `, target ${fmtRate(targetRps)}` : ''}.`);
        const p99s = series.map((s) => s.p99Ms).filter(isNum);
        lat.canvas.setAttribute('aria-label', `Latency per second. Worst p99 in any second ${fmtMs(Math.max(...p99s, 0))}\u202Fms.`);
      }
    },
  };
}

// ---------- coordinated omission ----------
// One honest line under "Late starts": did leaving late actually move p99? Amber only when
// many requests left late (> 5%) and the hidden p99 is real (> 10% of service p99 and > 0.5 ms).
function lateLine(o, hidden, svc, jitter) {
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
    const late = lateLine(o, hidden, svc, jitter);
    // The engine says "No hidden queueing" only when nothing waited, nothing was dropped and the
    // target did not stall; otherwise its verdict explains the numbers and is shown under the bars.
    const clean = same && /^No hidden queueing/i.test(o.verdict || '');
    return html`<section class="omission ${bad ? 'is-bad' : ''}" aria-labelledby="om-h">
      <div class="row" style="justify-content:space-between;align-items:baseline;flex-wrap:wrap"><h3 id="om-h">Coordinated omission check</h3><span class="label">p99, measured two ways</span></div>
      ${clean
        ? html`<p class="quote">No hidden queueing: p99 ${lat(usr)} ${fmtMs(usr) === fmtMs(svc) ? 'either way' : html`either way (service time ${lat(svc)})`}.</p>`
        : html`<p class="quote">Service time p99 (send to response) = ${lat(svc)}. Measured from when each request was due, your users waited <span class="${bad ? 'hot' : ''}">${lat(usr)}</span>.</p>`}
      <div class="truth" role="img" aria-label="${`Service time p99 ${fmtLat(svc)}\u202Fms versus user-felt p99 ${fmtLat(usr)}\u202Fms; ${fmtMs(Math.max(0, hidden))}\u202Fms hidden by queueing.`}">
        <span class="t-label"><b>${lat(svc)}</b>send to response</span>
        <div class="t-track"><div class="t-bar" style="${trusted(`width:${w(svc)}`)}"></div></div>
        <span class="t-label"><b>${lat(usr)}</b>what users waited</span>
        <div class="t-track t-stack"><div class="t-bar users" style="${trusted(`width:${w(svc)}`)}"></div>${hidden > 0 ? html`<div class="t-hidden" style="${trusted(`width:max(6px, ${w(Math.max(0, hidden))})`)}" title="hidden queueing"></div><span class="t-delta num">+${fmtMs(hidden)}${NNBSP}ms</span>` : ''}</div>
      </div>
      ${!clean && o.verdict ? html`<p>${o.verdict}</p>` : ''}
      <div class="omission-facts">
        <div class="fact"><span class="label">${jitter ? 'Gap at p99' : 'Hidden at p99'}</span><div class="v">${fmtMs(Math.max(0, hidden))}\u202Fms</div><p class="hint">${jitter ? HINT.jitter : HINT.hidden}</p></div>
        <div class="fact"><span class="label">Longest queue wait</span><div class="v">${fmtMs(o.maxQueueDelayMs)}\u202Fms</div><p class="hint">${HINT.maxQueue}</p></div>
        <div class="fact"><span class="label">Late starts</span><div class="v">${fmtPct(o.lateStartsPct)}</div><p class="${late.warn ? 'fact-line is-warn' : 'fact-line'}">${late.text}</p><p class="hint">${HINT.lateStarts}</p></div>
        <div class="fact"><span class="label">Dropped</span><div class="v">${fmtInt(o.droppedIterations)}</div><p class="hint">${HINT.dropped}</p></div>
      </div>
    </section>`;
  }
  const rate = v.throughput ? Math.max(1, Math.round(v.throughput * 0.8)) : null;
  return html`<section class="omission" aria-labelledby="om-h">
    <h3 id="om-h">Queueing is not visible in this run</h3>
    <p>${v.schema < 2 ? 'This run used the concurrency (closed) model of an older brench.' : 'This run used the concurrency (closed) model.'} Each client waits for its reply before sending again, so when the target slows down, brench slows down with it and never records the wait a real user would have had. These latencies are <strong>service time</strong>.</p>
    ${o && o.verdict ? html`<p>${o.verdict}</p>` : ''}
    <p class="hint">To see what users would wait, run in <strong>Fixed rate</strong> mode${rate ? html` at about <span class="num">${fmtInt(rate)}</span> req/s (80% of what this run achieved)` : ''}.</p>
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
        <span class="hint">${isThin ? `Only ${fmtInt(v.total)} requests: below 1,000, p99.9 is the max or close to it and not reliable.` : HINT[k]}</span></td>
    </tr>`;
  });
  return html`<section class="panel" aria-labelledby="pct-h">
    <div class="panel-head"><div class="panel-title"><h3 id="pct-h">Latency percentiles</h3><p class="hint">${v.corrected ? HINT.latencyOpen : HINT.latencyClosed}${v.schema < 2 ? ' Older runs computed these from a sample.' : ' From every request, via an HDR histogram.'}</p></div></div>
    <div class="tbl-scroll"><table class="${S ? 'tbl pct-tbl has-svc' : 'tbl pct-tbl'}">
      <thead><tr><th scope="col">Pct</th><th scope="col" class="r">${v.corrected ? 'Users felt, ms' : 'Latency, ms'}</th>${S ? html`<th scope="col" class="r">Service, ms</th>` : ''}<th scope="col" class="th-mean">Meaning</th></tr></thead>
      <tbody>${body}</tbody>
    </table></div>
    <p class="hint" style="margin-top:var(--s-3)">avg ${lat(L.avg, { exact: true })}${isNum(L.stdDev) ? html` · std dev ${lat(L.stdDev, { exact: true })}` : ''} · min ${lat(L.min, { exact: true })} · <span class="num">${fmtInt(L.count || v.total)}</span> requests. ${HINT.avg}</p>
    <p class="hint" style="margin-top:var(--s-1)">${v.schema < 2 ? 'Precision unknown: older runs sampled latencies.' : HINT.precision}</p>
  </section>`;
}

function statusTable(v) {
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
      <div class="tbl-scroll"><table class="tbl tbl-cards"><thead><tr><th scope="col">Error</th><th scope="col" class="r">Count</th><th scope="col" class="r">Of all</th></tr></thead><tbody>${erows}</tbody></table></div></section>
  </div>`;
}

const PHASE_SKIP = {
  dns: 'No lookup happened: the target is an IP address, or every connection was reused.',
  connect: 'No new connection was opened during the measured window.',
  tls: 'No TLS handshake: the target is plain http, or every connection was reused.',
};
const PHASES = [['dns', 'DNS', '--d-max'], ['connect', 'Connect', '--d-p50'], ['tls', 'TLS', '--neterr'], ['ttfb', 'Waiting (TTFB)', '--accent'], ['transfer', 'Download', '--d-p99']];
function phasesMarkup(v) {
  const p = v.phases;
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
  </section>`;
}

function stepsMarkup(v) {
  if (!v.steps.length) return '';
  const mode = (v.cfg.scenario && v.cfg.scenario.mode) || 'weighted';
  const rows = v.steps.map((s, i) => {
    const L = s.latency || {};
    const codes = Object.entries(s.statusCodes || {}).sort((a, b) => b[1] - a[1]).map(([c, n]) => `${statusLabel(c)} ×${fmtInt(n)}`).join(', ');
    return html`<tr><td class="c-head"><span class="num muted">${i + 1}</span> <b>${s.name}</b></td><td class="num r" data-label="Requests">${fmtInt(s.requests)}</td>
      <td class="num r ${s.failed ? 'delta-up' : ''}" data-label="Failed">${fmtInt(s.failed)}</td><td class="num r" data-label="p50 ms">${lat(L.p50, { unit: '' })}</td><td class="num r" data-label="p95 ms">${lat(L.p95, { unit: '' })}</td><td class="num r" data-label="p99 ms"><b>${lat(L.p99, { unit: '' })}</b></td><td class="num r" data-label="Max ms">${lat(L.max, { unit: '' })}</td>
      <td class="mono c-wide" style="font-size:var(--t-12)" data-label="Statuses">${codes}</td></tr>`;
  });
  return html`<section class="panel" aria-labelledby="st-h">
    <div class="panel-head"><div class="panel-title"><h3 id="st-h">Per step</h3><p class="hint">${mode === 'sequence' ? 'Sequence mode: every iteration ran these steps in order.' : 'Weighted mode: each request picked one step by weight.'}</p></div></div>
    <div class="tbl-scroll"><table class="tbl tbl-cards"><thead><tr><th scope="col">Step</th><th scope="col" class="r">Requests</th><th scope="col" class="r">Failed</th><th scope="col" class="r">p50 ms</th><th scope="col" class="r">p95 ms</th><th scope="col" class="r">p99 ms</th><th scope="col" class="r">Max ms</th><th scope="col">Statuses</th></tr></thead><tbody>${rows}</tbody></table></div>
  </section>`;
}

function envMarkup(v) {
  const e = v.environment; const c = v.cfg;
  const item = (k, val) => html`<div><dt>${k}</dt><dd>${val == null || val === '' ? '—' : val}</dd></div>`;
  const hdrs = Object.keys(c.headers || {});
  return html`<section class="panel" aria-labelledby="env-h">
    <div class="panel-head"><div class="panel-title"><h3 id="env-h">Setup</h3><p class="hint">Compare runs only when these match. brench never records host names, user names or IPs.</p></div></div>
    <dl class="env" style="margin:0">
      ${item('Executor', v.executor === 'constant-rate' ? 'constant-rate (open model)' : 'closed (fixed workers)')}
      ${v.executor === 'constant-rate' ? item('Rate', `${fmtInt(c.requestsPerSecond)}\u202Freq/s`) : item('Workers', fmtInt(c.workers))}
      ${v.executor === 'constant-rate' ? item('Max in-flight', fmtInt(c.maxInFlight || c.workers || 1000)) : item('Throttle', c.requestsPerSecond ? `${fmtInt(c.requestsPerSecond)}\u202Freq/s` : 'none')}
      ${item('Measured', v.plannedSec && Math.abs(v.durationSec - v.plannedSec) > 0.05 ? `${fmtSecExact(v.durationSec)} of ${fmtSec(v.plannedSec)} planned` : fmtSecExact(v.durationSec))}
      ${item('Warmup', v.warmupSec ? fmtSec(v.warmupSec) + ' (excluded)' : 'none')}
      ${item('Ramp-up', c.rampUpSeconds ? fmtSec(c.rampUpSeconds) : 'none')}
      ${item('Timeout', c.timeoutSeconds ? fmtSec(c.timeoutSeconds) : '—')}
      ${item('Headers sent', hdrs.length ? hdrs.join(', ') : 'none')}
      ${item('Requests in latency', v.latency.count ? fmtInt(v.latency.count) : '—')}
      ${item('Scatter samples', v.samples.length ? `${fmtInt(v.samples.length)} of ${fmtInt(v.total)}` : 'none')}
      ${item('Histogram', v.schema < 2 ? 'sampled (schema 1)' : `HDR, 1 µs unit, < 0.1% error · ${fmtInt(v.histogram.length)} bars`)}
      ${e ? [item('brench', e.brenchVersion), item('Go', e.goVersion), item('OS / arch', `${e.os}/${e.arch}`), item('CPUs · GOMAXPROCS', `${e.cpus} · ${e.gomaxprocs}`)] : item('Environment', v.schema < 2 ? 'not recorded (schema 1)' : 'not recorded')}
      ${item('Run id', v.id)}
    </dl>
  </section>`;
}

export function envLine(e) {
  return `brench ${e.brenchVersion} · ${e.goVersion} · ${e.os}/${e.arch} · ${e.cpus} CPUs`;
}
export function samplesNote(v) {
  const n = v.samples.length;
  if (n >= v.total) return `All ${fmtInt(v.total)} requests shown. Latency axis is logarithmic.`;
  return `${fmtInt(n)} of ${fmtInt(v.total)} requests, picked uniformly at random, so the single slowest request (${fmtDur(v.latency.max)}) may not be among them. Latency axis is logarithmic.`;
}
function runBanners(v) {
  const out = [];
  if (v.status === 'cancelled') {
    out.push(html`<div class="banner banner-warn">${icon('alert')}<p><strong>Stopped early.</strong> The measured window ran <span class="num">${fmtSecExact(v.durationSec)}</span>${v.plannedSec ? html` of the planned <span class="num">${fmtSec(v.plannedSec)}</span>` : ''}. Every number below covers only that part.</p></div>`);
  }
  if (v.total && v.failed === v.total) {
    const codes = Object.keys(v.statusCodes).map(statusLabel).join(', ');
    out.push(html`<div class="banner banner-fail">${icon('alert')}<p><strong>Every request failed</strong>${codes ? html` (${codes})` : ''}. The latencies below describe error responses, not your service working.</p></div>`);
  } else if (v.total && v.failed / v.total > 0.01) {
    out.push(html`<div class="banner banner-warn">${icon('alert')}<p><strong>${fmtPct(v.failed / v.total * 100)} of requests failed.</strong> Fast errors pull percentiles down, so check status codes before trusting the latency.</p></div>`);
  }
  return out;
}

// ---------- main entry ----------
export function renderReport(root, raw, ctx = {}) {
  destroyCharts();
  const v = normalize(raw);
  const a = v.assertions;
  const isOpen = v.executor === 'constant-rate';
  const p99 = v.latency.p99;
  const keyLabel = isOpen && v.corrected ? 'p99 users felt' : 'p99 latency';
  const failedPct = v.total ? v.failed / v.total * 100 : 0;
  const tputSub = v.targetRps ? `target ${fmtRate(v.targetRps)} · ${fmtPct(v.throughput / v.targetRps * 100, 1)}` : (v.executor === 'closed' ? `${fmtInt(v.cfg.workers)} workers` : '');

  const markup = html`
    ${ctx.banner || ''}
    <header class="rhead">
      <div class="rhead-top">
        ${statusPill(v.status)}
        <span class="pill">${modeName(v.executor)}</span>
        ${v.schema < 2 ? html`<span class="pill pill-warn" title="Saved by an older brench">schema 1</span>` : ''}
        ${a ? html`<span class="${a.passed ? 'pill pill-pass' : 'pill pill-fail'}">${a.passed ? 'gates passed' : 'gates failed'}</span>` : ''}
        <div class="rhead-actions no-print">
          <button class="btn btn-sm" type="button" data-act="json">${icon('down')}JSON</button>
          <button class="btn btn-sm" type="button" data-act="csv" ${v.series.length ? '' : trusted('disabled title="No per-second data"')}>${icon('down')}CSV</button>
          ${ctx.reportLink === false || !v.id
            ? html`<button class="btn btn-sm" type="button" disabled title="Only saved runs have an HTML report">${icon('doc')}HTML report</button>`
            : html`<a class="btn btn-sm" href="${`/api/tests/${encodeURIComponent(v.id)}/report.html`}" target="_blank" rel="noopener">${icon('doc')}HTML report</a>`}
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

    ${ctx.banner ? '' : tipMarkup('first-report', html`<strong>Reading a report:</strong> start with the big p99, the first number in the summary below, then the omission check under it, which says whether that p99 includes the time requests spent waiting in line. Every number has a one-line explanation under it.`)}
    <div class="readouts" role="group" aria-label="Summary">
      ${readout(keyLabel, fmtLat(p99), p99 === 0 ? '' : 'ms', html`p50 ${lat(v.latency.p50)} · max ${lat(v.latency.max)}`, isOpen && v.corrected ? TILE.p99Due : TILE.p99, 'is-key')}
      ${readout('Throughput', fmtRate(v.throughput), 'req/s', tputSub, TILE.throughput)}
      ${readout('Success', fmtPct(v.successRate), '', `${fmtInt(v.failed)} failed`, TILE.success, v.total && v.successRate < 99 ? 'is-bad' : '')}
      ${readout('Requests', fmtInt(v.total), '', v.warmupSec ? 'warmup excluded' : '', TILE.requests)}
      ${readout('Dropped', isOpen ? fmtInt(v.dropped) : 'n/a', '', isOpen ? `of ${fmtInt(v.total + v.dropped)} scheduled` : '', isOpen ? TILE.dropped : TILE.droppedClosed)}
    </div>

    ${omissionMarkup(v)}

    ${v.series.length ? perSecondMarkup('rep', { cumulative: v.cumulative, open: isOpen }) : html`<section class="panel"><div class="panel-head"><h3>Second by second</h3></div><p class="chart-empty">No time series was saved for this run.</p></section>`}

    <section class="panel" aria-labelledby="sc-plot-h">
      <div class="panel-head"><div class="panel-title"><h3 id="sc-plot-h">Every request, over time</h3><p class="hint">${HINT.scatter}</p></div>
        <span class="legend"><span><i class="dot" style="color:var(--d-ok)"></i>2xx/3xx</span><span><i class="dot" style="color:var(--d-4xx)"></i>4xx</span><span><i class="dot" style="color:var(--d-5xx)"></i>5xx</span><span><i class="dot" style="color:var(--d-net)"></i>no response</span><span><i class="dash" style="color:var(--d-p99)"></i>p99</span></span></div>
      ${v.samples.length ? html`<div class="chart-wrap"><canvas class="chart tall" id="rep-scatter"></canvas></div><p class="hint" style="margin-top:var(--s-2)">${samplesNote(v)}</p>`
        : html`<p class="chart-empty">${v.schema < 2 ? 'Per-request samples are not recorded in schema-1 runs.' : 'No samples in this run.'}</p>`}
    </section>

    <div class="two-col">
      ${percentileTable(v)}
      <section class="panel dist-panel" aria-labelledby="hist-h">
        <div class="panel-head"><div class="panel-title"><h3 id="hist-h">Distribution</h3><p class="hint">${HINT.histogram}</p></div></div>
        ${v.histogram.length ? html`<div class="chart-wrap"><canvas class="chart" id="rep-hist"></canvas></div><p class="hint" style="margin-top:var(--s-2)">Latency axis is logarithmic, so each bar covers a wider range than the one before.</p>`
          : html`<p class="chart-empty">${v.schema < 2 ? 'No histogram in schema-1 runs.' : 'No histogram in this run.'}</p>`}
      </section>
    </div>

    ${phasesMarkup(v)}
    ${stepsMarkup(v)}
    ${statusTable(v)}
    ${envMarkup(v)}
  `;
  render(root, markup);

  const xMax = Math.max(v.durationSec || 0, v.series.length ? v.series[v.series.length - 1].t : 0);
  if (v.series.length) mountPerSecond('rep', { targetRps: v.targetRps, xMax, cumulative: v.cumulative }).update(v.series);
  if (v.samples.length) {
    track(new ScatterChart(document.getElementById('rep-scatter'), { xMax, label: `Scatter of ${v.samples.length} sampled requests by time and latency. p99 line at ${fmtMs(p99)}\u202Fms.`, lines: [{ value: p99, label: `p99 ${fmtMs(p99)}\u202Fms`, color: '--d-p99' }] })).update(v.samples);
  }
  if (v.histogram.length) {
    track(new HistChart(document.getElementById('rep-hist'), {
      label: `Latency histogram. p50 ${fmtMs(v.latency.p50)}\u202Fms, p99 ${fmtMs(p99)}\u202Fms.`,
      markers: [{ v: v.latency.p50, label: 'p50', color: '--d-p50' }, { v: p99, label: 'p99', color: '--d-p99' }, ...(v.latency.p999 ? [{ v: v.latency.p999, label: 'p99.9', color: '--ink' }] : [])],
    })).update(v.histogram);
  }

  root.querySelector('[data-act="json"]').addEventListener('click', () => download(`brench-${safeFileName(v.name || v.id)}.json`, JSON.stringify(raw, null, 2), 'application/json'));
  const csvBtn = root.querySelector('[data-act="csv"]');
  if (csvBtn) csvBtn.addEventListener('click', () => { download(`brench-${safeFileName(v.name || v.id)}-per-second.csv`, intervalsCsv(v), 'text/csv'); toast('CSV saved'); });
  return v;
}
