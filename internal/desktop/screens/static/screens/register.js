/* The lists: ticking rows, and getting around them.

   Markup it answers to (templates/lists/register.html):
     [data-register]     a list
     table[data-every]   the id of each row that can be ticked, on every page, one to a line
     [data-tick]         a row's tick box; its value is the Application's id
     [data-tick-page]    the box in the heading, for the rows on this page
     [data-tick-every]   ticks every page's rows; [data-tick-clear] unticks them all
     [data-tick-bar]     what the ticked rows can be told to do; [data-ticked] is their number
     [data-picks]        a button that sends the ticked ids
     tr[data-row]        a click anywhere on it opens the row
     button.row-title    opens a summary under its row; the arrow keys take an open one along
     [data-clear-asks]   clears the questions of the Filters menu

   The ticks are kept here, across pages and filters. Only those the list holds as it is filtered
   count: the others wait for their row to come back. Up, Down, Home and End go from row to row. */
(function () {
  "use strict";

  if (!document.querySelector("[data-register]")) {
    return;
  }

  var ticked = new Set();
  var last = ""; // the row ticked last, which Shift ticks up to

  function all(selector) {
    return Array.prototype.slice.call(document.querySelectorAll(selector));
  }

  function one(selector) {
    return document.querySelector(selector);
  }

  function every() {
    var table = one("table[data-every]");
    var ids = table && table.getAttribute("data-every");
    return ids ? ids.split("\n") : [];
  }

  // The ticked rows that the list holds now.
  function picked() {
    return every().filter(function (id) { return ticked.has(id); });
  }

  function draw() {
    span();
    var ids = every();
    var count = picked().length;
    var boxes = all("[data-tick]");
    boxes.forEach(function (box) {
      box.checked = ticked.has(box.value);
      box.closest("tr").classList.toggle("ticked", box.checked);
    });
    var here = boxes.filter(function (box) { return box.checked; }).length;
    var page = one("[data-tick-page]");
    if (page) {
      page.disabled = boxes.length === 0;
      page.checked = here > 0 && here === boxes.length;
      page.indeterminate = here > 0 && here < boxes.length;
    }
    all("[data-ticked]").forEach(function (n) { n.textContent = count; });
    all("[data-every-count]").forEach(function (n) { n.textContent = ids.length; });
    var bar = one("[data-tick-bar]");
    if (bar) {
      bar.hidden = count === 0;
      bar.querySelector("[data-tick-every]").hidden = here < boxes.length || count >= ids.length;
    }
  }

  function tick(box, upTo) {
    var boxes = all("[data-tick]");
    var at = boxes.indexOf(box);
    var from = upTo ? boxes.findIndex(function (b) { return b.value === last; }) : -1;
    from = from < 0 ? at : from;
    boxes.slice(Math.min(at, from), Math.max(at, from) + 1).forEach(function (b) {
      ticked[box.checked ? "add" : "delete"](b.value);
    });
    last = box.value;
  }

  function clear() {
    ticked.clear();
    last = "";
    draw();
  }

  document.addEventListener("click", function (event) {
    var target = event.target;
    var box = target.closest("[data-tick]");
    if (box) {
      tick(box, event.shiftKey);
      draw();
      return;
    }
    if (target.closest("[data-tick-page]")) {
      var on = target.checked;
      all("[data-tick]").forEach(function (b) { ticked[on ? "add" : "delete"](b.value); });
      draw();
    } else if (target.closest("[data-tick-every]")) {
      every().forEach(function (id) { ticked.add(id); });
      draw();
      one("[data-tick-bar] [data-picks]").focus();
    } else if (target.closest("[data-tick-clear]")) {
      clear();
      one("[data-tick-page]").focus();
    } else if (target.closest("[data-clear-asks]")) {
      all("#asks select").forEach(function (select) { select.value = ""; });
      one("#asks-open").focus();
      window.htmx.trigger(one("#list-form"), "submit");
    } else {
      open(event);
    }
  });

  // A click on the row itself, and not at the end of selecting some of its text.
  function open(event) {
    var row = event.target.closest("tr[data-row]");
    if (!row || event.defaultPrevented || event.ctrlKey || event.metaKey || event.target.closest("a, button, input, select, summary, form, .menu, .c-check") || String(window.getSelection())) {
      return;
    }
    var title = row.querySelector(".row-title");
    title.focus({ preventScroll: true });
    title.click();
  }

  document.addEventListener("htmx:configRequest", function (event) {
    if (event.detail.elt.matches("[data-picks]")) {
      event.detail.parameters.pick = picked();
    }
  });

  // A batch that was made says so with a header.
  document.addEventListener("rolecall:bulk", clear);

  document.addEventListener("keydown", function (event) {
    var step = { ArrowDown: 1, ArrowUp: -1, Home: -Infinity, End: Infinity }[event.key];
    if (!step || event.ctrlKey || event.metaKey || event.altKey || event.shiftKey || !event.target.matches(".row-title")) {
      return;
    }
    var rows = all(".row-title");
    var next = rows[Math.max(0, Math.min(rows.length - 1, rows.indexOf(event.target) + step))];
    event.preventDefault();
    next.focus();
    if (one(".summary-row") && next.getAttribute("aria-expanded") === "false") {
      next.click();
    }
  });

  // The summary lies across the columns on show; a narrow window hides some.
  function span() {
    var cell = one(".summary-row > td");
    if (cell) {
      cell.colSpan = all(".grid thead :is(th, td)").filter(function (head) { return head.offsetWidth; }).length;
    }
  }
  window.addEventListener("resize", span);

  // The menus of the toolbar are drawn again with each answer. One that is open stays open.
  var opened = [];
  document.addEventListener("htmx:beforeSwap", function () {
    opened = all("#selects details[open]").map(function (menu) { return menu.id; });
  });
  document.addEventListener("htmx:oobAfterSwap", function (event) {
    if (event.detail.target.id === "selects") {
      opened.forEach(function (id) {
        var menu = document.getElementById(id);
        if (menu) {
          menu.open = true;
        }
      });
    }
    draw();
  });

  document.addEventListener("htmx:afterSwap", draw);
  document.addEventListener("htmx:afterSettle", function (event) {
    var from = event.detail.requestConfig.elt;
    if (/^(page|sort)-/.test(from.id)) {
      document.getElementById("rows").scrollTop = 0;
      if (document.activeElement === document.body) {
        (document.getElementById(from.id) || one(".page-nums [aria-current]") || one(".row-title")).focus({ preventScroll: true });
      }
    } else if (from.id === "show-weak") {
      one("[data-tick-offer] [data-tick-every]").focus();
    } else if (document.activeElement.matches("tr.open .row-title") && one(".summary-row")) {
      one(".summary-row").scrollIntoView({ block: "nearest" });
      one("tr.open").scrollIntoView({ block: "nearest" });
    } else if (document.activeElement === document.body && from.closest("[data-tick-bar], .undo-last, .feedback-box")) {
      // The button went with what it did.
      (one("[data-tick-page]:enabled") || document.getElementById("q")).focus({ preventScroll: true });
    }
  });

  draw();
})();
