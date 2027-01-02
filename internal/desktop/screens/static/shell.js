/* The little the shell needs a script for. Everything else is HTML, htmx and CSS. It keeps
   no state of its own beyond the page.

   Markup it answers to (internal/desktop/screens/README.md):
     #dialog-body           a swap opens the dialog, an empty one closes it
     [data-draft]           unsaved text the page must not replace or drop quietly
     [data-keep-drafts]     a page of small forms: one saved leaves the others' text alone
     form[data-typed]       fields that show Save and Cancel ([data-save]) once edited; Escape
                            cancels too, unless it is "keep", for a form that holds a lot
     [data-list-box]        a list ([data-list]) a form edits before saving: [data-list-add],
                            [data-list-up] and [data-list-remove] act on it, <template> is a new
                            item, and [data-n] is a name with the item's number for its #
     form[data-settled]     waits until its article holds no other unsaved text; with "rename",
                            only when it changes the name
     details[data-once]     a form that folds away once it is saved or cancelled
     a[data-abandon]        a link that means to leave unsaved text behind
     details.menu           a small menu: Escape, a click elsewhere or a choice closes it
     [data-copy]            copies that text, and says [data-copied]; in a dialog, in its
                            [data-dialog-echo]
     form[data-round]       a dialog that goes on to the next thing: a click or a held key meant
                            for the last one is dropped
     [data-setting]         a row; focus lost to a redraw goes back to it */
