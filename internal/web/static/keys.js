// Keyboard navigation for the board and the inbox. J moves to the next item, K to the previous one,
// and the item's first link takes focus, so Enter opens it. Typing in a field is left alone.
// Under ?full=1 every same-site link keeps full=1, so a shared wall-screen link stays full.
(function () {
  "use strict";

  // items in reading order: a board column moved with CSS order (Needs you first on a phone and in
  // the list view) is read where it shows, not where it sits in the markup.
  function items() {
    var list = Array.prototype.slice.call(document.querySelectorAll("[data-nav-item]"));
    var order = function (el) {
      var col = el.closest("[data-col]");
      return col ? parseInt(getComputedStyle(col).order, 10) || 0 : 0;
    };
    return list
      .map(function (el, i) { return { el: el, i: i, o: order(el) }; })
      .sort(function (a, b) { return a.o - b.o || a.i - b.i; })
      .map(function (x) { return x.el; });
  }

  function typing(t) {
    if (!t || !t.tagName) return false;
    var tag = t.tagName.toLowerCase();
    return tag === "input" || tag === "textarea" || tag === "select" || t.isContentEditable;
  }

  function move(step) {
    var list = items();
    if (!list.length) return;
    var cur = -1;
    for (var i = 0; i < list.length; i++) {
      if (list[i].hasAttribute("data-current") || list[i].contains(document.activeElement)) {
        cur = i;
        break;
      }
    }
    var next = cur < 0 ? (step > 0 ? 0 : list.length - 1) : Math.min(list.length - 1, Math.max(0, cur + step));
    list.forEach(function (el) { el.removeAttribute("data-current"); });
    var it = list[next];
    it.setAttribute("data-current", "");
    var target = it.querySelector("a[href]") || it;
    if (target === it) it.setAttribute("tabindex", "-1");
    target.focus();
    it.scrollIntoView({ block: "nearest" });
  }

  document.addEventListener("keydown", function (e) {
    if (e.defaultPrevented || e.altKey || e.ctrlKey || e.metaKey || typing(e.target)) return;
    if (e.key === "j" || e.key === "J") {
      move(1);
      e.preventDefault();
    } else if (e.key === "k" || e.key === "K") {
      move(-1);
      e.preventDefault();
    }
  });

  if (new URLSearchParams(location.search).get("full") === "1") {
    document.addEventListener("click", function (e) {
      var a = e.target.closest && e.target.closest("a[href]");
      if (!a || a.origin !== location.origin || a.getAttribute("href").charAt(0) === "#") return;
      var u = new URL(a.href);
      if (u.searchParams.get("full") !== "1") {
        u.searchParams.set("full", "1");
        a.href = u.toString();
      }
    });
  }
})();
