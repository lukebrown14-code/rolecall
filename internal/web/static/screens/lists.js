/* The list screens' script. The address is the only state: this keeps the location bar on
   what the page shows, and mends what a swap would otherwise drop.

   Markup it answers to (templates/list.html, record.html):
     [data-url]             the address of what the record pane shows
     #chosen, #chosen-auto  what the filter form carries of the chosen Application
     [data-focus-entry]     put the cursor in the search when the page opens
     [data-clear-filters]   restore the default list and focus the search
     #expired, #more-today  each Today group that stays as the Owner left it */
(function () {
  "use strict";

  function byId(id) {
    return document.getElementById(id);
  }

  // Live refresh re-reads the location bar's address, so it must name the Application on
  // screen, or a change could swap another in under the Owner.
  function showAddress(hash) {
    var pane = document.querySelector("#record-body [data-url]");
    var url = pane && pane.getAttribute("data-url");
    if (url && url !== window.location.pathname + window.location.search) {
      window.history.replaceState(window.history.state, "", url + (hash || ""));
    }
  }

  // Keep the explicit choice through a temporary filter, even when its result is
  // empty. The server still checks that the record belongs to the restored list.
  var choice;
  document.addEventListener("htmx:configRequest", function (event) {
    if (event.detail.elt.id !== "list-form") {
      return;
    }
    var params = event.detail.parameters;
    // Switching layout should show the first item in its own reading order.
    // An explicit selection, including one behind a filter, still wins.
    if (params.list && event.detail.triggeringEvent.target.id === "layout") {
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
      return;
    }
    if (request.elt.closest(".queue-row, #record-body")) {
      request.todayOpen = ["expired", "more-today"].filter(function (id) {
        return byId(id) && byId(id).open;
      });
    }
  });

  // Publish the new address as soon as the record swaps. A refresh may arrive
  // before htmx finishes settling the new controls.
  document.addEventListener("htmx:afterSwap", function () {
    showAddress();
    if (byId("pipeline-compare")) {
      var layout = document.querySelector(".pipeline-board, .pipeline");
      showRecord(!layout || byId("pipeline-compare").getAttribute("aria-expanded") === "true");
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
    if (request.elt.id === "list-form" && event.target.id === "row-list") {
      if (request.triggeringEvent.target.id === "layout") {
        if (byId("chosen-auto")) {
          byId("rows").scrollTo(0, 0);
        } else {
          revealSelection();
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
  });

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

  function showRecord(visible) {
    var button = byId("pipeline-compare");
    button.setAttribute("aria-expanded", String(visible));
    var label = document.querySelector(".pipeline-board") ? "Full board" : "Full table";
    button.textContent = visible ? label : "Show record";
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
    var button = event.target.closest("#pipeline-compare, #pipeline-filters");
    if (button) {
      var expand = button.getAttribute("aria-expanded") !== "true";
      if (button.id === "pipeline-compare") {
        showRecord(expand);
      } else {
        button.setAttribute("aria-expanded", String(expand));
        button.textContent = expand ? "Fewer filters" : "More filters";
      }
      return;
    }
    var row = event.target.closest('.queue-row[id^="row-"]');
    if (row && byId("chosen")) {
      if (byId("pipeline-compare")) {
        showRecord(true);
      }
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
  if (byId("pipeline-compare")) {
    var rows = byId("rows");
    rows.addEventListener("scroll", updatePan);
    new ResizeObserver(updatePan).observe(rows);
    updatePan();
  }
  if (!byId("chosen-auto") || !document.querySelector(".pipeline-board")) {
    revealSelection();
  }
  var entry = document.querySelector("[data-focus-entry] input[type=search]");
  if (entry) {
    entry.focus();
  }
})();
