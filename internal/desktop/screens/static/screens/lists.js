/* The list screens' script. The address is the only state: this keeps the location bar on
   what the page shows, and mends what a swap would otherwise drop.

   Markup it answers to (templates/list.html, split.html):
     [data-url]             the address of the list as it is filtered
     [data-focus-entry]     put the cursor in the search when the page opens
     [data-clear-filters]   restore the default list and focus the search
     #closed                the queue's disclosure */
(function () {
  "use strict";

  function byId(id) {
    return document.getElementById(id);
  }

  var pipeline = document.querySelector('.split[data-screen="pipeline"]');

  // Live refresh re-reads the location bar's address, so it must name the list on screen.
  function showAddress(hash) {
    var list = byId("row-list");
    var url = list && list.getAttribute("data-url");
    if (url && url !== window.location.pathname + window.location.search) {
      window.history.replaceState(window.history.state, "", url + (hash || ""));
    }
  }

  document.addEventListener("htmx:beforeSwap", function (event) {
    var request = event.detail.requestConfig;
    // An in-flight refresh can still name the list as it was filtered before.
    if (request.triggeringEvent && request.triggeringEvent.type === "rolecall:refresh" &&
        request.elt.id === "rows" &&
        request.headers["HX-Current-URL"] !== window.location.href) {
      event.detail.shouldSwap = false;
      // What it was asked to show still needs showing, so ask again for this address. htmx
      // has to be done with this answer first.
      setTimeout(window.htmx.trigger, 0, request.elt, "rolecall:refresh");
      return;
    }
    if (request.elt.id !== "list-form") {
      request.closedOpen = byId("closed") && byId("closed").open;
    }
    request.columnsOpen = byId("pipeline-columns") && byId("pipeline-columns").open;
    if (request.columnsOpen && document.activeElement.matches("#pipeline-columns input")) {
      request.columnFocus = document.activeElement.id;
    }
  });

  // Publish the new address as soon as the rows swap. A refresh may arrive
  // before htmx finishes settling the new controls.
  document.addEventListener("htmx:afterSwap", function (event) {
    var request = event.detail.requestConfig;
    // Restore only the replaced queue. A later refresh must not reopen Closed.
    if (request.closedOpen && event.target.matches("#rows, #row-list") && byId("closed")) {
      byId("closed").open = true;
    }
    showAddress();
    if (pipeline) {
      updatePan();
    }
  });

  document.addEventListener("htmx:afterSettle", function (event) {
    var request = event.detail.requestConfig;
    var closed = byId("closed");
    if (request.elt.id === "list-form" && event.target.id === "row-list") {
      if (request.columnsOpen && byId("pipeline-columns") && !byId("layout-board").checked) {
        byId("pipeline-columns").open = true;
        if (request.columnFocus && byId(request.columnFocus) && document.activeElement === document.body) {
          byId(request.columnFocus).focus({ preventScroll: true });
        }
      }
      if (request.triggeringEvent.target.name === "layout") {
        if (!restorePipelineScroll()) {
          byId("rows").scrollTo(0, 0);
        }
      }
      var count = document.querySelector("#queue-foot > span");
      byId("queue-results").textContent = count ? count.textContent : "No matching applications";
    }
    if (pipeline && request.elt.matches(".move-form") && !byId("dialog").open) {
      var menu = byId("board-menu-" + request.elt.elements.app.value);
      (menu ? menu.querySelector("summary") : byId("rows")).focus();
    }
  });

  // Holding Enter to undo must not undo twice.
  document.addEventListener("keydown", function (event) {
    if (event.repeat && event.key === "Enter" && event.target.closest("#feedback button")) {
      event.preventDefault();
    }
  });

  // A menu belongs to its trigger. Do not dismiss a dialog opened by Move.
  if (pipeline) {
    var openMenus = "#pipeline-columns[open], .pipeline-card-menu[open]";
    document.addEventListener("click", function (event) {
      pipeline.querySelectorAll(openMenus).forEach(function (menu) {
        if (!menu.contains(event.target) && !event.target.closest("dialog")) {
          menu.open = false;
        }
      });
    });
    pipeline.addEventListener("keydown", function (event) {
      if (event.key !== "Escape") {
        return;
      }
      var menu = event.target.closest(openMenus);
      if (menu) {
        event.preventDefault();
        menu.open = false;
        menu.querySelector("summary").focus();
      }
    });
  }

  function pipelineScrollKey() {
    var query = new URLSearchParams(window.location.search);
    query.set("layout", query.get("layout") || "table");
    query.sort();
    return query.toString();
  }

  function rememberPipelineScroll() {
    if (!pipeline) {
      return;
    }
    var rows = byId("rows");
    var key = pipelineScrollKey();
    var layout = new URLSearchParams(key).get("layout");
    try {
      window.sessionStorage.setItem("rolecall-pipeline-scroll-" + layout, JSON.stringify({
        key: key, top: rows.scrollTop, left: rows.scrollLeft
      }));
    } catch (_) {
      // The table still works without browser storage.
    }
  }

  function restorePipelineScroll() {
    var key = pipelineScrollKey();
    var layout = new URLSearchParams(key).get("layout");
    try {
      var saved = JSON.parse(window.sessionStorage.getItem("rolecall-pipeline-scroll-" + layout));
      if (saved && saved.key === key) {
        byId("rows").scrollTo(saved.left, saved.top);
        return true;
      }
    } catch (_) {
      // Storage may be disabled.
    }
    return false;
  }

  function updatePan() {
    var pan = document.querySelector(".pipeline-pan");
    if (pan) {
      var rows = byId("rows");
      var end = rows.scrollWidth - rows.clientWidth;
      pan.hidden = end <= 1;
      pan.firstElementChild.setAttribute("aria-disabled", String(rows.scrollLeft <= 1));
      pan.lastElementChild.setAttribute("aria-disabled", String(rows.scrollLeft >= end - 1));
    }
  }

  document.addEventListener("click", function (event) {
    var pan = event.target.closest("[data-pan]");
    if (pan) {
      var rows = byId("rows");
      var pinned = rows.querySelector(".pipeline th");
      var available = rows.clientWidth - (pinned ? pinned.offsetWidth : 0);
      rows.scrollBy({ left: Number(pan.dataset.pan) * available * 0.9 });
      return;
    }
    var button = event.target.closest("#pipeline-filters");
    if (button) {
      var expand = button.getAttribute("aria-expanded") !== "true";
      button.setAttribute("aria-expanded", String(expand));
      button.setAttribute("aria-label", expand ? "Fewer filters" : "More filters");
      button.title = button.getAttribute("aria-label");
      return;
    }
    var clear = event.target.closest("[data-clear-filters]");
    var form = byId("list-form");
    if (clear && form && window.htmx) {
      event.preventDefault();
      byId("q").value = "";
      form.querySelectorAll('select:not([name="layout"])').forEach(function (field) {
        field.value = "";
      });
      window.htmx.trigger(form, "submit");
      byId("q").focus();
    }
  });

  showAddress(window.location.hash);
  if (pipeline) {
    var rows = byId("rows");
    rows.addEventListener("scroll", function () {
      rememberPipelineScroll();
      updatePan();
    });
    new ResizeObserver(updatePan).observe(rows);
    updatePan();
    restorePipelineScroll();
  }
  var entry = document.querySelector("[data-focus-entry] input[type=search]");
  if (entry) {
    entry.focus();
  }
})();
