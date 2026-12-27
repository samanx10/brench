/* Benchy: an original 1-bit stopwatch character.
   Each frame is drawn as a soft greyscale scene on a 96x96 offscreen canvas,
   then reduced to ink/paper with a 4x4 Bayer threshold. An edge mask keeps the
   outline solid. The result is shown at 4x with image-rendering: pixelated. */
(function () {
  'use strict';
  var BAYER = [0, 8, 2, 10, 12, 4, 14, 6, 3, 11, 1, 9, 15, 7, 13, 5];
  var S = 96;

  function grey(v, a) { var c = Math.round(v * 255); return 'rgba(' + c + ',' + c + ',' + c + ',' + (a == null ? 1 : a) + ')'; }

  /* state: { tick, sweep (0..1), blink (bool), sprint (0..1), wave (0..1) } */
  function scene(ctx, st) {
    ctx.clearRect(0, 0, S, S);
    var bob = (st.sprint > 0 ? (st.tick % 2) : (Math.floor(st.tick / 4) % 2)) ;
    var cx = 48, cy = 50 + bob, r = 27;
    var step = st.sprint > 0 ? st.tick % 2 : Math.floor(st.tick / 4) % 2;

    // speed lines when sprinting
    if (st.sprint > 0) {
      ctx.strokeStyle = grey(.15); ctx.lineWidth = 1.6; ctx.lineCap = 'round';
      for (var k = 0; k < 3; k++) {
        var y = cy - 8 + k * 9, off = (st.tick * 3 + k * 5) % 8;
        ctx.beginPath(); ctx.moveTo(6 + off, y); ctx.lineTo(14 + off, y); ctx.stroke();
      }
    }

    // legs + feet
    ctx.strokeStyle = grey(.1); ctx.lineWidth = 3; ctx.lineCap = 'round';
    var lUp = step ? 3 : 0, rUp = step ? 0 : 3;
    ctx.beginPath(); ctx.moveTo(40, cy + r - 3); ctx.lineTo(39, 85 - lUp); ctx.stroke();
    ctx.beginPath(); ctx.moveTo(56, cy + r - 3); ctx.lineTo(57, 85 - rUp); ctx.stroke();
    ctx.fillStyle = grey(.08);
    ctx.beginPath(); ctx.ellipse(36.5, 86 - lUp, 5.5, 3.4, 0, 0, Math.PI * 2); ctx.fill();
    ctx.beginPath(); ctx.ellipse(59.5, 86 - rUp, 5.5, 3.4, 0, 0, Math.PI * 2); ctx.fill();

    // arms (wave on hover, pump when sprinting)
    ctx.lineWidth = 3.2;
    var la = st.sprint > 0 ? (step ? -0.5 : 0.4) : 0.5;
    var ra = st.wave > 0 ? -1.05 + Math.sin(st.tick * 1.6) * 0.4 : (st.sprint > 0 ? (step ? 0.4 : -0.5) : 0.5);
    function arm(sx, sy, ang, dir) {
      var len = 12, ex = sx + dir * Math.cos(ang) * len, ey = sy + Math.sin(ang) * len;
      ctx.beginPath(); ctx.moveTo(sx, sy); ctx.lineTo(ex, ey); ctx.stroke();
      ctx.beginPath(); ctx.arc(ex, ey, 3, 0, Math.PI * 2); ctx.fillStyle = grey(.05); ctx.fill();
    }
    arm(cx - r + 2, cy + 6, la, -1);
    arm(cx + r - 2, cy + 6, ra, 1);

    // crown: loop, stem, cap
    ctx.strokeStyle = grey(.1); ctx.lineWidth = 2.2;
    ctx.beginPath(); ctx.arc(48, 12 + bob, 4.2, 0, Math.PI * 2); ctx.stroke();
    ctx.fillStyle = grey(.18);
    ctx.fillRect(45, 16 + bob, 6, 4);
    var press = st.sprint > 0 && st.tick % 4 < 2 ? 1 : 0;
    ctx.fillStyle = grey(.3);
    ctx.fillRect(43, 19 + bob + press, 10, 3);
    // side pusher at 2 o'clock
    ctx.save(); ctx.translate(cx, cy); ctx.rotate(Math.PI / 4);
    ctx.fillStyle = grey(.04); ctx.fillRect(-3, -r - 5, 6, 5);
    ctx.restore();

    // body: shaded case
    var g = ctx.createRadialGradient(cx - 9, cy - 11, 4, cx, cy, r + 2);
    g.addColorStop(0, grey(.86)); g.addColorStop(.7, grey(.8)); g.addColorStop(1, grey(.62));
    ctx.fillStyle = g; ctx.beginPath(); ctx.arc(cx, cy, r, 0, Math.PI * 2); ctx.fill();
    ctx.strokeStyle = grey(0); ctx.lineWidth = 3; ctx.beginPath(); ctx.arc(cx, cy, r - 1.3, 0, Math.PI * 2); ctx.stroke();
    // dial face (lighter)
    ctx.fillStyle = grey(.985); ctx.beginPath(); ctx.arc(cx, cy, r - 5, 0, Math.PI * 2); ctx.fill();
    ctx.strokeStyle = grey(.2); ctx.lineWidth = 1.2; ctx.beginPath(); ctx.arc(cx, cy, r - 5, 0, Math.PI * 2); ctx.stroke();

    // ticks
    for (var i = 0; i < 12; i++) {
      var a = i / 12 * Math.PI * 2, big = i % 3 === 0;
      var r1 = r - 6, r0 = big ? r - 10 : r - 8;
      ctx.strokeStyle = grey(big ? .08 : .35); ctx.lineWidth = big ? 1.6 : 1;
      ctx.beginPath(); ctx.moveTo(cx + Math.sin(a) * r0, cy - Math.cos(a) * r0); ctx.lineTo(cx + Math.sin(a) * r1, cy - Math.cos(a) * r1); ctx.stroke();
    }

    // sweep hand: long, mid-grey so it dithers into a dotted hand behind the face
    // (kept below the mouth: pivot low, short hand, never crosses the eyes)
    var px = cx, py = cy + 12, ha = st.sweep * Math.PI * 2;
    ctx.strokeStyle = grey(.3); ctx.lineWidth = 1.6; ctx.lineCap = 'round';
    ctx.beginPath(); ctx.moveTo(px, py); ctx.lineTo(px + Math.sin(ha) * 8, py - Math.cos(ha) * 8); ctx.stroke();
    ctx.fillStyle = grey(0); ctx.beginPath(); ctx.arc(px, py, 1.7, 0, Math.PI * 2); ctx.fill();

    // eyes
    ctx.fillStyle = grey(0);
    var ey = cy - 5;
    if (st.sprint > 0) { // determined: ^ ^
      ctx.strokeStyle = grey(0); ctx.lineWidth = 2;
      [[40, ey], [56, ey]].forEach(function (p) {
        ctx.beginPath(); ctx.moveTo(p[0] - 3.5, p[1] + 2); ctx.lineTo(p[0], p[1] - 2); ctx.lineTo(p[0] + 3.5, p[1] + 2); ctx.stroke();
      });
    } else if (st.blink) {
      ctx.fillRect(37, ey, 7, 2); ctx.fillRect(53, ey, 7, 2);
    } else {
      ctx.beginPath(); ctx.ellipse(40.5, ey, 3.1, 4.1, 0, 0, Math.PI * 2); ctx.fill();
      ctx.beginPath(); ctx.ellipse(56.5, ey, 3.1, 4.1, 0, 0, Math.PI * 2); ctx.fill();
      ctx.fillStyle = grey(1); ctx.fillRect(41, ey - 3, 1.6, 1.6); ctx.fillRect(57, ey - 3, 1.6, 1.6);
    }
    // cheeks (light grey, dithers into a few dots)
    ctx.fillStyle = grey(.78, .9);
    ctx.beginPath(); ctx.ellipse(33.5, ey + 5, 3, 1.8, 0, 0, Math.PI * 2); ctx.fill();
    ctx.beginPath(); ctx.ellipse(63.5, ey + 5, 3, 1.8, 0, 0, Math.PI * 2); ctx.fill();
    // mouth
    ctx.strokeStyle = grey(0); ctx.lineWidth = 1.5;
    ctx.beginPath();
    if (st.sprint > 0) { ctx.ellipse(48.5, ey + 6.5, 2.2, 1.6, 0, 0, Math.PI * 2); }
    else { ctx.arc(48.5, ey + 4.5, 3, .2 * Math.PI, .8 * Math.PI); }
    ctx.stroke();

  }

  /* greyscale RGBA -> 1-bit ink pixels, written into out (ImageData) with color rgb */
  function dither(src, out, rgb) {
    var d = src.data, o = out.data, w = S, h = S;
    for (var y = 0; y < h; y++) {
      for (var x = 0; x < w; x++) {
        var i = (y * w + x) * 4, a = d[i + 3] / 255;
        var ink = false;
        if (a > 0.04) {
          var lum = (0.299 * d[i] + 0.587 * d[i + 1] + 0.114 * d[i + 2]) / 255;
          var lp = a * lum + (1 - a);              // premultiplied onto paper
          var t = (BAYER[(y & 3) * 4 + (x & 3)] + 0.5) / 16;
          ink = lp < t;
          if (!ink && a > 0.5) {                    // solid outline: opaque pixel next to transparent one
            var n = [x > 0 ? d[i - 1] : 0, x < w - 1 ? d[i + 7] : 0, y > 0 ? d[i - w * 4 + 3] : 0, y < h - 1 ? d[i + w * 4 + 3] : 0];
            if (n[0] < 128 || n[1] < 128 || n[2] < 128 || n[3] < 128) ink = true;
          }
        }
        o[i] = rgb[0]; o[i + 1] = rgb[1]; o[i + 2] = rgb[2]; o[i + 3] = ink ? 255 : 0;
      }
    }
  }

  function parseColor(str) {
    var m = /rgba?\(([^)]+)\)/.exec(str);
    if (m) { var p = m[1].split(/[ ,]+/).map(parseFloat); return [p[0] | 0, p[1] | 0, p[2] | 0]; }
    if (str[0] === '#') { var h = str.slice(1); if (h.length === 3) h = h.replace(/./g, '$&$&'); return [parseInt(h.slice(0, 2), 16), parseInt(h.slice(2, 4), 16), parseInt(h.slice(4, 6), 16)]; }
    return [16, 22, 50];
  }

  function create(canvas, inkSource) {
    var off = document.createElement('canvas'); off.width = S; off.height = S;
    var octx = off.getContext('2d', { willReadFrequently: true });
    var ctx = canvas.getContext('2d');
    var out = ctx.createImageData(S, S);
    var probe = inkSource;
    function render(st) {
      scene(octx, st);
      var rgb = parseColor(getComputedStyle(probe).getPropertyValue('color'));
      dither(octx.getImageData(0, 0, S, S), out, rgb);
      ctx.putImageData(out, 0, 0);
    }
    return { render: render };
  }

  /* Tiny 14x16 runner for the footer: two hand-drawn walk frames. */
  var RUN = [
    [
      '.....####.....',
      '.....#..#.....',
      '.....####.....',
      '....######....',
      '..##..#...##..',
      '.#..........#.',
      '#...#....#...#',
      '#...#....#...#',
      '#............#',
      '#.....#......#',
      '.#.....##...#.',
      '..##......##..',
      '....######....',
      '....#....#....',
      '...#......#...',
      '..##......##..'
    ],
    [
      '.....####.....',
      '.....#..#.....',
      '.....####.....',
      '....######....',
      '..##..#...##..',
      '.#..........#.',
      '#...#....#...#',
      '#...#....#...#',
      '#............#',
      '#......#.....#',
      '.#.....##...#.',
      '..##......##..',
      '....######....',
      '.....#..#.....',
      '.....#..#.....',
      '....##..##....'
    ]
  ];
  function drawRunner(canvas, frame, rgb) {
    var c = canvas.getContext('2d'), rows = RUN[frame % 2];
    c.clearRect(0, 0, 14, 16);
    c.fillStyle = 'rgb(' + rgb.join(',') + ')';
    for (var y = 0; y < 16; y++) for (var x = 0; x < 14; x++) if (rows[y][x] === '#') c.fillRect(x, y, 1, 1);
  }

  window.Benchy = { create: create, drawRunner: drawRunner, parseColor: parseColor, BAYER: BAYER };
})();
