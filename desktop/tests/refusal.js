// A refused save from a record stays on screen, with the Application's name, whenever another
// record is opened. smoke.sh runs this in Electron, on the hidden display, after smoke.js.
const assert = require("node:assert/strict");
const path = require("node:path");
const { DatabaseSync } = require("node:sqlite");
const { setTimeout: delay } = require("node:timers/promises");
const { app } = require("electron");

const page = `leads?app=${encodeURIComponent("SWE/kestrel-freight-backend-engineer-go-2026-11-14")}&tab=fit`;
const company = "Kestrel Freight";
const changed = /Interest changed/i;
const invalid = /Invalid Interest form/;
const applied = `submitted?app=${encodeURIComponent("SWE/mallee-robotics-software-engineer-fleet-tools-2026-11-03")}`;
const appliedAt = "Mallee Robotics";
const notRecorded = /Follow-up not recorded/;
const notAnswering = /Rolecall is not answering/;

async function test(window) {
  const contents = window.webContents;
  const inPage = (script) => contents.executeJavaScript(script);
  async function until(script, message) {
    const deadline = Date.now() + 10_000;
    while (contents.isLoadingMainFrame() || !await inPage(script)) {
      assert.ok(Date.now() < deadline, message);
      await delay(50);
    }
  }

  // Loads a record and keeps every message the feedback box is given.
  let open = company;
  async function load(address, name, ready) {
    const loaded = new Promise((resolve) => contents.once("did-finish-load", resolve));
    await inPage(`void location.assign(${JSON.stringify(address)})`);
    await loaded;
    await until(`!!window.htmx && !!document.querySelector(${JSON.stringify(ready)})`, "The record did not load");
    await inPage(`{
      window.said = [];
      new MutationObserver((changes) => changes.forEach((change) => change.addedNodes.forEach(
        (node) => window.said.push(node.textContent)))).observe(document.getElementById("feedback"), { childList: true });
    }`);
    open = name;
  }

  // Holds back the next request the page sends, until send.
  const holdBack = () => inPage(`{
      const send = XMLHttpRequest.prototype.send;
      XMLHttpRequest.prototype.send = function (...args) {
        XMLHttpRequest.prototype.send = send;
        window.send = () => { this.addEventListener("loadend", () => { window.answered = true; }); send.apply(this, args); };
      };
      void 0;
    }`);

  // Sends the Interest save that spoil has changed, held back until send.
  async function save(spoil) {
    await load(page, company, "#owner-interest");
    await holdBack();
    await inPage(`{
      const field = document.getElementById("owner-interest");
      ${spoil}
      field.value = field.value === "High" ? "Low" : "High";
      field.form.requestSubmit();
    }`);
    await until("!!window.send", "The save was not made");
  }
  // The same for Record follow-up.
  async function followUp() {
    await load(applied, appliedAt, "#record-followed-up");
    await holdBack();
    await inPage('void document.getElementById("record-followed-up").click()');
    await until("!!window.send", "The follow-up was not made");
  }
  const send = async () => {
    await inPage("void window.send()");
    await until("!!window.answered", "The save was not answered");
  };
  async function openAnother() {
    await inPage(`void document.querySelector('.queue-row:not([aria-current="true"])').click()`);
    await until(`document.querySelector("#record-body h1").textContent !== ${JSON.stringify(open)}`,
      "Another record did not open");
  }
  const refresh = async () => {
    await inPage(`void (window.old = document.getElementById("record-body"),
      htmx.trigger(window.old, "rolecall:refresh"))`);
    await until("!window.old.isConnected", "The record was not refreshed");
  };
  // The refusal is in the feedback box, named, and was put there once.
  async function said(refusal, message, name = open) {
    await delay(200);
    const text = await inPage('document.getElementById("feedback").textContent');
    assert.match(text, refusal, message);
    assert.ok(text.startsWith(`${name} \u00b7 `), `${message}: the Application is not named in "${text}"`);
    const times = (await inPage("window.said")).filter((one) => refusal.test(one)).length;
    assert.equal(times, 1, `${message}: it was said ${times} times`);
  }
  const inline = (refusal, message) => until(
    `${refusal}.test(document.querySelector("#record-body .follow-up-error").textContent)`, message);

  await until('document.querySelector("h1")?.textContent.trim() === "Today"', "Today did not load");

  const stale = 'field.form.elements.was.value = "Low";';
  const broken = 'field.form.elements.was.remove();';
  for (const [spoil, refusal] of [[stale, changed], [broken, invalid]]) {
    await save(spoil);
    await openAnother();
    await send();
    await said(refusal, "Another record opened before the answer, and the refusal is not shown");
  }

  await save(stale);
  await send();
  await openAnother();
  await said(changed, "Another record opened after the answer, and the refusal is not shown");

  await save(stale);
  await send();
  await refresh();
  await said(changed, "Live refresh removed the refusal");

  await save(broken);
  await send();
  await said(invalid, "A refusal for the open record does not name it");

  // A name that the message happens to hold is still added.
  await save(`document.querySelector("#record-body h1").textContent = "Interest"; ${stale}`);
  await send();
  await openAnother();
  await said(changed, "An Application named in passing is not named", "Interest");

  const database = new DatabaseSync(path.join(__dirname, "..", "workspace", "rolecall.sqlite"), { timeout: 5_000 });
  database.exec(`CREATE TRIGGER refuse_follow_up BEFORE UPDATE ON applications
    BEGIN SELECT RAISE(ABORT, 'refused by the test'); END`);
  try {
    await followUp();
    await openAnother();
    const chosen = await inPage('document.querySelector("#record-body h1").textContent');
    await send();
    await delay(500);
    assert.equal(await inPage('document.querySelector("#record-body h1").textContent'), chosen,
      "A refused follow-up replaced the record opened since");
    await said(notRecorded, "A follow-up refused after another record opened is not shown", appliedAt);
  } finally {
    database.exec("DROP TRIGGER refuse_follow_up");
    database.close();
  }

  contents.session.webRequest.onBeforeRequest((details, answer) => answer({ cancel: details.method === "POST" }));
  for (const [leave, how] of [[openAnother, "opening another record"], [refresh, "live refresh"]]) {
    await followUp();
    await inPage("void window.send()");
    await inline(notAnswering, "The unanswered follow-up is not shown in the record");
    await leave();
    await said(notAnswering, `An unanswered follow-up was lost by ${how}`, appliedAt);
  }
  contents.session.webRequest.onBeforeRequest(null);

  // The form sends "Unassessed" for an unset Interest, which the store refuses; send "" as it means.
  await save('field.form.elements.was.value = "";');
  await send();
  await openAnother();
  await delay(200);
  assert.equal(await inPage('document.getElementById("feedback").textContent'), "", "A save that worked was announced");
  console.log("A refused save stays on screen.");
  window.close();
}

app.once("browser-window-created", (_event, window) => {
  test(window).catch((error) => {
    // Electron load errors can contain the single-use sign-in link.
    console.error(error instanceof assert.AssertionError ? error.message : "The refused save test failed.");
    app.exit(1);
  });
});
require("../main.js");
