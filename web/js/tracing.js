// Report panels for what the target said about itself (Server-Timing) and
// the trace ids of the slowest and failed requests (--trace). Both are
// absent from runs that have neither.
import { html, trusted, fmtInt, fmtPct, lat } from './util.js';

const SAFE_LINK = /^https?:\/\//i;

// traceLink fills a --trace-url template with a trace id ("" without one).
export function traceLink(tmpl, id) {
  if (!tmpl || !SAFE_LINK.test(tmpl)) return '';
  return tmpl.split('{trace_id}').join(encodeURIComponent(id));
}

function descText(d) {
  const all = Object.entries(d || {});
  const total = all.reduce((a, [, n]) => a + n, 0) || 1;
  return all.sort((a, b) => b[1] - a[1] || (a[0] < b[0] ? -1 : 1)).slice(0, 3).map(([k, n]) => `${k} ${fmtPct(n / total * 100, 0)}`).join(' · ');
}

export function serverTimingMarkup(raw) {
  const st = raw && raw.serverTiming;
  if (!st || !st.responses) return '';
  const total = st.total || {};
  const from = st.totalFrom === 'total' ? 'its own total metric' : 'the sum of its metrics';
  const rows = (st.metrics || []).filter((m) => m.name !== 'total').map((m) => {
    const d = m.dur || {};
    const desc = descText(m.desc);
    return html`<tr><td class="c-head"><span class="mono">${m.name}</span>${desc ? html`<br><span class="hint">${desc}</span>` : ''}</td>
      ${d.count ? html`<td class="num r" data-label="p50">${lat(d.p50)}</td><td class="num r" data-label="p99">${lat(d.p99)}</td>
      <td data-label="Share"><span class="stbar" aria-hidden="true"><span style="${trusted(`width:${Math.min(100, Math.max(0, m.sharePct || 0)).toFixed(1)}%`)}"></span></span> <span class="num">${fmtPct(m.sharePct || 0, 1)}</span></td>`
        : html`<td class="num r muted" data-label="p50">—</td><td class="num r muted" data-label="p99">—</td><td class="muted" data-label="Share">no dur</td>`}
      <td class="num r" data-label="Seen">${fmtInt(m.count)}</td></tr>`;
  });
  return html`<section class="panel" aria-labelledby="stm-h">
    <div class="panel-head"><div class="panel-title"><h3 id="stm-h">The server says</h3><p class="hint">What the target reported about its own time in <span class="mono">Server-Timing</span> headers, on ${fmtInt(st.responses)} of ${fmtInt(raw.metrics && raw.metrics.totalRequests)} responses. The server row is ${from}. Shares are of the summed server time; p99 compares percentiles, not one request's split.${st.dropped ? ` ${fmtInt(st.dropped)} entries of names past the first 16 are not shown.` : ''}</p></div></div>
    <div class="tbl-scroll"><table class="tbl tbl-cards"><thead><tr><th scope="col">Metric</th><th scope="col" class="r">p50</th><th scope="col" class="r">p99</th><th scope="col">Share of server time</th><th scope="col" class="r">Seen</th></tr></thead><tbody>
      <tr><td class="c-head"><b>server</b></td><td class="num r" data-label="p50"><b>${lat(total.p50)}</b></td><td class="num r" data-label="p99"><b>${lat(total.p99)}</b></td><td class="muted" data-label="Share">all of it</td><td class="num r" data-label="Seen">${fmtInt(total.count)}</td></tr>
      ${rows}
    </tbody></table></div>
  </section>`;
}

function exStatus(ex) {
  if (ex.error) return ex.error;
  if (ex.status > 0) return String(ex.status);
  return ex.status === 0 ? 'no response' : 'ok';
}

export function tracesMarkup(raw) {
  const exs = (raw && raw.exemplars) || [];
  if (!exs.length) return '';
  const tmpl = raw.test && raw.test.config && raw.test.config.traceUrl;
  const row = (ex) => {
    const link = traceLink(tmpl, ex.traceId);
    const bad = ex.kind === 'failed' || ex.status === 0 || ex.status >= 400;
    return html`<tr><td class="c-head mono">${link ? html`<a href="${link}" target="_blank" rel="noopener noreferrer">${ex.traceId}</a>` : ex.traceId}</td>
      <td class="num r" data-label="Latency"><b>${lat(ex.latencyMs)}</b></td><td data-label="Status" class="${bad ? 'delta-up' : ''}">${exStatus(ex)}</td>
      <td data-label="Step">${ex.step || ''}</td><td class="num r" data-label="At">${(ex.t || 0).toFixed(1)}\u202Fs</td></tr>`;
  };
  const slow = exs.filter((e) => e.kind !== 'failed');
  const failed = exs.filter((e) => e.kind === 'failed');
  return html`<section class="panel" aria-labelledby="trc-h">
    <div class="panel-head"><div class="panel-title"><h3 id="trc-h">Traces</h3><p class="hint">Every request carried a W3C <span class="mono">traceparent</span> header. These are the trace ids of the slowest requests (latency from the scheduled send) and of failed ones. ${tmpl ? 'Each id opens its trace.' : html`Run with <span class="mono">--trace-url 'https://&lt;tracing UI&gt;/trace/{trace_id}'</span> to make them links.`}</p></div></div>
    <div class="tbl-scroll"><table class="tbl tbl-cards"><thead><tr><th scope="col">Trace id</th><th scope="col" class="r">Latency</th><th scope="col">Status</th><th scope="col">Step</th><th scope="col" class="r">At</th></tr></thead><tbody>
      ${slow.map(row)}
      ${failed.length ? html`<tr><td colspan="5" class="hint">Failed requests</td></tr>${failed.map(row)}` : ''}
    </tbody></table></div>
  </section>`;
}

// arrivalText names a non-uniform arrival process for the Setup panel ("" for uniform).
export function arrivalText(cfg) {
  const a = String((cfg && cfg.arrival) || '').toLowerCase();
  if (!a || a === 'uniform') return '';
  if (a === 'poisson') return cfg.arrivalSeed ? `poisson (random gaps; seed ${cfg.arrivalSeed})` : 'poisson (random gaps)';
  return a.startsWith('burst') ? `bursts of ${a.split(':')[1] || 10}` : a;
}
