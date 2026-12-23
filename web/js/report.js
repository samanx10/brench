// Final report view for one run (schema 2, with graceful fallbacks for schema 1).
import { html, render, trusted, icon, fmtMs, fmtDur, fmtInt, fmtRate, fmtPct, fmtSec, fmtWhen, isNum, statusClass, statusLabel, download, safeFileName, toast } from './util.js';
import { HINT } from './hints.js';
import { normalize, intervalsCsv } from './normalize.js';
import { TimeChart, ScatterChart, HistChart } from './charts.js';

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
    <span class="val num">${value}${unit ? html`<small>${unit}</small>` : ''}</span>
    ${sub ? html`<span class="sub">${sub}</span>` : ''}
    ${hint ? html`<span class="hint">${hint}</span>` : ''}
  </div>`;
}

// ---------- per-second charts (shared with the live view) ----------
export function perSecondMarkup(prefix, { cumulative = false, live = false } = {}) {
  const note = cumulative
    ? html`<div class="banner banner-warn" style="margin-bottom:var(--s-4)">${icon('alert')}<p>This run was saved by an older brench: these lines are <strong>running averages since the start</strong>, not per-second values, so slowdowns look smaller than they were.</p></div>`
    : '';
  return html`<section class="panel" aria-labelledby="${prefix}-ps-h">
    <div class="panel-head"><div class="panel-title"><h3 id="${prefix}-ps-h">${live ? 'Live, second by second' : 'Second by second'}</h3><p class="hint">${cumulative ? 'Cumulative values from a schema-1 run.' : HINT.perSecond}</p></div></div>
    ${note}
    <div class="chart-grid2">
      <div><div class="panel-head" style="margin-bottom:var(--s-2)"><span class="label">Throughput, req/s</span>
        <span class="legend"><span style="color:var(--accent)"><i></i>achieved</span><span style="color:var(--d-target)"><i class="dash"></i>target</span><span style="color:var(--warn-strong)"><i class="dot"></i>dropped (right axis)</span></span></div>
        <div class="chart-wrap"><canvas class="chart" id="${prefix}-rps"></canvas></div></div>
      <div><div class="panel-head" style="margin-bottom:var(--s-2)"><span class="label">Latency, ms</span>
        <span class="legend"><span style="color:var(--d-p50)"><i></i>p50</span><span style="color:var(--d-p95)"><i></i>p95</span><span style="color:var(--d-p99)"><i></i>p99</span><span style="color:var(--d-max)"><i class="dash"></i>max</span></span></div>
        <div class="chart-wrap"><canvas class="chart" id="${prefix}-lat"></canvas></div></div>
    </div>
    <div style="margin-top:var(--s-5)"><div class="panel-head" style="margin-bottom:var(--s-2)"><span class="label">Failed requests and in-flight</span>
      <span class="legend"><span style="color:var(--d-5xx)"><i class="dot"></i>failed / s</span><span style="color:var(--ink-subtle)"><i></i>in flight (right axis)</span></span></div>
      <div class="chart-wrap"><canvas class="chart short" id="${prefix}-err"></canvas></div></div>
  </section>`;
}

export function mountPerSecond(prefix, { targetRps, xMax, cumulative }) {
  const rps = track(new TimeChart(document.getElementById(`${prefix}-rps`), [
    { key: 'rps', label: 'achieved', color: '--accent', kind: 'area', unit: ' req/s' },
    { key: 'dropped', label: 'dropped', color: '--warn-strong', kind: 'bar', axis: 'right' },
  ], { xMax, target: targetRps ? { value: targetRps, label: `target ${fmtRate(targetRps)}` } : null, label: 'Throughput per second', yFmt: fmtRate }));
  const lat = track(new TimeChart(document.getElementById(`${prefix}-lat`), [
    { key: 'p50Ms', label: 'p50', color: '--d-p50', unit: ' ms' },
    { key: 'p95Ms', label: 'p95', color: '--d-p95', unit: ' ms' },
    { key: 'p99Ms', label: 'p99', color: '--d-p99', width: 2, unit: ' ms' },
    { key: 'maxMs', label: 'max', color: '--d-max', dash: [3, 3], width: 1.25, unit: ' ms' },
  ], { xMax, yFmt: fmtMs, label: 'Latency percentiles per second' }));
  const err = track(new TimeChart(document.getElementById(`${prefix}-err`), [
    { key: 'failed', label: cumulative ? 'failed (total)' : 'failed', color: '--d-5xx', kind: cumulative ? 'line' : 'bar' },
    { key: 'inFlight', label: 'in flight', color: '--ink-subtle', axis: 'right', width: 1.25 },
  ], { xMax, yFmt: fmtInt, integer: true, label: 'Failed requests and in-flight requests per second', emptyText: 'No per-second data' }));
  return {
    update(series) {
      rps.update(series); lat.update(series); err.update(series);
      const last = series[series.length - 1];
      if (last) {
        rps.canvas.setAttribute('aria-label', `Throughput per second. Latest ${fmtRate(last.rps)} requests per second${targetRps ? `, target ${fmtRate(targetRps)}` : ''}.`);
        const p99s = series.map((s) => s.p99Ms).filter(isNum);
        lat.canvas.setAttribute('aria-label', `Latency per second. Worst p99 in any second ${fmtMs(Math.max(...p99s, 0))} ms.`);
      }
    },
  };
}

// ---------- coordinated omission ----------
function omissionMarkup(v) {
  const o = v.omission;
  if (v.executor === 'constant-rate' && o && o.corrected) {
    const svc = o.serviceP99Ms, usr = o.correctedP99Ms;
    const hidden = isNum(o.hiddenP99Ms) ? o.hiddenP99Ms : usr - svc;
    const bad = hidden > Math.max(1, svc * 0.1);
    const scale = Math.max(svc, usr, 0.001) * 1.04;
    const w = (x) => `${Math.max(0.4, (x / scale) * 100).toFixed(2)}%`;
    return html`<section class="omission ${bad ? 'is-bad' : ''}" aria-labelledby="om-h">
      <div class="row" style="justify-content:space-between;align-items:baseline;flex-wrap:wrap"><h3 id="om-h">Coordinated omission check</h3><span class="label">p99, measured two ways</span></div>
      <p class="quote">A closed-loop tool would report p99 = <span class="num">${fmtMs(svc)} ms</span>. Your users waited <span class="num ${bad ? 'hot' : ''}">${fmtMs(usr)} ms</span>.</p>
      <div class="truth" role="img" aria-label="${`Service time p99 ${fmtMs(svc)} ms versus user-felt p99 ${fmtMs(usr)} ms; ${fmtMs(Math.max(0, hidden))} ms hidden by queueing.`}">
        <span class="t-label"><b>${fmtMs(svc)} ms</b>server's own time</span>
        <div class="t-track"><div class="t-bar" style="${trusted(`width:${w(svc)}`)}"></div></div>
        <span class="t-label"><b>${fmtMs(usr)} ms</b>what users waited</span>
        <div class="t-track"><div class="t-bar users" style="${trusted(`width:${w(svc)}`)}"></div>${hidden > 0 ? html`<div class="t-hidden" style="${trusted(`left:${w(svc)};width:${w(Math.max(0, hidden))}`)}" title="hidden queueing"></div>` : ''}</div>
      </div>
      ${o.verdict ? html`<p>${o.verdict}</p>` : ''}
      <div class="omission-facts">
        <div class="fact"><span class="label">Hidden at p99</span><div class="v">${fmtMs(Math.max(0, hidden))} ms</div><p class="hint">${HINT.hidden}</p></div>
        <div class="fact"><span class="label">Longest queue wait</span><div class="v">${fmtMs(o.maxQueueDelayMs)} ms</div><p class="hint">${HINT.maxQueue}</p></div>
        <div class="fact"><span class="label">Late starts</span><div class="v">${fmtPct(o.lateStartsPct)}</div><p class="hint">${HINT.lateStarts}</p></div>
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
      <td>${lbl}</td>
      <td class="v">${isNum(val) && (val > 0 || k !== 'p999') ? fmtMs(val) : html`<span class="muted">not recorded</span>`}</td>
      ${S ? html`<td class="svc">${fmtMs(S[k])}</td>` : ''}
      <td class="bar-cell"><div class="mini-bar"><i style="${trusted(`width:${isNum(val) ? Math.max(0.5, Math.log1p(val) / Math.log1p(top) * 100).toFixed(1) : 0}%;${k === 'p99' ? 'background:var(--d-p99)' : ''}`)}"></i></div>
        <span class="hint">${isThin ? `Only ${fmtInt(v.total)} requests: p99.9 is close to the max and not reliable.` : HINT[k]}</span></td>
    </tr>`;
  });
  return html`<section class="panel" aria-labelledby="pct-h">
    <div class="panel-head"><div class="panel-title"><h3 id="pct-h">Latency percentiles</h3><p class="hint">${v.corrected ? HINT.latencyOpen : HINT.latencyClosed}${v.schema < 2 ? ' Older runs computed these from a sample.' : ' From every request, via an HDR histogram.'}</p></div></div>
    <div class="tbl-scroll"><table class="tbl pct-tbl">
      <thead><tr><th scope="col">Pct</th><th scope="col" class="r">${v.corrected ? 'Users felt' : 'Latency'}</th>${S ? html`<th scope="col" class="r">Service</th>` : ''}<th scope="col">Meaning</th></tr></thead>
      <tbody>${body}</tbody>
    </table></div>
    <p class="hint" style="margin-top:var(--s-3)">avg <span class="num">${fmtMs(L.avg)} ms</span>${isNum(L.stdDev) ? html` · std dev <span class="num">${fmtMs(L.stdDev)} ms</span>` : ''} · min <span class="num">${fmtMs(L.min)} ms</span>. ${HINT.avg}</p>
  </section>`;
}

function statusTable(v) {
  const entries = Object.entries(v.statusCodes).map(([c, n]) => [Number(c), n]).sort((a, b) => b[1] - a[1]);
  const total = entries.reduce((a, [, n]) => a + n, 0) || 1;
  const rows = entries.length ? entries.map(([code, n]) => html`<tr>
      <td><span class="code-dot" style="${trusted(`background:var(${STATUS_VAR[statusClass(code)]})`)}"></span><span class="num">${statusLabel(code)}</span></td>
      <td>${code === 0 ? 'Network error, see below' : (STATUS_NAMES[code] || '')}</td>
      <td class="num r">${fmtInt(n)}</td><td class="num r">${fmtPct(n / total * 100)}</td></tr>`)
    : html`<tr><td colspan="4" class="muted">No responses recorded.</td></tr>`;
  const errs = Object.entries(v.errors).sort((a, b) => b[1] - a[1]);
  const erows = errs.length ? errs.map(([k, n]) => html`<tr><td><span class="mono">${k}</span><span class="hint">${ERROR_HINTS[k] || ''}</span></td><td class="num r">${fmtInt(n)}</td><td class="num r">${fmtPct(n / (v.total || 1) * 100, 3)}</td></tr>`)
    : html`<tr><td colspan="3" class="muted">No network errors.</td></tr>`;
  return html`<div class="two-col">
    <section class="panel" aria-labelledby="sc-h"><div class="panel-head"><div class="panel-title"><h3 id="sc-h">Status codes</h3><p class="hint">${HINT.successRate}</p></div></div>
      <div class="tbl-scroll"><table class="tbl"><thead><tr><th scope="col">Code</th><th scope="col">Meaning</th><th scope="col" class="r">Count</th><th scope="col" class="r">Share</th></tr></thead><tbody>${rows}</tbody></table></div></section>
    <section class="panel" aria-labelledby="er-h"><div class="panel-head"><div class="panel-title"><h3 id="er-h">Network errors</h3><p class="hint">Requests that got no HTTP response at all.</p></div></div>
      <div class="tbl-scroll"><table class="tbl"><thead><tr><th scope="col">Error</th><th scope="col" class="r">Count</th><th scope="col" class="r">Of all</th></tr></thead><tbody>${erows}</tbody></table></div></section>
  </div>`;
}

const PHASES = [['dns', 'DNS', '--d-max'], ['connect', 'Connect', '--d-p50'], ['tls', 'TLS', '--neterr'], ['ttfb', 'Waiting (TTFB)', '--accent'], ['transfer', 'Download', '--d-p99']];
function phasesMarkup(v) {
  const p = v.phases;
  if (!p) return html`<section class="panel"><div class="panel-head"><div class="panel-title"><h3>Where the time went</h3></div></div><p class="chart-empty">${v.schema < 2 ? 'Phase timings are not recorded in schema-1 runs.' : 'No phase timings in this run.'}</p></section>`;
  // weight each phase by how many requests paid for it, so the bar shows an average request
  const n = v.total || 1;
  const parts = PHASES.map(([k, lbl, c]) => { const s = p[k] || {}; const share = (s.count || 0) / n; return { k, lbl, c, s, avg: (s.avg || 0) * Math.min(1, share || (k === 'ttfb' || k === 'transfer' ? 1 : 0)) }; });
  const sum = parts.reduce((a, x) => a + x.avg, 0) || 1;
  return html`<section class="panel" aria-labelledby="ph-h">
    <div class="panel-head"><div class="panel-title"><h3 id="ph-h">Where the time went</h3><p class="hint">An average request, split by phase. DNS, connect and TLS only count for the ${fmtInt(p.newConns)} new connections; ${fmtPct(p.connReusePct, 1)} of requests reused one.</p></div></div>
    <div class="phasebar" role="img" aria-label="${parts.map((x) => `${x.lbl} ${fmtMs(x.avg)} ms`).join(', ')}">
      ${parts.map((x) => html`<div style="${trusted(`flex:${Math.max(0.002, x.avg / sum).toFixed(4)};background:var(${x.c})`)}" title="${`${x.lbl}: ${fmtMs(x.avg)} ms`}"></div>`)}
    </div>
    <div class="phase-list">
      ${parts.map((x) => html`<div class="ph"><span class="label"><span class="sw" style="${trusted(`background:var(${x.c})`)}"></span>${x.lbl}</span>
        <span class="v">${fmtMs(x.s.p50)} <small class="muted">p50</small> · ${fmtMs(x.s.p99)} <small class="muted">p99</small></span>
        <span class="hint">${HINT[x.k]}${x.k !== 'ttfb' && x.k !== 'transfer' ? ` ${fmtInt(x.s.count)} requests.` : ''}</span></div>`)}
    </div>
  </section>`;
}

function stepsMarkup(v) {
  if (!v.steps.length) return '';
  const mode = (v.cfg.scenario && v.cfg.scenario.mode) || 'weighted';
  const rows = v.steps.map((s, i) => {
    const L = s.latency || {};
    const codes = Object.entries(s.statusCodes || {}).sort((a, b) => b[1] - a[1]).map(([c, n]) => `${statusLabel(c)} ×${fmtInt(n)}`).join(', ');
    return html`<tr><td><span class="num muted">${i + 1}</span> <b>${s.name}</b></td><td class="num r">${fmtInt(s.requests)}</td>
      <td class="num r ${s.failed ? 'delta-up' : ''}">${fmtInt(s.failed)}</td><td class="num r">${fmtMs(L.p50)}</td><td class="num r">${fmtMs(L.p95)}</td><td class="num r"><b>${fmtMs(L.p99)}</b></td><td class="num r">${fmtMs(L.max)}</td>
      <td class="mono" style="font-size:var(--t-12)">${codes}</td></tr>`;
  });
  return html`<section class="panel" aria-labelledby="st-h">
    <div class="panel-head"><div class="panel-title"><h3 id="st-h">Per step</h3><p class="hint">${mode === 'sequence' ? 'Sequence mode: every iteration ran these steps in order.' : 'Weighted mode: each request picked one step by weight.'} Latency in ms.</p></div></div>
    <div class="tbl-scroll"><table class="tbl"><thead><tr><th scope="col">Step</th><th scope="col" class="r">Requests</th><th scope="col" class="r">Failed</th><th scope="col" class="r">p50</th><th scope="col" class="r">p95</th><th scope="col" class="r">p99</th><th scope="col" class="r">Max</th><th scope="col">Statuses</th></tr></thead><tbody>${rows}</tbody></table></div>
  </section>`;
}

function envMarkup(v) {
  const e = v.environment; const c = v.cfg;
  const item = (k, val) => html`<div><dt>${k}</dt><dd>${val == null || val === '' ? '—' : val}</dd></div>`;
  const hdrs = Object.keys(c.headers || {});
  return html`<section class="panel" aria-labelledby="env-h">
    <div class="panel-head"><div class="panel-title"><h3 id="env-h">Setup</h3><p class="hint">Compare runs only when these match. brench never records host names, user names or IPs.</p></div></div>
    <dl class="env" style="margin:0">
      ${item('Mode', modeName(v.executor))}
      ${v.executor === 'constant-rate' ? item('Rate', `${fmtInt(c.requestsPerSecond)} req/s`) : item('Workers', fmtInt(c.workers))}
      ${v.executor === 'constant-rate' ? item('Max in-flight', fmtInt(c.maxInFlight || c.workers || 1000)) : item('Throttle', c.requestsPerSecond ? `${fmtInt(c.requestsPerSecond)} req/s` : 'none')}
      ${item('Measured', fmtSec(v.durationSec))}
      ${item('Warmup', v.warmupSec ? fmtSec(v.warmupSec) + ' (excluded)' : 'none')}
      ${item('Ramp-up', c.rampUpSeconds ? fmtSec(c.rampUpSeconds) : 'none')}
      ${item('Timeout', c.timeoutSeconds ? fmtSec(c.timeoutSeconds) : '—')}
      ${item('Headers sent', hdrs.length ? hdrs.join(', ') : 'none')}
      ${e ? [item('brench', e.brenchVersion), item('Go', e.goVersion), item('OS / arch', `${e.os}/${e.arch}`), item('CPUs · GOMAXPROCS', `${e.cpus} · ${e.gomaxprocs}`)] : item('Environment', v.schema < 2 ? 'not recorded (schema 1)' : 'not recorded')}
      ${item('Run id', v.id)}
    </dl>
  </section>`;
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
        <span>${fmtWhen(v.startedAt || v.createdAt)}</span>
        <span>measured <span class="num">${fmtSec(v.durationSec)}</span>${v.warmupSec ? html` after <span class="num">${fmtSec(v.warmupSec)}</span> warmup` : ''}</span>
        ${v.environment ? html`<span>brench ${v.environment.brenchVersion} · ${v.environment.os}/${v.environment.arch}</span>` : ''}
      </p>
      ${v.error ? html`<div class="banner banner-warn">${icon('alert')}<p>${v.error}</p></div>` : ''}
    </header>

    ${v.schema < 2 ? html`<div class="banner banner-warn">${icon('alert')}<p>Saved by an older brench (schema 1). Its percentiles came from a sample and its time series is cumulative. Histogram, scatter, phases and the omission check were not recorded. Re-run to get the full report.</p></div>` : ''}

    ${a ? html`<div class="${a.passed ? 'verdict pass' : 'verdict fail'}" role="status">
      <div class="verdict-head">${icon(a.passed ? 'info' : 'alert')}${a.passed ? 'Every gate held.' : `${(a.failures || []).length} gate${(a.failures || []).length === 1 ? '' : 's'} failed.`}</div>
      ${!a.passed && a.failures && a.failures.length ? html`<ul>${a.failures.map((f) => html`<li>${f}</li>`)}</ul>` : ''}
    </div>` : ''}

    <div class="readouts" role="group" aria-label="Summary">
      ${readout(keyLabel, fmtMs(p99), 'ms', html`p50 ${fmtMs(v.latency.p50)} · max ${fmtDur(v.latency.max)}`, isOpen && v.corrected ? HINT.p99 + ' Counted from when each request was due.' : HINT.p99, 'is-key')}
      ${readout('Throughput', fmtRate(v.throughput), 'req/s', tputSub, HINT.throughput)}
      ${readout('Success', fmtPct(v.successRate), '', `${fmtInt(v.failed)} failed`, HINT.successRate)}
      ${readout('Requests', fmtInt(v.total), '', v.warmupSec ? 'warmup excluded' : '', HINT.requests)}
      ${readout('Dropped', fmtInt(v.dropped), '', isOpen ? `of ${fmtInt(v.total + v.dropped)} scheduled` : 'n/a in this mode', isOpen ? HINT.dropped : 'Only fixed-rate runs can drop requests.')}
    </div>

    ${omissionMarkup(v)}

    ${v.series.length ? perSecondMarkup('rep', { cumulative: v.cumulative }) : html`<section class="panel"><div class="panel-head"><h3>Second by second</h3></div><p class="chart-empty">No time series was saved for this run.</p></section>`}

    <section class="panel" aria-labelledby="sc-plot-h">
      <div class="panel-head"><div class="panel-title"><h3 id="sc-plot-h">Every request, over time</h3><p class="hint">${HINT.scatter}</p></div>
        <span class="legend"><span style="color:var(--d-ok)"><i class="dot"></i>2xx/3xx</span><span style="color:var(--d-4xx)"><i class="dot"></i>4xx</span><span style="color:var(--d-5xx)"><i class="dot"></i>5xx</span><span style="color:var(--d-net)"><i class="dot"></i>no response</span><span style="color:var(--d-p99)"><i class="dash"></i>p99</span></span></div>
      ${v.samples.length ? html`<div class="chart-wrap"><canvas class="chart tall" id="rep-scatter"></canvas></div><p class="hint" style="margin-top:var(--s-2)">${fmtInt(v.samples.length)} of ${fmtInt(v.total)} requests shown, so the single slowest request (${fmtDur(v.latency.max)}) may not be among them. Latency axis is logarithmic.</p>`
        : html`<p class="chart-empty">${v.schema < 2 ? 'Per-request samples are not recorded in schema-1 runs.' : 'No samples in this run.'}</p>`}
    </section>

    <div class="two-col">
      ${percentileTable(v)}
      <section class="panel" aria-labelledby="hist-h">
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
    track(new ScatterChart(document.getElementById('rep-scatter'), { xMax, label: `Scatter of ${v.samples.length} sampled requests by time and latency. p99 line at ${fmtMs(p99)} ms.`, lines: [{ value: p99, label: `p99 ${fmtMs(p99)} ms`, color: '--d-p99' }] })).update(v.samples);
  }
  if (v.histogram.length) {
    track(new HistChart(document.getElementById('rep-hist'), {
      label: `Latency histogram. p50 ${fmtMs(v.latency.p50)} ms, p99 ${fmtMs(p99)} ms.`,
      markers: [{ v: v.latency.p50, label: 'p50', color: '--d-p50' }, { v: p99, label: 'p99', color: '--d-p99' }, ...(v.latency.p999 ? [{ v: v.latency.p999, label: 'p99.9', color: '--ink' }] : [])],
    })).update(v.histogram);
  }

  root.querySelector('[data-act="json"]').addEventListener('click', () => download(`brench-${safeFileName(v.name || v.id)}.json`, JSON.stringify(raw, null, 2), 'application/json'));
  const csvBtn = root.querySelector('[data-act="csv"]');
  if (csvBtn) csvBtn.addEventListener('click', () => { download(`brench-${safeFileName(v.name || v.id)}-per-second.csv`, intervalsCsv(v), 'text/csv'); toast('CSV saved'); });
  return v;
}
