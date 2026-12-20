/* W6: the bulk selection on the work lists (bulk.go, templates/lists/bulk.html). The selection
   lives in the page and nowhere else: the ids are already on the row checkboxes, and are
   sent only when the Owner asks for the dialog. The marks are re-applied after every htmx
   swap, so a live refresh or a chosen row keeps them; a change of scope (filter, view,
   track or sort) clears them, as does a made batch.

   Markup it answers to (templates/list.html, parts.html):
     .queue                 the queue; the screen takes a selection when it holds the start
     [data-bulk-pick]       a row's checkbox; its value is the Application id
     [data-bulk-start]      the foot's "Select"
     [data-bulk-bar]        the bar that replaces the foot in Select mode
     [data-bulk-all]        "Select all" / "Clear all"
     [data-bulk-move]       the Move button; its label carries the count
     [data-bulk-cancel]     "Cancel" */
(function () {
  "use strict";

  var marks = new Set();
  var scope = null; // the filter state the marks belong to
  var mode = false;

  function queue() {
    var q = document.querySelector(".queue");
    return q && q.querySelector("[data-bulk-start]") ? q : null;
  }

  function bar() {
    return document.querySelector("[data-bulk-bar]");
  }

  function picks() {
    return Array.prototype.slice.call(document.querySelectorAll("[data-bulk-pick]"));
  }

  // scopeOf is the filter, view, track and sort the marks belong to: changing any of them
  // changes what "Select all" would mean, so the marks go.
  function scopeOf() {
    var form = document.getElementById("list-form");
    if (!form) {
      return "";
    }
    return ["q", "view", "track", "sort", "fit", "interest", "salary", "arrangement", "deadline", "source"].map(function (name) {
      var field = form.querySelector('[name="' + name + '"]');
      return field ? field.value : "";
    }).join("\u0000");
  }

  function everyMarked() {
    var ids = picks().map(function (box) { return box.value; });
    return ids.length > 0 && ids.every(function (id) { return marks.has(id); });
  }

  function apply() {
    var q = queue();
    if (q) {
      q.classList.toggle("bulk", mode);
    }
    picks().forEach(function (box) { box.checked = marks.has(box.value); });

    var foot = bar();
    if (!foot) {
      return;
    }
    foot.hidden = !mode;
    var all = foot.querySelector("[data-bulk-all]");
    if (all) {
      all.textContent = everyMarked() ? "Clear all" : "Select all";
    }
    var move = foot.querySelector("[data-bulk-move]");
    if (move) {
      move.textContent = "Move (" + marks.size + ")";
      move.disabled = marks.size === 0;
    }
  }

  document.addEventListener("change", function (event) {
    if (event.target.id === "bulk-to") {
      // Wait for the preview of the newly selected destination before allowing a move.
      var commit = event.target.form.querySelector(".button-primary");
      if (commit) {
        commit.disabled = true;
      }
      return;
    }
    var box = event.target.closest("[data-bulk-pick]");
    if (!box) {
      return;
    }
    if (box.checked) {
      marks.add(box.value);
    } else {
      marks.delete(box.value);
    }
    apply();
  });

  document.addEventListener("click", function (event) {
    if (event.target.closest("[data-bulk-start]")) {
      mode = true;
      scope = scopeOf();
      apply();
      var first = picks().find(function (box) { return box.getClientRects().length; });
      (first || bar().querySelector("[data-bulk-cancel]")).focus();
      return;
    }
    if (event.target.closest("[data-bulk-cancel]")) {
      mode = false;
      marks.clear();
      apply();
      document.querySelector("[data-bulk-start]").focus();
      return;
    }
    if (event.target.closest("[data-bulk-all]")) {
      var every = everyMarked();
      picks().forEach(function (box) {
        if (every) {
          marks.delete(box.value);
        } else {
          marks.add(box.value);
        }
      });
      apply();
    }
  });

  document.addEventListener("htmx:beforeSwap", function (event) {
    var source = event.detail.requestConfig.elt;
    if (source.id === "bulk-to" && !source.closest("dialog[open]")) {
      event.detail.shouldSwap = false;
    }
  });

  document.addEventListener("htmx:afterSettle", function () {
    if (scopeOf() !== scope) {
      marks.clear();
      scope = scopeOf();
    }
    apply();
  });

  // A made batch clears the selection; the server says so with an HX-Trigger header.
  document.addEventListener("rolecall:bulk", function () {
    mode = false;
    marks.clear();
    apply();
  });

  scope = scopeOf();
  apply();
})();
