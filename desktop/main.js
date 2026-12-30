const { spawn } = require("node:child_process");
const path = require("node:path");
const { createInterface } = require("node:readline");
const { app, BrowserWindow } = require("electron");
app.disableHardwareAcceleration(); // Keep idle memory under 350 MiB (docs/research/electron-ubuntu-24-04.md).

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
  let failed = false;
  function stop() {
    stopping = true;
    child.stdin.end();
  }

  function fail(message) {
    if (failed) return;
    failed = true;
    console.error(message);
    if (!stopping) stop();
  }

  app.on("window-all-closed", () => app.quit());
  app.on("before-quit", (event) => {
    event.preventDefault();
    if (!stopping) stop();
  });
  child.on("error", () => fail("Could not start the Rolecall program beside the Desktop app."));
  child.stdin.on("error", () => {
    if (!stopping) fail("Could not send a message to Rolecall.");
  });
  child.once("close", (code) => {
    if (!stopping) console.error("The Rolecall program stopped.");
    app.exit(stopping && !failed && code === 0 ? 0 : 1);
  });

  const version = app.isPackaged ? `v${app.getVersion()}` : "dev";
  let expected = "hello";
  const messages = createInterface({ input: child.stdout, crlfDelay: Infinity });
  const send = (message) => child.stdin.write(JSON.stringify(message) + "\n");

  messages.on("line", (line) => {
    if (stopping) return;
    let message;
    try {
      message = JSON.parse(line);
    } catch {
      fail("Rolecall sent an unreadable message.");
      return;
    }
    if (message?.type !== expected) {
      fail("Rolecall sent an unexpected message.");
      return;
    }
    switch (message.type) {
      case "hello":
        if (message.version !== version) {
          fail("The Rolecall installation is incomplete. Reinstall Rolecall.");
          return;
        }
        expected = "ready";
        send({ type: "start" });
        break;
      case "ready": {
        const signIn = typeof message.url === "string" ? URL.parse(message.url) : null;
        if (!signIn || signIn.protocol !== "http:" || signIn.hostname !== "127.0.0.1" ||
            !signIn.port || signIn.username || signIn.password) {
          fail("Rolecall sent an invalid sign-in link.");
          return;
        }
        expected = "request";
        openWindow(signIn).catch(() => {
          if (!stopping) fail("Could not load the Rolecall window.");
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
