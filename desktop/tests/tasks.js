// The main tasks, worked as an Owner works them: with a real mouse, in the real window. Each case
// is a fault that an Owner met (issue #567). smoke.sh runs this in Electron, on the hidden display.
const assert = require("node:assert/strict");
const { cpSync, writeFileSync } = require("node:fs");
const path = require("node:path");
const { setTimeout: delay } = require("node:timers/promises");
const { app } = require("electron");
const { asClient, until, waitFor } = require("./page");

// Its own Workspace: the tests before this one have changed theirs.
const workspace = path.join(__dirname, "..", "tasks-workspace");
const kestrel = "SWE/kestrel-freight-backend-engineer-go-2026-11-14";
const address = (page, id, tab = "") => `${page}?app=${encodeURIComponent(id)}${tab && `&tab=${tab}`}`;

let contents;
const inPage = (script) => contents.executeJavaScript(script);
const ready = (expression, message) => waitFor(contents, expression, message);
const company = () => inPage('document.querySelector("#record-body h1")?.textContent');

// Opens a page afresh, with nothing typed in it.
async function open(page) {
  const loaded = new Promise((resolve) => contents.once("did-finish-load", resolve));
  await inPage(`void location.assign(${JSON.stringify(page)})`);
  await loaded;
  await ready("!!window.htmx", `${page} did not load`);
  // Chromium drops a click on a page that it has not drawn yet.
  await inPage("new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(() => resolve())))");
}

// Where the middle of an element is, once it has been scrolled to.
const middle = (selector) => ready(`(() => {
  const element = document.querySelector(${JSON.stringify(selector)});
  if (!element) return null;
  element.scrollIntoView({ block: "nearest" });
  const { x, y, width, height } = element.getBoundingClientRect();
  return width && { x: Math.round(x + width / 2), y: Math.round(y + height / 2) };
})()`, `${selector} did not appear`);

// A real click. count is 2 for the second of a double-click, as Chromium counts it.
function clickAt(place, count = 1) {
  for (const type of ["mouseDown", "mouseUp"]) {
    contents.sendInputEvent({ ...place, type, button: "left", clickCount: count });
  }
}
const click = async (selector) => clickAt(await middle(selector));

const scrolled = (selector) => inPage(`document.querySelector(${JSON.stringify(selector)}).scrollTop`);

// Another program changes an Application, and the page hears of it.
const captureLeads = (names) => asClient(async (call) => {
  for (const name of names) {
    const result = await call("capture_lead", {
      title: `Fictional role ${name}`, company: `Example Company ${name}`, track: "SWE",
      url: `https://example.test/jobs/${name}`, jd_markdown: `Fictional ad ${name}.\n\n${"A long line of a job ad.\n\n".repeat(200)}`,
      jd_completeness: "full", allow_duplicate: true,
    });
    assert.ok(!result.isError, `MCP refused a fictional Lead: ${JSON.stringify(result.content)}`);
  }
});

// F8
async function theListStaysWhereItWasOnALiveRefresh() {
  await captureLeads(Array.from({ length: 80 }, (_, i) => `list-${i}`));
  await open("leads");
  await ready('document.querySelectorAll("#rows .queue-row").length > 80', "The Leads did not appear");
  await inPage('void (document.getElementById("rows").scrollTop = 1500)');
  // A row in the middle of what is on the screen.
  await inPage(`void (() => {
    const list = document.getElementById("rows").getBoundingClientRect();
    [...document.querySelectorAll("#rows .queue-row")]
      .find((row) => row.getBoundingClientRect().top > list.top + list.height / 2).setAttribute("data-test-row", "");
  })()`);
  await click("[data-test-row]");
  await ready(`document.querySelector('#rows .queue-row[aria-current="true"]')?.getBoundingClientRect().top > 0`, "No row was chosen");
  const before = await scrolled("#rows");
  await captureLeads(["elsewhere"]);
  await ready('document.getElementById("rows").textContent.includes("Example Company elsewhere")', "The list was not refreshed");
  await delay(300);
  assert.ok(Math.abs(await scrolled("#rows") - before) < 150, `The list went from ${before} to ${await scrolled("#rows")}`);
}

// F8
async function aReadingTabOpensNearItsTop() {
  await captureLeads(["reading"]);
  await open("leads");
  await click('[id^="row-SWE/example-company-reading-"]');
  await ready('document.querySelector("#record-body h1")?.textContent.includes("reading")', "The record did not open");
  await inPage('void (document.getElementById("record").scrollTop = 60)');
  const before = await scrolled("#record");
  await click("#tab-jd");
  await ready(`document.querySelector("#tab-jd").getAttribute("aria-pressed") === "true"`, "The Description did not open");
  await delay(300);
  assert.ok(await scrolled("#record") <= before + 10, `The record went from ${before} to ${await scrolled("#record")}`);
  // Nor does a live refresh of what is being read lose the place.
  await inPage('void (document.getElementById("record").scrollTop = 900)');
  await inPage('void (window.old = document.getElementById("record-body"), htmx.trigger(window.old, "rolecall:refresh"))');
  await ready("!window.old.isConnected", "The record was not refreshed");
  await delay(300);
  assert.equal(await scrolled("#record"), 900, "A live refresh lost the place in the record");
}

async function test(window) {
  contents = window.webContents;
  await ready('document.querySelector("h1")?.textContent.trim() === "Today"', "Today did not load");
  const only = process.env.ROLECALL_TEST_ONLY; // for working on one case
  for (const task of [theListStaysWhereItWasOnALiveRefresh, aReadingTabOpensNearItsTop]) {
    if (only && !task.name.match(only)) continue;
    try {
      await task();
    } catch (error) {
      error.message = `${task.name}: ${error.message}`;
      throw error;
    }
    console.log(`${task.name}: passed.`);
  }
  await open("today");
  window.close();
}

app.on("browser-window-created", function mainWindow(_event, window) {
  if (window.getTitle() !== "Rolecall") return;
  app.off("browser-window-created", mainWindow);
  test(window).catch((error) => {
    // Electron load errors can contain the single-use sign-in link.
    console.error(error.message.replace(/http:\/\/127\.0\.0\.1:[^\s'"`]+/g, "[local address]"));
    app.exit(1);
  });
});
cpSync(path.join(__dirname, "..", "untouched"), workspace, { recursive: true });
writeFileSync(path.join(process.env.XDG_CONFIG_HOME, "rolecall/config.toml"), `workspace = ${JSON.stringify(workspace)}\n`);
require("../main.js");
