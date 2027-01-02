// Compare: how many roles are out of sight on the right, and arrow keys to reach them.
(function () {
  "use strict";

  function count() {
    var wrap = document.querySelector(".compare-page .table-wrap");
    var say = document.querySelector(".more-right");
    if (!wrap || !say) {
      return;
    }
    var edge = wrap.getBoundingClientRect().right + 24;
    var hidden = Array.from(wrap.querySelectorAll(".names th")).filter(function (head) {
      return head.getBoundingClientRect().right > edge;
    }).length;
    var text = hidden ? hidden + " more to the right" : "";
    if (say.textContent !== text) {
      say.textContent = text;
    }
    if (wrap.scrollWidth > wrap.clientWidth) { // a keyboard scrolls what it can focus
      wrap.tabIndex = 0;
      wrap.setAttribute("role", "region");
      wrap.setAttribute("aria-label", "Applications side by side");
    }
  }

  document.addEventListener("scroll", count, true);
  window.addEventListener("resize", count);
  document.addEventListener("htmx:afterSettle", count);
  count();
})();
