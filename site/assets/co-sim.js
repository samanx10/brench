/* Coordinated-omission simulation for the brench landing page.
 *
 * A server answers every request in 1 ms of work, but it freezes for STALL ms
 * once every PERIOD seconds. During a freeze it does no work at all; requests
 * that are in progress or arrive then finish after the freeze ends. The server
 * handles any number of requests at once (no queue of its own), so the only
 * waiting is the freeze itself.
 *
 * Two load generators hit it for 10 simulated seconds:
 *   closed loop  N connections; each sends its next request only when the
 *                previous one returns. Latency = return - send.
 *   open model   requests are due at start + k/rate whether or not earlier ones
 *                returned. Latency = return - due time.
 *
 * Every request is simulated (no sampling) and percentiles are exact
 * nearest-rank values over all of them: sort, take index ceil(p*n)-1.
 * All times are integer microseconds, so results are deterministic.
 * No dependencies. */
(function () {
  'use strict';

  var US = 1000;              // microseconds per ms
  var DURATION = 10 * 1e6;    // 10 s simulated
  var WORK = 1 * US;          // 1 ms of work per request

  /* ---------- model ---------- */
  function stallWindows(periodUs, stallUs) {
    var w = [];
    // First freeze halfway through the first period, then one per period.
    for (var a = Math.round(periodUs / 2 - stallUs / 2); a < DURATION; a += periodUs) {
      if (a < 0) continue;
      w.push([a, a + stallUs]);
    }
    return w;
  }

  // When does a request that starts at t finish, given WORK of service that
  // only progresses outside freeze windows?
  function finish(t, windows) {
    var cur = t, rem = WORK;
    for (var i = 0; i < windows.length; i++) {
      var a = windows[i][0], b = windows[i][1];
      if (b <= cur) continue;
      if (cur >= a) { cur = b; continue; }
      if (cur + rem <= a) return cur + rem;
      rem -= a - cur;
      cur = b;
    }
    return cur + rem;
  }

  function inStall(t, windows) {
    for (var i = 0; i < windows.length; i++) if (t >= windows[i][0] && t < windows[i][1]) return true;
    return false;
  }

  // Closed loop: event-driven over N connections so requests come out in send order.
  function simulateClosed(conns, windows) {
    var next = new Array(conns);
    for (var c = 0; c < conns; c++) next[c] = Math.round(c * WORK / conns); // stagger starts
    var cap = Math.ceil(DURATION / WORK) * conns + conns * 4;
    var send = new Float64Array(cap), lat = new Float64Array(cap), n = 0;
    for (;;) {
      var bi = 0;
      for (var j = 1; j < conns; j++) if (next[j] < next[bi]) bi = j;
      var t = next[bi];
      if (t >= DURATION) break;
      var f = finish(t, windows);
      send[n] = t; lat[n] = f - t; n++;
      next[bi] = f;
    }
    return { send: send.subarray(0, n), lat: lat.subarray(0, n), n: n };
  }

  // Open model: request k is due at k * 1e6 / rate, latency from the due time.
  function simulateOpen(rate, windows) {
    var n = Math.ceil(DURATION * rate / 1e6);
    var send = new Float64Array(n), lat = new Float64Array(n), m = 0;
    for (var k = 0; k < n; k++) {
      var t = Math.round(k * 1e6 / rate);
      if (t >= DURATION) break;
      send[m] = t; lat[m] = finish(t, windows) - t; m++;
    }
    return { send: send.subarray(0, m), lat: lat.subarray(0, m), n: m };
  }

  function summarize(lat, send, windows) {
    var n = lat.length;
    if (!n) return { n: 0 };
    var s = Float64Array.from(lat).sort();
    var q = function (p) { return s[Math.max(0, Math.ceil(p * n) - 1)]; };
    var inSt = 0;
    for (var i = 0; i < n; i++) if (inStall(send[i], windows)) inSt++;
    return { n: n, p50: q(0.50), p99: q(0.99), p999: q(0.999), max: s[n - 1], sentInStall: inSt };
  }

  function simulate(opts) {
    var windows = stallWindows(opts.periodS * 1e6, opts.stallMs * US);
    var closed = simulateClosed(opts.conns, windows);
    var open = simulateOpen(opts.rate, windows);
    return {
      opts: opts, windows: windows, closed: closed, open: open,
      closedStats: summarize(closed.lat, closed.send, windows),
      openStats: summarize(open.lat, open.send, windows)
    };
  }

  /* ---------- formatting ---------- */
  function fmtMs(us) {
    if (us == null || isNaN(us)) return '–';
    var ms = us / US;
    if (ms >= 1000) return (ms / 1000).toFixed(2) + ' s';
    if (ms >= 100) return Math.round(ms) + ' ms';
    if (ms >= 10) return ms.toFixed(1) + ' ms';
    return ms.toFixed(2) + ' ms';
  }
  var nf = new Intl.NumberFormat('en-US');
  function fmtN(n) { return nf.format(n); }

  /* ---------- drawing ---------- */
  function cssVar(el, name, fallback) {
    var v = getComputedStyle(el).getPropertyValue(name).trim();
    return v || fallback;
  }

  function Lane(canvas) {
    this.canvas = canvas;
    this.ctx = canvas.getContext('2d');
    this.grid = null;
    this.key = '';
  }
  Lane.prototype.layout = function () {
    var dpr = Math.min(window.devicePixelRatio || 1, 2);
    var w = Math.max(200, Math.round(this.canvas.clientWidth));
    var h = Math.max(100, Math.round(this.canvas.clientHeight));
    if (this.canvas.width !== Math.round(w * dpr) || this.canvas.height !== Math.round(h * dpr)) {
      this.canvas.width = Math.round(w * dpr);
      this.canvas.height = Math.round(h * dpr);
    }
    this.w = w; this.h = h; this.dpr = dpr;
    this.pad = { l: 46, r: 8, t: 8, b: 22 };
    this.pw = w - this.pad.l - this.pad.r;
    this.ph = h - this.pad.t - this.pad.b;
  };
  // Bin every request into a cell (x by send time, y by log latency) once per size.
  Lane.prototype.build = function (data, yMaxUs, key) {
    if (this.key === key && this.grid) return;
    var cell = 2;
    var cols = Math.max(1, Math.floor(this.pw / cell)), rows = Math.max(1, Math.floor(this.ph / cell));
    var grid = new Uint8Array(cols * rows); // 0 none, 1 fast, 2 slow
    var lo = Math.log10(0.5 * US), hi = Math.log10(yMaxUs);
    for (var i = 0; i < data.n; i++) {
      var cx = Math.min(cols - 1, Math.floor(data.send[i] / DURATION * cols));
      var ly = Math.log10(Math.max(data.lat[i], 0.5 * US));
      var cy = Math.min(rows - 1, Math.max(0, Math.floor((1 - (ly - lo) / (hi - lo)) * rows)));
      var v = data.lat[i] > 2 * WORK ? 2 : 1;
      var idx = cy * cols + cx;
      if (grid[idx] < v) grid[idx] = v;
    }
    this.grid = grid; this.cols = cols; this.rows = rows; this.cell = cell;
    this.lo = lo; this.hi = hi; this.key = key;
  };
  Lane.prototype.draw = function (res, data, upto, theme) {
    var c = this.ctx, p = this.pad, dpr = this.dpr;
    c.setTransform(dpr, 0, 0, dpr, 0, 0);
    c.clearRect(0, 0, this.w, this.h);
    var x0 = p.l, y0 = p.t, pw = this.pw, ph = this.ph;

    // freeze windows
    res.windows.forEach(function (wnd) {
      var xa = x0 + wnd[0] / DURATION * pw, xb = x0 + Math.min(wnd[1], DURATION) / DURATION * pw;
      c.fillStyle = theme.stallFill;
      c.fillRect(xa, y0, Math.max(1, xb - xa), ph);
    });

    // grid lines + y labels (log scale)
    c.font = '10px ' + theme.mono;
    c.textBaseline = 'middle';
    c.textAlign = 'right';
    var ticks = [1, 10, 100, 1000, 10000];
    for (var i = 0; i < ticks.length; i++) {
      var us = ticks[i] * US;
      var ly = Math.log10(us);
      if (ly < this.lo || ly > this.hi) continue;
      var y = y0 + (1 - (ly - this.lo) / (this.hi - this.lo)) * ph;
      c.strokeStyle = theme.grid; c.lineWidth = 1;
      c.beginPath(); c.moveTo(x0, Math.round(y) + 0.5); c.lineTo(x0 + pw, Math.round(y) + 0.5); c.stroke();
      c.fillStyle = theme.muted;
      c.fillText(ticks[i] >= 1000 ? (ticks[i] / 1000) + ' s' : ticks[i] + ' ms', x0 - 6, y);
    }
    // x labels
    c.textAlign = 'center'; c.textBaseline = 'top';
    var step = pw < 360 ? 5 : 1;
    for (var s = 0; s <= 10; s += step) {
      c.fillStyle = theme.muted;
      c.fillText(s + ' s', Math.min(x0 + pw - 8, Math.max(x0 + 6, x0 + s / 10 * pw)), y0 + ph + 6);
    }
    // axis
    c.strokeStyle = theme.line;
    c.beginPath(); c.moveTo(x0 + 0.5, y0); c.lineTo(x0 + 0.5, y0 + ph); c.lineTo(x0 + pw, y0 + ph); c.stroke();

    // requests
    var maxCol = Math.min(this.cols, Math.ceil(upto * this.cols));
    var g = this.grid, cols = this.cols, cell = this.cell;
    for (var r = 0; r < this.rows; r++) {
      var row = r * cols;
      for (var col = 0; col < maxCol; col++) {
        var v = g[row + col];
        if (!v) continue;
        c.fillStyle = v === 2 ? theme.slow : theme.fast;
        c.fillRect(x0 + col * cell, y0 + r * cell, cell, cell);
      }
    }

    // playhead
    if (upto < 1) {
      var px = x0 + upto * pw;
      c.strokeStyle = theme.ink; c.lineWidth = 1.5;
      c.beginPath(); c.moveTo(px, y0); c.lineTo(px, y0 + ph); c.stroke();
    }
  };

  /* ---------- widget ---------- */
  function init(root) {
    var $ = function (sel) { return root.querySelector(sel); };
    var inputs = {
      stallMs: $('[name="co-stall"]'),
      periodS: $('[name="co-period"]'),
      rate: $('[name="co-rate"]'),
      conns: $('[name="co-conns"]')
    };
    var runBtn = $('[data-co-run]');
    var lanes = {
      closed: new Lane($('[data-co-canvas="closed"]')),
      open: new Lane($('[data-co-canvas="open"]'))
    };
    var out = function (k) { return root.querySelectorAll('[data-co-out="' + k + '"]'); };
    var set = function (k, txt) { out(k).forEach(function (el) { el.textContent = txt; }); };
    var verdict = $('[data-co-verdict]');
    var note = $('[data-co-note]');
    var reduce = window.matchMedia && window.matchMedia('(prefers-reduced-motion: reduce)');
    var res = null, raf = 0, theme = null;

    function readTheme() {
      theme = {
        fast: cssVar(root, '--d-ok', '#5b7fa8'),
        slow: cssVar(root, '--d-hidden', '#c0392b'),
        stallFill: cssVar(root, '--fail-subtle', 'rgba(200,60,40,0.12)'),
        grid: cssVar(root, '--grid', '#e6e2da'),
        line: cssVar(root, '--line-strong', '#c8c2b8'),
        muted: cssVar(root, '--ink-muted', '#5a6070'),
        ink: cssVar(root, '--ink', '#20242c'),
        mono: cssVar(root, '--font-mono', 'monospace')
      };
    }

    function opts() {
      var o = {
        stallMs: +inputs.stallMs.value,
        periodS: +inputs.periodS.value,
        rate: +inputs.rate.value,
        conns: +inputs.conns.value
      };
      o.clamped = false;
      var maxStall = o.periodS * 1000 / 2;
      if (o.stallMs > maxStall) { o.stallMs = maxStall; o.clamped = true; }
      return o;
    }

    function labelInputs(o) {
      set('stall', fmtN(+inputs.stallMs.value) + ' ms');
      set('period', inputs.periodS.value + ' s');
      set('rate', fmtN(o.rate) + ' req/s');
      set('conns', o.conns + (o.conns === 1 ? ' connection' : ' connections'));
      inputs.stallMs.setAttribute('aria-valuetext', inputs.stallMs.value + ' milliseconds');
      inputs.periodS.setAttribute('aria-valuetext', 'every ' + inputs.periodS.value + ' seconds');
      inputs.rate.setAttribute('aria-valuetext', o.rate + ' requests per second');
      inputs.conns.setAttribute('aria-valuetext', o.conns + ' connections');
      if (note) {
        note.hidden = !o.clamped;
        note.textContent = o.clamped ? 'A stall can be at most half the gap between stalls, so it is capped at ' + fmtN(o.stallMs) + ' ms here.' : '';
      }
    }

    function showStats(prefix, st) {
      set(prefix + '-p50', fmtMs(st.p50));
      set(prefix + '-p99', fmtMs(st.p99));
      set(prefix + '-p999', st.n < 1000 ? 'too few' : fmtMs(st.p999));
      set(prefix + '-max', fmtMs(st.max));
      set(prefix + '-n', fmtN(st.n));
      set(prefix + '-stall', fmtN(st.sentInStall));
    }

    function prefixStats(data, upto) {
      // Exact stats over the requests sent before the playhead.
      var cut = upto * DURATION, lo = 0, hi = data.n;
      while (lo < hi) { var mid = (lo + hi) >> 1; if (data.send[mid] < cut) lo = mid + 1; else hi = mid; }
      return summarize(data.lat.subarray(0, lo), data.send.subarray(0, lo), res.windows);
    }

    function showBars(cs, os) {
      var maxV = Math.max(cs.p99, os.p99, 1);
      var bc = $('[data-co-bar="closed"]'), bo = $('[data-co-bar="open"]'), bh = $('[data-co-bar="hidden"]');
      // Linear scale against the larger p99, with a thin minimum so a 1 ms bar is visible.
      var wc = Math.max(0.6, cs.p99 / maxV * 100), wo = Math.max(0.6, os.p99 / maxV * 100);
      if (bc) bc.style.width = wc + '%';
      if (bo) bo.style.width = wo + '%';
      if (bh) { bh.style.left = wc + '%'; bh.style.width = Math.max(0, wo - wc) + '%'; bh.hidden = os.p99 <= cs.p99; }
    }

    function writeVerdict() {
      var cs = res.closedStats, os = res.openStats, o = res.opts;
      var dueInStall = Math.round(res.windows.reduce(function (acc, w) {
        return acc + (Math.min(w[1], DURATION) - w[0]);
      }, 0) / 1e6 * o.rate);
      var ratio = os.p99 / cs.p99;
      var text;
      if (ratio < 1.5) {
        text = 'Here the two agree: p99 is ' + fmtMs(cs.p99) + ' closed and ' + fmtMs(os.p99) +
          ' on schedule. The stalls are too short or too rare to reach the slowest 1 in 100 requests. Try a longer stall.';
      } else {
        text = 'The closed loop reports p99 = ' + fmtMs(cs.p99) + '. Measured from when each request was due, p99 is ' +
          fmtMs(os.p99) + ' (' + (ratio >= 10 ? Math.round(ratio) : ratio.toFixed(1)) + '× higher). ' +
          'While the server was frozen the closed loop sent only ' + fmtN(cs.sentInStall) + ' request' + (cs.sentInStall === 1 ? '' : 's') +
          ', because every connection was stuck waiting. On the schedule, ' + fmtN(dueInStall) +
          ' requests were due in that time, and each of them waited.';
      }
      verdict.textContent = text;
      set('hidden', ratio < 1.5 ? 'none' : fmtMs(os.p99 - cs.p99));
      showBars(cs, os);
      root.setAttribute('data-co-state', 'done');
    }

    function key() {
      var o = res.opts;
      return [o.stallMs, o.periodS, o.rate, o.conns, lanes.closed.pw, lanes.closed.ph, lanes.open.pw].join('/');
    }

    function render(upto) {
      var yMax = Math.max(res.closedStats.max, res.openStats.max, 20 * US) * 1.4;
      ['closed', 'open'].forEach(function (k) {
        var lane = lanes[k];
        lane.layout();
        lane.build(res[k], yMax, key() + '/' + k);
        lane.draw(res, res[k], upto, theme);
      });
      var label = function (k, st) {
        return (k === 'closed' ? 'Closed loop' : 'Open model') + ' timeline: ' + fmtN(st.n) + ' requests, p99 ' + fmtMs(st.p99) +
          ', max ' + fmtMs(st.max) + '. Shaded bands are server stalls.';
      };
      lanes.closed.canvas.setAttribute('aria-label', label('closed', res.closedStats));
      lanes.open.canvas.setAttribute('aria-label', label('open', res.openStats));
    }

    function compute() {
      var o = opts();
      labelInputs(o);
      res = simulate(o);
      ['closed', 'open'].forEach(function (k) { lanes[k].key = ''; });
      set('closed-title', o.conns + (o.conns === 1 ? ' connection' : ' connections') + ', next request only after the last returns');
      set('open-title', fmtN(o.rate) + ' requests every second, on a schedule');
    }

    function finishRun() {
      cancelAnimationFrame(raf); raf = 0;
      render(1);
      showStats('closed', res.closedStats);
      showStats('open', res.openStats);
      writeVerdict();
      runBtn.disabled = false;
      runBtn.textContent = 'Run again';
    }

    function run(animate) {
      cancelAnimationFrame(raf);
      compute();
      if (!animate || (reduce && reduce.matches)) { finishRun(); return; }
      root.setAttribute('data-co-state', 'running');
      runBtn.disabled = true;
      runBtn.textContent = 'Running…';
      verdict.textContent = 'Running 10 simulated seconds…';
      var t0 = performance.now(), dur = 3600, lastStats = -1;
      var tick = function (now) {
        var upto = Math.min(1, (now - t0) / dur);
        render(upto);
        var bucket = Math.floor(upto * 20);
        if (bucket !== lastStats) {
          lastStats = bucket;
          showStats('closed', prefixStats(res.closed, upto));
          showStats('open', prefixStats(res.open, upto));
        }
        if (upto < 1) raf = requestAnimationFrame(tick); else finishRun();
      };
      raf = requestAnimationFrame(tick);
    }

    readTheme();
    Object.keys(inputs).forEach(function (k) {
      inputs[k].addEventListener('input', function () { run(false); });
    });
    runBtn.addEventListener('click', function () { run(true); });
    document.addEventListener('brench:theme', function () {
      // Wait a frame so the new custom properties have applied.
      requestAnimationFrame(function () { readTheme(); if (res) render(raf ? 0 : 1); });
    });
    var rt = 0;
    var onResize = function () {
      clearTimeout(rt);
      rt = setTimeout(function () { if (res && !raf) render(1); }, 80);
    };
    if (window.ResizeObserver) new ResizeObserver(onResize).observe(lanes.closed.canvas);
    else window.addEventListener('resize', onResize);

    root.removeAttribute('data-co-nojs');
    run(false);
    runBtn.textContent = 'Run the simulation';
  }

  // Exposed for checking the maths in a console or a test.
  window.brenchCoSim = { simulate: simulate, fmtMs: fmtMs };

  document.querySelectorAll('[data-co-sim]').forEach(init);
})();
