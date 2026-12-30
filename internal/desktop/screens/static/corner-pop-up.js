/* A notice announces itself without moving focus, then expires after ten seconds of idle time. */
(function () {
  "use strict";

  const notices = document.getElementById("corner-pop-ups");
  if (!notices) return;

  const announcement = document.getElementById("corner-announcement");
  let closeCurrent;

  function showPopUp(element) {
    closeCurrent?.();
    notices.replaceChildren(element);
    const message = element.querySelector("[data-pop-up-message]");
    announcement.textContent = message.innerText.trim();

    let remaining = 10000;
    let started;
    let timer;
    function pause() {
      if (timer === undefined) return;
      clearTimeout(timer);
      timer = undefined;
      remaining = Math.max(0, remaining - (performance.now() - started));
    }
    function resume(focus) {
      if (timer !== undefined || element.matches(":hover") || element.contains(focus)) return;
      started = performance.now();
      timer = setTimeout(close, remaining);
    }
    function close(restoreFocus) {
      pause();
      const focused = element.contains(document.activeElement);
      element.remove();
      closeCurrent = undefined;
      if (restoreFocus && focused) {
        const anchor = element.dataset.returnFocus;
        (document.getElementById(anchor) || document.getElementById("main"))?.focus();
      }
    }

    element.addEventListener("mouseenter", pause);
    element.addEventListener("mouseleave", () => resume(document.activeElement));
    element.addEventListener("focusin", pause);
    element.addEventListener("focusout", event => resume(event.relatedTarget));
    closeCurrent = close;
    resume(document.activeElement);
  }

  notices.addEventListener("rolecall:show-pop-up", event => showPopUp(event.detail));
  notices.addEventListener("rolecall:dismiss-pop-up", () => closeCurrent?.());
  notices.addEventListener("click", event => {
    if (event.target.closest("[data-pop-up-close]")) closeCurrent?.(true);
  });
  notices.addEventListener("keydown", event => {
    if (event.key === "Escape") {
      event.preventDefault();
      closeCurrent?.(true);
    }
  });
})();
