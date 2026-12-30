const { spawn } = require("node:child_process");
const path = require("node:path");
const { createInterface } = require("node:readline");
const { setTimeout: delay } = require("node:timers/promises");
const { app, BrowserWindow, dialog } = require("electron");
app.disableHardwareAcceleration(); // Keep idle memory under 350 MiB (docs/research/electron-ubuntu-24-04.md).

// hello is the first thing the Go program does, before it opens any file. Later steps have no
// time limit, because importing an old Workspace can take minutes.
const helloTimeout = 30_000;

// Rolecall answers a page well within this. A GET that takes longer may be waiting to write, as
// opening a Document's history can, so it then counts as a save. No list of routes to keep.
const slowRead = 1_000;
// How long a page has to say whether it is saving. One that hangs cannot hold the window.
const pageTimeout = 1_000;

// Runs in every page. The page knows of a save before Electron sees the request. It also stops
// itself from being left, by a link or a reload, and guardSaves then lets it go or not.
const watchPage = `(() => {
  const unanswered = new Set();
  window.rolecallSaving = () => unanswered.size > 0;
  document.addEventListener("htmx:beforeSend", ({ detail: { xhr, requestConfig } }) => {
    if (requestConfig.verb === "get") return;
    unanswered.add(xhr);
    xhr.addEventListener("loadend", () => unanswered.delete(xhr));
  });
  window.addEventListener("beforeunload", (event) => event.preventDefault());
})()`;

// Watches for saves the window sent that are unanswered, so a failed one is never lost unseen.
// Returns saving, what Electron itself can see now, and holdForSave, which asks the page too
// and says whether a close must wait. The window then stays to show the answer. Asked again
// before that, holdForSave asks the Owner.
function guardSaves(window) {
  const contents = window.webContents;
  const requests = new Map(); // unanswered: id to when it counts as a save
  let held = false; // a close was held up
  let waiting = false; // the title says so, for that or for a page that was not left
  let busy = false;
  let answered = new AbortController();

  const saving = () => requests.values().some((from) => Date.now() >= from);
  function wait() {
    waiting = true;
    window.setTitle("Saving… - Rolecall");
  }
  function settle() {
    if (!waiting || saving() || window.isDestroyed()) return;
    waiting = held = false;
    answered.abort(); // closes the question
    answered = new AbortController();
    window.setTitle(contents.getTitle());
  }
  window.on("page-title-updated", (event) => {
    if (waiting) event.preventDefault();
  });

  const { webRequest } = contents.session;
  webRequest.onBeforeRequest(({ id, method, url }, callback) => {
    const read = method === "GET" || method === "HEAD";
    // The live refresh stream stays open as long as its page.
    const stream = read && /^\/[^/]+\/events$/.test(URL.parse(url)?.pathname);
    if (!stream) requests.set(id, read ? Date.now() + slowRead : 0);
    callback({});
  });
  // A request ends in one of these, whether it was answered, failed or was given up.
  const ended = ({ id }) => {
    if (requests.delete(id)) settle();
  };
  webRequest.onCompleted(ended);
  webRequest.onErrorOccurred(ended);
  contents.on("render-process-gone", () => {
    requests.clear();
    settle();
  });

  contents.on("dom-ready", () => contents.mainFrame.executeJavaScript(watchPage).catch(() => {}));
  // preventDefault here lets the page go.
  contents.on("will-prevent-unload", (event) => {
    if (saving()) wait();
    else event.preventDefault();
  });

  // Whether the page has a save unanswered, or undefined if it does not say in time.
  const askPage = () => Promise.race([
    contents.mainFrame.executeJavaScript("Boolean(window.rolecallSaving?.())").catch(() => undefined),
    delay(pageTimeout),
  ]);
  // Whether a save was unanswered at any moment of asking.
  async function unansweredSave() {
    // Ends when Electron sees the save, or when nothing at all is unanswered.
    for (let seen = false; ;) {
      seen ||= saving();
      const page = await askPage();
      if (window.isDestroyed()) return false;
      seen ||= page === true;
      if (saving()) return true;
      if (page === undefined || (!page && !requests.size)) return seen;
      await delay(20);
    }
  }

  async function ask() {
    const { signal } = answered;
    const { response } = await dialog.showMessageBox(window, {
      type: "question",
      title: "Rolecall",
      message: "Rolecall is still saving your change.",
      detail: "Wait to see whether it was saved. If you close now, it may not be saved, " +
        "and Rolecall cannot tell you.",
      buttons: ["Wait", "Close anyway"],
      defaultId: 0,
      cancelId: 0,
      signal,
    });
    if (response === 1 && !signal.aborted && !window.isDestroyed()) window.destroy();
  }

  async function holdForSave() {
    if (busy) return true;
    busy = true;
    try {
      if (!(await unansweredSave())) return false;
      if (held) await ask();
      else {
        held = true;
        wait();
        settle(); // it may have been answered by now
      }
      return true;
    } finally {
      busy = false;
    }
  }
  return { saving, holdForSave };
}

