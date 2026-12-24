// Live run view: start/stop, WebSocket snapshots, per-second charts from `interval`.
import { html, render, fmtLat, fmtInt, fmtRate, fmtPct, fmtSec, isNum, icon } from './util.js';
import { HINT, TILE } from './hints.js';
import { perSecondMarkup, mountPerSecond, destroyCharts, readout, modeName } from './report.js';

export class LiveRun {
  constructor(root, cfg, { onFinal, announce }) {
    this.root = root; this.cfg = cfg; this.onFinal = onFinal; this.announce = announce;
    this.series = []; this.lastT = -1; this.phase = ''; this.derived = false; this.prev = null; this.done = false;
    this.sawInterval = false; this.phaseStart = 0;
    this.executor = cfg.executor || (cfg.requestsPerSecond > 0 ? 'constant-rate' : 'closed');
    this.build();
  }

  build() {
    destroyCharts();
    const c = this.cfg;
    const target = c.scenario ? `${c.scenario.steps.length}-step ${c.scenario.mode} scenario` : `${c.method} ${c.url}`;
    render(this.root, html`
      <header class="rhead">
        <div class="rhead-top"><span class="pill pill-live" id="lv-phase">starting</span><span class="pill">${modeName(this.executor)}</span>
          <span class="rhead-meta" style="margin-left:auto"><span class="num" id="lv-clock">0\u202Fs of ${fmtSec(c.durationSeconds)}</span></span></div>
        <h2>${c.name || target}</h2>
        ${c.name ? html`<p class="target">${target}</p>` : ''}
        <div class="progress" id="lv-prog"><i></i></div>
        <p class="hint" id="lv-note">${c.warmupSeconds ? `${c.warmupSeconds}\u202Fs warmup first. ${HINT.warmup}` : 'Connecting…'}</p>
      </header>
      <div class="readouts" role="group" aria-label="Live readings">
        ${readout('p99, latest second', '—', 'ms', 'no second closed yet', TILE.p99Live, 'is-key lv-p99')}
        ${readout('Throughput', '—', 'req/s', this.executor === 'constant-rate' ? `target ${fmtRate(c.requestsPerSecond)}` : `${fmtInt(c.workers)} workers`, TILE.throughputLive, 'lv-rps')}
        ${readout('Failed', '—', '/s', '0 so far', TILE.failedLive, 'lv-err')}
        ${readout('In flight', '—', '', this.executor === 'constant-rate' ? `cap ${fmtInt(c.maxInFlight || c.workers)}` : '', TILE.inFlight, 'lv-inf')}
        ${this.executor === 'constant-rate'
          ? readout('Dropped', '—', '', '', 'Counted when the run ends.', 'lv-drop')
          : readout('Dropped', 'n/a', '', '', TILE.droppedClosed, 'lv-drop')}
      </div>
      <p class="hint" id="lv-total"></p>
      ${perSecondMarkup('live', { live: true, open: this.executor === 'constant-rate' })}
    `);
    this.charts = mountPerSecond('live', { targetRps: this.executor === 'constant-rate' ? c.requestsPerSecond : 0, xMax: c.durationSeconds });
    this.charts.update([]);
  }

  setVal(cls, v, sub) {
    const el = this.root.querySelector(`.${cls} .val`);
    if (el && el.firstChild) el.firstChild.nodeValue = v;
    if (sub !== undefined) { const s = this.root.querySelector(`.${cls} .sub`); if (s) s.textContent = sub; }
  }

  snapshot(s) {
    if (this.done || !s || !s.testId) return;
    const c = this.cfg;
    const phase = s.phase || 'measure';
    if (phase !== this.phase) {
      this.phase = phase; this.phaseStart = performance.now();
      const p = this.root.querySelector('#lv-phase'); p.textContent = phase === 'warmup' ? 'warming up' : 'measuring';
      this.root.querySelector('#lv-prog').classList.toggle('warm', phase === 'warmup');
      this.root.querySelector('#lv-note').textContent = phase === 'warmup' ? HINT.warmup : 'Measuring. Charts show closed seconds only; the first one arrives about two seconds in. The full report follows when the run ends.';
      this.announce(phase === 'warmup' ? 'Warmup started. Not counted.' : 'Measuring.');
    }
    if (s.status === 'stopping') this.root.querySelector('#lv-phase').textContent = 'stopping';
    const total = phase === 'warmup' ? (c.warmupSeconds || 1) : (c.durationSeconds || 1);
    // the engine does not advance elapsedSeconds during warmup: use the browser clock there
    const wall = (performance.now() - this.phaseStart) / 1000;
    const el = Math.max(0, phase === 'warmup' && !(s.elapsedSeconds > 0) ? Math.min(wall, total) : (s.elapsedSeconds || 0));
    this.root.querySelector('#lv-prog > i').style.width = `${Math.min(100, (el / total) * 100).toFixed(1)}%`;
    this.root.querySelector('#lv-clock').textContent = phase === 'warmup' ? `warmup ${fmtSec(Math.round(el))} of ${fmtSec(total)}` : `${fmtSec(Math.round(el))} of ${fmtSec(total)}`;
    if (phase === 'warmup') return;

    let iv = s.interval;
    if (iv && !this.sawInterval) {
      // real windows arrived: throw away anything derived before the first one closed
      this.sawInterval = true;
      if (this.derived) { this.series = []; this.lastT = -1; this.derived = false; }
    }
    // older engines send no per-second window at all. The first real window closes
    // about 2 s into measuring, so only fall back after that.
    if (!iv && !this.sawInterval && (s.elapsedSeconds || 0) >= 3) iv = this.derive(s);
    if (iv && iv.t > this.lastT) {
      this.lastT = iv.t;
      this.series.push(iv);
      if (this.series.length > 3600) this.series.shift();
      this.charts.update(this.series);
      this.setVal('lv-p99', iv.requests === 0 ? '—' : fmtLat(iv.p99Ms));
      this.setVal('lv-rps', fmtRate(iv.rps));
      this.setVal('lv-err', fmtInt(iv.failed));
    }
    // Say how far the charts trail the clock, measured, not assumed. A second is only
    // published once no request due in it can still change it, and never the second that
    // has just ended, so the gap is 1 to 2 s and longer while slow requests are open.
    if (this.lastT >= 0) {
      const behind = Math.max(0, Math.floor(el - this.lastT));
      const sub = this.root.querySelector('.lv-p99 .sub');
      if (sub) sub.textContent = `second ${fmtInt(this.lastT)}`;
      this.root.querySelector('#lv-note').textContent = `Charts show closed seconds; latest: ${fmtSec(Math.round(this.lastT))}, ${behind ? `${fmtSec(behind)} behind the clock` : 'level with the clock'}. A second closes once every request due in it has finished. The full report follows when the run ends.`;
    }
    // the tile shows this second; the running total sits under it so the two never disagree
    if (isNum(s.failedRequests)) { const el = this.root.querySelector('.lv-err .sub'); if (el) el.textContent = `${fmtInt(s.failedRequests)} so far`; }
    this.setVal('lv-inf', fmtInt(isNum(s.inFlight) ? s.inFlight : s.activeWorkers));
    if (s.droppedIterations > 0) this.setVal('lv-drop', fmtInt(s.droppedIterations), 'so far');
    const ok = s.totalRequests ? s.successfulRequests / s.totalRequests * 100 : 0;
    this.root.querySelector('#lv-total').textContent = (s.totalRequests ? `So far: ${fmtInt(s.totalRequests)} requests · ${fmtPct(ok)} succeeded · p99 ${fmtLat(s.p99LatencyMs)}\u202Fms over the whole window.` : 'No request has finished in the measured window yet.')
      + (this.derived ? ' This engine sends no per-second windows: throughput is derived from totals and latency lines are running values.' : (this.sawInterval ? '' : ' The first one-second window appears about two seconds in.'));
  }

