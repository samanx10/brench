/* brench share buttons. Any <button data-share data-share-url data-share-title
 * hidden> becomes a Share button: the device's share sheet where the browser
 * has the Web Share API and a touch screen, otherwise a small menu with Copy link (confirmed
 * inline), X, LinkedIn, Bluesky and email. Plain links only: no share
 * scripts, nothing loaded from other sites. No dependencies. */
(function () {
  'use strict';
  var ICON_SHARE = '<svg viewBox="0 0 24 24" aria-hidden="true"><g fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><path d="M12 3v12M7.5 7.5L12 3l4.5 4.5"/><path d="M5 12v7a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2v-7"/></g></svg>';
  var ICON_LINK = '<svg viewBox="0 0 24 24" aria-hidden="true"><g fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round"><path d="M10 14a4.5 4.5 0 0 0 6.4 0l3-3a4.5 4.5 0 0 0-6.4-6.4l-1 1"/><path d="M14 10a4.5 4.5 0 0 0-6.4 0l-3 3a4.5 4.5 0 0 0 6.4 6.4l1-1"/></g></svg>';
  var ICON_CHECK = '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M5 12.5l4.5 4.5L19 7.5" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/></svg>';
  var ICON_OUT = '<svg viewBox="0 0 24 24" aria-hidden="true"><g fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><path d="M14 4h6v6M20 4l-9 9"/><path d="M18 14v5a1 1 0 0 1-1 1H5a1 1 0 0 1-1-1V7a1 1 0 0 1 1-1h5"/></g></svg>';
  var ICON_MAIL = '<svg viewBox="0 0 24 24" aria-hidden="true"><g fill="none" stroke="currentColor" stroke-width="1.7" stroke-linejoin="round"><rect x="3" y="5" width="18" height="14" rx="2"/><path d="M3.5 6.5L12 13l8.5-6.5"/></g></svg>';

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
  var enc = encodeURIComponent;
  var n = 0;

  document.querySelectorAll('[data-share]').forEach(function (btn) {
    var url = btn.getAttribute('data-share-url') || location.href.split('#')[0];
    var title = btn.getAttribute('data-share-title') || document.title;
    var wrap = document.createElement('span');
    wrap.className = 'share';
    btn.parentNode.insertBefore(wrap, btn);
    wrap.appendChild(btn);
    btn.hidden = false;
    btn.innerHTML = ICON_SHARE + '<span>Share</span>';
    btn.setAttribute('aria-label', 'Share this page');
    var menuId = 'share-menu-' + (++n);
    btn.setAttribute('aria-controls', menuId);
    btn.setAttribute('aria-expanded', 'false');

    var menu = document.createElement('ul');
    menu.className = 'share-menu';
    menu.id = menuId;
    menu.hidden = true;
    menu.setAttribute('aria-label', 'Share this page');
    var links = [
      ['X', 'https://x.com/intent/tweet?text=' + enc(title) + '&url=' + enc(url)],
      ['LinkedIn', 'https://www.linkedin.com/sharing/share-offsite/?url=' + enc(url)],
      ['Bluesky', 'https://bsky.app/intent/compose?text=' + enc(title + ' ' + url)],
    ];
    menu.innerHTML = '<li><button type="button" data-copy>' + ICON_LINK + '<span>Copy link</span></button></li>' +
      links.map(function (l) {
        return '<li><a href="' + l[1] + '" target="_blank" rel="noopener noreferrer">' + ICON_OUT + '<span>Post on ' + l[0] + '</span></a></li>';
      }).join('') +
      '<li><a href="mailto:?subject=' + enc(title) + '&body=' + enc(url) + '">' + ICON_MAIL + '<span>Send by email</span></a></li>';
    wrap.appendChild(menu);
    var live = document.createElement('span');
    live.className = 'sr-only';
    live.setAttribute('aria-live', 'polite');
    wrap.appendChild(live);

    function setOpen(open) {
      menu.hidden = !open;
      btn.setAttribute('aria-expanded', String(open));
      if (open) menu.querySelector('button, a').focus();
    }
    btn.addEventListener('click', function () {
      // The device's share sheet on phones and tablets; a menu elsewhere,
      // where copy-link and plain links serve better than a system dialog.
      if (navigator.share && window.matchMedia && matchMedia('(pointer: coarse)').matches) {
        navigator.share({ title: title, url: url }).catch(function (err) {
          if (!err || err.name !== 'AbortError') setOpen(true);
        });
        return;
      }
      setOpen(menu.hidden);
    });
    document.addEventListener('click', function (e) {
      if (!menu.hidden && !wrap.contains(e.target)) setOpen(false);
    });
    wrap.addEventListener('keydown', function (e) {
      if (e.key === 'Escape' && !menu.hidden) { e.stopPropagation(); setOpen(false); btn.focus(); return; }
      if ((e.key === 'ArrowDown' || e.key === 'ArrowUp') && !menu.hidden) {
        var items = Array.prototype.slice.call(menu.querySelectorAll('button, a'));
        var i = items.indexOf(document.activeElement);
        e.preventDefault();
        items[(i + (e.key === 'ArrowDown' ? 1 : -1) + items.length) % items.length].focus();
      }
    });
    menu.addEventListener('focusout', function (e) {
      if (!menu.hidden && e.relatedTarget && !wrap.contains(e.relatedTarget)) setOpen(false);
    });
    menu.querySelectorAll('a').forEach(function (a) { a.addEventListener('click', function () { setOpen(false); }); });

    var copyBtn = menu.querySelector('[data-copy]');
    var timer;
    copyBtn.addEventListener('click', function () {
      copyText(url).then(function () {
        copyBtn.dataset.state = 'copied';
        copyBtn.innerHTML = ICON_CHECK + '<span>Copied</span>';
        live.textContent = 'Link copied';
      }, function () {
        copyBtn.innerHTML = ICON_LINK + '<span>Press Ctrl+C to copy: ' + url.replace(/[&<>"]/g, '') + '</span>';
        live.textContent = 'Copy failed. The link is shown in the menu.';
      });
      clearTimeout(timer);
      timer = setTimeout(function () {
        delete copyBtn.dataset.state;
        copyBtn.innerHTML = ICON_LINK + '<span>Copy link</span>';
        live.textContent = '';
      }, 1500);
    });
  });
})();
