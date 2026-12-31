/* The corner lives outside live-refresh fragments. Only the masthead's offer is refreshed. */
(function () {
  "use strict";

  const corner = document.getElementById("update-corner");
  if (!corner) return;

  const storageKey = "rolecall.open-update-card";
  const trigger = () => document.querySelector("#update-button [data-update-open]");
  const card = () => document.getElementById("update-card");
  const notices = document.getElementById("corner-pop-ups");
  let pendingCard = false;
  let attemptedClaim = "";
  let checkedAfterOpen = false;

  function rememberedCard(version) {
    try {
      if (version === undefined) return sessionStorage.getItem(storageKey);
      if (version) sessionStorage.setItem(storageKey, version);
      else sessionStorage.removeItem(storageKey);
    } catch {
      // The card still works in browsers that disallow tab storage.
    }
  }

  function announce(message) {
    document.getElementById("corner-announcement").textContent = message;
  }

  // HTTP fragments come from the loopback server and all Release notes are escaped by Go.
  async function fragment(url, options) {
    const response = await fetch(url, options);
    if (!response.ok) throw new Error("Corner request failed");
    if (response.status === 204) return null;
    const template = document.createElement("template");
    template.innerHTML = await response.text();
    return template.content.firstElementChild;
  }

  function setExpanded(expanded) {
    trigger()?.setAttribute("aria-expanded", String(expanded));
  }

  async function openCard(focus) {
    const previous = card();
    if (previous && previous.dataset.version === trigger()?.dataset.version) {
      if (focus) previous.querySelector("h2").focus();
      return;
    }
    const button = trigger();
    if (!button || pendingCard) return;
    const version = button.dataset.version;
    pendingCard = true;
    try {
      const url = new URL(corner.dataset.cardUrl, location.href);
      url.searchParams.set("version", version);
      const element = await fragment(url);
      if (!element || trigger()?.dataset.version !== version || (previous && !previous.isConnected)) return;
      notices.dispatchEvent(new Event("rolecall:dismiss-pop-up"));
      const hadFocus = previous?.contains(document.activeElement);
      if (previous) previous.replaceWith(element);
      else corner.append(element);
      window.htmx?.process(element);
      rememberedCard(version);
      setExpanded(true);
      if (focus || hadFocus) element.querySelector("h2").focus();
    } catch {
      announce("Could not open the Release notes. Try again.");
    } finally {
      pendingCard = false;
    }
  }

  function closeCard() {
    card()?.remove();
    rememberedCard("");
    setExpanded(false);
    (trigger() || document.getElementById("main")).focus();
  }

  async function offerUpdate() {
    const button = trigger();
    if (!button) return;
    if (card()) {
      if (card().dataset.version !== button.dataset.version) await openCard(false);
      setExpanded(true);
      return;
    }
    const { version, claim } = button.dataset;
    if (rememberedCard()) {
      await openCard(false);
      return;
    }
    if (document.hidden || notices.firstElementChild || claim === attemptedClaim) return;
    attemptedClaim = claim;
    try {
      const element = await fragment(corner.dataset.popUpUrl, {
        method: "POST",
        headers: { "X-Rolecall-Token": corner.dataset.postToken },
        body: new URLSearchParams({ version }),
      });
      if (element && !card() && !pendingCard && trigger()?.dataset.claim === claim) {
        notices.dispatchEvent(new CustomEvent("rolecall:show-pop-up", { detail: element }));
      }
    } catch {
      attemptedClaim = "";
    }
  }

  async function offerAfterOpen() {
    if (checkedAfterOpen || document.hidden) return;
    checkedAfterOpen = true;
    try {
      const element = await fragment(corner.dataset.afterOpenUrl, {
        method: "POST",
        headers: { "X-Rolecall-Token": corner.dataset.postToken },
      });
      if (element && !notices.firstElementChild && !card()) {
        notices.dispatchEvent(new CustomEvent("rolecall:show-pop-up", { detail: element }));
      }
    } catch {
      // The app stays usable if local Settings cannot record the opened version.
    }
  }

  document.addEventListener("click", async event => {
    if (event.target.closest("[data-update-open]")) {
      await openCard(true);
    } else if (event.target.closest("[data-update-close]")) {
      closeCard();
    } else if (event.target.closest("[data-update-copy]")) {
      const command = card().querySelector("code");
      const status = card().querySelector("[data-update-copy-status]");
      try {
        await navigator.clipboard.writeText(command.textContent);
        status.textContent = "Command copied.";
      } catch {
        const range = document.createRange();
        range.selectNodeContents(command);
        const selection = window.getSelection();
        selection.removeAllRanges();
        selection.addRange(range);
        status.textContent = "Command selected. Copy it with your keyboard.";
      }
    }
  });

  document.addEventListener("keydown", event => {
    if (event.key !== "Escape" || event.defaultPrevented || document.querySelector("dialog[open], :popover-open")) return;
    if (card() && (event.target === document.body || card().contains(event.target) || trigger() === event.target)) {
      event.preventDefault();
      closeCard();
    }
  });

  document.addEventListener("htmx:afterSettle", offerUpdate);
  window.addEventListener("DOMContentLoaded", offerAfterOpen, { once: true });
  document.addEventListener("visibilitychange", () => {
    offerUpdate();
    offerAfterOpen();
  });
  window.addEventListener("pageshow", event => {
    if (!event.persisted) return;
    if (card() && rememberedCard() !== trigger()?.dataset.version) {
      card().remove();
      setExpanded(false);
    }
    offerUpdate();
  });
  offerUpdate();
  offerAfterOpen();
})();
