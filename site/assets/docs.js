// brench docs: mark the "On this page" entry for the section being read.
(function () {
  var links = Array.prototype.slice.call(document.querySelectorAll('.toc a[href^="#"]'));
  if (!links.length || !('IntersectionObserver' in window)) return;
  var byId = {};
  var heads = [];
  links.forEach(function (a) {
    var el = document.getElementById(decodeURIComponent(a.getAttribute('href').slice(1)));
    if (el) { byId[el.id] = a; heads.push(el); }
  });
  function mark(id) {
    links.forEach(function (a) { a.removeAttribute('aria-current'); });
    if (byId[id]) byId[id].setAttribute('aria-current', 'true');
  }
  var visible = {};
  var io = new IntersectionObserver(function (entries) {
    entries.forEach(function (e) { visible[e.target.id] = e.isIntersecting; });
    for (var i = 0; i < heads.length; i++) {
      if (visible[heads[i].id]) { mark(heads[i].id); return; }
    }
  }, { rootMargin: '-64px 0px -60% 0px' });
  heads.forEach(function (h) { io.observe(h); });
})();
