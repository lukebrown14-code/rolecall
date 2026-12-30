/* What the Application detail needs a script for: dropping a file on a slot, refusing one
   that is too large before it is sent, focusing Attach, and copying the ad's link.

   Markup it answers to (templates/application/detail.html):
     [data-slot]           a Document's place: a file dropped here is picked in its input
     form[data-max-bytes]  an upload, with the largest file it takes
     [data-attach-target]  moves from the task strip to the named file input
     [data-copy]           copies that text */
(function () {
  "use strict";

  function say(message) {
    var box = document.createElement("div");
    box.className = "feedback-box";
    box.textContent = message;
    var feedback = document.getElementById("feedback");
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

  document.addEventListener("click", function (event) {
    var jump = event.target.closest("[data-attach-target]");
    if (jump) {
      var input = document.getElementById(jump.hash.slice(1));
      if (input) {
        event.preventDefault();
        input.focus({ preventScroll: true });
        input.closest("label").scrollIntoView({ block: "nearest", inline: "nearest" });
      }
      return;
    }
    var copy = event.target.closest("[data-copy]");
    if (!copy) {
      return;
    }
    var promptCopy = copy.classList.contains("record-copy-prompt");
    var fallback = promptCopy ? copy.nextElementSibling : null;
    if (promptCopy) {
      document.querySelectorAll("[data-copy-fallback]").forEach(function (text) {
        text.hidden = true;
      });
    }
    navigator.clipboard.writeText(copy.getAttribute("data-copy")).then(function () {
      if (promptCopy) {
        say(copy.getAttribute("data-copy-task") + " prompt copied.");
      } else {
        copy.textContent = "Link copied";
      }
    }, function () {
      if (promptCopy) {
        if (fallback && fallback.hasAttribute("data-copy-fallback")) {
          fallback.hidden = false;
        }
        say(copy.getAttribute("data-copy-task") + " prompt copy failed. Select and copy the prompt shown below.");
      } else {
        copy.textContent = "Select the address above to copy it";
      }
    });
  });
})();
