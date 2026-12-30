const { spawn } = require("node:child_process");
const path = require("node:path");
const { createInterface } = require("node:readline");
const { app, BrowserWindow, dialog } = require("electron");

// hello is the first thing the Go program does, before it opens any file. Later steps have no
// time limit, because importing an old Workspace can take minutes.
const helloTimeout = 30_000;

function openWindow(signIn) {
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
    // Before ready, the Go program's own words say why it could not start.
    const detail = !ready && childErrors.trim() ? `${advice}\n\n${childErrors.trim()}` : advice;
    failure = dialog.showMessageBox({ type: "error", title: "Rolecall", message, detail, buttons: ["Close"] })
      .catch(() => {});
    stop();
  }
  const reinstall = "Install Rolecall again. This does not change your Workspace.";
  const incomplete = () => fail("Rolecall is not installed completely.", reinstall);
  const stopped = () => fail("Rolecall stopped working.",
    "Open Rolecall again. If this keeps happening, install Rolecall again.");

  app.on("window-all-closed", () => app.quit());
  app.on("before-quit", (event) => {
    event.preventDefault();
    if (!stopping) stop();
  });
  child.on("error", incomplete);
  child.stdin.on("error", () => {
    if (!stopping) stopped();
  });

  const version = app.isPackaged ? `v${app.getVersion()}` : "dev";
  let expected = "hello";
  // Nothing is open before start, so a Go program that says nothing is safe to kill.
  const helloTimer = setTimeout(() => {
    fail("Rolecall did not start.", `Open Rolecall again. If this keeps happening: ${reinstall}`);
    child.kill("SIGKILL");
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
        openWindow(signIn).catch(() => {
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
