/* The Add dialog's one line. The server reads it (add_line.go); this puts what it read in the
   boxes, but never over something the Owner typed in one. */
(function () {
  "use strict";

  // Enter on the line goes to what it filled in, to be checked. It never saves.
  document.addEventListener("keydown", function (event) {
    if (event.key === "Enter" && event.target.id === "add-line" && !event.isComposing) {
      var fetch = document.getElementById("add-fetch");
      var link = /^\s*https?:\/\/\S+\s*$/.test(event.target.value);
      event.preventDefault();
      fetch.hidden = fetch.hidden && !link;
      (link ? fetch : document.getElementById("add-title")).focus();
    }
  });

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