function openWindow(signIn, hold, sessionEnded) {
  const window = new BrowserWindow({
    title: "Rolecall",
    width: 1280,
    height: 840,
    minWidth: 420,
    minHeight: 480,
    show: false,
    autoHideMenuBar: true,
    webPreferences: {
      contextIsolation: true,
      sandbox: true,
      nodeIntegration: false,
      partition: "rolecall",
      spellcheck: false,
    },
  });
  const origin = signIn.origin;
  const allowLocal = (event) => {
    if (URL.parse(event.url)?.origin !== origin) event.preventDefault();
  };
  window.webContents.on("will-frame-navigate", allowLocal);
  window.webContents.on("will-redirect", allowLocal);
  window.webContents.setWindowOpenHandler(() => ({ action: "deny" }));
  Object.assign(window, guardSaves(window));
  window.on("close", hold);
  // Windows sends these, and no before-quit, at shutdown, restart and logout. It wants the
  // answer to the first at once, so there is no time to ask the page.
  window.on("query-session-end", (event) => {
    if (window.saving()) hold(event);
  });
  window.on("session-end", sessionEnded);
  window.once("ready-to-show", () => window.show());
  return window.loadURL(signIn.href);
}

function startDesktop() {
  const executable = process.platform === "win32" ? "rolecall.exe" : "rolecall";
  const binary = path.join(path.dirname(process.execPath), executable);
  const child = spawn(binary, ["desktop-pipe"], { stdio: "pipe", windowsHide: true });
  child.stderr.pipe(process.stderr, { end: false });

  let stopping = false;
  let failure; // settles when the Owner closes the message about what went wrong
  let ready = false;
  let childErrors = "";
  child.stderr.on("data", (text) => {
    childErrors = (childErrors + text).slice(-2000);
  });
  function stop() {
    stopping = true;
    child.stdin.end();
  }

  function fail(message, advice) {
    if (failure) return;
    console.error(message);
    // End Go first: macOS holds up this whole program while the message is open. destroy
    // closes the pipe at once, where end waits for the next turn of the event loop.
    stopping = true;
    child.stdin.destroy();
    // Before start the Go program has opened nothing, so it is safe to kill.
    if (expected === "hello") child.kill("SIGKILL");
    // Before ready, the Go program's own words say why it could not start.
    const detail = !ready && childErrors.trim() ? `${advice}\n\n${childErrors.trim()}` : advice;
    failure = Promise.resolve()
      .then(() => dialog.showMessageBox({ type: "error", title: "Rolecall", message, detail, buttons: ["Close"] }))
      .catch(() => {});
  }
  const reinstall = "Install Rolecall again. This does not change your Workspace.";
  const incomplete = () => fail("Rolecall is not installed completely.", reinstall);
  const checkSaved = "Open Rolecall again, and check that your last change was saved. " +
    "If this keeps happening, install Rolecall again.";
  const stopped = () => fail("Rolecall stopped working.", checkSaved);

  app.on("window-all-closed", () => app.quit());
  // Holds up a close, a quit or the end of the session until it is known that no save is
  // unanswered, then closes the window. A Go program that was told to stop can no longer be
  // waited for.
  function hold(event) {
    if (stopping) return;
    event.preventDefault();
    for (const window of BrowserWindow.getAllWindows()) {
      window.holdForSave().catch(() => false).then((held) => {
        if (!held && !window.isDestroyed()) window.destroy();
      });
    }
  }
  // Ends Go, which finishes what it is writing and exits.
  function finish() {
    if (!stopping) stop();
  }
  app.on("before-quit", (event) => {
    event.preventDefault();
    if (BrowserWindow.getAllWindows().length) hold(event); // closing the last one quits again
    else finish();
  });
  app.on("render-process-gone", (_event, _contents, { reason }) => {
    if (!stopping && reason !== "clean-exit") fail("The Rolecall window stopped working.", checkSaved);
  });
  child.on("error", incomplete);
  child.stdin.on("error", () => {
    if (!stopping) stopped();
  });

  const version = app.isPackaged ? `v${app.getVersion()}` : "dev";
  let expected = "hello";
  const helloTimer = setTimeout(() => {
    fail("Rolecall did not start.", `Open Rolecall again. If this keeps happening: ${reinstall}`);
  }, helloTimeout);
  child.once("close", async (code) => {
    clearTimeout(helloTimer);
    if (!stopping) {
      if (expected === "hello") incomplete();
      else stopped();
    }
    await failure;
    app.exit(!failure && code === 0 ? 0 : 1);
  });
  const messages = createInterface({ input: child.stdout, crlfDelay: Infinity });
  const send = (message) => child.stdin.write(JSON.stringify(message) + "\n");

  messages.on("line", (line) => {
    if (stopping) return;
    let message;
    try {
      message = JSON.parse(line);
    } catch {
      stopped();
      return;
    }
    if (message?.type !== expected) {
      stopped();
      return;
    }
    switch (message.type) {
      case "hello":
        if (message.version !== version) {
          fail("Rolecall is not installed completely: its two parts are different versions.",
            `${reinstall} Rolecall has not opened your Workspace.`);
          return;
        }
        clearTimeout(helloTimer);
        expected = "ready";
        send({ type: "start" });
        break;
      case "ready": {
        const signIn = typeof message.url === "string" ? URL.parse(message.url) : null;
        if (!signIn || signIn.protocol !== "http:" || signIn.hostname !== "127.0.0.1" ||
            !signIn.port || signIn.username || signIn.password) {
          stopped();
          return;
        }
        expected = "request";
        ready = true;
        openWindow(signIn, hold, finish).catch(() => {
          if (!stopping) stopped();
        });
        break;
      }
      case "request":
        send({ type: "reply", id: message.id, error: "This desktop action is not available yet." });
        break;
    }
  });
}

app.whenReady().then(startDesktop);
