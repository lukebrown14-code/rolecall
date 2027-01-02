// Settings and Profile: what should be in view when a page opens.
(() => {
  // The directory scrolls by itself in a short window, so it starts at the page open. A save
  // redraws it, which would put it back at the top.
  const showCurrent = () => document.querySelector('.desk-nav [aria-current="page"]')?.scrollIntoView({ block: "nearest" });
  showCurrent();
  document.addEventListener("htmx:oobAfterSwap", showCurrent);

  // An address may name a part further down its page.
  const part = document.querySelector("[data-at]");
  if (!part) return;
  part.scrollIntoView({ block: "start" });
  part.focus({ preventScroll: true });
})();
