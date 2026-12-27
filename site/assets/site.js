/* brench site: theme toggle, copy buttons, focusable scrolling code, mobile nav.
 * No dependencies. Loaded with `defer` on every page. */
(function () {
  'use strict';
  var root = document.documentElement;
  root.classList.add('js');

  var ICON_SUN = '<svg viewBox="0 0 24 24" aria-hidden="true"><g fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round"><circle cx="12" cy="12" r="4"/><path d="M12 2.5v2M12 19.5v2M2.5 12h2M19.5 12h2M5.3 5.3l1.4 1.4M17.3 17.3l1.4 1.4M5.3 18.7l1.4-1.4M17.3 6.7l1.4-1.4"/></g></svg>';
  var ICON_MOON = '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M20 14.5A8 8 0 1 1 9.5 4a6.5 6.5 0 0 0 10.5 10.5z" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linejoin="round"/></svg>';
  var ICON_MENU = '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M4 7h16M4 12h16M4 17h16" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round"/></svg>';
  var ICON_CLOSE = '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M6 6l12 12M18 6L6 18" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round"/></svg>';

  /* ---------- theme ---------- */
  var mq = window.matchMedia ? window.matchMedia('(prefers-color-scheme: dark)') : null;
  function currentTheme() {
    var t = root.dataset.theme;
    if (t === 'dark' || t === 'light') return t;
    return mq && mq.matches ? 'dark' : 'light';
  }
  function paintToggles() {
    var t = currentTheme();
    var next = t === 'dark' ? 'light' : 'dark';
    document.querySelectorAll('[data-theme-toggle]').forEach(function (b) {
      b.innerHTML = t === 'dark' ? ICON_SUN : ICON_MOON;
      b.setAttribute('aria-label', 'Switch to ' + next + ' theme');
      b.title = 'Switch to ' + next + ' theme';
    });
    var meta = document.querySelector('meta[name="theme-color"]:not([media])');
    if (meta) meta.content = getComputedStyle(root).getPropertyValue('--bg').trim() || meta.content;
  }
  document.addEventListener('click', function (e) {
    var b = e.target.closest && e.target.closest('[data-theme-toggle]');
    if (!b) return;
    var next = currentTheme() === 'dark' ? 'light' : 'dark';
    root.dataset.theme = next;
    try { localStorage.setItem('brench-theme', next); } catch (err) { /* storage blocked */ }
    paintToggles();
    document.dispatchEvent(new CustomEvent('brench:theme', { detail: { theme: next } }));
  });
  if (mq && mq.addEventListener) mq.addEventListener('change', function () {
    paintToggles();
    document.dispatchEvent(new CustomEvent('brench:theme', { detail: { theme: currentTheme() } }));
  });
  paintToggles();

  /* ---------- mobile nav ---------- */
  var header = document.querySelector('.site-header');
  var nav = header && header.querySelector('.site-nav');
  if (header && nav) {
    if (!nav.id) nav.id = 'site-nav';
    var tog = document.createElement('button');
    tog.type = 'button';
    tog.className = 'nav-toggle';
    tog.setAttribute('aria-controls', nav.id);
    tog.setAttribute('aria-expanded', 'false');
    tog.setAttribute('aria-label', 'Open menu');
    tog.innerHTML = ICON_MENU;
    nav.parentNode.insertBefore(tog, nav);
    var setOpen = function (open) {
      if (open) header.setAttribute('data-nav-open', ''); else header.removeAttribute('data-nav-open');
      tog.setAttribute('aria-expanded', String(open));
      tog.setAttribute('aria-label', open ? 'Close menu' : 'Open menu');
      tog.innerHTML = open ? ICON_CLOSE : ICON_MENU;
    };
    tog.addEventListener('click', function () { setOpen(!header.hasAttribute('data-nav-open')); });
    document.addEventListener('keydown', function (e) {
      if (e.key === 'Escape' && header.hasAttribute('data-nav-open')) { setOpen(false); tog.focus(); }
    });
    nav.addEventListener('click', function (e) { if (e.target.closest('a')) setOpen(false); });
  }

  /* ---------- copy buttons ---------- */
  function copyText(text) {
    if (navigator.clipboard && window.isSecureContext) return navigator.clipboard.writeText(text);
    return new Promise(function (resolve, reject) {
      var ta = document.createElement('textarea');
      ta.value = text; ta.setAttribute('readonly', ''); ta.style.position = 'fixed'; ta.style.opacity = '0';
      document.body.appendChild(ta); ta.select();
      try { document.execCommand('copy') ? resolve() : reject(new Error('copy failed')); } catch (err) { reject(err); }
      document.body.removeChild(ta);
    });
  }
  function codeText(code) {
    // Leave out prompt markers and comments marked up with .p / .prompt so the copied text runs as-is.
    var clone = code.cloneNode(true);
    clone.querySelectorAll('.p, .prompt').forEach(function (n) { n.remove(); });
    return clone.textContent.replace(/\n+$/, '');
  }
  var liveRegion;
  function announce(msg) {
    if (!liveRegion) {
      liveRegion = document.createElement('div');
      liveRegion.className = 'sr-only';
      liveRegion.setAttribute('aria-live', 'polite');
      document.body.appendChild(liveRegion);
    }
    liveRegion.textContent = '';
    setTimeout(function () { liveRegion.textContent = msg; }, 30);
  }
  // One behaviour for every copy button on the site: the label says "Copied ✓"
  // (or how to copy by hand), a live region tells screen readers, and the
  // width is locked so the swap does not move anything.
  function wireCopy(btn, getText, selectNode) {
    var label = btn.textContent, timer;
    btn.addEventListener('click', function () {
      var text = getText();
      if (!text) return;
      if (!btn.dataset.state) btn.style.minWidth = btn.offsetWidth + 'px';
      copyText(text).then(function () {
        btn.textContent = 'Copied ✓'; btn.dataset.state = 'copied';
        announce('Copied to the clipboard');
      }, function () {
        btn.textContent = 'Press Ctrl+C'; btn.dataset.state = 'error';
        var node = selectNode && selectNode();
        if (node) { var r = document.createRange(); r.selectNodeContents(node); var sel = window.getSelection(); sel.removeAllRanges(); sel.addRange(r); }
        announce('Copy failed. ' + (node ? 'The code is selected: press Ctrl+C.' : 'Select the text and press Ctrl+C.'));
      });
      clearTimeout(timer);
      timer = setTimeout(function () { btn.textContent = label; delete btn.dataset.state; btn.style.minWidth = ''; }, 1500);
    });
  }

  // Buttons written into the page: data-copy="text", or data-copy-from="prev"
  // for the code block just before the button.
  document.querySelectorAll('button.copy[data-copy], button.copy[data-copy-from]').forEach(function (btn) {
    function source() {
      if (btn.dataset.copyFrom !== 'prev') return null;
      var prev = btn.previousElementSibling;
      return prev && (prev.querySelector('code') || prev);
    }
    wireCopy(btn, function () {
      if (btn.dataset.copy) return btn.dataset.copy;
      var n = source();
      return n ? codeText(n) : '';
    }, source);
  });

  // Every other code block gets a button, unless it has one or opts out.
  document.querySelectorAll('pre > code').forEach(function (code) {
    var pre = code.parentNode;
    if (pre.hasAttribute('data-no-copy') || (pre.parentNode.querySelector && pre.parentNode.querySelector(':scope > .copy-btn, :scope > button.copy'))) return;
    var btn = document.createElement('button');
    btn.type = 'button';
    btn.className = 'copy-btn';
    btn.textContent = 'Copy';
    btn.setAttribute('aria-label', 'Copy code to clipboard');
    wireCopy(btn, function () { return codeText(code); }, function () { return code; });
    // Put the button in a wrapper so it stays put when the block scrolls sideways.
    var wrap = pre.parentNode;
    if (!wrap.classList || !wrap.classList.contains('code-wrap')) {
      wrap = document.createElement('div');
      wrap.className = 'code-wrap';
      pre.parentNode.insertBefore(wrap, pre);
      wrap.appendChild(pre);
    }
    wrap.appendChild(btn);
  });

  /* ---------- scrolling code blocks take keyboard focus ---------- */
  // A block that scrolls sideways must be reachable with the keyboard, so it
  // can be scrolled with the arrow keys; one that fits stays out of the tab order.
  var scrollers = document.querySelectorAll('pre, .code-chip > code');
  function markScrollers() {
    scrollers.forEach(function (el) {
      if (el.dataset.focusable === 'always') return;
      var scrolls = el.scrollWidth > el.clientWidth + 1;
      if (scrolls && !el.hasAttribute('tabindex')) { el.setAttribute('tabindex', '0'); el.dataset.focusable = 'auto'; }
      else if (!scrolls && el.dataset.focusable === 'auto') { el.removeAttribute('tabindex'); delete el.dataset.focusable; }
    });
  }
  scrollers.forEach(function (el) { if (el.hasAttribute('tabindex') && !el.dataset.focusable) el.dataset.focusable = 'always'; });
  markScrollers();
  var resizeTimer;
  window.addEventListener('resize', function () { clearTimeout(resizeTimer); resizeTimer = setTimeout(markScrollers, 150); });
  if (document.fonts && document.fonts.ready) document.fonts.ready.then(markScrollers);
  // tabs show hidden blocks: check again after a click or key
  ['click', 'keyup'].forEach(function (ev) { document.addEventListener(ev, function () { requestAnimationFrame(markScrollers); }); });
})();
