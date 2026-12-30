// The Desktop app as lifecycle.js runs it: the real main.js, watched from inside Electron.
const { existsSync } = require("node:fs");
const path = require("node:path");
const { setTimeout: delay } = require("node:timers/promises");
const { app, dialog } = require("electron");

// The real message opens, then closes by itself as if the Owner had pressed Close.
const showMessageBox = dialog.showMessageBox;
dialog.showMessageBox = async (options) => {
  console.log("DIALOG " + JSON.stringify(options));
  const result = await showMessageBox.call(dialog, { ...options, signal: AbortSignal.timeout(1000) });
  console.log("DIALOG-CLOSED");
  return result;
};

const realSetTimeout = global.setTimeout;
if (process.env.ROLECALL_TEST_HELLO_TIMEOUT) {
  const wait = Number(process.env.ROLECALL_TEST_HELLO_TIMEOUT);
  global.setTimeout = (run, ms, ...args) => realSetTimeout(run, ms === 30_000 ? wait : ms, ...args);
}

// lifecycle.js makes a file for each step when it is ready for it.
async function step(name) {
  while (!existsSync(path.join(process.env.ROLECALL_TEST_STEPS, name))) await delay(50);
}

async function addTrackThenClose(window) {
  const contents = window.webContents;
  await step("add");
  // Sent as the page's own forms are. Closing the window ends the request, not the change.
  await contents.executeJavaScript(`void fetch("settings/track/add", {
    method: "POST",
    headers: JSON.parse(document.body.getAttribute("hx-headers")),
    body: new URLSearchParams({ name: "Robotics" }),
  })`);
  await step("close");
  window.close();
  console.log("CLOSED");
}

app.once("browser-window-created", (_event, window) => {
  window.webContents.once("did-finish-load", () => console.log("LOADED"));
  if (!process.env.ROLECALL_TEST_STEPS) return;
  addTrackThenClose(window).catch(() => {
    // Electron load errors can contain the single-use sign-in link.
    console.error("Could not add a Track.");
    app.exit(1);
  });
});
require("..");
