/* The Add dialog's one line. The server reads it (add_line.go); this puts what it read in the
   boxes, but never over something the Owner typed in one. */
(function () {
  "use strict";

  document.addEventListener("htmx:afterSwap", function () {
    var read = document.getElementById("add-read");
    if (!read || read.done) {
      return;
    }
    read.done = true;
    ["title", "company", "closes"].forEach(function (name) {
      var box = document.getElementById("add-" + name);
      var said = read.getAttribute("data-read-" + name);
      if (box.value !== said && (box.value === "" || box.value === box.filled)) {
        box.value = box.filled = said;
        box.dispatchEvent(new Event("input", { bubbles: true }));
      }
    });
    document.getElementById("add-fetch").hidden = !read.hasAttribute("data-read-link");
  });
})();
