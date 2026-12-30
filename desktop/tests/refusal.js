// A refused save from a record stays on screen, with the Application's name, whenever another
// record is opened. smoke.sh runs this in Electron, on the hidden display, after smoke.js.
const assert = require("node:assert/strict");
const { setTimeout: delay } = require("node:timers/promises");
const { app } = require("electron");

const page = `leads?app=${encodeURIComponent("SWE/kestrel-freight-backend-engineer-go-2026-11-14")}&tab=fit`;
const company = "Kestrel Freight";
const changed = /Interest changed/i;
const invalid = /Invalid Interest form/;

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

  // Loads the record and holds back the Interest save that spoil has changed, until send.
  async function save(spoil) {
    const loaded = new Promise((resolve) => contents.once("did-finish-load", resolve));
    await inPage(`void location.assign(${JSON.stringify(page)})`);
    await loaded;
    await until('!!window.htmx && !!document.getElementById("owner-interest")', "The record did not load");
    await inPage(`{
      const send = XMLHttpRequest.prototype.send;
      XMLHttpRequest.prototype.send = function (...args) {
        XMLHttpRequest.prototype.send = send;
        window.send = () => { this.addEventListener("loadend", () => { window.answered = true; }); send.apply(this, args); };
      };
      const field = document.getElementById("owner-interest");
      ${spoil}
      field.value = field.value === "High" ? "Low" : "High";
      field.form.requestSubmit();
    }`);
    await until("!!window.send", "The save was not made");
  }
  const send = async () => {
    await inPage("void window.send()");
    await until("!!window.answered", "The save was not answered");
  };
  async function openAnother() {
    await inPage(`void document.querySelector('.queue-row:not([aria-current="true"])').click()`);
    await until(`document.querySelector("#record-body h1").textContent !== ${JSON.stringify(company)}`,
      "Another record did not open");
  }
  const refresh = async () => {
    await inPage(`void (window.old = document.getElementById("record-body"),
      htmx.trigger(window.old, "rolecall:refresh"))`);
    await until("!window.old.isConnected", "The record was not refreshed");
  };
  async function said(refusal, message) {
    await delay(200);
    const text = await inPage('document.getElementById("feedback").textContent');
    assert.match(text, refusal, message);
    assert.ok(text.includes(company), `${message}: the Application is not named in "${text}"`);
  }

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
