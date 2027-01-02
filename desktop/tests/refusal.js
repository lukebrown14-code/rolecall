// A record is not left while a save made on it is unanswered, and a refusal stays on screen, even
// after a live refresh. smoke.sh runs this in Electron, on the hidden display, after smoke.js.
const assert = require("node:assert/strict");
const { createSocket } = require("node:dgram");
const { once } = require("node:events");
const { cpSync, writeFileSync } = require("node:fs");
const path = require("node:path");
const { DatabaseSync } = require("node:sqlite");
const { setTimeout: delay } = require("node:timers/promises");
const { app } = require("electron");

const page = `leads?app=${encodeURIComponent("SWE/kestrel-freight-backend-engineer-go-2026-11-14")}`;
const changed = /Interest changed/i;
const invalid = /Invalid Interest form/;
const applied = `submitted?app=${encodeURIComponent("SWE/mallee-robotics-software-engineer-fleet-tools-2026-11-03")}`;
const notRecorded = /Follow-up not recorded/;
const notAnswering = /Rolecall is not answering/;
// Its own Workspace: smoke.js leaves Rolecall set to another one.
const workspace = path.join(__dirname, "..", "refusal-workspace");
const draft = "SWE/corella-pay-software-engineer-payments-platform-2026-11-05";
const backLink = 'document.getElementById("record-back")';

// WebRTC could send UDP around the page's rules. A STUN server here must hear nothing, and must
// hear from the same page once the window's setting is lifted. smoke.js cannot hold this check:
// network.mjs refuses any UDP datagram in its trace.
async function checkWebRTC(contents) {
  const server = createSocket("udp4");
  let datagrams = 0;
  server.on("message", () => { datagrams++; });
  server.bind(0, "127.0.0.1");
  await once(server, "listening");
  const gather = () => contents.executeJavaScript(`(async () => {
    const peer = new RTCPeerConnection({ iceServers: [{ urls: "stun:127.0.0.1:${server.address().port}" }] });
    peer.createDataChannel("test");
    await peer.setLocalDescription(await peer.createOffer());
    await new Promise((resolve) => setTimeout(resolve, 1500));
    peer.close();
  })()`);
  const policy = contents.getWebRTCIPHandlingPolicy();
  try {
    await gather();
    assert.equal(datagrams, 0, "The app window sent WebRTC UDP");
    contents.setWebRTCIPHandlingPolicy("default");
    await gather();
    assert.ok(datagrams > 0, "The WebRTC control sent nothing, so the check proves nothing");
  } finally {
    contents.setWebRTCIPHandlingPolicy(policy);
    server.close();
  }
}

