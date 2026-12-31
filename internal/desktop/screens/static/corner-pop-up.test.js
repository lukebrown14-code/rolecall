"use strict";

const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");

function setup() {
  let now = 0;
  let nextTimer = 0;
  const timers = new Map();
  const listeners = new Map();
  const focusTarget = {};
  const announcement = { textContent: "" };
  const notices = {
    firstElementChild: null,
    listeners: {},
    addEventListener(name, listener) { this.listeners[name] = listener; },
    replaceChildren(element) { this.firstElementChild = element; },
    dispatchEvent(event) { this.listeners[event.type]?.(event); },
  };
  const document = {
    activeElement: {},
    getElementById(id) { return id === "corner-pop-ups" ? notices : announcement; },
    querySelector() { return null; },
  };
  const window = {
    addEventListener(name, listener) { listeners.set(name, listener); },
  };
  const context = {
    document,
    window,
    CustomEvent: class CustomEvent { constructor(type, init = {}) { this.type = type; this.detail = init.detail; } },
    performance: { now: () => now },
    sessionStorage: { setItem() {}, getItem() { return null; }, removeItem() {} },
    setTimeout(callback, delay) {
      const id = ++nextTimer;
      timers.set(id, { callback, due: now + delay });
      return id;
    },
    clearTimeout(id) { timers.delete(id); },
  };
  vm.runInNewContext(fs.readFileSync(path.join(__dirname, "corner-pop-up.js"), "utf8"), context);

  const element = {
    hover: false,
    removed: false,
    listeners: {},
    dataset: {},
    querySelector() { return { innerText: "Rolecall was updated" }; },
    addEventListener(name, listener) { this.listeners[name] = listener; },
    matches(selector) { return selector === ":hover" && this.hover; },
    contains(target) { return target === focusTarget; },
    remove() { this.removed = true; notices.firstElementChild = null; },
  };
  notices.listeners["rolecall:show-pop-up"]({ detail: element });

  function advance(ms) {
    now += ms;
    for (const [id, timer] of [...timers]) {
      if (timer.due <= now) {
        timers.delete(id);
        timer.callback();
      }
    }
  }
  return { advance, announcement, document, element, focusTarget, notices, timers };
}

test("corner pop-up closes after ten seconds of idle time", () => {
  const pop = setup();
  assert.equal(pop.announcement.textContent, "Rolecall was updated");
  pop.advance(9999);
  assert.equal(pop.element.removed, false);
  pop.advance(1);
  assert.equal(pop.element.removed, true);
});

test("hover and keyboard focus pause the ten-second countdown", () => {
  const pop = setup();
  pop.advance(4000);
  pop.element.hover = true;
  pop.element.listeners.mouseenter();
  pop.advance(15000);
  assert.equal(pop.element.removed, false);
  pop.element.hover = false;
  pop.element.listeners.mouseleave();
  pop.advance(5999);
  assert.equal(pop.element.removed, false);
  pop.advance(1);
  assert.equal(pop.element.removed, true);

  const focused = setup();
  focused.advance(4000);
  focused.document.activeElement = focused.focusTarget;
  focused.element.listeners.focusin();
  focused.advance(15000);
  assert.equal(focused.element.removed, false);
  focused.document.activeElement = {};
  focused.element.listeners.focusout({ relatedTarget: null });
  focused.advance(5999);
  assert.equal(focused.element.removed, false);
  focused.advance(1);
  assert.equal(focused.element.removed, true);
});
