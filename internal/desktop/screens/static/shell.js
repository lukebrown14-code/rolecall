/* The little the shell needs a script for. Everything else is HTML, htmx and CSS. It keeps
   no state of its own beyond the page, and adds no keyboard shortcuts.

   Markup it answers to (internal/desktop/screens/README.md):
     #more-panel            Arrows, Home and End move through More
     [data-pane-switch]     a narrow window: the queue or the record
     .queue-row             choosing a row shows its record
     [data-focus-record]    the record alone, the queue hidden
     #dialog-body           a swap opens the dialog, an empty one closes it
     [data-draft]           unsaved text the page must not replace or drop quietly
     [data-keep-drafts]     a page of small forms: one saved leaves the others' text alone
     form[data-typed]       fields that show Save and Cancel ([data-save]) once edited
     [data-setting]         a row; focus lost to a redraw goes back to it */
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
      if (field.type === "radio" || field.hasAttribute("data-instant")) {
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

  // The forms on a page of settings whose text is not saved.
  function drafts() {
    var page = document.querySelector("[data-keep-drafts]");
    return page ? all(page, "form[id]").filter(hasDraft) : [];
  }

  // Redrawing the page after one form is saved must not take the text out of another. htmx
  // moves an element marked hx-preserve across a swap whole, with the values its form was
  // drawn with, so saving it later still notices a change made meanwhile.
  function keepDrafts(detail, sender) {
    var kept = drafts().filter(function (form) { return form !== sender; });
    if (!kept.length) {
      return;
    }
    var answer = new DOMParser().parseFromString(detail.serverResponse, "text/html");
    kept.forEach(function (form) {
      var drawn = answer.getElementById(form.id);
      if (drawn) {
        drawn.setAttribute("hx-preserve", "true");
      }
    });
    detail.serverResponse = answer.body.innerHTML;
  }

  function showSave(form) {
    form.querySelector("[data-save]").hidden = !edited(form);
  }

  function fieldsOf(form) {
    return all(form, "input:not([type=hidden]), textarea");
  }

  // Cancel puts a typed field back to what was drawn and takes its refusal away.
  function cancel(form) {
    form.reset();
    showSave(form);
    fieldsOf(form).forEach(function (field) {
      field.removeAttribute("aria-invalid");
      all(byId(field.getAttribute("aria-describedby")), ".error-text, .setting-conflict").forEach(function (note) { note.remove(); });
    });
    fieldsOf(form)[0].focus();
  }

  document.addEventListener("input", function (event) {
    var form = event.target.closest("form[data-typed]");
    if (form) {
      showSave(form);
    }
  });

  document.addEventListener("click", function (event) {
    var button = event.target.closest("[data-cancel], [data-take-theirs]");
    if (!button) {
      return;
    }
    var form = button.form || byId(button.getAttribute("data-take-theirs"));
    cancel(form);
    if (button.hasAttribute("data-take-theirs")) {
      window.htmx.trigger(form.closest("[data-keep-drafts]"), REFRESH);
    }
  });

  // A refusal fills a row's status line. The field it is about says so too.
  document.addEventListener("htmx:oobAfterSwap", function (event) {
    var status = event.detail.target;
    if (status && status.matches(".setting-status")) {
      var refused = status.querySelector(".error-text") !== null;
      all(document, '[aria-describedby="' + status.id + '"]').forEach(function (field) {
        if (refused && field.form && edited(field.form)) {
          field.setAttribute("aria-invalid", "true");
        } else {
          field.removeAttribute("aria-invalid");
        }
      });
    }
  });

  // A link away from unsaved text asks first.
  document.addEventListener("click", function (event) {
    var link = event.target.closest("a[href]");
    if (!link || event.button || event.ctrlKey || event.metaKey || event.shiftKey || link.target || link.hasAttribute("download") ||
        link.getAttribute("href").charAt(0) === "#" || !drafts().length) {
      return;
    }
    event.preventDefault();
    var ask = byId("leave");
    ask.returnValue = "";
    ask.onclose = function () {
      if (ask.returnValue === "leave") {
        window.location.assign(link.href);
      }
    };
    ask.showModal();
  }, true);

  // The server says how the page should look after a change to it, so nothing is reloaded.
  document.addEventListener("rolecall:appearance", function (event) {
    document.documentElement.className = event.detail.root;
  });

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
    var typed = event.key === "Escape" && event.target.closest("form[data-typed]");
    if (typed && edited(typed)) {
      event.preventDefault();
      cancel(typed);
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
    var page = document.querySelector("[data-keep-drafts]");
    var target = event.detail.target;
    if (page) {
      var row = document.activeElement.closest("[data-setting]");
      request.settingRow = row && row.getAttribute("data-setting");
      keepDrafts(event.detail, request.elt);
    }
    // Live refresh never takes away what someone is writing.
    if (cause && cause.type === REFRESH && target !== page && hasDraft(target)) {
      event.detail.shouldSwap = false;
      return;
    }
    request.openDetails = all(page || target, "details[open][id]").map(function (d) { return d.id; });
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
        dialog.openerId = document.activeElement.id;
        dialog.showModal();
      }
    }
  });

  document.addEventListener("htmx:afterSettle", function (event) {
    all(document, "[data-focus-record]").forEach(queueToggle);
    returnToSetting(event.detail.requestConfig.settingRow);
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

  // The button just pressed may be gone from the redrawn page, as an Undo is once used. The
  // keyboard then carries on from the setting it was in.
  function returnToSetting(id) {
    if (!id || document.activeElement !== document.body) {
      return;
    }
    var row = document.querySelector('[data-setting="' + id + '"]');
    var next = row && (row.querySelector('[data-refocus], [aria-pressed="true"]') || all(row, "input:not([type=hidden]), textarea, select, button, a[href]").find(function (field) {
      return field.getClientRects().length > 0;
    }));
    (next || byId("main")).focus({ preventScroll: true });
  }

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
    // away, go to what was drawn in its place, the record, or the screen.
    if (!document.activeElement || document.activeElement === document.body) {
      (event.target.openerId && byId(event.target.openerId) || byId("record") || byId("main")).focus({ preventScroll: true });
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