async function test(window) {
  const contents = window.webContents;
  // As from a click: Chromium lets no page that was never touched stop itself from being left.
  const inPage = (script) => contents.executeJavaScript(script, true);
  async function until(script, message) {
    const deadline = Date.now() + 10_000;
    while (contents.isLoadingMainFrame() || !await inPage(script)) {
      assert.ok(Date.now() < deadline, message);
      await delay(50);
    }
  }

  // Loads a record and keeps every message the feedback box is given.
  async function load(address, ready) {
    const loaded = new Promise((resolve) => contents.once("did-finish-load", resolve));
    await inPage(`void location.assign(${JSON.stringify(address)})`);
    await loaded;
    // Until htmx has set the form up, a click on its button would submit it as a plain page.
    await until(`!!window.htmx && !!document.querySelector(${JSON.stringify(ready)})
      ?.closest("form")?.["htmx-internal-data"]?.initHash`, "The record did not load");
    await inPage(`{
      window.said = [];
      new MutationObserver((changes) => changes.forEach((change) => change.addedNodes.forEach(
        (node) => window.said.push(node.textContent)))).observe(document.getElementById("feedback"), { childList: true });
    }`);
  }

  // Holds back the next request that matches, until send. Others, such as a live refresh, go.
  const holdBack = (matches) => inPage(`{
      window.send = undefined;
      window.answered = false;
      const hold = ({ detail: { xhr, elt, requestConfig } }) => {
        if (!(${matches})) return;
        document.removeEventListener("htmx:beforeSend", hold);
        const send = xhr.send;
        xhr.send = (...args) => {
          window.send = () => { xhr.addEventListener("loadend", () => { window.answered = true; }); send.apply(xhr, args); };
        };
      };
      document.addEventListener("htmx:beforeSend", hold);
    }`);
  const post = (address) => `requestConfig.verb === "post" && requestConfig.path.includes("${address}")`;

  // Sends the Interest save that spoil has changed, held back until send.
  async function save(spoil) {
    await load(page, "#record-interest");
    await holdBack(post("/record/interest"));
    await inPage(`{
      const field = document.getElementById("record-interest");
      ${spoil}
      field.value = field.value === "High" ? "Low" : "High";
      field.dispatchEvent(new Event("change", { bubbles: true }));
    }`);
    await until("!!window.send", "The save was not made");
  }
  // The same for Followed up today.
  async function followUp() {
    await load(applied, "#also-record");
    await holdBack(post("/move/followed-up"));
    await inPage('void document.getElementById("also-record").click()');
    await until("!!window.send", "The follow-up was not made");
  }
  const send = async () => {
    await inPage("void window.send()");
    await until("!!window.answered", "The save was not answered");
  };
  // Asks for the list. An unanswered save keeps the record.
  async function stays() {
    await inPage(`void ${backLink}.click()`);
    await delay(300);
    assert.ok(await inPage('!!document.getElementById("record-body")'), "The record was left with a save unanswered");
  }
  const refresh = async () => {
    await inPage(`void (window.old = document.getElementById("record-body"),
      htmx.trigger(window.old, "rolecall:refresh"))`);
    await until("!window.old.isConnected", "The record was not refreshed");
  };
  // The message is in the feedback box, and was put there once.
  async function said(refusal, message) {
    await delay(200);
    const text = await inPage('document.getElementById("feedback").textContent');
    assert.ok(refusal.test(text), `${message}: the feedback box says "${text}"`);
    const times = (await inPage("window.said")).filter((one) => refusal.test(one)).length;
    assert.equal(times, 1, `${message}: it was said ${times} times`);
  }

  await until('(document.querySelector("#today") ? "Today" : document.querySelector("h1")?.textContent.trim()) === "Today"', "Today did not load");
  await checkWebRTC(contents);

  // No live refresh comes of its own accord: one can redraw the record under a click, or take
  // away the form a held request came from. The test asks for each refresh it needs. The
  // debugger blocks addresses without replacing main.js's own request listeners.
  contents.debugger.attach();
  await contents.debugger.sendCommand("Network.enable");
  const block = (...more) => contents.debugger.sendCommand("Network.setBlockedURLs", { urls: ["*/events*", ...more] });
  await block();

  const stale = 'field.form.elements.was.value = "Low";';
  const broken = 'field.form.elements.was.remove();';
  for (const [spoil, refusal] of [[stale, changed], [broken, invalid]]) {
    await save(spoil);
    await stays();
    await send();
    await said(refusal, "The refusal of a save that kept the record is not shown");
  }

  await save(stale);
  await send();
  await refresh();
  await said(changed, "Live refresh removed the refusal");

  const database = new DatabaseSync(path.join(workspace, "rolecall.sqlite"), { timeout: 5_000 });
  database.exec(`CREATE TRIGGER refuse_follow_up BEFORE UPDATE ON applications
    BEGIN SELECT RAISE(ABORT, 'refused by the test'); END`);
  try {
    await followUp();
    await stays();
    await send();
    await said(notRecorded, "A refused follow-up is not shown");
  } finally {
    database.exec("DROP TRIGGER refuse_follow_up");
    database.close();
  }

  await block("*/move/followed-up");
  await followUp();
  await inPage("void window.send()");
  await said(notAnswering, "The unanswered follow-up is not shown");
  await refresh();
  await said(notAnswering, "An unanswered follow-up was lost by live refresh");
  await block();

  await save("");
  await send();
  await said(/Interest set to High\./, "A save that worked is not shown");

  // A Dismiss is shown on the record, and the list is without it.
  await load(`pipeline?layout=board&app=${encodeURIComponent(draft)}`, "#dismiss-record");
  await holdBack(post("/move/dismiss"));
  await inPage('void document.getElementById("dismiss-record").click()');
  await until("!!window.send", "The Dismiss was not made");
  await stays();
  await send();
  await until('/Dismissed/.test(document.getElementById("change-status").textContent)', "The record does not show the Dismiss");
  await inPage(`void ${backLink}.click()`);
  await until('!!document.getElementById("row-list")', "Back did not open the list");
  assert.ok(await inPage(`!document.getElementById(${JSON.stringify(`row-${draft}`)})`), "The dismissed card stayed on the board");
  console.log("A refused save stays on screen.");
  window.close();
}

app.on("browser-window-created", function mainWindow(_event, window) {
  if (window.getTitle() !== "Rolecall") return;
  app.off("browser-window-created", mainWindow);
  test(window).catch((error) => {
    // Electron load errors can contain the single-use sign-in link.
    console.error(error instanceof assert.AssertionError ? error.message : "The refused save test failed.");
    app.exit(1);
  });
});
cpSync(path.join(__dirname, "..", "untouched"), workspace, { recursive: true });
writeFileSync(path.join(process.env.XDG_CONFIG_HOME, "rolecall/config.toml"), `workspace = ${JSON.stringify(workspace)}\n`);
require("../main.js");
