/* The list screens' script. The address is the only state: this keeps the location bar on
   what the page shows, and mends what a swap would otherwise drop.

   Markup it answers to (templates/list.html, application.html):
     [data-url]             the address of what the record pane shows
     #chosen, #chosen-auto  what the filter form carries of the chosen Application
     [data-focus-entry]     put the cursor in the search when the page opens
     [data-clear-filters]   restore the default list and focus the search
     #expired, #more-today, #closed  queue disclosures */
(function () {
  "use strict";

  function byId(id) {
    return document.getElementById(id);
  }

  var pipeline = document.querySelector('.split[data-screen="pipeline"]');

  // Live refresh re-reads the location bar's address, so it must name the Application on
  // screen, or a change could swap another in under the Owner.
  function showAddress(hash) {
    var pane = document.querySelector("#record-body [data-url]");
    var url = pane && pane.getAttribute("data-url");
    if (!url) {
      return;
    }
    var address = new URL(url, window.location.href);
    if (pipeline) {
      if (pipeline.dataset.pane === "list" && address.searchParams.has("app") && !address.searchParams.has("list")) {
        address.searchParams.set("compare", "1");
      } else {
        address.searchParams.delete("compare");
      }
      address.searchParams.sort();
      if (url.includes("compare=") || address.searchParams.has("compare")) {
        url = address.pathname + address.search;
      }
    }
    if (url !== window.location.pathname + window.location.search) {
      window.history.replaceState(window.history.state, "", url + (hash || ""));
    }
  }

  // Keep the explicit choice through a temporary filter, even when its result is
  // empty. The server still checks that the record belongs to the restored list.
  var choice;
  var foldingClosed = false;
  document.addEventListener("htmx:configRequest", function (event) {
    if (event.detail.elt.id !== "list-form") {
      return;
    }
    var params = event.detail.parameters;
    if (foldingClosed) {
      choice = null;
      delete params.app;
      delete params.tab;
      delete params.list;
      event.detail.foldedClosed = true;
      return;
    }
    // Switching layout should show the first item in its own reading order.
    // An explicit selection, including one behind a filter, still wins.
    if (params.list && event.detail.triggeringEvent.target.name === "layout") {
      delete params.app;
    }
    var address = new URLSearchParams(window.location.search);
    if (address.has("app") && !address.has("list")) {
      choice = address;
    }
    if (choice) {
      params.app = choice.get("app");
      params.tab = choice.get("tab") || "";
      params.packet = choice.get("packet") || "";
      delete params.list;
    }
  });

  function revealSelection() {
    var current = document.querySelector('.queue-row[aria-current="true"]');
    if (current) {
      current.scrollIntoView({ block: "nearest", inline: "nearest" });
    }
  }

  // Changing rows also replaces the queue out of band. Preserve its disclosures
  // per request, without closing an expired group opened by a search.
  document.addEventListener("htmx:beforeSwap", function (event) {
    var request = event.detail.requestConfig;
    // An in-flight refresh can still name the previous employer after Undo
    // or a row change. Never let its rows or hidden selection replace this view.
    if (request.triggeringEvent && request.triggeringEvent.type === "rolecall:refresh" &&
        request.elt.matches("#rows, #record-body") &&
        request.headers["HX-Current-URL"] !== window.location.href) {
      event.detail.shouldSwap = false;
      // What it was asked to show still needs showing, so ask again for this address. htmx
      // has to be done with this answer first.
      setTimeout(window.htmx.trigger, 0, request.elt, "rolecall:refresh");
      return;
    }
    if (request.elt.closest(".queue-row, #record-body")) {
      request.todayOpen = ["expired", "more-today"].filter(function (id) {
        return byId(id) && byId(id).open;
      });
    }
    if (request.elt.id !== "list-form") {
      request.closedOpen = byId("closed") && byId("closed").open;
    }
    request.columnsOpen = byId("pipeline-columns") && byId("pipeline-columns").open;
    if (request.columnsOpen && document.activeElement.matches("#pipeline-columns input")) {
      request.columnFocus = document.activeElement.id;
    }
  });

  // Publish the new address as soon as the record swaps. A refresh may arrive
  // before htmx finishes settling the new controls.
  document.addEventListener("htmx:afterSwap", function (event) {
    var request = event.detail.requestConfig;
    if (pipeline && request.elt.matches(".queue-row")) {
      pipeline.dataset.pane = "record";
    }
    // Choosing a row brings the record alone, so mark the row here. If the answer brought
    // the queue too, the row that was clicked has left the page.
    if (request.elt.matches('.queue-row[id^="row-"]') && request.elt.isConnected) {
      document.querySelectorAll('#rows .queue-row[aria-current="true"]').forEach(function (row) {
        row.removeAttribute("aria-current");
      });
      request.elt.setAttribute("aria-current", "true");
    }
    // Restore only the replaced queue. A later record refresh must not reopen Closed.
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
    (request.todayOpen || []).forEach(function (id) {
      if (byId(id)) {
        byId(id).open = true;
      }
    });
    var closed = byId("closed");
    if (request.elt.id === "list-form" && event.target.id === "row-list") {
      if (request.foldedClosed) {
        (closed ? closed.querySelector("summary") : byId("view")).focus();
      }
      if (request.columnsOpen && byId("pipeline-columns") && !byId("layout-board").checked) {
        byId("pipeline-columns").open = true;
        if (request.columnFocus && byId(request.columnFocus) && document.activeElement === document.body) {
          byId(request.columnFocus).focus({ preventScroll: true });
        }
      }
      if (request.triggeringEvent.target.name === "layout") {
        if (!restorePipelineScroll()) {
          byId("rows").scrollTo(0, 0);
          if (!byId("chosen-auto")) {
            revealSelection();
          }
        }
      }
      var count = document.querySelector("#queue-foot > span");
      byId("queue-results").textContent = count ? count.textContent : "No matching applications";
    }
    if (request.elt.matches("#record-review, [id^=goto-]")) {
      var tab = document.querySelector('#record .tabs [aria-pressed="true"]');
      if (tab) {
        tab.focus();
      }
    }
    if (pipeline && pipeline.dataset.pane === "list" && request.elt.matches(".move-form") && !byId("dialog").open) {
      var menu = byId("board-menu-" + request.elt.elements.app.value);
      (menu ? menu.querySelector("summary") : byId("rows")).focus();
    }
  });

  document.addEventListener("toggle", function (event) {
    var closed = event.target;
    if (closed.id === "closed" && closed.isConnected && !closed.open &&
        closed.querySelector('.queue-row[aria-current="true"]') && window.htmx) {
      foldingClosed = true;
      window.htmx.trigger(byId("list-form"), "submit");
      foldingClosed = false;
    }
  }, true);

  document.addEventListener("rolecall:follow-up-restored", function () {
    var button = byId("record-followed-up");
    if (button) {
      var panel = byId("more-panel");
      if (panel && panel.matches(":popover-open")) {
        panel.hidePopover();
      }
      button.focus();
    }
  });

  // Holding Enter to open a row must not also record a follow-up or undo it.
  document.addEventListener("keydown", function (event) {
    if (event.repeat && event.key === "Enter" &&
        event.target.closest(".queue-row, .task-actions, #feedback button")) {
      event.preventDefault();
    }
  });

  document.addEventListener("htmx:beforeSend", function (event) {
    var form = event.detail.elt;
    if (form.matches(".record-follow-up")) {
      document.querySelector(".queue").inert = true;
      form.querySelector(".follow-up-error").textContent = "";
      form.querySelector("button").textContent = "Recording follow-up…";
      form.querySelector("button").setAttribute("aria-disabled", "true");
      form.querySelector('[role="status"]').textContent = "Recording follow-up…";
      form.setAttribute("aria-busy", "true");
    }
  });

  document.addEventListener("htmx:afterRequest", function (event) {
    var form = event.detail.requestConfig.elt;
    if (!form.matches(".record-follow-up")) {
      return;
    }
    document.querySelector(".queue").inert = false;
    if (form.isConnected) {
      form.removeAttribute("aria-busy");
      form.querySelector("button").removeAttribute("aria-disabled");
      form.querySelector('[role="status"]').textContent = "";
      form.querySelector("button").textContent = "Record follow-up";
      form.querySelector("button").focus();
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
    ["app", "list", "tab", "compare"].forEach(function (key) { query.delete(key); });
    query.set("layout", query.get("layout") || "table");
    query.sort();
    return query.toString();
  }

  function rememberPipelineScroll() {
    if (!pipeline || pipeline.dataset.pane !== "list") {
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
      // The comparison can still be opened without browser storage.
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
    if (event.target.closest(".queue-row")) {
      choice = null;
    }
    var button = event.target.closest("#pipeline-filters");
    if (button) {
      var expand = button.getAttribute("aria-expanded") !== "true";
      button.setAttribute("aria-expanded", String(expand));
      button.setAttribute("aria-label", expand ? "Fewer filters" : "More filters");
      button.title = button.getAttribute("aria-label");
      return;
    }
    if (pipeline && event.target.closest("[data-pane-switch]")) {
      window.requestAnimationFrame(function () {
        showAddress(window.location.hash);
        updatePan();
        if (!restorePipelineScroll()) {
          revealSelection();
        }
      });
      return;
    }
    var row = event.target.closest('.queue-row[id^="row-"]');
    if (row && byId("chosen")) {
      rememberPipelineScroll();
      // The form carries the chosen Application at once, before the record arrives.
      byId("chosen").value = row.id.slice("row-".length);
      var auto = byId("chosen-auto");
      if (auto) {
        auto.remove();
      }
      return;
    }
    var clear = event.target.closest("[data-clear-filters]");
    var form = byId("list-form");
    if (clear && form && window.htmx) {
      event.preventDefault();
      byId("q").value = "";
      form.querySelectorAll('select:not([name="layout"]), #chosen, [name="tab"]').forEach(function (field) {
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
    if (pipeline.dataset.pane === "list") {
      restorePipelineScroll();
    }
  } else {
    revealSelection();
  }
  var entry = document.querySelector("[data-focus-entry] input[type=search]");
  if (entry) {
    entry.focus();
  }
})();
