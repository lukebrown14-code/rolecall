// The Desktop app as lifecycle.js runs it: the real main.js, watched from inside Electron.
const childProcess = require("node:child_process");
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
// picks the button for that. ROLECALL_TEST_ANSWER picks another. ROLECALL_TEST_READING leaves
// the message open, as an Owner who is still reading does.
const showMessageBox = dialog.showMessageBox;
dialog.showMessageBox = async (...args) => {
  const options = args.at(-1);
  // macOS holds up the whole program while an unparented message is open. Do the same for a
  // second, without one turn of the event loop, then see that Go has already been ended.
  Atomics.wait(new Int32Array(new SharedArrayBuffer(4)), 0, 0, 1000);
  console.log("DIALOG " + JSON.stringify({ ...options, goRunning: goRunning() }));
  if (!process.env.ROLECALL_TEST_READING) {
    const signals = [AbortSignal.timeout(1000), options.signal].filter(Boolean);
    args[args.length - 1] = { ...options, signal: AbortSignal.any(signals) };
  }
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

// The Go program has accepted start: from here a slow start is not a failure.
const { spawn } = childProcess;
childProcess.spawn = (...args) => {
  const child = spawn(...args);
  const write = child.stdin.write;
  child.stdin.write = (text, ...rest) => {
    if (text.includes('"start"')) console.log("STARTED");
    return write.call(child.stdin, text, ...rest);
  };
  return child;
};

// Each save is sent as the Owner sends it. Scripts in the page run as from a click, because
// Chromium lets no page that was never touched stop itself from being left.
const inPage = (window, script) => window.webContents.mainFrame.executeJavaScript(script, true);

// Settings, Add Track, a name, then the dialog's own button.
const track = {
  page: "settings?page=tracks",
  prepare: `new Promise((resolve) => {
    document.addEventListener("htmx:afterSettle", function ready({ detail }) {
      if (detail.target.id !== "dialog-body") return; // live refresh settles too
      const field = detail.target.querySelector('input[name="name"]');
      document.removeEventListener("htmx:afterSettle", ready);
      field.value = "Robotics";
      resolve();
    });
    document.querySelector('[hx-get$="/settings/track/new"]').click();
  })`,
  send: `void document.querySelector('#dialog input[name="name"]').form.requestSubmit()`,
};
const application = "SWE/corella-pay-software-engineer-payments-platform-2026-11-05";
// Files of an Application, a file dropped on a Document's place.
const upload = {
  page: `leads?app=${encodeURIComponent(application)}&tab=files`,
  prepare: "void 0",
  send: `{
    const files = new DataTransfer();
    files.items.add(new File(["%PDF-1.4 fictional"], "resume.pdf", { type: "application/pdf" }));
    const input = document.querySelector("form.attach input[type=file]");
    input.files = files.files;
    input.dispatchEvent(new Event("change", { bubbles: true }));
  }`,
};
// Opening a Document's history is a GET that writes.
const history = {
  page: "today",
  prepare: "void 0",
  send: `void htmx.ajax("GET", "files/history?app=${encodeURIComponent(application)}&name=resume.md", "#dialog-body")`,
};

// Resolves when the named screen has loaded. The page that signs in goes on to Today by itself.
const finished = (window, page) => new Promise((resolve) => {
  window.webContents.on("did-finish-load", function check() {
    if (!new URL(window.webContents.getURL()).pathname.endsWith(`/${page.split("?")[0]}`)) return;
    window.webContents.off("did-finish-load", check);
    resolve();
  });
});

async function open(window, { page, prepare }) {
  const contents = window.webContents;
  const loaded = finished(window, page);
  await inPage(window, `void location.assign(${JSON.stringify(page)})`);
  await loaded;
  await inPage(window, prepare);
  contents.session.webRequest.onSendHeaders((details) => {
    if (details.method === "POST" || details.url.includes("/files/history")) console.log("SENT");
  });
}

async function submit(window, save) {
  await open(window, save);
  await inPage(window, save.send);
}

// The page sends the save and Electron, which is busy, is asked to close before it can see it.
async function submitAndClose(window, save) {
  await open(window, save);
  await inPage(window, `void setTimeout(() => { ${save.send} }, 100)`);
  Atomics.wait(new Int32Array(new SharedArrayBuffer(4)), 0, 0, 700);
  window.close();
}

const commands = {
  submit: (window) => submit(window, track),
  history: (window) => submit(window, history),
  submitAndClose: (window) => submitAndClose(window, track),
  uploadAndClose: (window) => submitAndClose(window, upload),
  // The Owner goes to another screen, or loads this one again.
  leave: (window) => inPage(window, `void document.querySelector('.masthead-link[href$="/today"]').click()`),
  reload: (window) => window.webContents.reload(),
  // The page is stuck, and answers nothing.
  hang: (window) => void inPage(window, "for (;;);").catch(() => {}),
  crash: (window) => window.webContents.forcefullyCrashRenderer(),
  // htmx gives up the form's request, as for a lost connection.
  abort: (window) => window.webContents.executeJavaScript(
    'void htmx.trigger(document.querySelector("#dialog form[hx-post]"), "htmx:abort")'),
  state: async (window) => ({ title: window.getTitle(), ...await inPage(window, `({
    page: location.pathname.split("/").pop(),
    open: document.getElementById("dialog").open,
    error: document.querySelector("#dialog[open]")?.innerText ?? "",
    value: document.querySelector('#dialog input[name="name"]')?.value,
  })`) }),
  recoveryRetry: (window) => window.webContents.executeJavaScript(
    'void document.querySelector(\'[hx-post$="/recovery/retry"]\').click()'),
  duplicateRecoveryChoose: (window) => window.webContents.executeJavaScript(
    'fetch("recovery/choose", { method: "POST", headers: JSON.parse(document.body.getAttribute("hx-headers")) }).then((res) => res.text())'),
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
  if (process.env.ROLECALL_TEST_NATIVE_DONE || process.env.ROLECALL_TEST_RECOVERY) {
    window.webContents.once("did-finish-load", () => console.log("LOADED"));
  } else finished(window, "today").then(() => console.log("LOADED"));
  if (!process.env.ROLECALL_TEST_STEPS) return;
  obey(window).catch(() => {
    // Electron load errors can contain the single-use sign-in link.
    console.error("The test could not work the window.");
    app.exit(1);
  });
});
require("..");
