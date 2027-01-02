/* The list screens' script. The address is the only state: this keeps the location bar on
   what the page shows, and mends what a swap would otherwise drop.

   Markup it answers to (templates/list.html, split.html):
     [data-url]             the address of the list as it is filtered
     [data-focus-entry]     put the cursor in the search when the page opens
     [data-clear-filters]   restore the default list and focus the search */
(function () {
  "use strict";

  function byId(id) {
    return document.getElementById(id);
  }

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
  });

  // Publish the new address as soon as the rows swap. A refresh may arrive
  // before htmx finishes settling the new controls.
  document.addEventListener("htmx:afterSwap", function (event) {
    showAddress();
  });

  document.addEventListener("htmx:afterSettle", function (event) {
    if (event.detail.requestConfig.elt.id === "list-form" && event.target.id === "row-list" && byId("queue-results")) {
      var count = document.querySelector("#queue-foot > span");
      byId("queue-results").textContent = count ? count.textContent : "No matching applications";
    }
  });

  // Holding Enter to undo must not undo twice.
  document.addEventListener("keydown", function (event) {
    if (event.repeat && event.key === "Enter" && event.target.closest("#feedback button")) {
      event.preventDefault();
    }
  });

  document.addEventListener("click", function (event) {
    var clear = event.target.closest("[data-clear-filters]");
    var form = byId("list-form");
    if (clear && form && window.htmx) {
      event.preventDefault();
      byId("q").value = "";
      form.querySelectorAll("select").forEach(function (field) {
        field.value = "";
      });
      window.htmx.trigger(form, "submit");
      byId("q").focus();
    }
  });

  showAddress(window.location.hash);
  var entry = document.querySelector("[data-focus-entry] input[type=search]");
  if (entry) {
    entry.focus();
  }
})();
