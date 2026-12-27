/* brench landing page ("Lab"): theme switch, reveals, tabs, Benchy, the
 * histogram and the footer runner. No dependencies. Copy buttons and
 * focusable code blocks are site-wide, in site.js. */
(function () {
  'use strict';
  var root = document.documentElement;
  var reduceMQ = window.matchMedia('(prefers-reduced-motion: reduce)');
  var darkMQ = window.matchMedia('(prefers-color-scheme: dark)');
  var reduced = reduceMQ.matches;
  var themeListeners = [];

  function onTheme(fn) { themeListeners.push(fn); }
  function themeChanged() { themeListeners.forEach(function (f) { try { f(); } catch (e) {} }); }
  function isDark() { var t = root.getAttribute('data-theme'); return t ? t === 'dark' : darkMQ.matches; }
  function cssVar(name) { return getComputedStyle(root).getPropertyValue(name).trim(); }

  /* ---------------- theme: system | light | dark ---------------- */
  (function theme() {
    var btns = document.querySelectorAll('[data-set-theme]');
    function mark(choice) { btns.forEach(function (b) { b.setAttribute('aria-checked', String(b.dataset.setTheme === choice)); b.tabIndex = b.dataset.setTheme === choice ? 0 : -1; }); }
    function apply(choice) {
      if (choice === 'system') root.removeAttribute('data-theme'); else root.setAttribute('data-theme', choice);
      root.setAttribute('data-theme-choice', choice);
      // Same key and values as the rest of the site (site.js): light or dark,
      // or no entry to follow the system.
      try { if (choice === 'system') localStorage.removeItem('brench-theme'); else localStorage.setItem('brench-theme', choice); } catch (e) {}
      mark(choice); themeChanged();
      document.dispatchEvent(new CustomEvent('brench:theme', { detail: { theme: isDark() ? 'dark' : 'light' } }));
    }
    function choose(choice) {
      if (document.startViewTransition && !reduced) document.startViewTransition(function () { apply(choice); });
      else apply(choice);
    }
    mark(root.getAttribute('data-theme-choice') || 'system');
    btns.forEach(function (b, i) {
      b.addEventListener('click', function () { choose(b.dataset.setTheme); });
      b.addEventListener('keydown', function (e) {
        var d = e.key === 'ArrowRight' || e.key === 'ArrowDown' ? 1 : e.key === 'ArrowLeft' || e.key === 'ArrowUp' ? -1 : 0;
        if (!d) return; e.preventDefault();
        var n = btns[(i + d + btns.length) % btns.length]; n.focus(); choose(n.dataset.setTheme);
      });
    });
    darkMQ.addEventListener('change', function () { if (!root.getAttribute('data-theme')) themeChanged(); });
    // a choice made in another tab of the site
    window.addEventListener('storage', function (e) {
      if (e.key !== 'brench-theme') return;
      var t = e.newValue === 'light' || e.newValue === 'dark' ? e.newValue : 'system';
      if (t !== root.getAttribute('data-theme-choice')) apply(t);
    });
  })();

  /* ---------------- reveal on scroll ---------------- */
  (function reveal() {
    var els = document.querySelectorAll('.reveal');
    if (reduced || !('IntersectionObserver' in window)) { els.forEach(function (e) { e.classList.add('in'); }); return; }
    els.forEach(function (el) {
      var sibs = el.parentElement ? Array.prototype.filter.call(el.parentElement.children, function (c) { return c.classList.contains('reveal'); }) : [];
      var idx = sibs.indexOf(el); if (idx > 0) el.style.transitionDelay = Math.min(idx, 5) * 60 + 'ms';
    });
    var io = new IntersectionObserver(function (entries) {
      entries.forEach(function (en) { if (en.isIntersecting) { en.target.classList.add('in'); io.unobserve(en.target); } });
    }, { rootMargin: '0px 0px -8% 0px', threshold: 0.08 });
    els.forEach(function (e) { io.observe(e); });
  })();

  /* ---------------- tabs (ARIA, arrow keys) ---------------- */
  document.querySelectorAll('[data-tabs]').forEach(function (wrap) {
    var tabs = Array.prototype.slice.call(wrap.querySelectorAll('[role=tab]'));
    var note = wrap.querySelector('.term-note');
    function select(t, focus) {
      tabs.forEach(function (x) {
        var on = x === t; x.setAttribute('aria-selected', String(on)); x.tabIndex = on ? 0 : -1;
        var p = document.getElementById(x.getAttribute('aria-controls')); if (p) p.hidden = !on;
        if (on && note && p && p.dataset.note) note.textContent = p.dataset.note;
      });
      if (focus) t.focus();
    }
    tabs.forEach(function (t, i) {
      t.addEventListener('click', function () { select(t); });
      t.addEventListener('keydown', function (e) {
        var n = null;
        if (e.key === 'ArrowRight') n = tabs[(i + 1) % tabs.length];
        else if (e.key === 'ArrowLeft') n = tabs[(i - 1 + tabs.length) % tabs.length];
        else if (e.key === 'Home') n = tabs[0]; else if (e.key === 'End') n = tabs[tabs.length - 1];
        if (n) { e.preventDefault(); select(n, true); }
      });
    });
    select(tabs.filter(function (t) { return t.getAttribute('aria-selected') === 'true'; })[0] || tabs[0]);
  });

  /* ---------------- terminal replay ---------------- */
  (function replay() {
    var pre = document.querySelector('.replay code'); if (!pre) return;
    var lines = pre.innerHTML.split('\n');
    pre.innerHTML = lines.map(function (l, i) { return '<span class="ln" style="transition-delay:' + (i * 45) + 'ms">' + l + '\n</span>'; }).join('');
    var box = pre.parentElement;
    if (reduced || !('IntersectionObserver' in window)) { box.classList.add('play'); return; }
    var io = new IntersectionObserver(function (en) { if (en[0].isIntersecting) { box.classList.add('play'); io.disconnect(); } }, { threshold: 0.3 });
    io.observe(box);
  })();

  /* ---------------- Benchy ---------------- */
  (function benchy() {
    var stage = document.getElementById('benchy-btn');
    var canvas = stage && stage.querySelector('.benchy-canvas');
    if (!canvas || !window.Benchy) return;
    stage.style.color = 'var(--benchy-ink)';
    var b = window.Benchy.create(canvas, stage);
    var pauseBtn = document.getElementById('benchy-pause');
    var soundBtn = document.getElementById('benchy-sound');
    var lap = document.getElementById('benchy-lap');
    var st = { tick: 0, sweep: 0, blink: false, sprint: 0, wave: 0 };
    var userPaused = reduced, visible = true, docVisible = !document.hidden, timer = null, hovering = false;
    var nextBlink = 30, elapsed = 0, sound = false, actx = null;
    // bezel: 60 ticks; ticks the sweep has passed light up, ticks passed while sprinting turn "late"
    var bezel = document.querySelector('.bezel'), ticks = [];
    if (bezel) {
      var NS = 'http://www.w3.org/2000/svg';
      for (var i = 0; i < 60; i++) {
        var a = i / 60 * Math.PI * 2, major = i % 5 === 0, r0 = major ? 91 : 94, r1 = 99;
        var l = document.createElementNS(NS, 'line');
        l.setAttribute('x1', (100 + Math.sin(a) * r0).toFixed(2)); l.setAttribute('y1', (100 - Math.cos(a) * r0).toFixed(2));
        l.setAttribute('x2', (100 + Math.sin(a) * r1).toFixed(2)); l.setAttribute('y2', (100 - Math.cos(a) * r1).toFixed(2));
        if (major) l.setAttribute('class', 'major');
        bezel.appendChild(l); ticks.push(l);
      }
    }
    var lastTick = -1;
    function paintBezel(fast) {
      if (!ticks.length) return;
      var idx = Math.floor(st.sweep * 60);
      if (idx < lastTick) ticks.forEach(function (t) { t.classList.remove('on', 'late'); });
      for (var k = lastTick + 1; k <= idx; k++) if (ticks[k]) ticks[k].classList.add(fast ? 'late' : 'on');
      lastTick = idx;
    }

    function fmt(ms) { var s = ms / 1000, m = Math.floor(s / 60); s = s - m * 60; return (m < 10 ? '0' : '') + m + ':' + (s < 10 ? '0' : '') + s.toFixed(1); }
    function beep(freq, dur, vol) {
      if (!sound) return;
      try {
        actx = actx || new (window.AudioContext || window.webkitAudioContext)();
        var o = actx.createOscillator(), g = actx.createGain();
        o.type = 'square'; o.frequency.value = freq; g.gain.value = vol || 0.025;
        g.gain.exponentialRampToValueAtTime(0.0001, actx.currentTime + dur);
        o.connect(g); g.connect(actx.destination); o.start(); o.stop(actx.currentTime + dur);
      } catch (e) {}
    }
    function frame() {
      st.tick++;
      var fast = st.sprint > 0;
      st.sweep = (st.sweep + (fast ? 4 : 1) / 60) % 1;
      elapsed += fast ? 500 : 125;
      st.blink = false;
      if (!fast && --nextBlink <= 0) { st.blink = true; nextBlink = 24 + Math.floor(Math.random() * 24); }
      if (fast) { st.sprint--; beep(2400, 0.02); } else if (st.tick % 8 === 0) beep(1800, 0.018, 0.018);
      st.wave = hovering ? 1 : 0;
      b.render(st); paintBezel(fast);
      lap.textContent = fmt(elapsed);
    }
    function running() { return !userPaused && visible && docVisible; }
    function sync() {
      if (running() && !timer) timer = setInterval(frame, 125);
      else if (!running() && timer) { clearInterval(timer); timer = null; }
    }
    pauseBtn.setAttribute('aria-pressed', String(userPaused));
    pauseBtn.setAttribute('aria-label', userPaused ? 'Play Benchy' : 'Pause Benchy');
    pauseBtn.addEventListener('click', function () {
      userPaused = !userPaused;
      pauseBtn.setAttribute('aria-pressed', String(userPaused));
      pauseBtn.setAttribute('aria-label', userPaused ? 'Play Benchy' : 'Pause Benchy');
      sync();
    });
    soundBtn.addEventListener('click', function () {
      sound = !sound;
      soundBtn.setAttribute('aria-pressed', String(sound));
      soundBtn.setAttribute('aria-label', sound ? "Turn Benchy's ticking off" : "Turn Benchy's ticking on");
      if (sound) beep(2000, 0.03);
    });
    stage.addEventListener('click', function () {
      st.sprint = 14; beep(2600, 0.04, 0.03);
      if (!running()) { // a still Benchy still reacts once
        frame();
      }
    });
    stage.addEventListener('pointerenter', function () { hovering = true; if (!running()) { st.wave = 1; b.render(st); } });
    stage.addEventListener('pointerleave', function () { hovering = false; if (!running()) { st.wave = 0; b.render(st); } });
    stage.addEventListener('focus', function () { if (!running()) b.render(st); });
    stage.addEventListener('blur', function () { if (!running()) b.render(st); });
    if ('IntersectionObserver' in window) new IntersectionObserver(function (en) { visible = en[0].isIntersecting; sync(); }).observe(stage);
    document.addEventListener('visibilitychange', function () { docVisible = !document.hidden; sync(); });
    reduceMQ.addEventListener('change', function (e) { if (e.matches && !userPaused) pauseBtn.click(); });
    onTheme(function () { b.render(st); });
    // hover/focus changes the ink: re-render on next frame so a paused Benchy also turns blue
    ['pointerenter', 'pointerleave', 'focus', 'blur'].forEach(function (ev) { stage.addEventListener(ev, function () { requestAnimationFrame(function () { b.render(st); }); }); });
    st.sweep = 7 / 60; b.render(st); paintBezel(false);
    sync();
  })();

  /* ---------------- seasonal packets (Dec / Jan) ---------------- */
  (function packets() {
    var c = document.querySelector('.packets'); if (!c) return;
    var m = new Date().getMonth();
    if (reduced || !(m === 11 || m === 0)) { c.remove(); return; }
    var hero = c.parentElement, ctx = c.getContext('2d'), W = 0, H = 0, dpr = 1, flakes = [], avoid = [], raf = 0, last = 0, on = true;
    var avoidEls = hero.querySelectorAll('.pixel-h1 .line, .lede, .cta-row, .eyebrow, .meta-line, .stage-wrap, .benchy-controls');
    function measure() {
      var r = hero.getBoundingClientRect(); dpr = Math.min(2, window.devicePixelRatio || 1);
      W = r.width; H = r.height; c.width = Math.round(W * dpr); c.height = Math.round(H * dpr);
      avoid = Array.prototype.map.call(avoidEls, function (e) { var b = e.getBoundingClientRect(); return { x: b.left - r.left, y: b.top - r.top, w: b.width, h: b.height }; });
    }
    function spawn(f, top) { f.x = Math.random() * W; f.y = top ? -4 : Math.random() * H; f.v = 14 + Math.random() * 26; f.s = Math.random() < .25 ? 3 : 2; f.ph = Math.random() * 6.28; f.a = .35 + Math.random() * .5; return f; }
    function edgeDist(x, y) {
      var d = 1e9;
      for (var i = 0; i < avoid.length; i++) { var a = avoid[i]; var dx = Math.max(a.x - x, 0, x - a.x - a.w), dy = Math.max(a.y - y, 0, y - a.y - a.h); d = Math.min(d, Math.hypot(dx, dy)); }
      return d;
    }
    function step(t) {
      raf = 0; if (!on) return;
      var dt = Math.min(0.05, (t - (last || t)) / 1000); last = t;
      ctx.setTransform(dpr, 0, 0, dpr, 0, 0); ctx.clearRect(0, 0, W, H);
      ctx.fillStyle = cssVar('--accent');
      for (var i = 0; i < flakes.length; i++) {
        var f = flakes[i]; f.y += f.v * dt; f.ph += dt * 1.2; var x = f.x + Math.sin(f.ph) * 6;
        if (f.y > H + 4) spawn(f, true);
        var d = edgeDist(x, f.y); var k = Math.max(0, Math.min(1, (d - 6) / 26));
        if (k <= 0) continue;
        ctx.globalAlpha = f.a * k; ctx.fillRect(Math.round(x), Math.round(f.y), f.s, f.s);
      }
      ctx.globalAlpha = 1;
      raf = requestAnimationFrame(step);
    }
    function start() { if (!raf && on) { last = 0; raf = requestAnimationFrame(step); } }
    measure();
    var n = Math.round(Math.min(46, W / 26)); for (var i = 0; i < n; i++) flakes.push(spawn({}, false));
    var rt; window.addEventListener('resize', function () { clearTimeout(rt); rt = setTimeout(measure, 120); });
    if (document.fonts && document.fonts.ready) document.fonts.ready.then(measure);
    if ('IntersectionObserver' in window) new IntersectionObserver(function (en) { on = en[0].isIntersecting && !document.hidden; if (on) start(); }).observe(hero);
    document.addEventListener('visibilitychange', function () { on = !document.hidden; if (on) start(); });
    start();
  })();

  /* ---------------- dithered dot fade inside the tail panel ---------------- */
  (function dotFade() {
    var c = document.querySelector('.dot-fade'); if (!c) return;
    var panel = c.parentElement, B = window.Benchy ? window.Benchy.BAYER : [0, 8, 2, 10, 12, 4, 14, 6, 3, 11, 1, 9, 15, 7, 13, 5];
    function draw() {
      var r = panel.getBoundingClientRect(), dpr = Math.min(2, window.devicePixelRatio || 1);
      c.width = Math.round(r.width * dpr); c.height = Math.round(r.height * dpr);
      var ctx = c.getContext('2d'); ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
      var P = 7, cols = Math.ceil(r.width / P), rows = Math.ceil(r.height / P);
      var col = isDark() ? '#4366B8' : '#7fa2f5';
      ctx.fillStyle = col;
      for (var y = 0; y < rows; y++) for (var x = 0; x < cols; x++) {
        var u = x / cols, v = y / rows;
        // bottom horizon shaped like a slow wave, plus a light top-left corner
        var dens = (v - .62) * 2.4 + .07 * Math.sin(u * 9.0) + .05 * Math.cos(u * 23 + 1.3);
        dens = Math.max(dens, (.22 - Math.hypot(u, v * 1.3)) * 3.2);
        if (dens * 16 > B[(y & 3) * 4 + (x & 3)] + .5) ctx.fillRect(x * P + 1, y * P + 1, 4, 4);
      }
    }
    draw();
    var rt; window.addEventListener('resize', function () { clearTimeout(rt); rt = setTimeout(draw, 120); });
    onTheme(draw);
  })();

  /* ---------------- dithered latency histogram ---------------- */
  (function histogram() {
    var data = window.BRENCH_HIST, c = document.querySelector('.hist-canvas');
    if (!data || !c) return;
    var B = window.Benchy ? window.Benchy.BAYER : [0, 8, 2, 10, 12, 4, 14, 6, 3, 11, 1, 9, 15, 7, 13, 5];
    var mode = 'both', prog = reduced ? 1 : 0, started = false, raf = 0;
    var N = data.axis.n, lo = Math.log10(data.axis.loMs), hi = Math.log10(data.axis.hiMs);
    function n(v) { return Number(v).toLocaleString('en-US'); }
    var runs = {
      closed: { d: data.closed, label: 'Closed loop · 10 connections', sub: n(data.closed.count) + ' requests · ' + n(data.closed.rps) + ' req/s', short: 'Closed loop', shortSub: '10 connections' },
      open: { d: data.open, label: 'Fixed rate · ' + n(data.open.rps) + ' req/s', sub: n(data.open.count) + ' requests · timed from the schedule', short: 'Fixed rate', shortSub: n(data.open.rps) + ' req/s' }
    };
    var maxShare = 0;
    ['closed', 'open'].forEach(function (k) { var t = runs[k].d.bins.reduce(function (a, b) { return a + b; }, 0); runs[k].total = t; runs[k].d.bins.forEach(function (v) { maxShare = Math.max(maxShare, v / t); }); });

    function xOf(ms, W) { return (Math.log10(ms) - lo) / (hi - lo) * W; }
    function fmtMs(v) { return v >= 100 ? Math.round(v) + ' ms' : v >= 10 ? v.toFixed(1) + ' ms' : v.toFixed(2) + ' ms'; }
    function ease(t) { return 1 - Math.pow(1 - t, 3); }

    function draw() {
      raf = 0;
      var r = c.getBoundingClientRect(); if (!r.width) return;
      var dpr = Math.min(2, window.devicePixelRatio || 1), W = r.width, H = r.height;
      c.width = Math.round(W * dpr); c.height = Math.round(H * dpr);
      var ctx = c.getContext('2d'); ctx.setTransform(dpr, 0, 0, dpr, 0, 0); ctx.clearRect(0, 0, W, H);
      var dark = isDark();
      var ink = cssVar('--ink'), muted = cssVar('--muted'), line = cssVar('--line');
      var body = dark ? '#3f63b8' : '#8fb0ff', tail = dark ? '#7ea6ff' : '#1d4ed8', p99c = dark ? '#9db9ff' : '#1e3a8a';
      var mono = '500 11px "Geist Mono", ui-monospace, monospace', monoS = '400 10.5px "Geist Mono", ui-monospace, monospace';
      var axisH = 26, P = 4;
      var keys = mode === 'both' ? ['closed', 'open'] : [mode];
      var narrow = W < 520;
      var gap = 22, bandH = (H - axisH - gap * (keys.length - 1)) / keys.length;

      keys.forEach(function (k, bi) {
        var R = runs[k], top = bi * (bandH + gap), base = top + bandH;
        var p99x = xOf(R.d.p99, W);
        // baseline
        ctx.fillStyle = line; ctx.fillRect(0, Math.round(base), W, 1);
        // tail zone hatch
        ctx.save(); ctx.beginPath(); ctx.rect(p99x, top + 30, W - p99x, bandH - 30); ctx.clip();
        ctx.strokeStyle = line; ctx.lineWidth = 1;
        for (var hx = -bandH; hx < W; hx += 7) { ctx.beginPath(); ctx.moveTo(hx, base); ctx.lineTo(hx + bandH, top); ctx.stroke(); }
        ctx.restore();
        // columns of dithered cells
        var cols = Math.floor(W / P), maxH = bandH - 40;
        for (var cx = 0; cx < cols; cx++) {
          var xc = cx * P, bin = Math.min(N - 1, Math.floor((xc + P / 2) / W * N));
          var share = R.d.bins[bin] / R.total; if (!share) continue;
          var hFull = Math.sqrt(share / maxShare) * maxH;
          var local = Math.max(0, Math.min(1, (prog * 1.5 - cx / cols * 0.5)));
          var h = hFull * ease(local); if (h < 1) continue;
          var cells = Math.max(1, Math.round(h / P));
          var inTail = xc >= p99x;
          ctx.fillStyle = inTail ? tail : body;
          for (var cy = 0; cy < cells; cy++) {
            var depth = cy / cells;                 // 0 at base, 1 at top
            var dens = 1 - depth * 0.5;            // denser near the base
            var bx = cx & 3, by = cy & 3;
            if (dens * 16 > B[by * 4 + bx] + .5) ctx.fillRect(xc, base - (cy + 1) * P + 1, P - 1, P - 1);
          }
        }
        // p99 marker
        ctx.save(); ctx.setLineDash([3, 3]); ctx.strokeStyle = p99c; ctx.lineWidth = 1;
        ctx.beginPath(); ctx.moveTo(Math.round(p99x) + .5, top + 22); ctx.lineTo(Math.round(p99x) + .5, base); ctx.stroke(); ctx.restore();
        var lab = 'p99 ' + fmtMs(R.d.p99);
        ctx.font = mono; var tw = ctx.measureText(lab).width + 12;
        var lx = Math.min(W - tw, Math.max(0, p99x - tw / 2));
        ctx.fillStyle = p99c; ctx.fillRect(lx, top + 6, tw, 18);
        ctx.fillStyle = dark ? '#0b0d14' : '#ffffff'; ctx.textBaseline = 'middle'; ctx.fillText(lab, lx + 6, top + 15.5);
        // band label
        ctx.textBaseline = 'alphabetic';
        var L1 = narrow ? R.short : R.label, L2 = narrow ? R.shortSub : R.sub;
        if (narrow || lx > 210 || p99x > W * .5) {
          ctx.font = '600 13px "Geist", ui-sans-serif, system-ui'; ctx.fillStyle = ink; ctx.fillText(L1, 0, top + 16);
          ctx.font = monoS; ctx.fillStyle = muted; ctx.fillText(L2, 0, top + 32);
        } else {
          ctx.font = '600 13px "Geist", ui-sans-serif, system-ui'; ctx.fillStyle = ink; ctx.textAlign = 'right'; ctx.fillText(R.label, W, top + 16);
          ctx.font = monoS; ctx.fillStyle = muted; ctx.fillText(R.sub, W, top + 32); ctx.textAlign = 'left';
        }
      });

      // CAD dimension between the two p99s
      if (mode === 'both' && prog > .6) {
        var a = xOf(runs.closed.d.p99, W), b = xOf(runs.open.d.p99, W), y = bandH + gap / 2 + .5;
        ctx.globalAlpha = Math.min(1, (prog - .6) / .3);
        ctx.strokeStyle = p99c; ctx.fillStyle = p99c; ctx.lineWidth = 1;
        ctx.beginPath(); ctx.moveTo(a, y); ctx.lineTo(b, y); ctx.moveTo(a, y - 4); ctx.lineTo(a, y + 4); ctx.moveTo(b, y - 4); ctx.lineTo(b, y + 4); ctx.stroke();
        var t = '×' + (runs.open.d.p99 / runs.closed.d.p99).toFixed(1) + (narrow ? '' : ' · same server');
        ctx.font = mono; var w = ctx.measureText(t).width + 10, mx = Math.min(W - w, Math.max(0, (a + b) / 2 - w / 2));
        ctx.fillStyle = cssVar('--paper'); ctx.fillRect(mx, y - 8, w, 16);
        ctx.fillStyle = p99c; ctx.textBaseline = 'middle'; ctx.fillText(t, mx + 5, y + .5); ctx.textBaseline = 'alphabetic';
        ctx.globalAlpha = 1;
      }

      // axis
      var ay = H - axisH + 4;
      ctx.font = monoS; ctx.fillStyle = muted; ctx.strokeStyle = line;
      [0.1, 1, 10, 100, 1000].forEach(function (v, i, arr) {
        var x = xOf(v, W); ctx.fillRect(Math.round(x), ay - 4, 1, 5);
        var s = v < 1 ? '0.1 ms' : v >= 1000 ? '1 s' : v + ' ms';
        var w = ctx.measureText(s).width;
        ctx.fillText(s, Math.max(0, Math.min(W - w, x - w / 2)), ay + 13);
      });
    }
    function animate() {
      if (reduced) { prog = 1; draw(); return; }
      var t0 = performance.now();
      (function tick(now) { prog = Math.min(1, (now - t0) / 1600); draw(); if (prog < 1) requestAnimationFrame(tick); })(t0);
    }
    function queue() { if (!raf) raf = requestAnimationFrame(draw); }
    // tabs
    var tabs = Array.prototype.slice.call(document.querySelectorAll('.hist-tabs [role=tab]'));
    var fig = document.getElementById('hist-fig');
    tabs.forEach(function (t, i) {
      t.tabIndex = t.getAttribute('aria-selected') === 'true' ? 0 : -1;
      t.addEventListener('click', function () { pick(t); });
      t.addEventListener('keydown', function (e) {
        var d = e.key === 'ArrowRight' ? 1 : e.key === 'ArrowLeft' ? -1 : 0; if (!d) return;
        e.preventDefault(); var n = tabs[(i + d + tabs.length) % tabs.length]; n.focus(); pick(n);
      });
    });
    function pick(t) {
      tabs.forEach(function (x) { var on = x === t; x.setAttribute('aria-selected', String(on)); x.tabIndex = on ? 0 : -1; });
      fig.setAttribute('aria-labelledby', t.id);
      mode = t.dataset.show; if (started) animate();
    }
    var rt; window.addEventListener('resize', function () { clearTimeout(rt); rt = setTimeout(queue, 80); });
    onTheme(queue);
    if (document.fonts && document.fonts.ready) document.fonts.ready.then(queue);
    if (reduced || !('IntersectionObserver' in window)) { started = true; prog = 1; draw(); return; }
    var io = new IntersectionObserver(function (en) { if (en[0].isIntersecting) { started = true; setTimeout(animate, 350); io.disconnect(); } }, { threshold: 0.35 });
    io.observe(c);
    draw();
  })();

  /* ---------------- footer runner on the wordmark ---------------- */
  (function runner() {
    var c = document.querySelector('.runner'), wrap = document.querySelector('.wordmark-wrap');
    if (!c || !wrap || !window.Benchy) return;
    var letters = Array.prototype.slice.call(wrap.querySelectorAll('.wordmark span'));
    var x = 0, dir = 1, frame = 0, on = false, last = 0, raf = 0, rgb = [16, 22, 50];
    function color() { rgb = window.Benchy.parseColor(getComputedStyle(c.parentElement.querySelector('.wordmark')).color); window.Benchy.drawRunner(c, frame, rgb); }
    function place() {
      // feet on the x-height line: measure the top of an "n" in the real font
      var wm = wrap.querySelector('.wordmark'), n = wm.children[3], cs = getComputedStyle(wm);
      var m = document.createElement('canvas').getContext('2d');
      m.font = cs.fontSize + ' ' + cs.fontFamily; m.textBaseline = 'alphabetic';
      var asc = m.measureText('n').actualBoundingBoxAscent;
      var probe = document.createElement('span'); probe.style.cssText = 'display:inline-block;width:0;height:0;vertical-align:baseline';
      n.appendChild(probe); var baseY = probe.getBoundingClientRect().top - wrap.getBoundingClientRect().top; probe.remove();
      c.style.top = Math.round(baseY - asc - c.offsetHeight + 2) + 'px';
    }
    function bumpUnder(px) {
      var wr = wrap.getBoundingClientRect();
      letters.forEach(function (l) {
        var b = l.getBoundingClientRect(), mid = b.left - wr.left + b.width / 2;
        if (Math.abs(mid - px) < 6 && !l.classList.contains('bump')) { l.classList.add('bump'); setTimeout(function () { l.classList.remove('bump'); }, 220); }
      });
    }
    function step(t) {
      raf = 0; if (!on) return;
      var dt = Math.min(.05, (t - (last || t)) / 1000); last = t;
      var max = wrap.clientWidth - c.offsetWidth;
      x += dir * 70 * dt;
      if (x > max) { x = max; dir = -1; } else if (x < 0) { x = 0; dir = 1; }
      var f = Math.floor(t / 140) % 2; if (f !== frame) { frame = f; window.Benchy.drawRunner(c, frame, rgb); }
      c.style.transform = 'translateX(' + Math.round(x) + 'px)' + (dir < 0 ? ' scaleX(-1)' : '');
      bumpUnder(x + c.offsetWidth / 2);
      raf = requestAnimationFrame(step);
    }
    color(); place();
    if (document.fonts && document.fonts.ready) document.fonts.ready.then(place);
    window.addEventListener('resize', place);
    onTheme(color);
    if (reduced) { x = 0; c.style.transform = 'translateX(' + Math.round(wrap.clientWidth * .8) + 'px)'; return; }
    var seen = false; // on screen; it runs only while seen and the tab is visible
    if ('IntersectionObserver' in window) new IntersectionObserver(function (en) { seen = en[0].isIntersecting; on = seen && !document.hidden; if (on && !raf) { last = 0; raf = requestAnimationFrame(step); } }).observe(wrap);
    document.addEventListener('visibilitychange', function () {
      on = !document.hidden && seen;
      if (on && !raf) { last = 0; raf = requestAnimationFrame(step); }
    });
  })();
})();
