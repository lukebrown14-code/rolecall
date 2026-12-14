/* Live refresh for the Desktop app. htmx 2 has no SSE support, so this small client opens
   the server's /events stream and turns its events into htmx requests (internal/web/events.go).

   A screen opts an element in by giving it an hx-get and hx-trigger="rolecall:refresh",
   plus one attribute saying what it wants to hear about:

     data-rolecall-app="SWE/fern"   re-fetch when that Application changes
     data-rolecall-apps             re-fetch when any Application changes

   Both are also re-fetched on a full refresh: the server sends one when a page connects or
   reconnects, when a page has fallen behind, and when the shell's Rescan is pressed. The
   events name Application ids (paths under jobs/) only, never file contents. */
(function () {
  "use strict";

  if (!window.EventSource || !window.htmx) {
    return;
  }

  var REFRESH = "rolecall:refresh";
  var source = new EventSource("/events");

  function triggerAll(elements) {
    elements.forEach(function (element) {
      window.htmx.trigger(element, REFRESH);
    });
  }

  function optedIn(selector) {
    return Array.prototype.slice.call(document.querySelectorAll(selector));
  }

  source.addEventListener("changed", function (message) {
    var ids;
    try {
      ids = JSON.parse(message.data).applications || [];
    } catch (e) {
      return; // a message we cannot read is no reason to refresh the wrong rows
    }
    if (!ids.length) {
      return;
    }
    var changed = new Set(ids);
    optedIn("[data-rolecall-app]").forEach(function (element) {
      if (changed.has(element.getAttribute("data-rolecall-app"))) {
        window.htmx.trigger(element, REFRESH);
      }
    });
    triggerAll(optedIn("[data-rolecall-apps]"));
  });

  source.addEventListener("refresh", function () {
    triggerAll(optedIn("[data-rolecall-app], [data-rolecall-apps]"));
  });
})();
