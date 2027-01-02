/* A form meant for htmx can be sent a moment too early: while the page still loads, or just
   after a swap drew the form and before htmx has taken it over. The browser would then load a
   page with the typed text in its address. This holds such a submit back, and sends it once
   htmx is ready. It is loaded in the head, before anything can be pressed. */
(function () {
  "use strict";

  var TAKEN_BY_HTMX = 'form[hx-post], form[hx-get]:not([hx-trigger]), form[hx-get][hx-trigger*="submit"]';
  var waiting = new Map(); // each form held back, and the button that sent it

  document.addEventListener("submit", function (event) {
    var form = event.target;
    if (!form.matches(TAKEN_BY_HTMX)) {
      return;
    }
    if (event.defaultPrevented) { // by htmx, which has it now
      waiting.delete(form);
      return;
    }
    event.preventDefault();
    waiting.set(form, event.submitter);
  });

  document.addEventListener("htmx:afterProcessNode", function (event) {
    var form = event.target;
    if (waiting.has(form)) {
      setTimeout(function () { // once htmx has all of the form
        var button = waiting.get(form);
        if (!waiting.delete(form) || !form.isConnected) {
          return;
        }
        if (!button) {
          form.requestSubmit();
        } else if (button.form === form) {
          button.click(); // htmx learns from a click which button it was, and so what was chosen
        } // else what was pressed has gone. Nothing is sent, and the Owner can press again.
      });
    }
  });
})();
