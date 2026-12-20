/* The little the shell needs a script for. Everything else is HTML, htmx and CSS. It keeps
   no state of its own beyond the page, and adds no keyboard shortcuts.

   Markup it answers to (internal/desktop/screens/README.md):
     #more-panel            Arrows, Home and End move through More
     [data-pane-switch]     a narrow window: the queue or the record
     .queue-row             choosing a row shows its record
     [data-focus-record]    the record alone, the queue hidden
     #dialog-body           a swap opens the dialog, an empty one closes it
     [data-draft]           unsaved text the page must not replace or drop quietly */
(function () {
  "use strict";

  var NARROW = "(max-width: 57rem)";
  var REFRESH = "rolecall:refresh";

  function all(root, selector) {
    return Array.prototype.slice.call(root.querySelectorAll(selector));
  }

  function byId(id) {
    return document.getElementById(id);
  }

  // Whether anyone has typed or chosen something in root that the server did not draw.
  function edited(root) {
    return all(root, "input, textarea, select").some(function (field) {
      if (field.type === "radio") {
        return false; // picking between choices is not typing that can be lost
      }
      if (field.type === "checkbox") {
        return field.checked !== field.defaultChecked;
      }
      if (field.options) {
        var drawn = all(field, "option").findIndex(function (o) { return o.defaultSelected; });
        return field.selectedIndex !== Math.max(drawn, 0);
      }
      return field.value !== field.defaultValue;
    });
  }

  function hasDraft(root) {
    return edited(root) || root.querySelector("[data-draft]") !== null;
  }

  // Escape in a dialog is caught as a key, not as the dialog's "cancel": a browser lets a
  // page refuse that only once, so a second Escape would drop the draft.
  function onEscape(event, dialog) {
    var question = dialog.querySelector("[data-discard]");
    if (question && !question.hidden) {
      event.preventDefault();
      keepEditing(dialog);
    } else if (askBeforeClosing(dialog)) {
      event.preventDefault();
    }
  }

  document.addEventListener("keydown", function (event) {
    var dialog = event.key === "Escape" && event.target.closest("dialog");
    if (dialog) {
      onEscape(event, dialog);
      return;
    }
    // More: the popover opens and closes by itself; DESIGN.md also asks for these keys.
    var panel = event.target.closest("#more-panel");
    var step = { ArrowDown: 1, ArrowUp: -1, Home: 0, End: 0 }[event.key];
    if (!panel || step === undefined) {
      return;
    }
    var items = all(panel, "a[href], button");
    var next = (items.indexOf(document.activeElement) + step + items.length) % items.length;
    if (event.key === "Home") {
      next = 0;
    } else if (event.key === "End") {
      next = items.length - 1;
    }
    event.preventDefault();
    items[next].focus();
  });

  function queueToggle(button) {
    var visible = !button.closest(".split.focused");
    button.setAttribute("aria-expanded", String(visible));
    button.title = visible ? "Hide queue" : "Show queue";
    button.setAttribute("aria-label", button.title);
  }

  document.addEventListener("click", function (event) {
    if (event.target.closest("[data-dismiss-lead]")) {
      byId("feedback").replaceChildren();
      (document.querySelector(".queue-add button") || byId("main")).focus();
      return;
    }
    var split = event.target.closest(".split");
    var keep = event.target.closest("[data-keep-editing]");
    if (keep) {
      keepEditing(keep.closest("dialog"));
    }
    if (!split) {
      return;
    }
    if (event.target.closest("[data-pane-switch]")) {
      var list = split.getAttribute("data-pane") !== "list";
      split.setAttribute("data-pane", list ? "list" : "record");
      var current = split.querySelector('.queue-row[aria-current="true"]');
      var entry = current && current.getClientRects().length ? current : split.querySelector("[data-pane-focus]");
      (list ? entry || byId("rows") : byId("record")).focus({preventScroll: split.dataset.screen === "pipeline"});
    }
    if (event.target.closest(".queue-row") && split.dataset.screen !== "pipeline") {
      split.setAttribute("data-pane", "record");
    }
    var focus = event.target.closest("[data-focus-record]");
    if (focus) {
      split.classList.toggle("focused");
      queueToggle(focus);
    }
  });

  document.addEventListener("htmx:beforeSwap", function (event) {
    var request = event.detail.requestConfig;
    var cause = request.triggeringEvent;
    // Live refresh never takes away what someone is writing.
    if (cause && cause.type === REFRESH && hasDraft(event.detail.target)) {
      event.detail.shouldSwap = false;
      return;
    }
    request.openDetails = all(event.detail.target, "details[open][id]").map(function (d) { return d.id; });
  });

  document.addEventListener("htmx:afterSwap", function (event) {
    // Disclosures the Owner opened stay open.
    (event.detail.requestConfig.openDetails || []).forEach(function (id) {
      var details = byId(id);
      if (details) {
        details.open = true;
      }
    });
    if (event.detail.target.id === "dialog-body") {
      var dialog = byId("dialog");
      if (!event.detail.target.firstElementChild) {
        dialog.close();
      } else if (!dialog.open) {
        dialog.showModal();
      }
    }
  });

  document.addEventListener("htmx:afterSettle", function (event) {
    all(document, "[data-focus-record]").forEach(queueToggle);
    if (event.detail.target.id === "dialog-body" && event.detail.requestConfig.elt.matches(".add-form")) {
      var link = document.querySelector("[data-saved-lead] a");
      if (link && !byId("dialog").open) {
        link.focus();
      }
    }
    // A row chosen by keyboard, or in a window that then hides the queue, takes focus to
    // the record's main action.
    var request = event.detail.requestConfig;
    var record = byId("record");
    if (request && request.elt.matches(".record-follow-up")) {
      var undo = document.querySelector("#feedback button[aria-label]");
      var retry = byId("record-followed-up");
      if (undo || retry) {
        (undo || retry).focus();
      }
      return;
    }
    if (!record || !request || !request.elt.classList.contains("queue-row")) {
      return;
    }
    var keyboard = request.triggeringEvent && request.triggeringEvent.detail === 0;
    if (keyboard || window.matchMedia(NARROW).matches || record.closest('[data-screen="pipeline"]')) {
      (record.querySelector("[data-row-focus]") || byId("record-move") || record).focus();
    }
  });

  // Closing a dialog that holds a draft asks first.
  function askBeforeClosing(dialog) {
    var question = dialog.querySelector("[data-discard]");
    if (!question || !hasDraft(dialog)) {
      return false;
    }
    if (question.hidden) {
      question.returnFocus = document.activeElement;
      question.siblings = Array.from(question.parentElement.children).filter(function (element) {
        return element !== question && !element.inert;
      });
      question.siblings.forEach(function (element) { element.inert = true; });
    }
    question.hidden = false;
    question.querySelector("[data-keep-editing]").focus();
    return true;
  }

  function keepEditing(dialog) {
    var question = dialog.querySelector("[data-discard]");
    question.hidden = true;
    question.siblings.forEach(function (element) { element.inert = false; });
    var field = question.returnFocus;
    if (!field || !field.matches("input, textarea, select")) {
      field = dialog.querySelector("input:not([type=hidden]), textarea, select");
    }
    if (field) {
      field.focus();
    }
  }

  function onClose(event) {
    byId("dialog-body").replaceChildren();
    // The browser gives focus back to what opened the dialog; if that has been redrawn
    // away, go to the record, or the screen.
    if (!document.activeElement || document.activeElement === document.body) {
      (byId("record") || byId("main")).focus({ preventScroll: true });
    }
  }

  document.addEventListener("submit", function (event) { // Close and Cancel
    var discard = event.submitter && event.submitter.hasAttribute("data-discard-confirm");
    if (event.target.id === "dialog-close" && !discard && askBeforeClosing(event.target.closest("dialog"))) {
      event.preventDefault();
    }
  });

  var dialog = byId("dialog");
  if (dialog) {
    dialog.addEventListener("close", onClose);
  }

  // A refused or unanswered request is said out loud, in the dialog if one is open.
  function say(event, message) {
    var form = event.detail.requestConfig.elt;
    if (form.isConnected && form.matches(".record-follow-up")) {
      form.querySelector(".follow-up-error").textContent = message;
      return;
    }
    var open = byId("dialog");
    var error = open && open.open && open.querySelector("[data-dialog-error]");
    if (error) {
      error.textContent = message;
      return;
    }
    var box = document.createElement("div");
    box.className = "feedback-box";
    box.textContent = message;
    byId("feedback").replaceChildren(box);
  }

  document.addEventListener("htmx:responseError", function (event) {
    var answer = (event.detail.xhr.responseText || "").trim();
    say(event, answer.slice(0, 300) || "Rolecall could not do that. Reload the page and try again.");
  });
  document.addEventListener("htmx:sendError", function (event) {
    say(event, "Rolecall is not answering. Check that the Rolecall app is still running.");
  });
})();
