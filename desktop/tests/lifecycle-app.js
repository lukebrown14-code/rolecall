// The Desktop app as lifecycle.js runs it: the real main.js, watched from inside Electron.
const { existsSync, readdirSync, readFileSync } = require("node:fs");
const path = require("node:path");
const { setTimeout: delay } = require("node:timers/promises");
const { app, clipboard, dialog, shell } = require("electron");

const goProgram = path.join(path.dirname(process.execPath), "rolecall");
const goRunning = () => readdirSync("/proc").some((pid) => {
  try {
    return readFileSync(`/proc/${pid}/cmdline`, "utf8").includes(goProgram);
  } catch {
    return false;
  }
});

// The real message opens, then closes by itself as if the Owner had pressed Escape, which
// picks the button for that. ROLECALL_TEST_ANSWER picks another.
const showMessageBox = dialog.showMessageBox;
dialog.showMessageBox = async (...args) => {
  const options = args.at(-1);
  // macOS holds up the whole program while an unparented message is open. Do the same for a
  // second, without one turn of the event loop, then see that Go has already been ended.
  Atomics.wait(new Int32Array(new SharedArrayBuffer(4)), 0, 0, 1000);
  console.log("DIALOG " + JSON.stringify({ ...options, goRunning: goRunning() }));
  args[args.length - 1] = { ...options, signal: AbortSignal.timeout(1000) };
  const result = await showMessageBox.apply(dialog, args);
  console.log("DIALOG-CLOSED");
  const answer = process.env.ROLECALL_TEST_ANSWER;
  return answer ? { ...result, response: Number(answer) } : result;
};

if (process.env.ROLECALL_TEST_NATIVE_DONE) {
  shell.openExternal = async (url) => {
    if (url.endsWith("/browser-failure")) throw new Error("browser unavailable");
    console.log("EXTERNAL " + url);
  };
  clipboard.writeText = (text) => console.log("COPIED " + text);
  dialog.showMessageBox = async (_window, options) => {
    if (options.buttons.includes("Copy address")) {
      console.log("LINK-MESSAGE " + (options.message.includes("https") ? "https" : "browser"));
      return { response: options.buttons.indexOf("Copy address") };
    }
    return { response: 0 };
  };
  app.on("browser-window-created", (_event, window) => {
    window.webContents.session.on("will-download", (event, item) => {
      const kind = item.getFilename().startsWith("local") ? "local" : "foreign";
      if (kind === "local") {
        item.setSavePath(path.join(process.env.ROLECALL_TEST_STEPS, item.getFilename()));
        item.once("done", (_event, state) => console.log(`DOWNLOAD ${kind} ${state}`));
      } else {
        setImmediate(() => console.log(`DOWNLOAD ${kind} ${event.defaultPrevented ? "cancelled" : "allowed"}`));
      }
    });
  });
  dialog.showOpenDialog = async () => {
    console.log("UNEXPECTED-FOLDER-DIALOG");
    return { canceled: true, filePaths: [] };
  };
}

if (process.env.ROLECALL_TEST_PENDING_PICK) {
  dialog.showOpenDialog = () => {
    console.log("FOLDER-DIALOG");
    return new Promise(() => {});
  };
}

const realSetTimeout = global.setTimeout;
if (process.env.ROLECALL_TEST_HELLO_TIMEOUT) {
  const wait = Number(process.env.ROLECALL_TEST_HELLO_TIMEOUT);
  global.setTimeout = (run, ms, ...args) => realSetTimeout(run, ms === 30_000 ? wait : ms, ...args);
}

// Sent as the Owner sends it: Settings, Add Track, a name, the dialog's own button.
const submit = `new Promise((resolve) => {
  const click = () => document.querySelector('[hx-get$="/settings/track/new"]')?.click();
  const fill = () => {
    const field = document.querySelector('#dialog[open] input[name="name"]');
    if (!field) return setTimeout(fill, 100);
    field.value = "Robotics";
    field.form.requestSubmit();
    resolve();
  };
  click();
  fill();
})`;

const commands = {
  async submit(window) {
    const contents = window.webContents;
    const loaded = new Promise((resolve) => contents.once("did-finish-load", resolve));
    await contents.executeJavaScript('void location.assign("settings?page=tracks")');
    await loaded;
    contents.session.webRequest.onSendHeaders((details) => {
      if (details.method === "POST") console.log("SENT");
    });
    await contents.executeJavaScript(submit);
  },
  // htmx gives up the form's request, as for a lost connection.
  abort: (window) => window.webContents.executeJavaScript(
    'void htmx.trigger(document.querySelector("#dialog form[hx-post]"), "htmx:abort")'),
  state: (window) => window.webContents.executeJavaScript(`({
    open: document.getElementById("dialog").open,
    error: document.querySelector("#dialog[open]")?.innerText ?? "",
    value: document.querySelector('#dialog input[name="name"]')?.value,
  })`),
  recoveryRetry: (window) => window.webContents.executeJavaScript(
    'void document.querySelector(\'[hx-post$="/recovery/retry"]\').click()'),
  recoveryChoose: (window) => window.webContents.executeJavaScript(
    'void document.querySelector(\'[hx-post$="/recovery/choose"]\').click()'),
  heading: (window) => window.webContents.executeJavaScript('document.querySelector("h1")?.textContent.trim()'),
  followHTTPS: (window) => window.webContents.executeJavaScript(
    'void location.assign("https://example.test/from-page")'),
  followRedirect: (window) => window.webContents.executeJavaScript('void location.assign("/redirect")'),
  followRefusedRedirect: (window) => window.webContents.executeJavaScript('void location.assign("/refuse")'),
  followBrowserFailure: (window) => window.webContents.executeJavaScript(
    'void window.open("https://example.test/browser-failure")'),
  downloadLinks: (window) => {
    window.webContents.downloadURL(new URL("/local-download", window.webContents.getURL()).href);
    window.webContents.downloadURL(new URL("/foreign-download", window.webContents.getURL()).href);
  },
  close: (window) => window.close(),
  quit: () => app.quit(),
  // What Windows sends a window at shutdown, restart and logout. Linux cannot send it.
  logoff(window) {
    let held = false;
    window.emit("query-session-end", { preventDefault: () => { held = true; }, reasons: ["logoff"] });
    return { held };
  },
};

// lifecycle.js writes each command to its own numbered file when it is ready for it.
async function obey(window) {
  for (let number = 1; ; number++) {
    const file = path.join(process.env.ROLECALL_TEST_STEPS, String(number));
    while (!existsSync(file)) await delay(50);
    const name = readFileSync(file, "utf8");
    const result = window.isDestroyed() && name !== "quit" ? { gone: true } : await commands[name](window);
    console.log(`DONE ${number} ${JSON.stringify(result ?? {})}`);
  }
}

app.once("browser-window-created", (_event, window) => {
  window.webContents.once("did-finish-load", () => console.log("LOADED"));
  if (!process.env.ROLECALL_TEST_STEPS) return;
  obey(window).catch(() => {
    // Electron load errors can contain the single-use sign-in link.
    console.error("The test could not work the window.");
    app.exit(1);
  });
});
require("..");
