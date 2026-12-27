/* brench docs search. A header button (and / or Ctrl+K) opens a dialog that
 * searches search.json, an index sitegen writes from the docs. The index is
 * fetched from this site the first time search opens; matching runs in the
 * browser and nothing is sent anywhere. No dependencies. */
(function () {
  'use strict';
  var script = document.currentScript;
  var root = (script && script.getAttribute('data-root')) || '';
  // The button goes in the site header, or where a page marks data-search-mount (the landing page).
  var headerWrap = document.querySelector('[data-search-mount]') || document.querySelector('.site-header .wrap');
  if (!headerWrap || !window.HTMLDialogElement) return;

  var ICON = '<svg viewBox="0 0 24 24" aria-hidden="true"><g fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round"><circle cx="10.5" cy="10.5" r="6.5"/><path d="M15.5 15.5L21 21"/></g></svg>';
  var isMac = /Mac|iPhone|iPad/.test(navigator.platform || navigator.userAgent);

  /* ---------- button ---------- */
  var btn = document.createElement('button');
  btn.type = 'button';
  btn.className = 'search-btn';
  btn.setAttribute('aria-haspopup', 'dialog');
  btn.setAttribute('aria-keyshortcuts', 'Slash Control+K Meta+K');
  btn.innerHTML = ICON + '<span class="search-btn-label">Search docs</span><kbd>/</kbd>';
  btn.setAttribute('aria-label', 'Search docs');
  var anchor = headerWrap.querySelector('[data-search-before], .theme-toggle');
  headerWrap.insertBefore(btn, anchor || null);

  /* ---------- dialog ---------- */
  var dlg = document.createElement('dialog');
  dlg.className = 'search-dialog';
  dlg.setAttribute('aria-label', 'Search the docs');
  dlg.innerHTML =
    '<div class="search-field">' + ICON +
    '<input type="search" id="search-q" role="combobox" aria-expanded="true" aria-controls="search-list" aria-autocomplete="list" ' +
    'autocomplete="off" spellcheck="false" placeholder="Search docs: a flag, a word, a question" aria-label="Search the docs">' +
    '<button type="button" class="search-close" aria-label="Close search">Esc</button></div>' +
    '<p class="search-status" role="status" aria-live="polite"></p>' +
    '<ul class="search-results" id="search-list" role="listbox" aria-label="Results"></ul>' +
    '<div class="search-foot"><span><kbd>↑</kbd> <kbd>↓</kbd> to move</span><span><kbd>Enter</kbd> to open</span><span><kbd>Esc</kbd> to close</span><span>Search runs in your browser.</span></div>';
  document.body.appendChild(dlg);
  var input = dlg.querySelector('input');
  var list = dlg.querySelector('.search-results');
  var status = dlg.querySelector('.search-status');
  dlg.querySelector('.search-close').addEventListener('click', function () { dlg.close(); });
  dlg.addEventListener('click', function (e) { if (e.target === dlg) dlg.close(); }); // backdrop
  dlg.addEventListener('close', function () { btn.focus(); });

  var index = null, loading = null, failed = false;
  function load() {
    if (index || loading) return loading;
    failed = false;
    loading = fetch(root + 'search.json', { credentials: 'same-origin' })
      .then(function (r) { if (!r.ok) throw new Error(r.status); return r.json(); })
      .then(function (data) { index = prepare(data); loading = null; })
      .catch(function () { failed = true; loading = null; });
    return loading;
  }
  btn.addEventListener('pointerenter', load, { once: true });

  function open() {
    if (dlg.open) { input.select(); return; }
    dlg.showModal();
    input.select();
    var p = load();
    if (p) { setStatus('Loading the search index…'); p.then(update); }
    update();
  }
  btn.addEventListener('click', open);

  document.addEventListener('keydown', function (e) {
    var t = e.target;
    var typing = t && (t.isContentEditable || /^(INPUT|TEXTAREA|SELECT)$/.test(t.tagName));
    if ((e.key === 'k' || e.key === 'K') && (e.ctrlKey || e.metaKey) && !e.altKey) {
      e.preventDefault(); open();
    } else if (e.key === '/' && !typing && !e.ctrlKey && !e.metaKey && !e.altKey) {
      e.preventDefault(); open();
    }
  });
  var hint = document.querySelector('[data-search-hint]');
  if (hint) hint.hidden = false;

  /* ---------- index and matching ---------- */
  function norm(s) { return (s || '').toLowerCase(); }
  function prepare(data) {
    var docs = [];
    data.forEach(function (p) {
      docs.push({ page: p, id: '', title: p.t, text: p.l || '', kw: '', isPage: true });
      (p.s || []).forEach(function (s) {
        docs.push({ page: p, id: s[0], title: s[1], text: s[2], kw: s[3], isPage: false });
      });
    });
    docs.forEach(function (d) {
      d.nTitle = norm(d.title); d.nPage = norm(d.page.t); d.nText = norm(d.text); d.nKw = ' ' + norm(d.kw) + ' ';
    });
    return docs;
  }
  function wordStart(hay, tok) {
    var i = hay.indexOf(tok);
    while (i >= 0) {
      if (i === 0 || /[^a-z0-9]/.test(hay.charAt(i - 1))) return true;
      i = hay.indexOf(tok, i + 1);
    }
    return false;
  }
  function score(d, toks) {
    var total = 0;
    for (var i = 0; i < toks.length; i++) {
      var t = toks[i], s = 0;
      if (d.nKw.indexOf(' ' + t + ' ') >= 0) s += 9;
      else if (d.nKw.indexOf(t) >= 0) s += 4;
      if (wordStart(d.nTitle, t)) s += 10; else if (d.nTitle.indexOf(t) >= 0) s += 5;
      if (wordStart(d.nPage, t)) s += 3;
      if (wordStart(d.nText, t)) s += 2; else if (d.nText.indexOf(t) >= 0) s += 1;
      if (!s) return 0; // every word must match somewhere
      total += s;
    }
    if (d.isPage) total += 2;
    return total;
  }
  function search(q) {
    var toks = norm(q).split(/\s+/).filter(Boolean);
    if (!toks.length) return [];
    var hits = [];
    for (var i = 0; i < index.length; i++) {
      var s = score(index[i], toks);
      if (s) hits.push({ d: index[i], s: s });
    }
    hits.sort(function (a, b) { return b.s - a.s; });
    return { hits: hits.slice(0, 12), toks: toks };
  }

  /* ---------- rendering ---------- */
  function esc(s) { return String(s).replace(/[&<>"]/g, function (c) { return { '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;' }[c]; }); }
  function mark(s, toks) {
    var out = esc(s);
    toks.forEach(function (t) {
      if (t.length < 2) return;
      var re = new RegExp('(' + esc(t).replace(/[.*+?^${}()|[\]\\]/g, '\\$&') + ')', 'gi');
      out = out.replace(/(^|>)([^<]+)/g, function (m, a, txt) { return a + txt.replace(re, '<mark>$1</mark>'); });
    });
    return out;
  }
  function setStatus(msg) { status.textContent = msg; status.hidden = !msg; }
  var active = -1;
  function select(i) {
    var items = list.querySelectorAll('a');
    if (!items.length) { active = -1; input.removeAttribute('aria-activedescendant'); return; }
    active = (i + items.length) % items.length;
    items.forEach(function (a, k) { a.setAttribute('aria-selected', String(k === active)); });
    input.setAttribute('aria-activedescendant', items[active].id);
    items[active].scrollIntoView({ block: 'nearest' });
  }
  function item(d, toks, k) {
    var url = root + d.page.u + (d.id ? '#' + d.id : '');
    var page = d.isPage ? d.page.g : d.page.t + ' · ' + d.page.g;
    return '<li role="presentation"><a role="option" id="search-opt-' + k + '" aria-selected="false" tabindex="-1" href="' + esc(url) + '">' +
      '<span class="search-hit-title">' + mark(d.title, toks) + '</span>' +
      '<span class="search-hit-page">' + esc(page) + '</span>' +
      (d.text ? '<span class="search-hit-text">' + mark(d.text, toks) + '</span>' : '') + '</a></li>';
  }
  var SUGGEST = ['Getting started', 'Concepts', 'Reading results', 'CLI reference', 'CI and load gates'];
  function update() {
    list.innerHTML = '';
    active = -1;
    input.removeAttribute('aria-activedescendant');
    if (failed) {
      setStatus('');
      status.hidden = false;
      status.innerHTML = 'Could not load the search index. Check your connection and <button type="button" class="btn btn-sm" data-retry>try again</button>, or browse the <a href="' + esc(root) + 'docs/index.html">docs menu</a>.';
      status.querySelector('[data-retry]').addEventListener('click', function () { var p = load(); setStatus('Loading the search index…'); if (p) p.then(update); });
      return;
    }
    if (!index) return; // still loading
    var q = input.value.trim();
    if (!q) {
      var pages = index.filter(function (d) { return d.isPage && SUGGEST.indexOf(d.page.t) >= 0; });
      if (!pages.length) pages = index.filter(function (d) { return d.isPage; }).slice(0, 5);
      setStatus('Start typing, or jump to a common page:');
      list.innerHTML = pages.map(function (d, k) { return item(d, [], k); }).join('');
      return;
    }
    var r = search(q);
    if (!r.hits.length) {
      setStatus('No matches for “' + q + '”. Try a flag such as --rate, or a word such as percentile.');
      return;
    }
    setStatus(r.hits.length === 1 ? '1 result' : r.hits.length + ' results');
    list.innerHTML = r.hits.map(function (h, k) { return item(h.d, r.toks, k); }).join('');
    select(0);
  }
  var timer;
  input.addEventListener('input', function () { clearTimeout(timer); timer = setTimeout(update, 60); });
  input.addEventListener('keydown', function (e) {
    if (e.key === 'Escape') { e.preventDefault(); dlg.close(); } // a search field would clear itself first
    else if (e.key === 'ArrowDown') { e.preventDefault(); select(active + 1); }
    else if (e.key === 'ArrowUp') { e.preventDefault(); select(active - 1); }
    else if (e.key === 'Enter') {
      var items = list.querySelectorAll('a');
      if (active >= 0 && items[active]) { e.preventDefault(); items[active].click(); }
    }
  });
  list.addEventListener('mousemove', function (e) {
    var a = e.target.closest && e.target.closest('a');
    if (!a) return;
    var items = Array.prototype.indexOf.call(list.querySelectorAll('a'), a);
    if (items !== active) select(items);
  });
  list.addEventListener('click', function (e) {
    var a = e.target.closest && e.target.closest('a');
    if (a) dlg.close();
  });
  if (isMac) btn.setAttribute('title', 'Search docs (/ or ⌘K)'); else btn.setAttribute('title', 'Search docs (/ or Ctrl+K)');
})();
