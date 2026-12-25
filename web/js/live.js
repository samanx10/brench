// Live run view: start/stop, WebSocket snapshots, per-second charts from `interval`.
import { html, render, fmtLat, fmtInt, fmtRate, fmtPct, fmtSec, isNum, icon } from './util.js';
import { HINT, TILE } from './hints.js';
import { perSecondMarkup, mountPerSecond, destroyCharts, readout, modeName, say } from './report.js';
import { protoOf, grpcKind } from './proto.js';
import { renderEmpty } from './config.js';

// A bidi stream rate is a fixed schedule of rate × workers: the engine switches to
// constant-rate, so the live view reads it as one.
export const bidiSchedule = (cfg, target) => ({ ...cfg, executor: 'constant-rate', requestsPerSecond: target, maxInFlight: cfg.workers || 1 });

export class LiveRun {
  constructor(root, cfg, { onFinal, announce }) {
    const g = cfg.grpc;
    const kind = cfg.protocol === 'grpc' && g ? grpcKind('r', g.method) : '';
    if (kind === 'bidi-streaming' && g.streamRate > 0 && !(cfg.requestsPerSecond > 0)) cfg = bidiSchedule(cfg, g.streamRate * (cfg.workers || 1));
    this.root = root; this.cfg = cfg; this.onFinal = onFinal; this.announce = announce;
    this.series = []; this.lastT = -1; this.phase = ''; this.derived = false; this.prev = null; this.done = false;
    this.sawInterval = false; this.phaseStart = 0; this.meter = []; this.lineId = ''; this.lineText = '';
    this.executor = cfg.executor || (cfg.requestsPerSecond > 0 ? 'constant-rate' : 'closed');
    this.words = protoOf(cfg, kind ? { protocol: `grpc ${kind}` } : null);
    // A hand-typed method was never discovered: its kind is unknown until the engine
    // says (grpcKind in the snapshots), so the pill must not claim "unary" meanwhile.
    this.kindKnown = cfg.protocol !== 'grpc' || !!kind;
    if (!this.kindKnown) this.words = { ...this.words, label: 'gRPC' };
    this.build();
  }

  // The engine resolved the call kind of a method typed by hand: name it, and use its
  // words (round trips for bidi). A bidi stream rate also brings targetRps (adoptTarget).
  adoptKind(s) {
    if (this.kindKnown || !s.grpcKind) return;
    this.kindKnown = true;
    this.words = protoOf(this.cfg, { protocol: `grpc ${s.grpcKind}` });
    if (s.grpcKind === 'bidi-streaming' && s.targetRps > 0 && this.executor !== 'constant-rate' && !this.sawInterval) return; // adoptTarget rebuilds
    if (this.sawInterval) return; // charts are drawn: keep them (the report names the kind)
    this.phase = ''; this.meter = [];
    this.build();
  }

  // A method typed by hand was never discovered, so its kind is unknown here; the
  // engine resolves it and sends the fixed schedule it runs (`targetRps`). Only a
  // bidi stream rate turns a Concurrency run into a fixed rate, so switch to that view.
  adoptTarget(s) {
    if (!(s.targetRps > 0) || this.executor === 'constant-rate' || this.sawInterval) return;
    this.cfg = bidiSchedule(this.cfg, s.targetRps);
    this.executor = 'constant-rate'; this.phase = ''; this.meter = []; // build() redraws the phase pill
    if (this.cfg.protocol === 'grpc') { this.words = protoOf(this.cfg, { protocol: 'grpc bidi-streaming' }); this.kindKnown = true; }
    this.build();
  }

