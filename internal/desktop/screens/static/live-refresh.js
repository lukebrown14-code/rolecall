/* Live refresh for the Desktop app. htmx 2 has no SSE support, so this small client opens
   the server's /events stream and turns its events into htmx requests (internal/desktop/screens/live_refresh.go).

   A screen opts an element in by giving it an hx-get and hx-trigger="rolecall:refresh",
   plus one attribute saying what it wants to hear about:

     data-rolecall-app="SWE/fern"   re-fetch when that Application changes
     data-rolecall-apps             re-fetch when any Application changes

   Both are also re-fetched on a full refresh: the server sends one when a page connects
   without the current version, when a page has fallen behind, and when Rescan is pressed. The
   events name Application ids (paths under jobs/) only, never file contents.

   The stream is open only while the tab is showing. A browser allows about six connections
   to one server and a stream holds one, so streams in hidden tabs would leave none for any
   tab to load a page. A tab that shows again reconnects with the version it last had, and is
   sent a full refresh only if something has changed since. */
(function () {
  "use strict";

  if (!window.EventSource || !window.htmx) {
    return;
  }

  var REFRESH = "rolecall:refresh";
  var address = document.currentScript.getAttribute("data-events");
  var source = null;

  // The version of the Workspace this page shows, or "" to be sent a full refresh. It is not
  // trusted after a minute hidden, because what is due also changes with the clock.
  var MAX_HIDDEN = 60 * 1000;
  var version = document.currentScript.getAttribute("data-version");
  var seenAt = Date.now();

  function on(name, handle) {
    source.addEventListener(name, function (message) {
      version = message.lastEventId;
      handle(message);
    });
  }

  // A refresh that another script turned down, or that failed, leaves the page behind. The
  // window hears of a swap after every listener on the document has had its say.
  function missed(event) {
    var cause = event.detail.requestConfig.triggeringEvent;
    if (cause && cause.type === REFRESH && (event.type !== "htmx:beforeSwap" || !event.detail.shouldSwap)) {
      version = "";
    }
  }
  ["htmx:beforeSwap", "htmx:responseError", "htmx:sendError"].forEach(function (name) {
    window.addEventListener(name, missed);
  });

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
      seenAt = Date.now();
    } else if (!document.hidden && !source) {
      var since = Date.now() - seenAt < MAX_HIDDEN ? version : "";
      source = new EventSource(address + "?since=" + encodeURIComponent(since));
      source.addEventListener("error", function () {
        // Closed for good, as when the desktop window keeps a page that was being left.
        if (source === this && source.readyState === EventSource.CLOSED) {
          source = null;
          setTimeout(followVisibility, 1000);
        }
      });
      on("changed", onChanged);
      on("refresh", onRefresh);
      on("handoff", onHandoff);
      on("reminders", function () {
        triggerAll(optedIn("[data-rolecall-reminders]"));
      });
    }
  }

  document.addEventListener("visibilitychange", followVisibility);
  followVisibility();
})();