(function () {
  "use strict";

  var REFRESH = "rolecall:refresh";
  var FIELD = "input:not([type=hidden]), textarea, select";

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

  function focusField(dialog) {
    var field = !dialog.querySelector("[autofocus]") && dialog.querySelector(FIELD);
    if (field) {
      field.focus();
    }
  }

  function hasDraft(root) {
    return edited(root) || root.querySelector("[data-draft]") !== null;
  }

  // Whether leaving this page would lose something typed on it: a page of settings, or a note,
  // a question or an ad on a record.
  function unsaved() {
    return drafts().length > 0 || all(document, ".note-form, .ask-form").some(hasDraft);
  }

  // The forms on a page of settings whose text is not saved.
  function drafts() {
    var page = document.querySelector("[data-keep-drafts]");
    return page ? all(page, "form[id]").filter(hasDraft) : [];
  }

  // Redrawing the page after one form is saved must not take the text out of another. htmx
  // moves an element marked hx-preserve across a swap whole, with the values its form was
  // drawn with, so saving it later still notices a change made meanwhile. False means the new
  // page has no place for one of them.
  function keepDrafts(detail, sender) {
    var kept = drafts().filter(function (form) { return form !== sender; });
    if (!kept.length) {
      return true;
    }
    var answer = new DOMParser().parseFromString(detail.serverResponse, "text/html");
    var placed = kept.filter(function (form) {
      var drawn = answer.getElementById(form.id);
      if (drawn) {
        drawn.setAttribute("hx-preserve", "true");
      }
      return drawn;
    });
    detail.serverResponse = answer.body.innerHTML;
    return placed.length === kept.length;
  }

  function showSave(form) {
    if (form.hasAttribute("data-typed")) {
      form.querySelector("[data-save]").hidden = !hasDraft(form);
    }
  }

  function fieldsOf(form) {
    return all(form, "input:not([type=hidden]), textarea");
  }

  // Cancel puts a typed field back to what was drawn and takes its refusal away.
  function cancel(form) {
    form.reset();
    all(form, "[data-list][data-draft]").forEach(function (list) {
      list.innerHTML = list.drawn;
      list.removeAttribute("data-draft");
    });
    showSave(form);
    fieldsOf(form).forEach(function (field) {
      field.removeAttribute("aria-invalid");
      var status = byId(field.getAttribute("aria-describedby"));
      if (status) {
        all(status, ".error-text, .setting-conflict").forEach(function (note) { note.remove(); });
      }
    });
    var fold = form.closest("details[data-once]");
    if (fold) {
      fold.open = false;
      fold.querySelector("summary").focus();
    } else if (fieldsOf(form).length) {
      fieldsOf(form)[0].focus();
    }
  }

  // A list edited before it is saved. What was drawn is kept for Cancel.
  function changeList(button) {
    var box = button.closest("[data-list-box]");
    var list = box.querySelector("[data-list]");
    var item = button.closest("[data-list] > *");
    var focus = box.querySelector("[data-list-text]") || box.querySelector("[data-list-add]");
    if (!list.hasAttribute("data-draft")) {
      list.drawn = list.innerHTML;
    }
    if (button.hasAttribute("data-list-up")) {
      item.previousElementSibling.before(item);
      focus = item.previousElementSibling ? button : item.querySelector("textarea");
    } else if (button.hasAttribute("data-list-remove")) {
      item.remove();
    } else {
      item = box.querySelector("template").content.firstElementChild.cloneNode(true);
      var typed = box.querySelector("[data-list-text]");
      if (typed) {
        var text = typed.value.trim();
        if (!text) {
          typed.focus();
          return;
        }
        item.querySelector("span").textContent = text;
        item.querySelector("input").value = text;
        item.querySelector("button").setAttribute("aria-label", "Remove " + text);
        typed.value = "";
      }
      list.append(item);
      focus = typed || item.querySelector("textarea");
    }
    Array.from(list.children).forEach(function (child, i) {
      all(child, "[data-n]").forEach(function (part) {
        part.setAttribute("aria-label", part.getAttribute("data-n").replace("#", i + 1));
      });
    });
    list.setAttribute("data-draft", "");
    showSave(button.form);
    focus.focus();
  }

  document.addEventListener("input", function (event) {
    var form = event.target.closest("form[data-typed]");
    if (form) {
      showSave(form);
    }
  });

  document.addEventListener("click", function (event) {
    var change = event.target.closest("[data-list-add], [data-list-up], [data-list-remove]");
    if (change) {
      changeList(change);
    }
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
      var refused = status.querySelector(".error-text");
      var only = refused && refused.getAttribute("data-field");
      all(document, '[aria-describedby="' + status.id + '"]').forEach(function (field) {
        if (refused && field.form && (only ? field.name === only : edited(field.form))) {
          field.setAttribute("aria-invalid", "true");
          if (only) {
            field.focus();
          }
        } else {
          field.removeAttribute("aria-invalid");
        }
      });
    }
  });

  // Ctrl or Cmd with F filters the list in view, and from anywhere else opens Search.
  document.addEventListener("keydown", function (event) {
    if (!(event.ctrlKey || event.metaKey) || event.shiftKey || event.altKey || event.key.toLowerCase() !== "f" || document.querySelector("dialog[open]")) {
      return;
    }
    var filter = byId("q");
    event.preventDefault();
    if (filter && filter.getClientRects().length) {
      filter.focus();
      filter.select();
    } else {
      document.querySelector(".spine-search").click();
    }
  });

  // Ctrl or Cmd with Z takes back the last change. In a field it is the field's own.
  document.addEventListener("keydown", function (event) {
    if (!(event.ctrlKey || event.metaKey) || event.shiftKey || event.altKey || event.repeat || event.key.toLowerCase() !== "z" ||
        document.querySelector("dialog[open]") || event.target.closest("textarea, input:not([type=checkbox], [type=radio])")) {
      return;
    }
    var undo = document.querySelector("#undo-last button");
    if (undo) {
      event.preventDefault();
      undo.click();
    }
  });

  // A new page takes the keyboard with it: to the row of the record just left, else to its title.
  function arrive() {
    var moved = window.navigation && window.navigation.activation && window.navigation.activation.from;
    var from = moved && moved.url || document.referrer;
    var waiting = all(document, "[autofocus]").some(function (field) { return field.getClientRects().length; });
    if (!from || window.location.hash || waiting || document.activeElement !== document.body) {
      return;
    }
    var left = new URL(from).searchParams.get("app");
    var row = left && !new URLSearchParams(window.location.search).has("app") && all(document, "main [data-tick], main a[href]").find(function (entry) {
      return entry.href ? new URL(entry.href).searchParams.get("app") === left : entry.value === left;
    });
    if (row) {
      row = !row.href && row.closest("tr").querySelector(".row-title") || row;
      row.scrollIntoView({ block: "center" });
    } else {
      row = document.querySelector("main h1") || byId("main");
      row.tabIndex = -1;
    }
    row.focus({ preventScroll: true });
  }
  arrive();

  // A link away from unsaved text asks first.
  document.addEventListener("click", function (event) {
    var link = event.target.closest("a[href]");
    if (!link || event.button || event.ctrlKey || event.metaKey || event.shiftKey || link.target || link.hasAttribute("download") || link.hasAttribute("data-abandon") ||
        link.getAttribute("href").charAt(0) === "#" || !unsaved()) {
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

  // Removing or renaming an entry leaves unsaved text in its other menus nowhere to go.
  document.addEventListener("submit", function (event) {
    var form = event.target;
    var kind = form.getAttribute("data-settled");
    if (kind === null || kind === "rename" && form.elements.name.value === form.elements.name.defaultValue) {
      return;
    }
    var box = form.closest("article");
    if (drafts().some(function (other) { return other !== form && box.contains(other); })) {
      event.preventDefault();
      event.stopImmediatePropagation();
      tell("Save or cancel the other changes in this box first.");
    }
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

  // A menu closes when it is left or used. Focus goes to what opened it, which is also where
  // a dialog it opens gives focus back.
  function closeMenu(menu) {
    menu.querySelector("summary").focus();
    menu.open = false;
  }

  document.addEventListener("click", function (event) {
    all(document, "details.menu[open]").forEach(function (menu) {
      if (!menu.contains(event.target)) {
        menu.open = false;
      } else if (event.target.closest(".menu-list button, .menu-list a")) {
        closeMenu(menu);
      }
    });
  });

  document.addEventListener("keydown", function (event) {
    var dialog = event.key === "Escape" && event.target.closest("dialog");
    if (dialog) {
      onEscape(event, dialog);
      return;
    }
    var typed = event.key === "Escape" && event.target.closest('form[data-typed=""]');
    if (typed && edited(typed)) {
      event.preventDefault();
      cancel(typed);
      return;
    }
    var menu = event.key === "Escape" && event.target.closest("details.menu[open]");
    if (menu) {
      event.preventDefault();
      closeMenu(menu);
    }
  });

  document.addEventListener("click", function (event) {
    if (event.target.closest("[data-dismiss-lead]")) {
      byId("feedback").replaceChildren();
      (document.querySelector(".spine-add") || byId("main")).focus();
      return;
    }
    var keep = event.target.closest("[data-keep-editing]");
    if (keep) {
      keepEditing(keep.closest("dialog"));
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
      var kept = keepDrafts(event.detail, request.elt);
    }
    // Live refresh never takes away what someone is writing.
    if (cause && cause.type === REFRESH && (target === page ? !kept : hasDraft(target))) {
      event.detail.shouldSwap = false;
      return;
    }
    // Menus left open stay open, unless this one is done.
    var once = request.elt.closest("details[data-once]");
    request.openDetails = all(page || target, "details[open][id]").filter(function (d) {
      return d !== once;
    }).map(function (d) { return d.id; });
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
        focusField(dialog); // rather than Close, which comes first
      }
    }
  });

  document.addEventListener("htmx:afterSettle", function (event) {
    returnToSetting(event.detail.requestConfig.settingRow);
    if (event.detail.target.id === "dialog-body" && byId("dialog").open && document.activeElement === document.body) {
      focusField(byId("dialog")); // it was refused, and the button pressed is redrawn
    }
    if (event.detail.target.id === "dialog-body" && event.detail.requestConfig.elt.matches(".add-form")) {
      var link = document.querySelector("[data-saved-lead] a");
      if (link && !byId("dialog").open) {
        link.focus();
      }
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
      field = dialog.querySelector(FIELD);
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

  function tell(message) {
    var box = document.createElement("div");
    box.className = "feedback-box";
    box.textContent = message;
    byId("feedback").replaceChildren(box);
  }

  // Nothing behind a dialog is read out, so a dialog says it itself.
  function tellCopied(message) {
    var echo = byId("dialog").open && document.querySelector("#dialog [data-dialog-echo]");
    if (echo) {
      echo.textContent = message;
    } else {
      tell(message);
    }
  }

  function copyText(button) {
    var fallback = button.nextElementSibling;
    fallback = fallback && fallback.hasAttribute("data-copy-fallback") ? fallback : null;
    document.querySelectorAll("[data-copy-fallback]").forEach(function (text) {
      text.hidden = true;
    });
    var text = button.getAttribute("data-copy");
    navigator.clipboard.writeText(text).then(function () {
      tellCopied(button.getAttribute("data-copied"));
    }, function () {
      if (fallback) {
        fallback.hidden = false;
        tellCopied("Not copied. Select the prompt shown below the button.");
      } else {
        tellCopied("Not copied. It is " + text);
      }
    });
  }

  document.addEventListener("click", function (event) {
    var copy = event.target.closest("[data-copy]");
    if (copy) {
      copyText(copy);
    }
  });

  // The second half of a double click never answers for the next company.
  var roundDrawn = 0;
  document.addEventListener("htmx:afterSwap", function (event) {
    if (event.detail.target.querySelector("form[data-round]")) {
      roundDrawn = performance.now();
    }
  });
  document.addEventListener("click", function (event) {
    if (event.target.closest("form[data-round] button") && performance.now() - roundDrawn < 350) {
      event.preventDefault();
      event.stopImmediatePropagation();
    }
  }, true);
  document.addEventListener("keydown", function (event) {
    if (event.repeat && event.key === "Enter" && event.target.closest("form[data-round]")) {
      event.preventDefault();
    }
  });

  var NOT_ANSWERING = "Rolecall is not answering. Check that the Rolecall app is still running.";

  function refusal(xhr) {
    var answer = (xhr.responseText || "").trim();
    return answer.slice(0, 300) || "Rolecall could not do that. Reload the page and try again.";
  }

  function words(note) {
    return note.textContent.trim().replace(/\s+/g, " ");
  }

  // The refusal a piece of a page holds, or "".
  function refusalIn(root) {
    var note = all(root, '[role="alert"], .error-text').find(words);
    return note ? words(note) : "";
  }

  // Refusals a record shows, to be said once live refresh draws it again without them.
  var shown = [];

  function sayLost() {
    setTimeout(function () { // after the whole answer, which may empty the feedback box
      shown = shown.filter(function (refusal) {
        if (!refusal.note.isConnected) {
          tell(refusal.message);
        }
        return refusal.note.isConnected;
      });
    });
  }
  document.addEventListener("htmx:afterSwap", sayLost);
  document.addEventListener("htmx:oobAfterSwap", sayLost);

  // A request that failed is said beside what sent it, in the dialog if one is open, else
  // in the feedback box.
  function sayFailure(form, message) {
    var open = form.isConnected && byId("dialog");
    var error = open && open.open && open.querySelector("[data-dialog-error]");
    if (error) {
      error.textContent = message;
    } else {
      tell(message);
    }
  }

  // A refusal the answer draws in the record is left there while it is on the page.
  function sayRecordRefusal(message) {
    var note = all(byId("record-body") || document, '[role="alert"]').find(function (n) { return words(n) === message; });
    if (note) {
      shown.push({ note: note, message: message });
    } else {
      tell(message);
    }
  }

  // A refusal drawn for a place that is no longer on the page is said instead.
  function sayRefusal(answer) {
    var message = refusalIn(answer);
    if (message) {
      tell(message);
    }
  }

  document.addEventListener("htmx:oobErrorNoTarget", function (event) {
    sayRefusal(event.detail.content);
  });

  // htmx's own events go to the form that sent a request, and the page hears nothing once
  // that form has gone, as when its dialog was closed or live refresh redrew it. So each
  // request is heard here. A read whose form has gone says nothing; a change is still said.
  document.addEventListener("htmx:beforeSend", function (event) {
    var xhr = event.detail.xhr;
    var form = event.detail.elt;
    var change = event.detail.requestConfig.verb !== "get";
    var place = event.detail.target;
    var inRecord = change && form.closest("#record-body");
    var gone = false;
    function read() {
      return new DOMParser().parseFromString(xhr.responseText, "text/html");
    }
    function failed(message) {
      if (change || form.isConnected) {
        sayFailure(form, message);
      }
    }
    if (change) {
      // Saving again replaces what was refused before.
      shown = shown.filter(function (refusal) {
        return !form.contains(refusal.note) && !place.contains(refusal.note);
      });
    }
    xhr.addEventListener("readystatechange", function () { // before htmx draws the answer
      gone = !place.isConnected;
    });
    xhr.addEventListener("load", function () {
      if (xhr.status >= 400) {
        failed(refusal(xhr));
      } else if (change && xhr.responseText) {
        if (inRecord) {
          var message = refusalIn(read());
          if (message) {
            sayRecordRefusal(message);
          }
        } else if (gone) {
          sayRefusal(read());
        }
      }
    });
    xhr.addEventListener("error", function () {
      failed(NOT_ANSWERING);
    });
  });
})();