  build() {
    destroyCharts();
    const c = this.cfg;
    const w = this.words;
    const target = c.scenario ? `${c.scenario.steps.length}-step ${c.scenario.mode} scenario`
      : w.proto === 'websocket' ? `WebSocket ${w.mode} ${c.url}` : w.proto === 'grpc' ? `gRPC ${c.url} ${(c.grpc && c.grpc.method) || ''}` : `${c.method} ${c.url}`;
    render(this.root, html`
      <header class="rhead">
        <div class="rhead-top"><span class="pill pill-live" id="lv-phase">starting</span>${w.proto !== 'http' ? html`<span class="pill">${w.label}</span>` : ''}<span class="pill">${modeName(this.executor)}</span>
          <span class="rhead-meta" style="margin-left:auto"><span class="num" id="lv-clock">0\u202Fs of ${fmtSec(c.durationSeconds)}</span></span></div>
        <h2>${c.name || target}</h2>
        ${c.name ? html`<p class="target">${target}</p>` : ''}
        <div class="progress" id="lv-prog"><i></i></div>
        <p class="live-line is-wait" id="lv-line"><span class="ll-dot" aria-hidden="true"></span><span class="ll-text">${c.warmupSeconds ? 'The reading starts after the warmup.' : 'Reading the first second…'}</span></p>
        <p class="hint" id="lv-note">${c.warmupSeconds ? `${c.warmupSeconds}\u202Fs warmup first. ${HINT.warmup}` : 'Connecting…'}</p>
      </header>
      <div class="readouts" role="group" aria-label="Live readings">
        ${readout(w.gap ? 'p99 gap, latest second' : 'p99, latest second', '—', 'ms', 'no second closed yet', say(TILE.p99Live, w), 'is-key lv-p99')}
        ${this.executor === 'constant-rate'
          ? readout('Completed', '—', w.rate, `target ${fmtRate(c.requestsPerSecond)}`, say(TILE.completedLive, w), 'lv-rps')
          : readout('Throughput', '—', w.rate, `${fmtInt(c.workers)} ${w.proto === 'http' ? 'workers' : 'connections'}`, TILE.throughputLive, 'lv-rps')}
        ${readout('Failed', '—', '/s', '0 so far', TILE.failedLive, 'lv-err')}
        ${readout('In flight', '—', '', this.executor === 'constant-rate' ? `cap ${fmtInt(c.maxInFlight || c.workers)}` : '', TILE.inFlight, 'lv-inf')}
        ${this.executor === 'constant-rate'
          ? readout('Dropped', '—', '', '', 'Counted when the run ends.', 'lv-drop')
          : readout('Dropped', 'n/a', '', '', TILE.droppedClosed, 'lv-drop')}
      </div>
      <p class="hint" id="lv-total"></p>
      ${perSecondMarkup('live', { live: true, open: this.executor === 'constant-rate', words: w })}
    `);
    this.charts = mountPerSecond('live', { targetRps: this.executor === 'constant-rate' ? c.requestsPerSecond : 0, xMax: c.durationSeconds, words: w });
    this.charts.update([]);
  }

  setVal(cls, v, sub) {
    const el = this.root.querySelector(`.${cls} .val`);
    if (el && el.firstChild) el.firstChild.nodeValue = v;
    if (sub !== undefined) { const s = this.root.querySelector(`.${cls} .sub`); if (s) s.textContent = sub; }
  }

