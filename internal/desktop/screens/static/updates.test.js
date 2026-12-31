"use strict";

const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");

function harness(responses) {
  const documentListeners = new Map();
  const noticeListeners = new Map();
  const calls = [];
  const trigger = { dataset: { version: "1.2.0", claim: "claim-1" }, setAttribute() {} };
  const notices = {
    firstElementChild: null,
    addEventListener(name, listener) { noticeListeners.set(name, listener); },
    dispatchEvent(event) {
      if (event.type === "rolecall:show-pop-up") {
        this.firstElementChild = event.detail;
      } else if (event.type === "rolecall:dismiss-pop-up") {
        this.firstElementChild = null;
      }
      noticeListeners.get(event.type)?.(event);
    },
  };
  const document = {
    hidden: false,
    activeElement: {},
    addEventListener(name, listener) { documentListeners.set(name, listener); },
    getElementById(id) {
      if (id === "update-corner") return { dataset: {
        afterOpenUrl: "/updates/after-open", popUpUrl: "/updates/pop-up",
        claimUrl: "/updates/notice/claim", postToken: "token",
      } };
      if (id === "corner-pop-ups") return notices;
      if (id === "corner-announcement") return { textContent: "" };
      if (id === "update-card") return null;
      return null;
    },
    querySelector(selector) { return selector === "#update-button [data-update-open]" ? trigger : null; },
    createElement(name) {
      assert.equal(name, "template");
      return { content: { firstElementChild: null }, set innerHTML(value) { this.content.firstElementChild = parseElement(value); } };
    },
  };
  const location = { href: "http://localhost/today", assign() {} };
  const window = { addEventListener() {}, htmx: null };
  class CustomEvent { constructor(type, init = {}) { this.type = type; this.detail = init.detail; } }
  class Event { constructor(type) { this.type = type; } }
  function parseElement(html) {
    const receipt = html.match(/data-notice-receipt="([^"]+)"/)?.[1] || "";
    const label = html.match(/<strong>([^<]+)<\/strong>/)?.[1] || "";
    return { dataset: { noticeReceipt: receipt }, label, isConnected: true };
  }
  async function fetch(url, options = {}) {
    calls.push({ url: String(url), options });
    const response = await responses(String(url), options);
    return { ok: response !== null, status: response === null ? 204 : 200, text: async () => response || "" };
  }
  vm.runInNewContext(fs.readFileSync(path.join(__dirname, "updates.js"), "utf8"), {
    document, window, location, fetch, URL, URLSearchParams, CustomEvent, Event,
    sessionStorage: { getItem() { return null; }, setItem() {}, removeItem() {} },
  });
  return { calls, document, notices };
}

const updated = '<section data-notice-receipt="opened-1.2.0">Rolecall was updated</section>';
const offer = '<section data-notice-receipt="available-1.3.0_2026-12-31"><strong>Security update</strong></section>';
const settle = () => new Promise(resolve => setImmediate(resolve));

test("updated notice is shown and claimed before the update offer", async () => {
  const pop = harness(async (url) => {
    if (url === "/updates/after-open") return updated;
    if (url === "/updates/notice/claim") return "";
    if (url === "/updates/pop-up") return offer;
    return null;
  });
  await settle();
  await settle();
  assert.equal(pop.notices.firstElementChild?.dataset.noticeReceipt, "opened-1.2.0");
  assert.deepEqual(pop.calls.map(call => call.url), ["/updates/after-open", "/updates/notice/claim"]);
  pop.notices.firstElementChild = null;
  pop.notices.dispatchEvent(new CustomEvent("rolecall:pop-up-closed"));
  await settle();
  assert.deepEqual(pop.calls.map(call => call.url), ["/updates/after-open", "/updates/notice/claim", "/updates/pop-up", "/updates/notice/claim"]);
  assert.equal(pop.notices.firstElementChild?.label, "Security update");
  assert.equal(pop.notices.firstElementChild?.dataset.noticeReceipt, "available-1.3.0_2026-12-31");
});

test("late update response waits until the active notice closes", async () => {
  let resolveOffer;
  const pop = harness(async (url) => {
    if (url === "/updates/after-open") return null;
    if (url === "/updates/pop-up") return new Promise(resolve => { resolveOffer = resolve; });
    if (url === "/updates/notice/claim") return "";
    return null;
  });
  await settle();
  pop.notices.dispatchEvent(new CustomEvent("rolecall:show-pop-up", { detail: { dataset: { noticeReceipt: "other" } } }));
  resolveOffer(offer);
  await settle();
  assert.equal(pop.notices.firstElementChild.dataset.noticeReceipt, "other");
  pop.notices.firstElementChild = null;
  pop.notices.dispatchEvent(new CustomEvent("rolecall:pop-up-closed"));
  await settle();
  assert.equal(pop.notices.firstElementChild.dataset.noticeReceipt, "available-1.3.0_2026-12-31");
});
