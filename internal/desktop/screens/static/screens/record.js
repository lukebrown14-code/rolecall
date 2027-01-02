/* What a record needs a script for: dropping a file on its place, refusing one that is too
   large before it is sent, copying, the timeline, rehearsing and keeping typed text through a
   redraw.

   Markup it answers to (templates/record/):
     [data-slot]           a Document's place: a file dropped here is picked in its input
     [data-pick]           opens the file picker of the input it names
     form[data-max-bytes]  an upload, with the largest file it takes
     [data-copy]           copies that text, and says [data-copied]
     [data-print]          prints the page
     [data-hide-answers], [data-show-answer], [data-rehearsed]  the briefing's questions */
(function () {
  "use strict";

  function byId(id) {
    return document.getElementById(id);
  }

  function say(message) {
    var box = document.createElement("div");
    box.className = "feedback-box";
    box.textContent = message;
    var feedback = byId("feedback");
    feedback.replaceChildren(box);
  }

  function carriesFiles(event) {
    return Array.prototype.indexOf.call(event.dataTransfer.types, "Files") >= 0;
  }

  function slotOf(event) {
    return event.target.closest ? event.target.closest("[data-slot]") : null;
  }

  function unmark(except) {
    Array.prototype.forEach.call(document.querySelectorAll(".dropping"), function (slot) {
      if (slot !== except) {
        slot.classList.remove("dropping");
      }
    });
  }

  // A file dropped beside a slot would replace the page with the file.
  document.addEventListener("dragover", function (event) {
    if (!carriesFiles(event)) {
      return;
    }
    event.preventDefault();
    var slot = slotOf(event);
    unmark(slot);
    if (slot) {
      slot.classList.add("dropping");
    } else {
      event.dataTransfer.dropEffect = "none";
    }
  });

  document.addEventListener("dragleave", function (event) {
    if (!event.relatedTarget) {
      unmark(null);
    }
  });

  document.addEventListener("drop", function (event) {
    if (!carriesFiles(event)) {
      return;
    }
    event.preventDefault();
    unmark(null);
    var slot = slotOf(event);
    if (!slot) {
      return;
    }
    if (event.dataTransfer.files.length !== 1) {
      say("Drop one file at a time.");
      return;
    }
    var input = slot.querySelector("input[type=file]");
    input.files = event.dataTransfer.files;
    input.dispatchEvent(new Event("change", { bubbles: true }));
  });

  document.addEventListener("htmx:beforeRequest", function (event) {
    var form = event.target;
    var max = Number(form.getAttribute && form.getAttribute("data-max-bytes"));
    if (!max) {
      return;
    }
    var file = form.querySelector("input[type=file]").files[0];
    if (!file) {
      event.preventDefault();
    } else if (file.size > max) {
      event.preventDefault();
      form.reset();
      say("Not attached: the file is larger than 20 MB.");
    }
  });

  // The file is on its way: an input that still held it would count as unsaved typing and
  // keep the record from refreshing.
  document.addEventListener("htmx:beforeSend", function (event) {
    if (event.target.getAttribute && event.target.hasAttribute("data-max-bytes")) {
      event.target.reset();
    }
  });

  function copyText(button) {
    var fallback = button.nextElementSibling;
    fallback = fallback && fallback.hasAttribute("data-copy-fallback") ? fallback : null;
    document.querySelectorAll("[data-copy-fallback]").forEach(function (text) {
      text.hidden = true;
    });
    var text = button.getAttribute("data-copy");
    navigator.clipboard.writeText(text).then(function () {
      say(button.getAttribute("data-copied"));
    }, function () {
      if (fallback) {
        fallback.hidden = false;
        say("Not copied. Select the prompt shown below the button.");
      } else {
        say("Not copied. It is " + text);
      }
    });
  }

  // What was rehearsed is for this visit only. It is kept here, by question, so that a redraw
  // of the briefing does not lose it.
  var hideAnswers = false;
  var shown = new Set();
  var rehearsed = new Set();

  function drawBriefing() {
    var hide = byId("hide-answers");
    if (!hide) {
      return;
    }
    hide.checked = hideAnswers;
    document.querySelector(".practice").classList.toggle("hidden", hideAnswers);
    document.querySelectorAll(".practice > li").forEach(function (item) {
      var question = item.getAttribute("data-question");
      item.classList.toggle("shown", shown.has(question));
      item.classList.toggle("done", rehearsed.has(question));
      item.querySelector("[data-rehearsed]").checked = rehearsed.has(question);
    });
  }

  document.addEventListener("change", function (event) {
    if (event.target.matches("[data-hide-answers]")) {
      hideAnswers = event.target.checked;
      shown.clear();
      drawBriefing();
    } else if (event.target.matches("[data-rehearsed]")) {
      var question = event.target.closest("li").getAttribute("data-question");
      rehearsed[event.target.checked ? "add" : "delete"](question);
      drawBriefing();
    }
  });

  document.addEventListener("click", function (event) {
    var pick = event.target.closest("[data-pick]");
    var copy = event.target.closest("[data-copy]");
    var answer = event.target.closest("[data-show-answer]");
    if (pick) {
      byId(pick.getAttribute("data-pick")).click();
    } else if (copy) {
      copyText(copy);
    } else if (event.target.closest("[data-print]")) {
      window.print();
    } else if (answer) {
      var item = answer.closest("li");
      shown.add(item.getAttribute("data-question"));
      drawBriefing();
      item.querySelector("[data-rehearsed]").focus({ preventScroll: true });
    }
  });

  // The timeline opens with today in view. Its ends fade while there is more to scroll to.
  var ranTo = null;

  function fadeRun() {
    var run = document.querySelector(".run-wrap");
    if (!run) {
      return;
    }
    var more = run.scrollWidth - run.clientWidth;
    run.classList.toggle("cut-left", run.scrollLeft > 1);
    run.classList.toggle("cut-right", run.scrollLeft < more - 1);
    if (more > 1) {
      run.tabIndex = 0;
    } else {
      run.removeAttribute("tabindex");
    }
  }

  function drawRun() {
    var run = document.querySelector(".run-wrap");
    if (!run) {
      return;
    }
    var now = run.querySelector(".now, .last");
    if (ranTo !== null) {
      run.scrollLeft = ranTo;
    } else if (now && now.offsetLeft + now.offsetWidth > run.clientWidth) {
      run.scrollLeft = Math.max(0, now.offsetLeft - run.clientWidth / 2);
    }
    run.addEventListener("scroll", function () {
      ranTo = run.scrollLeft;
      fadeRun();
    });
    fadeRun();
  }

  // A change to one part of a record redraws it all. What is typed in another part comes back,
  // and the keyboard stays in the record when the button pressed is gone.
  var TYPED = "#note-text, #ad-paste, #ask-new";
  var sender = null;
  var kept = [];
  var hadFocus = false;
  var lastId = "";

  // Before the button is disabled, which takes the focus off it.
  document.addEventListener("htmx:beforeRequest", function (event) {
    var active = document.activeElement;
    if (byId("record-body") && event.detail.requestConfig.verb !== "get" && active !== document.body) {
      hadFocus = true;
      lastId = active.id;
    }
  });

  document.addEventListener("htmx:beforeSend", function (event) {
    if (event.detail.requestConfig.verb !== "get") {
      sender = event.detail.elt;
    }
  });

  function isRecord(element) {
    return element && element.id === "record-body";
  }

  document.addEventListener("htmx:oobBeforeSwap", function (event) {
    var record = byId("record-body");
    if (!record || !isRecord(event.detail.target)) {
      return;
    }
    hadFocus = hadFocus || record.contains(document.activeElement);
    kept = Array.prototype.filter.call(record.querySelectorAll(TYPED), function (field) {
      return field.form !== sender && field.value.trim() !== "";
    }).map(function (field) {
      return { id: field.id, value: field.value };
    });
  });

  // A live refresh can take away the button the keyboard is on, as when its file is gone.
  document.addEventListener("htmx:beforeSwap", function (event) {
    if (isRecord(event.detail.target) && event.detail.target.contains(document.activeElement)) {
      hadFocus = true;
    }
  });

  function redrawn() {
    kept.forEach(function (typed) {
      var field = byId(typed.id);
      if (field) {
        field.value = typed.value;
      }
    });
    kept = [];
    drawBriefing();
    drawRun();
  }

  document.addEventListener("htmx:oobAfterSwap", function (event) {
    if (isRecord(event.detail.target)) {
      redrawn();
    }
  });

  document.addEventListener("htmx:afterSwap", function (event) {
    if (isRecord(event.detail.target)) {
      redrawn();
    }
  });

  document.addEventListener("htmx:afterSettle", function (event) {
    var dialog = byId("dialog");
    var small = event.detail.requestConfig.verb === "get" && !isRecord(event.detail.target);
    if (small || !hadFocus || !byId("record") || dialog.open) {
      return;
    }
    if (document.activeElement === document.body) {
      (lastId && byId(lastId) || dialog.openerId && byId(dialog.openerId) || byId("record")).focus({ preventScroll: true });
    }
    hadFocus = false;
    lastId = "";
  });

  window.addEventListener("resize", fadeRun);
  drawBriefing();
  drawRun();
})();