  // Fallback for engines without `interval`: per-second throughput from the change in
  // totals; latency is the cumulative percentile (labelled as such in the note).
  derive(s) {
    const t = Math.floor(s.elapsedSeconds || 0);
    if (!this.prev) { this.prev = { t, total: s.totalRequests, failed: s.failedRequests }; return null; }
    if (t <= this.prev.t) return null;
    this.derived = true;
    const dt = t - this.prev.t;
    const iv = { t, requests: s.totalRequests - this.prev.total, rps: (s.totalRequests - this.prev.total) / dt, failed: s.failedRequests - this.prev.failed,
      p50Ms: s.p50LatencyMs, p95Ms: s.p95LatencyMs, p99Ms: s.p99LatencyMs, maxMs: undefined, inFlight: isNum(s.inFlight) ? s.inFlight : s.activeWorkers, dropped: 0 };
    this.prev = { t, total: s.totalRequests, failed: s.failedRequests };
    return iv;
  }

  final(result) {
    if (this.done) return;
    this.done = true;
    this.close();
    this.onFinal(result);
  }

  connect(id) {
    this.id = id;
    const proto = location.protocol === 'https:' ? 'wss:' : 'ws:';
    this.ws = new WebSocket(`${proto}//${location.host}/ws/tests/${encodeURIComponent(id)}`);
    this.ws.onmessage = (ev) => {
      let msg; try { msg = JSON.parse(ev.data); } catch { return; }
      if (msg.type === 'final' && msg.result) this.final(msg.result);
      else this.snapshot(msg);
    };
    this.ws.onclose = () => { if (!this.done) this.fetchFinal(0); };
  }
  async fetchFinal(attempt) {
    if (this.done) return;
    try {
      const r = await fetch(`/api/tests/${encodeURIComponent(this.id)}/results`);
      const d = await r.json();
      const st = d.test && d.test.status;
      if (['completed', 'cancelled', 'failed'].includes(st)) { this.final(d); return; }
    } catch { /* retry below */ }
    if (attempt < 20) setTimeout(() => this.fetchFinal(attempt + 1), 1000);
    else this.root.querySelector('#lv-note').textContent = 'Lost the connection to the brench server. The run may still finish; check History.';
  }
  close() { if (this.ws) { try { this.ws.onclose = null; this.ws.close(); } catch { /* already closed */ } } if (this.timer) clearInterval(this.timer); }

  /** Dev only: replay a fixture's intervals as if they were live (?fixture=…&live=1). */
  replay(result, speedMs = 250) {
    const ivs = result.intervals || []; let i = -2; let tot = 0, okN = 0, fail = 0, drop = 0;
    this.timer = setInterval(() => {
      if (i < 0) { this.snapshot({ testId: 'fixture', status: 'running', phase: 'warmup', elapsedSeconds: (i + 3) * 2 }); i++; return; }
      if (i >= ivs.length) { this.final(result); return; }
      const iv = ivs[i++]; tot += iv.requests; okN += iv.ok; fail += iv.failed; drop += iv.dropped;
      this.snapshot({ testId: 'fixture', status: 'running', phase: 'measure', elapsedSeconds: iv.t, totalRequests: tot, successfulRequests: okN, failedRequests: fail,
        p99LatencyMs: result.latency.p99, inFlight: iv.inFlight, droppedIterations: drop, interval: iv });
    }, speedMs);
  }
}

export function errorView(root, title, msg) {
  destroyCharts();
  render(root, html`<section class="panel"><div class="banner banner-warn">${icon('alert')}<div><p><strong>${title}</strong></p><p>${msg}</p></div></div></section>`);
}
