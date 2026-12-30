const { spawn } = require("node:child_process");
const path = require("node:path");
const { createInterface } = require("node:readline");
const { app, BrowserWindow, dialog } = require("electron");

// hello is the first thing the Go program does, before it opens any file. Later steps have no
// time limit, because importing an old Workspace can take minutes.
const helloTimeout = 30_000;

// Returns a function that holds up a close or a quit while a change the window sent is
// unanswered, so a failed save is never lost unseen. It says whether it did. The window then
// stays to show the answer. Asked again before that, it asks the Owner.
function guardSaves(window) {
  const unanswered = new Set();
  let held = false;
  let asking = false;
  const requests = window.webContents.session.webRequest;
  requests.onBeforeRequest((details, callback) => {
    if (details.method !== "GET" && details.method !== "HEAD") unanswered.add(details.id);
    callback({});
  });
  // A request ends in one of these, whether it was answered, failed or was given up.
  const ended = ({ id }) => {
    unanswered.delete(id);
    if (!unanswered.size) held = false;
  };
  requests.onCompleted(ended);
  requests.onErrorOccurred(ended);
  window.webContents.on("render-process-gone", () => unanswered.clear());

  async function ask() {
    asking = true;
    const { response } = await dialog.showMessageBox(window, {
      type: "question",
      title: "Rolecall",
      message: "Rolecall is still saving your change.",
      detail: "Wait to see whether it was saved. If you close now, Rolecall still tries to save it, " +
        "but cannot tell you if it fails.",
      buttons: ["Wait", "Close anyway"],
      defaultId: 0,
      cancelId: 0,
    });
    asking = false;
    if (response === 1) window.destroy();
  }

  return () => {
    if (window.isDestroyed() || !unanswered.size) return false;
    if (!held) held = true;
    else if (!asking) ask();
    return true;
  };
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
  window.holdForSave = guardSaves(window);
  window.on("close", hold);
  // Windows sends these, and no before-quit, at shutdown, restart and logout.
  window.on("query-session-end", hold);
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
  const stopped = () => fail("Rolecall stopped working.",
    "Open Rolecall again. If this keeps happening, install Rolecall again.");

  app.on("window-all-closed", () => app.quit());
  // Holds up a close, a quit or the end of the session while a save is unanswered. A Go
  // program that was told to stop can no longer be waited for.
  function hold(event) {
    const held = !stopping && BrowserWindow.getAllWindows().some((window) => window.holdForSave());
    if (held) event.preventDefault();
    return held;
  }
  // Ends Go, which finishes what it is writing and exits.
  function finish() {
    if (!stopping) stop();
  }
  app.on("before-quit", (event) => {
    if (hold(event)) return;
    event.preventDefault();
    finish();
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