  snapshot(s) {
    if (this.done || !s || !s.testId) return;
    // another view (an error, a report) has replaced this one: stop listening
    if (!this.root.querySelector('#lv-prog')) { this.close(); return; }
    this.adoptKind(s);
    this.adoptTarget(s);
    const c = this.cfg;
    const phase = s.phase || 'measure';
    if (phase !== this.phase) {
      this.phase = phase; this.phaseStart = performance.now(); this.meter = [];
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
      if (this.executor !== 'constant-rate') this.setVal('lv-rps', fmtRate(iv.rps));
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
    if (s.live) this.liveLine(s.live);
    if (this.executor === 'constant-rate' && isNum(s.totalRequests)) this.completed(s.totalRequests);
    // the tile shows this second; the running total sits under it so the two never disagree
    if (isNum(s.failedRequests)) { const el = this.root.querySelector('.lv-err .sub'); if (el) el.textContent = `${fmtInt(s.failedRequests)} so far`; }
    this.setVal('lv-inf', fmtInt(isNum(s.inFlight) ? s.inFlight : s.activeWorkers));
    if (s.droppedIterations > 0) this.setVal('lv-drop', fmtInt(s.droppedIterations), 'so far');
    const ok = s.totalRequests ? s.successfulRequests / s.totalRequests * 100 : 0;
    this.root.querySelector('#lv-total').textContent = (s.totalRequests ? `So far: ${fmtInt(s.totalRequests)} ${this.words.many} · ${fmtPct(ok)} succeeded · p99 ${fmtLat(s.p99LatencyMs)}\u202Fms over the whole window.` : `No ${this.words.one} has finished in the measured window yet.`)
      + (this.derived ? ' This engine sends no per-second windows: throughput is derived from totals and latency lines are running values.' : (this.sawInterval ? '' : ' The first one-second window appears about two seconds in.'));
  }

  // The server's plain-English reading of the last seconds (insights.LiveStatus in the
  // snapshot's `live`): shown as sent, touched only when it changes, and announced to
  // screen readers only when the rule changes (not every second's new numbers).
  liveLine(l) { applyLiveLine(this, this.root.querySelector('#lv-line'), l, this.announce); }

  // Fixed rate: the tile counts completions over the last second as they happen, the way
  // the terminal dashboard does. A per-second window counts requests by when they were
  // due, so it reads the target even while a stalled target is queueing them.
  completed(total) {
    const r = completedRate(this.meter, performance.now(), total);
    if (r === null) return;
    const target = this.cfg.requestsPerSecond;
    const note = rateNote(r, target);
    this.setVal('lv-rps', fmtRate(r), `target ${fmtRate(target)}${note ? ` · ${note}` : ''}`);
    const el = this.root.querySelector('.lv-rps .sub');
    if (el) el.classList.toggle('is-warn', note !== '');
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

// The live line's tone as a class suffix; anything unknown reads as neutral.
export const liveTone = (t) => (['ok', 'info', 'warn', 'bad'].includes(t) ? t : 'info');

// Puts a live line into el (the #lv-line paragraph) for state st ({ lineId, lineText }).
// Text and class are written only when they change, so nothing flickers; a screen
// reader hears the line when the rule changes, and the very first line only when it
// is a problem.
export function applyLiveLine(st, el, l, announce) {
  if (!el || !l || !l.text) return;
  if (l.text !== st.lineText) { st.lineText = l.text; el.querySelector('.ll-text').textContent = l.text; }
  const cls = `live-line is-${liveTone(l.tone)}`;
  if (el.className !== cls) el.className = cls;
  if (l.id !== st.lineId) {
    const first = st.lineId === '';
    st.lineId = l.id;
    if (!first || l.tone === 'warn' || l.tone === 'bad') announce(l.text);
  }
}

// Completed per second over the last second, from the running total. `pts` keeps
// [ms, total] pairs; null until half a second of history exists.
export function completedRate(pts, now, total) {
  pts.push([now, total]);
  while (pts.length > 2 && now - pts[1][0] >= 1000) pts.shift();
  const dt = (now - pts[0][0]) / 1000;
  if (dt < 0.5) return null;
  return Math.max(0, (total - pts[0][1]) / dt);
}

// What a fixed-rate run's completed count says against its target: above it after a
// stall means the backlog is clearing, not that brench sent more than asked.
export function rateNote(cur, target) {
  if (!(target > 0) || !(cur > 0)) return '';
  if (cur > 1.05 * target) return 'catching up';
  if (cur < 0.95 * target) return 'below target';
  return '';
}

// A run that did not start or broke off: say what happened, what usually fixes
// it, and offer a way back instead of a dead end.
export function errorFix(msg) {
  const m = String(msg || '');
  if (/private|loopback/i.test(m)) return 'brench serve was started without --allow-private. If you own this target, stop the server and start it again with brench serve --allow-private.';
  if (/409|already running|active/i.test(m)) return 'Only one run goes at a time. Wait for it to finish, or stop it first.';
  if (/429|too many/i.test(m)) return 'At most 10 runs start per minute. Wait a moment and press Start again.';
  if (/could not reach|failed to fetch|network/i.test(m)) return 'The brench server is not answering. Check the terminal where brench serve runs.';
  return '';
}
export function errorView(root, title, msg) {
  destroyCharts();
  const fix = errorFix(msg);
  render(root, html`<section class="panel stack" style="gap:var(--s-3)"><div class="banner banner-warn" role="alert">${icon('alert')}<div><p><strong>${title}</strong></p><p>${msg}</p>${fix ? html`<p style="margin-top:var(--s-2)"><strong>What to do:</strong> ${fix}</p>` : ''}</div></div>
    <div class="row row-wrap"><button class="btn" type="button" data-err="edit">Edit the setup</button><button class="btn btn-ghost" type="button" data-err="back">Back to the first-run guide</button></div></section>`);
  const back = root.querySelector('[data-err="back"]');
  back.addEventListener('click', () => renderEmpty(root));
  root.querySelector('[data-err="edit"]').addEventListener('click', () => {
    const form = document.getElementById('configForm');
    const edit = form && form.querySelector('#configBar button');
    if (form && form.classList.contains('has-results') && !form.classList.contains('editing') && edit && edit.offsetParent) edit.click();
    const u = document.getElementById('url'); if (u) { const d = u.closest('details'); if (d) d.open = true; u.focus(); }
  });
}
