/* Live refresh for the Desktop app. htmx 2 has no SSE support, so this small client opens
   the server's /events stream and turns its events into htmx requests (internal/desktop/screens/live_refresh.go).

   A screen opts an element in by giving it an hx-get and hx-trigger="rolecall:refresh",
   plus one attribute saying what it wants to hear about:

     data-rolecall-app="SWE/fern"   re-fetch when that Application changes
     data-rolecall-apps             re-fetch when any Application changes

   Both are also re-fetched on a full refresh: the server sends one when a page connects or
   reconnects, when a page has fallen behind, and when Rescan is pressed. The
   events name Application ids (paths under jobs/) only, never file contents.

   The stream is open only while the tab is showing. A browser allows about six connections
   to one server and a stream holds one, so streams in hidden tabs would leave none for any
   tab to load a page. A tab that shows again reconnects, and so is sent a full refresh. */
(function () {
  "use strict";

  if (!window.EventSource || !window.htmx) {
    return;
  }

  var REFRESH = "rolecall:refresh";
  var address = document.currentScript.getAttribute("data-events");
  var source = null;

  function triggerAll(elements) {
    elements.forEach(function (element) {
      window.htmx.trigger(element, REFRESH);
    });
  }

  function optedIn(selector) {
    return Array.prototype.slice.call(document.querySelectorAll(selector));
  }

  function onChanged(message) {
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
  }

  function onHandoff() {
    triggerAll(optedIn("[data-rolecall-handoff]"));
  }

  function onRefresh() {
    // Leave inline Profile editors alone until the Owner closes or saves them.
    triggerAll(optedIn("[data-rolecall-app], [data-rolecall-apps], [data-rolecall-handoff], [data-rolecall-reminders], [data-rolecall-profile]:not(:has(.profile-history details[open]))"));
  }

  function followVisibility() {
    if (document.hidden && source) {
      source.close();
      source = null;
    } else if (!document.hidden && !source) {
      source = new EventSource(address);
      source.addEventListener("changed", onChanged);
      source.addEventListener("refresh", onRefresh);
      source.addEventListener("handoff", onHandoff);
      source.addEventListener("reminders", function () {
        triggerAll(optedIn("[data-rolecall-reminders]"));
      });
    }
  }

  document.addEventListener("visibilitychange", followVisibility);
  followVisibility();
})();
