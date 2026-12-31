/* A notice announces itself without moving focus, then expires after ten seconds of idle time. */
(function () {
  "use strict";

  const notices = document.getElementById("corner-pop-ups");
  if (!notices) return;

  const masthead = document.querySelector(".masthead");
  if (masthead) {
    const measure = () => document.documentElement.style.setProperty("--corner-masthead-height", masthead.offsetHeight + "px");
    measure();
    new ResizeObserver(measure).observe(masthead);
  }

  const announcement = document.getElementById("corner-announcement");
  const storageKey = "rolecall.corner-pop-up";
  let closeCurrent;
  let saveCurrent;

  function showPopUp(element, remaining = 10000, announce = true) {
    closeCurrent?.();
    notices.replaceChildren(element);
    const message = element.querySelector("[data-pop-up-message]");
    if (announce) announcement.textContent = message.innerText.trim();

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
    function close(restoreFocus, navigate = false) {
      pause();
      const focused = element.contains(document.activeElement);
      element.remove();
      closeCurrent = undefined;
      saveCurrent = undefined;
      notices.dispatchEvent(new CustomEvent("rolecall:pop-up-closed", { detail: { navigate } }));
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
    saveCurrent = () => {
      pause();
      if (remaining > 0) {
        sessionStorage.setItem(storageKey, JSON.stringify({ html: element.outerHTML, remaining }));
      }
    };
    resume(document.activeElement);
  }

  function restore() {
    try {
      const saved = JSON.parse(sessionStorage.getItem(storageKey));
      sessionStorage.removeItem(storageKey);
      if (!saved || !(saved.remaining > 0 && saved.remaining <= 10000)) return;
      // This is the original escaped loopback fragment, saved by this tab on pagehide.
      const template = document.createElement("template");
      template.innerHTML = saved.html;
      const element = template.content.firstElementChild;
      if (element?.matches("[data-corner-pop-up]")) showPopUp(element, saved.remaining, false);
    } catch {
      // The notice still works when tab storage is disabled.
    }
  }

  window.addEventListener("pagehide", () => {
    try {
      saveCurrent?.();
    } catch {
      // Navigation can still continue with tab storage disabled.
    } finally {
      closeCurrent?.();
      announcement.textContent = "";
    }
  });
  window.addEventListener("pageshow", event => {
    if (event.persisted) restore();
  });
  restore();

  notices.addEventListener("rolecall:show-pop-up", event => showPopUp(event.detail));
  notices.addEventListener("rolecall:dismiss-pop-up", () => closeCurrent?.());
  notices.addEventListener("click", event => {
    if (event.target.closest("[data-pop-up-link]")) closeCurrent?.(false, true);
    else if (event.target.closest("[data-pop-up-close]")) closeCurrent?.(true);
  });
  notices.addEventListener("keydown", event => {
    if (event.key === "Escape") {
      event.preventDefault();
      closeCurrent?.(true);
    }
  });
})();
