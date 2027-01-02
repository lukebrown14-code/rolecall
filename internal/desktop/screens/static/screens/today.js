/* Today's script. The page is the server's; this keeps its times true and its one fold open.

   Markup it answers to (templates/today/body.html):
     #today    asks for itself again on rolecall:refresh
     #missed   the fold of ads that closed: it stays as the Owner left it */
(function () {
  "use strict";

  var MINUTE = 60 * 1000;
  var missedOpen = false;

  function byId(id) {
    return document.getElementById(id);
  }

  // "in 40 min" and what is late change with the clock alone. A page the Owner is in the
  // middle of something on waits for the next minute.
  window.setInterval(function () {
    var busy = document.hidden || document.querySelector("dialog[open], details.menu[open]");
    if (!busy && window.htmx && byId("today")) {
      window.htmx.trigger(byId("today"), "rolecall:refresh");
    }
  }, MINUTE);

  document.addEventListener("toggle", function (event) {
    if (event.target.id === "missed" && event.target.isConnected) {
      missedOpen = event.target.open;
    }
  }, true);

  ["htmx:afterSwap", "htmx:oobAfterSwap"].forEach(function (name) {
    document.addEventListener(name, function () {
      if (missedOpen && byId("missed")) {
        byId("missed").open = true;
      }
    });
  });

  // A count in the sentence goes to its place on the page, which may be folded away.
  document.addEventListener("click", function (event) {
    if (event.target.closest('#today a[href="#missed"]') && byId("missed")) {
      byId("missed").open = true;
    }
  });
})();
