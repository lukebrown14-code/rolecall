/* The little the shell needs a script for. Everything else is HTML, htmx and CSS. It keeps
   no state of its own beyond the page, and adds no keyboard shortcuts.

   Markup it answers to (internal/desktop/screens/README.md):
     #more-panel            Arrows, Home and End move through More
     [data-pane-switch]     a narrow window: the queue or the record
     .queue-row             choosing a row shows its record
     [data-focus-record]    the record alone, the queue hidden
     #dialog-body           a swap opens the dialog, an empty one closes it
     [data-draft]           unsaved text the page must not replace or drop quietly
     form[data-answered]    set by this script: its answer, below it, is carried along too
     [data-keep-drafts]     a page of small forms: one saved leaves the others' text alone
     #record form[id]       the same for the record's forms; without an id it holds no draft. Its
                            hidden field "app" says which Application it belongs to
     form[data-typed]       fields that show Save and Cancel ([data-save]) once edited; Escape
                            cancels too, unless it is "keep", for a form that holds a lot
     [data-list-box]        a list ([data-list]) a form edits before saving: [data-list-add],
                            [data-list-up] and [data-list-remove] act on it, <template> is a new
                            item, and [data-n] is a name with the item's number for its #
     form[data-settled]     its answer may leave no place for the other forms of its
                            [data-settled-box]. It waits until they hold no unsaved text, with
                            "rename" only when it changes the name, and locks them while it is sent
     details[data-once]     a form that folds away once it is saved or cancelled
     a[data-abandon]        a link that means to leave its own form's text behind
     button[data-leaves]    a button that redraws the page without the other forms' text; with
                            "own", without the text of its own form
     form[data-carry-fields] only its chosen fields are carried across a redraw, by their id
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

  // The second click of a double-click is meant for what the first one hit. A button can be
  // redrawn for the next Application by then, in the same place, so a click counted as a
  // repeat does nothing to a button the first click did not hit. Keys count no clicks. A list
  // edited before it is saved moves its own buttons about, and changes nothing else.
  var firstHit = null;
  document.addEventListener("click", function (event) {
    var hit = event.target.closest("button, a[href]");
    if (event.detail < 2) {
      firstHit = hit;
    } else if (hit && hit !== firstHit && !hit.closest("[data-list-box]")) {
      event.preventDefault();
      event.stopImmediatePropagation();
    }
  }, true);

  // Half a date or time: the browser says that its value is empty.
  function halfTyped(field) {
    return Boolean(field.validity) && field.validity.badInput;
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
      if (halfTyped(field)) {
        return true;
      }
      if (field.options) {
        var drawn = all(field, "option").findIndex(function (o) { return o.defaultSelected; });
        return field.selectedIndex !== Math.max(drawn, 0);
      }
      return field.value !== drawnValue(field);
    });
  }

  // A date or time field shows nothing when it was drawn with a value it cannot hold.
  function drawnValue(field) {
    if (field.type !== "date" && field.type !== "time") {
      return field.defaultValue;
    }
    var fresh = document.createElement("input");
    fresh.type = field.type;
    fresh.value = field.defaultValue;
    return fresh.value;
  }

  // A dialog form that was refused holds what was typed, as if the server had drawn it.
  function hasDraft(root) {
    return edited(root) || root.querySelector('[data-draft], #dialog-body [aria-invalid="true"]') !== null;
  }

  // The forms on the page whose text is not saved. A form is one of them by having an id: on a
  // page of settings, and in the record.
  function drafts() {
    return all(document, "[data-keep-drafts] form[id], #record form[id]").filter(hasDraft);
  }

  // The server did what a form asked and left the form on the page, with its answer below it.
  // What was sent is no draft now, and nothing could be typed since.
  document.addEventListener("rolecall:kept", function (event) {
    var form = event.target;
    Array.from(form.elements).forEach(function (field) {
      field.defaultValue = field.value;
      field.removeAttribute("data-draft");
    });
    form.setAttribute("data-answered", "");
  });

  // The Application a form of the record was drawn for. Others have forms with the same ids.
  function appOf(form) {
    var app = form.querySelector('[name="app"]');
    return app ? app.value : "";
  }

  // Redrawing the page after one form is saved must not take the text out of another. htmx
  // moves an element marked hx-preserve across a swap whole, with the values its form was
  // drawn with, so saving it later still notices a change made meanwhile. False means the
  // swap would still take one of them away.
  function keepDrafts(detail, sender) {
    var under = recordUnderDialog(detail);
    var kept = drafts().concat(all(document, "form[id][data-answered]")).filter(function (form) { return form !== sender; });
    if (!kept.length && !under) {
      return true;
    }
    var answer = new DOMParser().parseFromString(detail.serverResponse, "text/html");
    var next = under && answer.getElementById("record-body");
    var another = Boolean(next) && next.getAttribute("data-rolecall-app") !== under.getAttribute("data-rolecall-app");
    var homeless = kept.filter(function (form) {
      var drawn = answer.getElementById(form.id);
      if (!drawn || appOf(drawn) !== appOf(form)) {
        return hasDraft(form) && !choiceBeingSaved(form);
      }
      (form.hasAttribute("data-carry-fields") ? all(drawn, "[id]") : [drawn]).forEach(function (part) {
        part.setAttribute("hx-preserve", "true");
      });
      if (form.closest("details[open]")) {
        unfold(drawn);
      }
      return false;
    });
    if (another || homeless.some(function (form) { return form.closest("#record-body"); })) {
      keepRecord(answer);
    }
    // What goes elsewhere on the page can be wider than the form that was sent.
    all(answer, "[hx-swap-oob]").forEach(function (part) {
      var now = byId(part.id);
      if (now && homeless.some(function (form) { return now.contains(form); })) {
        part.remove();
        setTimeout(tell, 0, "Your change was made. The page was not redrawn, because it holds other text you have not saved.");
      }
    });
    detail.serverResponse = answer.body.innerHTML;
    if (another) {
      // Once the dialog has closed, a row chosen before it opens. Anything else has had its
      // answer, so the record is only read again.
      var asked = detail.requestConfig;
      var row = asked.verb === "get" && !isRefresh(asked) && detail.target.contains(under) ? asked.elt : null;
      byId("dialog").addEventListener("close", function () {
        setTimeout(row ? press : refreshNow, 0, row || "record-body");
      }, { once: true });
      if (detail.target.contains(under)) {
        detail.underDialog = true;
        return false;
      }
    }
    return !homeless.some(function (form) { return detail.target.contains(form); });
  }

  // The record a dialog lies over, which the answer to something pressed before must not replace
  // meanwhile. What the open dialog itself changes can bring another.
  function recordUnderDialog(detail) {
    var dialog = byId("dialog");
    var own = detail.requestConfig.fromDialog && detail.requestConfig.elt.isConnected;
    return dialog && dialog.open && !own ? byId("record-body") : null;
  }

  function isRefresh(request) {
    return Boolean(request.triggeringEvent) && request.triggeringEvent.type === REFRESH;
  }

  // Asks for a part of the page again, as a live refresh does.
  function refreshNow(id) {
    var part = byId(id);
    behind.delete(id);
    if (part) {
      window.htmx.process(part); // it can have been drawn just now
      window.htmx.trigger(part, REFRESH);
    }
  }

  // The parts whose live refresh was turned down, because they held text that was not saved. Each
  // is asked for again once that text is saved or dropped, and no field of it is in use.
  var behind = new Set();
  function catchUp() {
    if (byId("dialog").open || drafts().length) {
      return;
    }
    behind.forEach(function (id) {
      var part = byId(id);
      // A page that keeps drafts keeps the field in use as well.
      var inUse = part && !part.matches("[data-keep-drafts]") && part.contains(document.activeElement.closest("form"));
      if (!inUse && !(part && hasDraft(part))) {
        refreshNow(id);
      }
    });
  }
  ["htmx:afterSettle", "rolecall:kept", "focusout"].forEach(function (type) {
    document.addEventListener(type, function () {
      if (behind.size) {
        setTimeout(catchUp);
      }
    });
  });

  function unfold(element) {
    for (var fold = element.closest("details"); fold; fold = fold.parentElement.closest("details")) {
      fold.open = true;
    }
  }

  // A filter, a Status change or an Undo can bring another record. The one on the page stays
  // while it holds unsaved text, and the rows say so.
  function keepRecord(answer) {
    var app = byId("record-body").getAttribute("data-rolecall-app");
    ["record", "record-body", "pane-name", "chosen-auto"].forEach(function (id) {
      if (answer.getElementById(id)) {
        answer.getElementById(id).remove();
      }
    });
    all(answer, '.queue-row[aria-current="true"]').forEach(function (row) { row.removeAttribute("aria-current"); });
    if (answer.getElementById("row-" + app)) {
      answer.getElementById("row-" + app).setAttribute("aria-current", "true");
    }
    if (answer.getElementById("chosen")) {
      answer.getElementById("chosen").setAttribute("value", app);
    }
  }

  // What an Add form holds, by the id of each field. A fetch can take most of a minute, and the
  // Owner goes on typing.
  function holds(form) {
    return new Map(all(form, "input[id], textarea, select").map(function (field) {
      return [field.id, field.type === "checkbox" ? field.checked : field.value];
    }));
  }

  // An answer that draws the form again leaves alone what has changed since it was asked for.
  function keepTyped(detail, before) {
    var form = document.querySelector(".add-form");
    var answer = new DOMParser().parseFromString(detail.serverResponse, "text/html");
    holds(form).forEach(function (value, id) {
      if (before.get(id) !== value) {
        [id, id + "-echo"].map(function (part) { return answer.getElementById(part); }).filter(Boolean).forEach(function (part) {
          part.setAttribute("hx-preserve", "true");
        });
      }
    });
    all(answer, "textarea").forEach(function (field) { field.prepend("\n"); }); // reading it again drops one
    detail.serverResponse = answer.body.innerHTML;
  }

  // Whether an answer would draw over a dialog that is no longer the one it was asked from: that
  // one was discarded, or another is open. A save whose dialog was closed without the question
  // comes back. Nor does a dialog asked for from one record open over another.
  function dialogMovedOn(request) {
    var open = byId("dialog").open;
    if (!request.fromDialog) {
      return open && hasDraft(byId("dialog")) || request.verb === "get" && request.app && !stillOpen(request);
    }
    return !request.elt.isConnected &&
      (open || request.elt.id === "add-fetch" || request.elt.closest("[data-discarded]") !== null);
  }

  function showSave(form) {
    if (form.hasAttribute("data-typed")) {
      form.querySelector("[data-save]").hidden = !hasDraft(form);
    }
  }

  function fieldsOf(form) {
    return all(form, "input:not([type=hidden]), textarea");
  }

  // Puts a form back to what was drawn. Nothing in it is unsaved then.
  function drop(form) {
    form.reset();
    all(form, "input").filter(halfTyped).forEach(function (field) { field.value = ""; }); // a reset leaves it
    all(form, "[data-list][data-draft]").forEach(function (list) { list.innerHTML = list.drawn; });
    all(form, "[data-draft], [aria-invalid]").forEach(function (part) {
      part.removeAttribute("data-draft");
      part.removeAttribute("aria-invalid");
    });
    showSave(form);
  }

  // Cancel puts a typed field back to what was drawn and takes its refusal away.
  function cancel(form) {
    drop(form);
    fieldsOf(form).forEach(function (field) {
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
    // What a saved form said was about the values it was saved with.
    var answered = event.target.closest("form[data-answered]");
    if (answered) {
      answered.removeAttribute("data-answered");
      document.querySelector(answered.getAttribute("hx-target")).replaceChildren();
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

  // Every form with unsaved text: those on the page, and the one in the dialog. A dialog that
  // asks nothing when it is closed has nothing to lose.
  function unsaved() {
    var dialog = byId("dialog");
    var open = dialog && dialog.open && dialog.querySelector("[data-discard]");
    return drafts().concat(open ? all(dialog, "form").filter(hasDraft) : []);
  }

  function boosted(link) {
    var holder = link.closest("[hx-boost]");
    return holder !== null && holder.getAttribute("hx-boost") === "true";
  }

  // The forms a click would take off the page with their text in them: those in what htmx
  // would swap, or every one when the page itself goes.
  function atStake(control) {
    if (control.hasAttribute("data-leaves")) {
      var own = control.getAttribute("data-leaves") === "own";
      return unsaved().filter(function (form) { return (form === control.form) === own; });
    }
    if (!control.hasAttribute("hx-get") && !boosted(control)) {
      return unsaved();
    }
    var holder = control.closest("[hx-target]");
    var selector = holder ? holder.getAttribute("hx-target") : "";
    var target = selector.charAt(0) === "#" && document.querySelector(selector);
    return target ? unsaved().filter(function (form) { return target.contains(form); }) : [];
  }

  // Asks before these forms lose their text. Discard drops it, then goes on.
  function ask(forms, go) {
    var question = byId("leave");
    if (question.open) {
      return;
    }
    question.returnValue = "";
    question.onclose = function () {
      if (question.returnValue === "leave") {
        forms.forEach(drop);
        go();
      } else if (document.activeElement === document.body) { // what was pressed has been redrawn
        fieldsOf(forms[0])[0].focus();
      }
    };
    question.showModal();
  }

  // Presses a control again, or what was drawn in its place meanwhile.
  function press(control) {
    if (!control.isConnected) {
      control = byId(control.id) || all(document, control.localName).find(control.isEqualNode.bind(control));
    }
    if (control) {
      control.click();
    }
  }

  // A form whose save is not answered yet. Its text is not lost: a refusal brings it back.
  function sending(form) {
    return Boolean(form.xhr) && form.xhr.readyState > 0 && form.xhr.readyState < 4;
  }

  function notSending(form) {
    return !sending(form);
  }

  // A choice being saved, with no text, holds nothing up. A refusal names its Application.
  function choiceBeingSaved(form) {
    return sending(form) && !form.querySelector("textarea, input:not([type=hidden])");
  }

  // The answer to a save draws its form again, so nothing in it can change until then. Its
  // text fields are read-only, which leaves the focus where it is. The rest have no such state.
  function lock(form, xhr) {
    form.lockedBy = xhr;
    form.locked = form.locked || all(form, "input, textarea").filter(function (field) { return !field.readOnly; });
    form.locked.forEach(function (field) { field.readOnly = true; });
    xhr.addEventListener("loadend", function () {
      if (form.lockedBy === xhr) { // else it has been sent again
        form.locked.forEach(function (field) { field.readOnly = false; });
        form.locked = null;
      }
    });
  }

  // A live refresh would draw a form that is being sent again, without its lock. It is asked for
  // again once the form is answered.
  function refreshOnceAnswered(target, form) {
    if (target.refreshHeld) {
      return;
    }
    target.refreshHeld = true;
    form.xhr.addEventListener("loadend", function () {
      setTimeout(function () {
        target.refreshHeld = false;
        refreshNow(target.id);
      });
    });
  }

  ["mousedown", "click", "keydown"].forEach(function (type) {
    document.addEventListener(type, function (event) {
      var field = event.target.closest("select, [type=checkbox], [type=radio], [type=file], [data-list-box] button, button[hx-post]");
      if (field && field.form && sending(field.form) && event.key !== "Tab" && event.key !== "Escape") {
        event.preventDefault();
        event.stopImmediatePropagation();
      }
    }, true);
  });

  // What was pressed while a save was under way waits for the answer. The last press wins.
  var waiting = null;
  function pressOnceAnswered(control, form) {
    waiting = control;
    form.xhr.addEventListener("loadend", function () {
      setTimeout(function () {
        if (waiting === control) {
          waiting = null;
          press(control);
        }
      });
    });
  }

  // A tab, a row or a link away from unsaved text asks first, and so does a link in a dialog.
  document.addEventListener("click", function (event) {
    var control = event.target.closest("a[href], button[hx-get], button[data-leaves]");
    if (!control || event.button || control.matches('[download], [data-clear-filters], [href^="#"]') ||
        control.matches("a:not([hx-get])") && (event.ctrlKey || event.metaKey || control.target || event.shiftKey && !boosted(control))) {
      return; // or a link that opens elsewhere, though htmx takes one it boosts with Shift
    }
    if (control.matches("[data-abandon]")) {
      drop(control.closest("form"));
    }
    var forms = atStake(control);
    var sent = forms.filter(sending);
    forms = forms.filter(notSending);
    var typed = sent.find(function (form) { return !choiceBeingSaved(form); });
    if (forms.length) {
      ask(forms, press.bind(null, control));
    } else if (typed && control.hasAttribute("hx-get")) {
      pressOnceAnswered(control, typed);
    } else {
      return;
    }
    event.preventDefault();
    event.stopImmediatePropagation();
  }, true);

  // So do the mouse's Back and Forward buttons.
  document.addEventListener("mouseup", function (event) {
    var back = event.button === 3;
    var steps = window.navigation;
    if (!back && event.button !== 4 || steps && !(back ? steps.canGoBack : steps.canGoForward)) {
      return;
    }
    var forms = unsaved().filter(notSending);
    if (forms.length) {
      event.preventDefault();
      ask(forms, function () { history.go(back ? -1 : 1); });
    }
  }, true);

  // Anything else that takes the page away, such as a reload. A browser asks in its own words.
  // Electron asks nothing, and its window has no address bar to leave by, so the page asks.
  window.addEventListener("beforeunload", function (event) {
    if (!unsaved().length) {
      return;
    }
    event.preventDefault();
    var forms = unsaved().filter(notSending);
    if (window.rolecallSaving && forms.length) {
      setTimeout(function () { ask(forms, function () { location.reload(); }); });
    }
  });

  // The next page can take a while to come. What is typed meanwhile keeps this one.
  var leaving = null; // the event, as what is asked after this can still refuse
  window.addEventListener("beforeunload", function (event) { leaving = event; });
  function stay() {
    var left = leaving !== null && !leaving.defaultPrevented;
    leaving = null;
    if (left) {
      window.stop();
      if (window.rolecallStayed) {
        window.rolecallStayed(); // Electron began this one, so Electron stops it
      }
    }
    return left;
  }
  ["input", "change", "keyup", "click"].forEach(function (type) { // half a date is no input yet
    document.addEventListener(type, function () {
      if (leaving && unsaved().length && stay()) {
        tell("This page stayed open, because you typed in it. Save that, then open the other page again.");
      }
    });
  });

  // Electron's only question about the page's text: is any of it unsaved? It asks before the
  // window closes. Once the Owner has chosen Discard, it says so.
  window.rolecallUnsaved = function (discard) {
    if (discard) {
      unsaved().forEach(drop);
    }
    return unsaved().length > 0;
  };

  // Removing or renaming an entry leaves unsaved text in its other menus nowhere to go.
  document.addEventListener("submit", function (event) {
    var form = event.target;
    var kind = form.getAttribute("data-settled");
    if (kind === null || kind === "rename" && form.elements.name.value === form.elements.name.defaultValue) {
      return;
    }
    var box = form.closest("[data-settled-box]");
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

  // Rows that are drawn again stay where they were on the screen, whatever was added above
  // them. The same scroll position would show others: new rows have a guessed height, until the
  // browser draws those near the window. So they are put back for a few frames.
  var places = []; // where the rows on the screen were, before the first of several swaps
  var framesLeft = 0;
  function holdRows() {
    var rows = byId("rows");
    if (!rows || rows.closest('[data-screen="pipeline"]')) { // which keeps its own place
      return;
    }
    if (!framesLeft) {
      var box = rows.getBoundingClientRect();
      places = all(rows, ".queue-row[id]").map(function (row) {
        return { id: row.id, top: row.getBoundingClientRect().top };
      }).filter(function (place) { return place.top >= box.top && place.top < box.bottom; });
      rows.setAttribute("data-swapping", "");
      setTimeout(putBack, 0, rows); // once the swap is done
    }
    framesLeft = 4;
  }

  function putBack(rows) {
    var place = places.find(function (place) { return byId(place.id); });
    if (place) {
      rows.scrollTop += byId(place.id).getBoundingClientRect().top - place.top;
    }
    framesLeft--;
    if (framesLeft) {
      requestAnimationFrame(putBack.bind(null, rows));
    } else {
      rows.removeAttribute("data-swapping");
    }
  }

  document.addEventListener("htmx:beforeSwap", function (event) {
    var request = event.detail.requestConfig;
    if (request.elt.id !== "list-form") {
      holdRows();
    }
    var page = document.querySelector("[data-keep-drafts]");
    var target = event.detail.target;
    // Once another record is open, take only the message of a change, and leave the page alone.
    if (request.from && !stillOpen(request.from)) {
      var answer = new DOMParser().parseFromString(event.detail.serverResponse, "text/html");
      event.detail.serverResponse = all(answer, '[hx-swap-oob$="#feedback"], [hx-swap-oob$="#more-undo"]')
        .map(function (part) { return part.outerHTML; }).join("");
    }
    if (target.id === "dialog-body") {
      if (dialogMovedOn(request)) {
        event.detail.swapOverride = "none"; // what goes elsewhere on the page still does
      } else if (request.elt.id === "add-fetch" && byId("add-url").value !== request.typed.get("add-url")) {
        event.detail.swapOverride = "none";
        document.querySelector("#dialog [data-dialog-error]").textContent =
          "The link has changed, so the ad for the old link was not used.";
      } else if (request.typed) {
        keepTyped(event.detail, request.typed);
        var at = document.activeElement;
        request.typingIn = at !== request.sentFrom && at.closest("#dialog-body") && at.matches("input, textarea, select") ? at.id : "";
      }
    }
    if (page) {
      var row = document.activeElement.closest("[data-setting]");
      request.settingRow = row && row.getAttribute("data-setting");
    }
    var refresh = isRefresh(request);
    var busy = refresh && all(target, "form").find(sending);
    if (busy) {
      refreshOnceAnswered(target, busy);
      event.detail.shouldSwap = false;
      return;
    }
    var kept = keepDrafts(event.detail, request.elt);
    // Live refresh never takes away what someone is writing.
    if (!kept || refresh && target !== page && hasDraft(target)) {
      event.detail.shouldSwap = false;
      if (refresh && target.id) {
        behind.add(target.id);
      }
      if (!refresh && !event.detail.underDialog) {
        tell("The page was not redrawn, because it holds text you have not saved.");
      }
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
      }
    }
  });

  document.addEventListener("htmx:afterSettle", function (event) {
    all(document, "[data-focus-record]").forEach(queueToggle);
    // A redrawn form takes the focus to its first field. Not from someone who is typing.
    var typingIn = byId(event.detail.requestConfig.typingIn);
    if (typingIn) {
      typingIn.focus();
    }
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
    if (discard) {
      Array.from(byId("dialog-body").children).forEach(function (part) { part.setAttribute("data-discarded", ""); });
    }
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

  var NOT_ANSWERING = "Rolecall is not answering. Check that the Rolecall app is still running.";

  function refusal(xhr) {
    var answer = (xhr.responseText || "").trim();
    return answer.slice(0, 300) || "Rolecall could not do that. Reload the page and try again.";
  }

  // Another record can be open by the time a change made from one is answered, or take its
  // refusal away later. A refusal therefore names the Application it was for.
  function sender(form) {
    var pane = form.closest("#record-body");
    return pane && { app: pane.getAttribute("data-rolecall-app"), name: pane.querySelector("h1").textContent.trim() };
  }

  function naming(from, message) {
    var name = from && from.name + " \u00b7 ";
    return name && message.indexOf(name) !== 0 ? name + message : message;
  }

  // Whether the record on the page is still the one a change was made from.
  function stillOpen(from) {
    var pane = byId("record-body");
    return pane && pane.getAttribute("data-rolecall-app") === from.app ? pane : null;
  }

  function words(note) {
    return note.textContent.trim().replace(/\s+/g, " ");
  }

  // The refusal a piece of a page holds, or "".
  function refusalIn(root) {
    var note = all(root, '[role="alert"], .error-text').find(words);
    return note ? words(note) : "";
  }

  // Refusals a record shows, to be said once they leave the page: another record was opened,
  // or live refresh redrew this one.
  var shown = [];

  function watch(note, from, message) {
    shown.push({ note: note, message: naming(from, message) });
  }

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
  function sayFailure(form, from, message) {
    if (form.isConnected) {
      var followUp = form.matches(".record-follow-up") && form.querySelector(".follow-up-error");
      if (followUp) {
        followUp.textContent = message;
        watch(followUp, from, message);
        return;
      }
      var open = byId("dialog");
      var error = open && open.open && open.querySelector("[data-dialog-error]");
      if (error) {
        error.textContent = message;
        return;
      }
    }
    tell(naming(from, message));
  }

  // A refusal the answer draws in the record is left there while it is on the page.
  function sayRecordRefusal(from, message) {
    var pane = stillOpen(from);
    var note = pane && all(pane, '[role="alert"]').find(function (n) { return words(n) === message; });
    if (note) {
      watch(note, from, message);
    } else {
      tell(naming(from, message));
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

  // What an answer replaces can be drawn again before the answer comes. What is there now takes
  // its place for a form that was carried along, or for the last tab pressed in this record.
  // Without a place, a change is still said, and nothing else is drawn.
  var lastRead = null;
  function findPlace(detail) {
    var place = detail.target;
    var request = detail.requestConfig;
    var now = byId(place.id);
    if (place.isConnected) {
      return true;
    }
    if (now && (request.elt.isConnected || request === lastRead &&
        now.getAttribute("data-rolecall-app") === place.getAttribute("data-rolecall-app"))) {
      detail.target = now;
      return true;
    }
    detail.target = byId("feedback"); // htmx says nothing to the page about one that has gone
    detail.swapOverride = "none";
    if (request.verb === "get") {
      detail.shouldSwap = false;
    }
    return false;
  }

  // htmx's own events go to the form that sent a request, and the page hears nothing once
  // that form has gone, as when its dialog was closed or live refresh redrew it. So each
  // request is heard here. A read whose form has gone says nothing; a change is still said.
  document.addEventListener("htmx:beforeSend", function (event) {
    var xhr = event.detail.xhr;
    var form = event.detail.elt;
    var change = event.detail.requestConfig.verb !== "get";
    var place = event.detail.target;
    form.xhr = xhr;
    if (change) {
      stay();
    }
    // In a dialog a button can draw the whole form again, or save it. Fetch the ad may take long,
    // and has its own way to keep what is typed.
    var whole = place.id === "dialog-body" && form.id !== "add-fetch" ? form.closest("#dialog-body form") : null;
    if (change && (whole || form.localName === "form")) {
      (form.hasAttribute("data-settled") ? all(form.closest("[data-settled-box]"), "form") : [whole || form]).forEach(function (one) {
        one.xhr = xhr;
        lock(one, xhr);
      });
    } else if (whole) {
      lock(whole, xhr);
    }
    var from = change && sender(form);
    var gone = false;
    var request = event.detail.requestConfig;
    request.fromDialog = form.closest("#dialog-body") !== null;
    var pane = form.closest("#record-body");
    request.app = pane && pane.getAttribute("data-rolecall-app");
    if (form.closest(".add-form")) {
      request.typed = holds(form.closest(".add-form"));
      request.sentFrom = document.activeElement;
    }
    function read() {
      return new DOMParser().parseFromString(xhr.responseText, "text/html");
    }
    function failed(message) {
      if (change || form.isConnected) {
        sayFailure(form, from, message);
      }
    }
    if (change) {
      // Saving again replaces what was refused before.
      shown = shown.filter(function (refusal) {
        return !form.contains(refusal.note) && !place.contains(refusal.note);
      });
    }
    if (from && place === form) {
      request.from = from; // the answer draws the record again, and the rows
    }
    if (!change && place !== form) {
      lastRead = request;
    }
    xhr.addEventListener("readystatechange", function () { // before htmx draws the answer
      if (xhr.readyState === 4) {
        gone = !findPlace(event.detail) || place.id === "dialog-body" && dialogMovedOn(request);
      }
    });
    xhr.addEventListener("load", function () {
      if (xhr.status >= 400) {
        failed(refusal(xhr));
      } else if (change && xhr.responseText) {
        if (from) {
          var message = refusalIn(read());
          if (message) {
            sayRecordRefusal(from, message);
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
