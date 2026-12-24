/* brench example report gallery.
 * Renders schema-v2 reports (docs/report-schema.md) from data/<id>.json, client-side,
 * with inline SVG charts. No dependencies. Every number shown is read from the JSON;
 * nothing is recomputed except display formatting. Missing sections are skipped. */
(function () {
  'use strict';

  var cache = {};
  var charts = [];

  /* ---------- helpers ---------- */
  function isNum(v) { return typeof v === 'number' && isFinite(v); }
  function esc(s) {
    return String(s == null ? '' : s).replace(/[&<>"']/g, function (c) {
      return { '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c];
    });
  }
  var nf0 = new Intl.NumberFormat('en-US', { maximumFractionDigits: 0 });
  function fmtInt(v) { return isNum(v) ? nf0.format(Math.round(v)) : '—'; }
  function fmtMs(v) {
    if (!isNum(v)) return '—';
    if (v === 0) return '0';
    var a = Math.abs(v);
    if (a >= 1000) return nf0.format(v);
    if (a >= 100) return v.toFixed(0);
    if (a >= 10) return v.toFixed(1);
    return v.toFixed(2);
  }
  function fmtRate(v) {
    if (!isNum(v)) return '—';
    if (v === 0) return '0';
    if (Math.abs(v) >= 1000) return nf0.format(v);
    if (Math.abs(v) >= 100) return v.toFixed(0);
    return v.toFixed(1);
  }
  function fmtPct(v, d) {
    if (!isNum(v)) return '—';
    if (v === 100 || v === 0) return v.toFixed(0) + '%';
    return v.toFixed(d == null ? 2 : d) + '%';
  }
  function statusClass(code) {
    code = Number(code);
    if (code === 0) return 'net';
    if (code >= 500) return '5xx';
    if (code >= 400) return '4xx';
    return 'ok';
  }
  var STATUS_VAR = { ok: '--d-ok', '4xx': '--d-4xx', '5xx': '--d-5xx', net: '--d-net' };
  var STATUS_NAMES = { 200: 'OK', 201: 'Created', 204: 'No Content', 301: 'Moved', 302: 'Found', 304: 'Not Modified', 400: 'Bad Request', 401: 'Unauthorized', 403: 'Forbidden', 404: 'Not Found', 408: 'Request Timeout', 429: 'Too Many Requests', 500: 'Internal Server Error', 502: 'Bad Gateway', 503: 'Service Unavailable', 504: 'Gateway Timeout' };

  var HINT = {
    p50: 'Half of all requests were faster than this. The typical experience.',
    p90: '9 in 10 requests were faster than this.',
    p95: '95 in 100 requests were faster than this.',
    p99: '1 in 100 requests was slower than this. At scale, that is a lot of people.',
    p999: '1 in 1,000 requests was slower than this. Needs at least 1,000 requests to mean much.',
    max: 'The single slowest request. Exact, not sampled.',
    dns: 'Looking up the host name. Only for new connections.',
    connect: 'Opening the TCP connection. Only for new connections.',
    tls: 'The TLS handshake. Only for new HTTPS connections.',
    ttfb: 'From the request being sent to the first byte back: mostly the server thinking.',
    transfer: 'From the first byte to the last: downloading the body.'
  };

  function load(id) {
    if (!cache[id]) {
      cache[id] = fetch('data/' + encodeURIComponent(id) + '.json').then(function (r) {
        if (!r.ok) throw new Error('HTTP ' + r.status);
        return r.json();
      });
    }
    return cache[id];
  }

  function view(d) {
    var test = d.test || {};
    var cfg = test.config || {};
    var lat = d.latency || {};
    var m = d.metrics || {};
    var om = d.omission || null;
    var executor = cfg.executor || (om && om.executor) || (cfg.requestsPerSecond > 0 ? 'constant-rate' : 'closed');
    var dropped = om && isNum(om.droppedIterations) ? om.droppedIterations : m.droppedIterations;
    return {
      d: d, cfg: cfg, lat: lat, svc: d.serviceTime || null, om: om, executor: executor,
      corrected: !!(om && om.corrected),
      total: isNum(lat.count) ? lat.count : m.totalRequests,
      dropped: dropped,
      intervals: Array.isArray(d.intervals) ? d.intervals : [],
      dur: d.durationSec
    };
  }

  /* ---------- charts (inline SVG, redrawn at the container's width) ---------- */
  function niceMax(v) {
    if (!(v > 0)) return 1;
    var p = Math.pow(10, Math.floor(Math.log10(v)));
    var steps = [1, 1.2, 1.5, 2, 2.5, 3, 4, 5, 6, 8, 10];
    for (var i = 0; i < steps.length; i++) if (steps[i] * p >= v) return steps[i] * p;
    return 10 * p;
  }
  function attachChart(el, draw) {
    var c = { el: el, draw: draw };
    charts.push(c);
    paint(c);
  }
  function paint(c) {
    var w = Math.max(240, Math.floor(c.el.clientWidth || 320));
    c.el.innerHTML = c.draw(w);
  }
  var rt;
  window.addEventListener('resize', function () {
    clearTimeout(rt);
    rt = setTimeout(function () {
      charts = charts.filter(function (c) { return document.body.contains(c.el); });
      charts.forEach(paint);
    }, 120);
  });

  // Per-second chart. series: [{key, color, kind:'bar'|'line', width, dash}]; one y axis.
  function timeChart(rows, series, o) {
    return function (w) {
      var h = o.h || 150, padL = 44, padR = 10, padT = 10, padB = 24;
      var iw = w - padL - padR, ih = h - padT - padB;
      var n = rows.length;
      if (!n) return '<p class="chart-empty">No per-second data in this report.</p>';
      var xMax = o.xMax || n;
      var yMax = o.yMax || niceMax(Math.max.apply(null, rows.map(function (r) {
        return Math.max.apply(null, series.map(function (s) { return isNum(r[s.key]) ? r[s.key] : 0; }).concat(o.target || 0));
      })));
      var slot = iw / xMax;
      var x = function (t) { return padL + (t - 0.5) * slot; };
      var y = function (v) { return padT + ih - (Math.min(v, yMax) / yMax) * ih; };
      var out = '<svg class="chart" width="' + w + '" height="' + h + '" viewBox="0 0 ' + w + ' ' + h + '" role="img" aria-label="' + esc(o.label) + '">';
      for (var g = 0; g <= 4; g++) {
        var gv = yMax * g / 4, gy = y(gv);
        out += '<line x1="' + padL + '" x2="' + (w - padR) + '" y1="' + gy.toFixed(1) + '" y2="' + gy.toFixed(1) + '" class="grid"/>';
        out += '<text x="' + (padL - 6) + '" y="' + (gy + 4).toFixed(1) + '" text-anchor="end" class="ax">' + esc(o.yFmt(gv)) + '</text>';
      }
      var every = Math.max(1, Math.ceil(xMax / Math.max(2, Math.floor(iw / 44))));
      for (var t = 1; t <= xMax; t++) {
        if (t % every) continue;
        out += '<text x="' + x(t).toFixed(1) + '" y="' + (h - 6) + '" text-anchor="middle" class="ax">' + t + 's</text>';
      }
      series.forEach(function (s) {
        if (s.kind === 'bar') {
          var bw = Math.max(2, slot * 0.62);
          rows.forEach(function (r) {
            var v = r[s.key];
            if (!isNum(v) || v <= 0) return;
            var yy = y(v);
            out += '<rect x="' + (x(r.t) - bw / 2).toFixed(1) + '" y="' + yy.toFixed(1) + '" width="' + bw.toFixed(1) + '" height="' + (padT + ih - yy).toFixed(1) + '" rx="1.5" style="fill:var(' + s.color + ')" opacity="' + (s.opacity || 0.85) + '"><title>' + esc(r.t + 's: ' + s.fmt(v)) + '</title></rect>';
          });
        } else {
          var pts = rows.filter(function (r) { return isNum(r[s.key]); }).map(function (r) { return x(r.t).toFixed(1) + ',' + y(r[s.key]).toFixed(1); });
          if (!pts.length) return;
          out += '<polyline points="' + pts.join(' ') + '" fill="none" style="stroke:var(' + s.color + ')" stroke-width="' + (s.width || 1.5) + '"' + (s.dash ? ' stroke-dasharray="' + s.dash + '"' : '') + ' stroke-linejoin="round" stroke-linecap="round"/>';
          rows.forEach(function (r) {
            if (!isNum(r[s.key])) return;
            out += '<circle cx="' + x(r.t).toFixed(1) + '" cy="' + y(r[s.key]).toFixed(1) + '" r="' + (s.dot || 2.25) + '" style="fill:var(' + s.color + ')"><title>' + esc(r.t + 's: ' + s.fmt(r[s.key])) + '</title></circle>';
          });
        }
      });
      if (o.target) {
        var ty = y(o.target).toFixed(1);
        out += '<line x1="' + padL + '" x2="' + (w - padR) + '" y1="' + ty + '" y2="' + ty + '" class="target"/>';
      }
      return out + '</svg>';
    };
  }

  function histChart(buckets, label) {
    var first = -1, last = -1;
    buckets.forEach(function (b, i) { if (b.count > 0) { if (first < 0) first = i; last = i; } });
    if (first < 0) return null;
    var bs = buckets.slice(first, last + 1);
    var cMax = Math.max.apply(null, bs.map(function (b) { return b.count; }));
    return function (w) {
      var h = 150, padL = 44, padR = 10, padT = 10, padB = 24, iw = w - padL - padR, ih = h - padT - padB;
      var bw = iw / bs.length;
      var scale = function (c) { return c > 0 ? Math.log10(c + 1) / Math.log10(cMax + 1) : 0; };
      var out = '<svg class="chart" width="' + w + '" height="' + h + '" viewBox="0 0 ' + w + ' ' + h + '" role="img" aria-label="' + esc(label) + '">';
      [1, 10, 100, 1000, 10000, 100000].forEach(function (c) {
        if (c > cMax) return;
        var gy = padT + ih - scale(c) * ih;
        out += '<line x1="' + padL + '" x2="' + (w - padR) + '" y1="' + gy.toFixed(1) + '" y2="' + gy.toFixed(1) + '" class="grid"/>';
        out += '<text x="' + (padL - 6) + '" y="' + (gy + 4).toFixed(1) + '" text-anchor="end" class="ax">' + fmtInt(c) + '</text>';
      });
      bs.forEach(function (b, i) {
        if (!(b.count > 0)) return;
        var bh = scale(b.count) * ih;
        out += '<rect x="' + (padL + i * bw + 0.5).toFixed(1) + '" y="' + (padT + ih - bh).toFixed(1) + '" width="' + Math.max(1, bw - 1).toFixed(1) + '" height="' + bh.toFixed(1) + '" style="fill:var(--accent)" opacity="0.85"><title>' + esc('≤ ' + fmtMs(b.leMs) + ' ms: ' + fmtInt(b.count) + ' requests') + '</title></rect>';
      });
      var ticks = Math.max(2, Math.floor(iw / 70));
      for (var k = 0; k < ticks; k++) {
        var idx = Math.round(k * (bs.length - 1) / (ticks - 1));
        out += '<text x="' + (padL + (idx + 0.5) * bw).toFixed(1) + '" y="' + (h - 6) + '" text-anchor="middle" class="ax">' + esc(fmtMs(bs[idx].leMs)) + '</text>';
      }
      return out + '</svg>';
    };
  }

  function scatterChart(samples, dur, yMax, label) {
    return function (w) {
      var h = 170, padL = 44, padR = 10, padT = 10, padB = 24, iw = w - padL - padR, ih = h - padT - padB;
      var xm = dur || Math.max.apply(null, samples.map(function (s) { return s.t; })) || 1;
      var ym = yMax || niceMax(Math.max.apply(null, samples.map(function (s) { return s.latencyMs || 0; })));
      var paths = { ok: '', '4xx': '', '5xx': '', net: '' };
      samples.forEach(function (s) {
        if (!isNum(s.t) || !isNum(s.latencyMs)) return;
        var px = padL + Math.min(1, s.t / xm) * iw, py = padT + ih - Math.min(1, s.latencyMs / ym) * ih;
        paths[statusClass(s.status)] += 'M' + px.toFixed(1) + ' ' + py.toFixed(1) + 'h0';
      });
      var out = '<svg class="chart" width="' + w + '" height="' + h + '" viewBox="0 0 ' + w + ' ' + h + '" role="img" aria-label="' + esc(label) + '">';
      for (var g = 0; g <= 4; g++) {
        var gy = padT + ih - ih * g / 4;
        out += '<line x1="' + padL + '" x2="' + (w - padR) + '" y1="' + gy.toFixed(1) + '" y2="' + gy.toFixed(1) + '" class="grid"/>';
        out += '<text x="' + (padL - 6) + '" y="' + (gy + 4).toFixed(1) + '" text-anchor="end" class="ax">' + fmtMs(ym * g / 4) + '</text>';
      }
      var every = Math.max(1, Math.ceil(xm / Math.max(2, Math.floor(iw / 44))));
      for (var t = 0; t <= xm; t += every) {
        out += '<text x="' + (padL + t / xm * iw).toFixed(1) + '" y="' + (h - 6) + '" text-anchor="middle" class="ax">' + t + 's</text>';
      }
      Object.keys(paths).forEach(function (k) {
        if (paths[k]) out += '<path d="' + paths[k] + '" style="stroke:var(' + STATUS_VAR[k] + ')" stroke-width="2.6" stroke-linecap="round" opacity="0.55"/>';
      });
      return out + '</svg>';
    };
  }

  function chartBox(id, title, legend, hint) {
    return '<div class="chart-box"><div class="chart-head"><span class="label">' + esc(title) + '</span>' + (legend || '') + '</div>' +
      '<div class="chart-slot" id="' + id + '"></div>' + (hint ? '<p class="hint">' + hint + '</p>' : '') + '</div>';
  }
  function legend(items) {
    return '<span class="legend">' + items.map(function (it) {
      return '<span><i class="' + (it[2] || '') + '" style="' + (it[2] === 'dash' ? 'border-top-color' : 'background') + ':var(' + it[1] + ')"></i>' + esc(it[0]) + '</span>';
    }).join('') + '</span>';
  }

  /* ---------- report sections ---------- */
  function readout(label, value, unit, hint, cls) {
    return '<div class="readout ' + (cls || '') + '"><span class="label">' + esc(label) + '</span>' +
      '<span class="val num">' + esc(value) + (unit ? '<small>' + esc(unit) + '</small>' : '') + '</span>' +
      (hint ? '<span class="hint">' + hint + '</span>' : '') + '</div>';
  }

  function headline(v) {
    var d = v.d, out = '<div class="readouts">';
    out += readout('Throughput', fmtRate(d.throughput), 'req/s', isNum(d.targetRps) && d.targetRps > 0 ? 'Target ' + esc(fmtRate(d.targetRps)) + ' req/s. Requests that finished per second.' : 'Requests that finished per second, over the measured window.');
    out += readout('Requests', fmtInt(v.total), '', 'In ' + esc(isNum(v.dur) ? v.dur + ' s' : '—') + ' measured' + (d.warmupSec ? ', after ' + esc(d.warmupSec) + ' s of warmup that is not counted.' : '. No warmup.'));
    out += readout('Success', fmtPct(d.successRate), '', 'Share of requests that got a 2xx or 3xx response.', d.successRate < 100 ? 'is-bad' : '');
    out += readout('p99', fmtMs(v.lat.p99), 'ms', v.corrected ? 'From when each request was due on the schedule.' : 'Service time: from when each request was actually sent.');
    out += readout('Dropped', fmtInt(v.dropped), '', v.executor === 'constant-rate' ? 'Requests the schedule wanted while max in-flight was full. Counted, never hidden.' : 'Closed loop never drops: it just sends less.');
    return out + '</div>';
  }

  function assertionsBlock(d) {
    var a = d.assertions;
    if (!a) return '';
    if (a.passed) return '<p class="callout g-pass"><strong>Assertions passed.</strong> brench exited with code 0.</p>';
    return '<div class="callout warn"><p><strong>Assertions failed.</strong> brench exited with code 1, which fails a CI job.</p><ul>' +
      (a.failures || []).map(function (f) { return '<li><code>' + esc(f) + '</code></li>'; }).join('') + '</ul></div>';
  }

  function percentiles(v) {
    var L = v.lat, S = v.svc;
    var rows = [['p50', 'p50'], ['p90', 'p90'], ['p95', 'p95'], ['p99', 'p99'], ['p99.9', 'p999'], ['max', 'max']];
    var thin = isNum(v.total) && v.total < 1000;
    var body = rows.map(function (r) {
      var k = r[1];
      return '<tr' + (k === 'p99' ? ' class="hl"' : '') + '><th scope="row">' + r[0] + '</th>' +
        '<td class="r num">' + (isNum(L[k]) ? esc(fmtMs(L[k])) : '<span class="muted">not recorded</span>') + '</td>' +
        (S ? '<td class="r num muted-num">' + esc(fmtMs(S[k])) + '</td>' : '') +
        '<td class="hint">' + (k === 'p999' && thin ? 'Only ' + fmtInt(v.total) + ' requests: p99.9 is close to the max and not reliable.' : HINT[k]) + '</td></tr>';
    }).join('');
    return '<section class="r-sec"><h3>Latency percentiles</h3>' +
      '<p class="hint">' + (v.corrected ? 'Measured from when each request was due on the schedule, so waiting in line counts. Service time is from actually sending to the full response.' : 'Measured from when each request was actually sent (service time).') + ' From every request, via an HDR histogram. Milliseconds.</p>' +
      '<div class="table-wrap"><table class="pct' + (S ? ' svc' : '') + '"><thead><tr><th scope="col">Percentile</th><th scope="col" class="r">' + (v.corrected ? 'From schedule' : 'Latency') + '</th>' + (S ? '<th scope="col" class="r">Service time</th>' : '') + '<th scope="col">Meaning</th></tr></thead><tbody>' + body + '</tbody></table></div>' +
      '<p class="hint">avg <span class="num">' + esc(fmtMs(L.avg)) + ' ms</span>' + (isNum(L.stdDev) ? ' · std dev <span class="num">' + esc(fmtMs(L.stdDev)) + ' ms</span>' : '') + ' · min <span class="num">' + esc(fmtMs(L.min)) + ' ms</span>. The mean hides slow requests, so read the percentiles.</p></section>';
  }

  function omission(v) {
    var o = v.om;
    if (!o) return '';
    if (o.corrected) {
      var svc = o.serviceP99Ms, usr = o.correctedP99Ms, hidden = isNum(o.hiddenP99Ms) ? o.hiddenP99Ms : null;
      var scale = Math.max(svc || 0, usr || 0, 0.001) * 1.04;
      var wd = function (x) { return Math.max(0.5, (x / scale) * 100).toFixed(2) + '%'; };
      return '<section class="r-sec co"><h3>Coordinated-omission check</h3>' +
        '<p class="hint">p99 measured two ways. Service time runs from send to response; from-schedule also includes any wait before the request could be sent. A closed-loop tool samples slow stretches less often and usually reports lower than both.</p>' +
        '<div class="co-bars" role="img" aria-label="' + esc('Service time p99 ' + fmtMs(svc) + ' ms, from schedule p99 ' + fmtMs(usr) + ' ms') + '">' +
        '<span class="co-l">Service time p99 <b class="num">' + esc(fmtMs(svc)) + ' ms</b></span><div class="co-track"><i style="width:' + wd(svc) + '"></i></div>' +
        '<span class="co-l">From schedule p99 <b class="num">' + esc(fmtMs(usr)) + ' ms</b></span><div class="co-track"><i class="u" style="width:' + wd(usr) + '"></i></div></div>' +
        (o.verdict ? '<p class="verdict">' + esc(o.verdict) + '</p>' : '') +
        '<dl class="facts">' +
        '<div><dt>Gap at p99</dt><dd class="num">' + esc(fmtMs(hidden)) + ' ms</dd></div>' +
        '<div><dt>Longest wait past its slot</dt><dd class="num">' + esc(fmtMs(o.maxQueueDelayMs)) + ' ms</dd></div>' +
        '<div><dt>Late starts</dt><dd class="num">' + esc(fmtPct(o.lateStartsPct)) + '</dd></div>' +
        '<div><dt>Dropped</dt><dd class="num">' + esc(fmtInt(o.droppedIterations)) + '</dd></div></dl></section>';
    }
    return '<section class="r-sec co"><h3>Queueing is not visible in this run</h3>' +
      '<p>This run used the closed-loop (concurrency) model. Each connection waits for its reply before sending again, so when the target slows down, brench slows down with it and never records the wait a real user would have had.</p>' +
      (o.verdict ? '<p class="verdict">' + esc(o.verdict) + '</p>' : '') + '</section>';
  }

  function perSecond(v, pfx, yMaxLat) {
    if (!v.intervals.length) return '';
    var target = isNum(v.d.targetRps) && v.d.targetRps > 0 ? v.d.targetRps : 0;
    var anyFail = v.intervals.some(function (r) { return r.failed > 0; });
    var anyDrop = v.intervals.some(function (r) { return r.dropped > 0; });
    return '<section class="r-sec"><h3>Second by second</h3><p class="hint">One point per second of the measured window, for that second only. Not a running average.</p><div class="chart-grid">' +
      chartBox(pfx + '-rps', 'Requests per second', legend([['achieved', '--accent']].concat(target ? [['target', '--d-target', 'dash']] : []).concat(anyFail ? [['failed', '--d-5xx']] : []))) +
      chartBox(pfx + '-lat', 'Latency per second, ms', legend([['p50', '--d-p50'], ['p95', '--d-p95'], ['p99', '--d-p99'], ['max', '--d-max', 'dash']])) +
      '</div>' + (anyDrop ? '<p class="hint">Some seconds dropped requests: see the intervals in the JSON.</p>' : '') + '</section>';
  }
  function mountPerSecond(v, pfx, yMaxLat) {
    var rpsEl = document.getElementById(pfx + '-rps'), latEl = document.getElementById(pfx + '-lat');
    if (!rpsEl || !latEl) return;
    var target = isNum(v.d.targetRps) && v.d.targetRps > 0 ? v.d.targetRps : 0;
    var rs = [{ key: 'rps', color: '--accent', kind: 'bar', opacity: 0.7, fmt: function (x) { return fmtRate(x) + ' req/s'; } }];
    if (v.intervals.some(function (r) { return r.failed > 0; })) rs.push({ key: 'failed', color: '--d-5xx', kind: 'bar', opacity: 0.95, fmt: function (x) { return fmtInt(x) + ' failed'; } });
    attachChart(rpsEl, timeChart(v.intervals, rs, { xMax: v.dur, target: target, yFmt: function (x) { return x % 1 ? fmtRate(x) : fmtInt(x); }, label: 'Requests per second, each second of the run' }));
    var msf = function (x) { return fmtMs(x) + ' ms'; };
    attachChart(latEl, timeChart(v.intervals, [
      { key: 'p50Ms', color: '--d-p50', fmt: msf, width: 1.25, dot: 1.75 },
      { key: 'p95Ms', color: '--d-p95', fmt: msf, width: 1.25, dot: 1.75 },
      { key: 'p99Ms', color: '--d-p99', fmt: msf, width: 2 },
      { key: 'maxMs', color: '--d-max', fmt: msf, width: 1, dash: '3 3', dot: 1.5 }
    ], { xMax: v.dur, yMax: yMaxLat, yFmt: fmtMs, label: 'Latency percentiles per second in milliseconds' }));
  }

  function distribution(v, pfx) {
    var hasH = Array.isArray(v.d.histogram) && v.d.histogram.some(function (b) { return b.count > 0; });
    var hasS = Array.isArray(v.d.samples) && v.d.samples.length > 0;
    if (!hasH && !hasS) return '';
    return '<section class="r-sec"><h3>Distribution</h3><div class="chart-grid">' +
      (hasH ? chartBox(pfx + '-hist', 'Histogram, ms (count on a log scale)', '', 'How many requests took each amount of time. A long tail to the right is where users suffer.') : '') +
      (hasS ? chartBox(pfx + '-scat', 'Each request: when it was due, how long it took', legend([['2xx/3xx', '--d-ok'], ['4xx', '--d-4xx'], ['5xx', '--d-5xx'], ['no response', '--d-net']].filter(function (it) {
        return v.d.samples.some(function (s) { return STATUS_VAR[statusClass(s.status)] === it[1]; });
      })), 'Up to 5,000 requests picked at random by brench. x: seconds into the run; y: latency in ms.') : '') +
      '</div></section>';
  }
  function mountDistribution(v, pfx, yMax) {
    var h = document.getElementById(pfx + '-hist');
    if (h) { var hc = histChart(v.d.histogram, 'Latency histogram'); if (hc) attachChart(h, hc); }
    var s = document.getElementById(pfx + '-scat');
    if (s) attachChart(s, scatterChart(v.d.samples, v.dur, yMax, 'Scatter of sampled requests: start time against latency'));
  }

  function phases(v) {
    var p = v.d.phases;
    if (!p) return '';
    var rows = [['dns', 'DNS'], ['connect', 'Connect'], ['tls', 'TLS'], ['ttfb', 'Waiting (TTFB)'], ['transfer', 'Download']].map(function (r) {
      var s = p[r[0]] || {};
      var none = !isNum(s.count) && !s.p99;
      return '<tr><th scope="row">' + r[1] + '</th><td class="r num">' + (none ? '<span class="muted">—</span>' : esc(fmtMs(s.p50))) + '</td><td class="r num">' + (none ? '<span class="muted">—</span>' : esc(fmtMs(s.p99))) + '</td><td class="r num">' + esc(isNum(s.count) ? fmtInt(s.count) : '0') + '</td><td class="hint">' + HINT[r[0]] + '</td></tr>';
    }).join('');
    return '<section class="r-sec"><h3>Where the time went</h3><p class="hint">Timings per phase of a request, in ms. ' +
      esc(fmtInt(p.newConns)) + ' new connections; ' + esc(fmtPct(p.connReusePct, 1)) + ' of requests reused one and skipped DNS, connect and TLS.</p>' +
      '<div class="table-wrap"><table><thead><tr><th scope="col">Phase</th><th scope="col" class="r">p50</th><th scope="col" class="r">p99</th><th scope="col" class="r">Requests</th><th scope="col">Meaning</th></tr></thead><tbody>' + rows + '</tbody></table></div></section>';
  }

  function steps(v) {
    var st = v.d.steps;
    if (!Array.isArray(st) || !st.length) return '';
    var mode = (v.cfg.scenario && v.cfg.scenario.mode) || 'weighted';
    var rows = st.map(function (s, i) {
      var L = s.latency || {};
      var codes = Object.keys(s.statusCodes || {}).map(function (c) { return (Number(c) === 0 ? 'no response' : c) + ' ×' + fmtInt(s.statusCodes[c]); }).join(', ');
      return '<tr><th scope="row"><span class="muted num">' + (i + 1) + '</span> ' + esc(s.name) + '</th><td class="r num">' + esc(fmtInt(s.requests)) + '</td><td class="r num' + (s.failed ? ' bad' : '') + '">' + esc(fmtInt(s.failed)) + '</td><td class="r num">' + esc(fmtMs(L.p50)) + '</td><td class="r num"><b>' + esc(fmtMs(L.p99)) + '</b></td><td class="r num">' + esc(fmtMs(L.max)) + '</td><td class="mono small">' + esc(codes) + '</td></tr>';
    }).join('');
    return '<section class="r-sec"><h3>Per step</h3><p class="hint">' + (mode === 'sequence' ? 'Sequence mode: every iteration ran these steps in order.' : 'Weighted mode: each request picked one step by weight.') + ' Latency in ms.</p>' +
      '<div class="table-wrap"><table><thead><tr><th scope="col">Step</th><th scope="col" class="r">Requests</th><th scope="col" class="r">Failed</th><th scope="col" class="r">p50</th><th scope="col" class="r">p99</th><th scope="col" class="r">max</th><th scope="col">Status codes</th></tr></thead><tbody>' + rows + '</tbody></table></div></section>';
  }

  function statuses(v) {
    var sc = v.d.statusCodes || {}, er = v.d.errors || {};
    var codes = Object.keys(sc).sort(function (a, b) { return sc[b] - sc[a]; });
    if (!codes.length && !Object.keys(er).length) return '';
    var total = codes.reduce(function (a, c) { return a + sc[c]; }, 0) || 1;
    var rows = codes.map(function (c) {
      var n = Number(c);
      return '<tr><th scope="row"><span class="dot" style="background:var(' + STATUS_VAR[statusClass(n)] + ')"></span><span class="num">' + (n === 0 ? 'no response' : esc(c)) + '</span></th><td>' + (n === 0 ? 'Network error, see right' : esc(STATUS_NAMES[n] || '')) + '</td><td class="r num">' + esc(fmtInt(sc[c])) + '</td><td class="r num">' + esc(fmtPct(sc[c] / total * 100)) + '</td></tr>';
    }).join('');
    var ek = Object.keys(er).sort(function (a, b) { return er[b] - er[a]; });
    var erows = ek.length ? ek.map(function (k) {
      return '<tr><td class="mono small">' + esc(k) + '</td><td class="r num">' + esc(fmtInt(er[k])) + '</td></tr>';
    }).join('') : '<tr><td colspan="2" class="muted">No network errors.</td></tr>';
    return '<section class="r-sec"><h3>Responses</h3><div class="chart-grid">' +
      '<div><p class="label">Status codes</p><div class="table-wrap"><table><thead><tr><th scope="col">Code</th><th scope="col">Meaning</th><th scope="col" class="r">Count</th><th scope="col" class="r">Share</th></tr></thead><tbody>' + rows + '</tbody></table></div></div>' +
      '<div><p class="label">Network errors (no HTTP response at all)</p><div class="table-wrap"><table><thead><tr><th scope="col">Error</th><th scope="col" class="r">Count</th></tr></thead><tbody>' + erows + '</tbody></table></div></div>' +
      '</div></section>';
  }

  function envLine(d) {
    var e = d.environment;
    if (!e) return '';
    return [e.brenchVersion && 'brench ' + e.brenchVersion, e.goVersion, e.os && e.arch && e.os + '/' + e.arch, isNum(e.cpus) && e.cpus + ' CPUs', isNum(e.gomaxprocs) && 'GOMAXPROCS ' + e.gomaxprocs].filter(Boolean).join(' · ');
  }

  function configLine(v) {
    var c = v.cfg, parts = [];
    parts.push(v.executor === 'constant-rate' ? 'fixed rate ' + fmtRate(c.requestsPerSecond) + ' req/s' + (c.maxInFlight ? ', max in flight ' + fmtInt(c.maxInFlight) : '') : 'closed loop, ' + fmtInt(c.workers) + ' connections');
    if (c.durationSeconds) parts.push(c.durationSeconds + ' s');
    if (c.warmupSeconds) parts.push('warmup ' + c.warmupSeconds + ' s');
    if (c.rampUpSeconds) parts.push('ramp ' + c.rampUpSeconds + ' s');
    if (c.scenario) parts.push((c.scenario.mode || 'weighted') + ' scenario, ' + ((c.scenario.steps || []).length) + ' steps');
    else if (c.url) parts.push((c.method || 'GET') + ' ' + c.url);
    return parts.join(' · ');
  }

  /* ---------- full report ---------- */
  var reportEl = document.getElementById('report');
  var openId = null;

  function openReport(id, focus) {
    if (!reportEl) return;
    openId = id;
    reportEl.hidden = false;
    reportEl.innerHTML = '<p class="hint">Loading ' + esc(id) + '.json…</p>';
    document.querySelectorAll('[data-open]').forEach(function (b) {
      var on = b.getAttribute('data-open') === id;
      b.setAttribute('aria-expanded', String(on));
      b.textContent = on ? 'Showing below' : 'Open report';
    });
    load(id).then(function (d) {
      if (openId !== id) return;
      var v = view(d), name = v.cfg.name || id;
      var card = document.getElementById('ex-' + id);
      var title = card ? card.querySelector('h3').textContent : name;
      reportEl.innerHTML =
        '<div class="r-head"><div><p class="eyebrow">Report · ' + esc(name) + '.json</p><h2>' + esc(title) + '</h2>' +
        '<p class="hint">' + esc(configLine(v)) + '</p></div>' +
        '<div class="r-actions"><a class="btn btn-sm" href="data/' + esc(id) + '.json" download>Download JSON</a><a class="btn btn-sm" href="#ex-' + esc(id) + '">Back to card</a><button class="btn btn-sm" type="button" data-close>Close</button></div></div>' +
        headline(v) + assertionsBlock(d) + omission(v) + percentiles(v) + perSecond(v, 'rp') + distribution(v, 'rp') + steps(v) + statuses(v) + phases(v) +
        (envLine(d) ? '<p class="hint env">Recorded by ' + esc(envLine(d)) + '. Schema version ' + esc(d.schemaVersion || 1) + '.</p>' : '');
      mountPerSecond(v, 'rp');
      mountDistribution(v, 'rp');
      if (focus) { reportEl.focus({ preventScroll: true }); reportEl.scrollIntoView({ behavior: 'smooth', block: 'start' }); }
    }).catch(function (err) {
      reportEl.innerHTML = '<p class="callout warn">Could not load data/' + esc(id) + '.json (' + esc(err.message) + '). <a href="data/' + esc(id) + '.json">Open the file directly</a>.</p>';
    });
  }
  function closeReport() {
    openId = null;
    reportEl.hidden = true;
    reportEl.innerHTML = '';
    document.querySelectorAll('[data-open]').forEach(function (b) { b.setAttribute('aria-expanded', 'false'); b.textContent = 'Open report'; });
    if (location.hash.indexOf('#report-') === 0) history.replaceState(null, '', location.pathname + location.search);
  }

  document.addEventListener('click', function (e) {
    var b = e.target.closest && e.target.closest('[data-open]');
    if (b) {
      var id = b.getAttribute('data-open');
      history.replaceState(null, '', '#report-' + id);
      openReport(id, true);
      return;
    }
    var c = e.target.closest && e.target.closest('[data-close]');
    if (c) {
      var back = openId;
      closeReport();
      var card = back && document.getElementById('ex-' + back);
      if (card) { card.scrollIntoView({ block: 'center' }); var btn = card.querySelector('[data-open]'); if (btn) btn.focus(); }
    }
  });

  /* ---------- the closed vs open pair ---------- */
  function renderPair() {
    var grid = document.querySelector('[data-pair]');
    if (!grid) return;
    var ids = grid.getAttribute('data-pair').split(' ');
    Promise.all(ids.map(load)).then(function (ds) {
      var vs = ds.map(view);
      // Shared y scales so the two sides compare at a glance.
      var latMax = niceMax(Math.max.apply(null, vs.map(function (v) { return Math.max.apply(null, v.intervals.map(function (r) { return r.p99Ms || 0; }).concat(0)); })));
      var scatMax = niceMax(Math.max.apply(null, vs.map(function (v) { return v.lat.max || 0; })));
      ids.forEach(function (id, i) {
        var v = vs[i], col = grid.querySelector('[data-id="' + id + '"] .pair-body');
        if (!col) return;
        var L = v.lat;
        col.innerHTML = '<dl class="pair-nums">' +
          ['p50', 'p90', 'p99', 'p999', 'max'].map(function (k) {
            return '<div' + (k === 'p99' ? ' class="hl"' : '') + '><dt>' + (k === 'p999' ? 'p99.9' : k) + '</dt><dd class="num">' + esc(fmtMs(L[k])) + ' <small>ms</small></dd></div>';
          }).join('') +
          '<div><dt>req/s</dt><dd class="num">' + esc(fmtRate(v.d.throughput)) + '</dd></div>' +
          '<div><dt>requests</dt><dd class="num">' + esc(fmtInt(v.total)) + '</dd></div></dl>' +
          chartBox('pair-' + id + '-p99', 'p99 in each second, ms', '', '') +
          chartBox('pair-' + id + '-scat', 'Sampled requests, latency in ms', '', '') +
          '<div class="pair-actions"><button class="btn btn-sm" type="button" data-open="' + esc(id) + '" aria-controls="report">Open report</button><a class="btn btn-sm" href="data/' + esc(id) + '.json" download>Download JSON</a></div>';
        attachChart(document.getElementById('pair-' + id + '-p99'), timeChart(v.intervals, [
          { key: 'p99Ms', color: '--d-p99', width: 2, fmt: function (x) { return 'p99 ' + fmtMs(x) + ' ms'; } }
        ], { xMax: v.dur, yMax: latMax, yFmt: fmtMs, h: 130, label: id + ': p99 latency in each second, shared scale with the other run' }));
        if (Array.isArray(v.d.samples) && v.d.samples.length) {
          attachChart(document.getElementById('pair-' + id + '-scat'), scatterChart(v.d.samples, v.dur, scatMax, id + ': sampled requests, start time against latency'));
        }
      });
    }).catch(function () {
      grid.querySelectorAll('.pair-body').forEach(function (b) { b.innerHTML = '<p class="hint">Could not load the reports. Download them from the cards below.</p>'; });
    });
  }

  function renderEnv() {
    var el = document.getElementById('g-env');
    if (!el) return;
    load('closed-fast').then(function (d) {
      var line = envLine(d);
      if (line) el.textContent = 'Recorded by ' + line + '. Each report carries its own environment block; it never includes hostnames or IP addresses.';
    }).catch(function () {});
  }

  renderPair();
  renderEnv();
  function fromHash() {
    var m = /^#report-([a-z0-9-]+)$/.exec(location.hash);
    if (m && m[1] !== openId && document.getElementById('ex-' + m[1])) openReport(m[1], true);
  }
  window.addEventListener('hashchange', fromHash);
  fromHash();
})();
