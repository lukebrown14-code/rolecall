/* The list screens' script. The address is the only state: this keeps the location bar on
   what the page shows, and mends what a swap would otherwise drop.

   Markup it answers to (templates/list.html, record.html):
     [data-url]             the address of what the record pane shows
     #chosen, #chosen-auto  what the filter form carries of the chosen Application
     [data-focus-entry]     put the cursor in the search when the page opens
     [data-clear-filters]   clear the Track and text filters
     #expired               the Today group that stays as the Owner left it */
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

  var expandedByOwner = null; // whether #expired was open before the swap under way

  document.addEventListener("htmx:beforeSwap", function () {
    var expired = byId("expired");
    expandedByOwner = expired ? expired.open : expandedByOwner;
  });

  document.addEventListener("htmx:afterSettle", function (event) {
    var expired = byId("expired");
    var request = event.detail.requestConfig;
    // A row or a reading tab chosen: the group stays as it was. A filter may open it, so
    // it is left alone.
    if (expired && expandedByOwner !== null && request && request.elt.closest(".queue-row, #record-body")) {
      expired.open = expired.open || expandedByOwner;
    }
    showAddress();
  });

  document.addEventListener("click", function (event) {
    var row = event.target.closest('.queue-row[id^="row-"]');
    if (row && byId("chosen")) {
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
      byId("track").value = "";
      if (byId("pipeline-fit")) {
        byId("view").value = "";
        form.querySelectorAll('[id^="pipeline-"]').forEach(function (field) { field.value = ""; });
      }
      window.htmx.trigger(form, "submit");
      byId("q").focus();
    }
  });

  showAddress(window.location.hash);
  var current = document.querySelector('.queue-row[aria-current="true"]');
  if (current) {
    current.scrollIntoView({ block: "nearest" });
  }
  var entry = document.querySelector("[data-focus-entry] input[type=search]");
  if (entry) {
    entry.focus();
  }
})();
