const { spawn } = require("node:child_process");
const path = require("node:path");
const { createInterface } = require("node:readline");
const { app, BrowserWindow, clipboard, dialog, shell } = require("electron");

// hello is the first thing the Go program does, before it opens any file. Later steps have no
// time limit, because importing an old Workspace can take minutes.
const helloTimeout = 30_000;

// Returns a function that holds up a close or a quit while a change the window sent is
// unanswered, so a failed save is never lost unseen. It says whether it did. The window then
// stays to show the answer. Asked again before that, it asks the Owner.
function guardSaves(window, origin, savesAnswered) {
  const requests = new Map();
  let held = false;
  let asking = false;
  const saving = () => requests.values().some((request) => !request.picking);
  const webRequest = window.webContents.session.webRequest;
  webRequest.onBeforeRequest(({ id, method }, callback) => {
    if (method !== "GET" && method !== "HEAD") {
      for (const request of requests.values()) request.overlapped = true;
      requests.set(id, { overlapped: requests.size > 0, picking: false });
    }
    callback({});
  });
  webRequest.onBeforeSendHeaders(({ id, url, requestHeaders }, callback) => {
    if (requests.has(id) && URL.parse(url)?.origin === origin) {
      requestHeaders["X-Rolecall-Request"] = String(id);
    }
    callback({ requestHeaders });
  });
  const ended = ({ id }) => {
    if (!requests.delete(id)) return;
    if (!saving()) held = false;
    savesAnswered(id);
  };
  webRequest.onCompleted(ended);
  webRequest.onErrorOccurred(ended);
  window.webContents.on("render-process-gone", () => requests.clear());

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

  return {
    saving,
    overlapped: (id) => requests.get(id)?.overlapped ?? saving(),
    setPicking(id, picking) {
      const request = requests.get(id);
      if (request) request.picking = picking;
    },
    hold() {
      if (window.isDestroyed() || !saving()) return false;
      if (!held) held = true;
      else if (!asking) ask();
      return true;
    },
  };
}

function textValue(value) {
  return typeof value === "string" && value.length > 0 && value.isWellFormed() && !value.includes("\0");
}

function folderPath(value) {
  return textValue(value) && path.isAbsolute(value) &&
    // On Windows, "\\folder" is rooted at the current drive. It needs a drive or UNC share.
    (process.platform !== "win32" || path.parse(value).root.length > 1);
}

function fields(message, required, optional = []) {
  return required.every((key) => Object.hasOwn(message, key)) &&
    Object.keys(message).every((key) => required.includes(key) || optional.includes(key));
}

function signInURL(raw) {
  if (!textValue(raw) || !/^http:\/\/127\.0\.0\.1:\d+\//.test(raw) || /[\\\s]/u.test(raw)) return null;
  const url = URL.parse(raw);
  if (!url || !url.port || url.hash || url.username || url.password ||
      [...url.searchParams].length !== 1 || !url.searchParams.get("t")) return null;
  return url;
}

function externalURL(raw) {
  if (!textValue(raw) || !/^https:\/\/[^/\\?#]/i.test(raw) || /[\\\u0000-\u0020\u007f]/u.test(raw)) return null;
  const url = URL.parse(raw);
  if (!url || url.protocol !== "https:" || !url.hostname || url.username || url.password) return null;
  return url;
}

async function openExternal(raw) {
  const url = externalURL(raw);
  if (!url) return { error: "Only HTTPS links without credentials can be opened." };
  try {
    await shell.openExternal(url.href);
    return {};
  } catch {
    return { error: "Rolecall could not open the link in your browser." };
  }
}

// One native message at a time, even if a page attempts several new windows.
const linkMessages = new WeakSet();

async function explainLink(window, raw) {
  const result = await openExternal(raw);
  if (!result.error || window.isDestroyed() || linkMessages.has(window)) return;
  linkMessages.add(window);
  try {
    const url = URL.parse(raw);
    if (url) url.username = url.password = "";
    const address = (url?.href ?? raw).replace(/[\p{Cc}\p{Cf}]/gu, "");
    const detail = address.length > 200 ? address.slice(0, 200) + "…" : address;
    const { response } = await dialog.showMessageBox(window, {
      type: "info",
      title: "Rolecall",
      message: externalURL(raw) ? result.error : "Rolecall opens only secure https links without sign-in details.",
      detail,
      buttons: ["Close", "Copy address"],
      defaultId: 0,
      cancelId: 0,
    });
    if (response === 1) clipboard.writeText(address);
  } catch {
    // The window may close while the message is opening.
  } finally {
    linkMessages.delete(window);
  }
}

async function pickFolder(window, { title, initial }) {
  const options = { title, properties: ["openDirectory"] };
  if (initial !== undefined) options.defaultPath = initial;
  try {
    const chosen = await dialog.showOpenDialog(window, options);
    if (chosen.canceled) return {};
    if (chosen.filePaths.length === 1 && folderPath(chosen.filePaths[0])) return { path: chosen.filePaths[0] };
  } catch {
    // The platform dialog could not open.
  }
  return { error: "Rolecall could not choose a local folder." };
}

function openWindow(origin, hold, sessionEnded) {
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
  const navigate = (event) => {
    const url = URL.parse(event.url);
    if (url?.protocol === "http:" && url.origin === origin && !url.username && !url.password) return;
    event.preventDefault();
    if (event.isMainFrame) void explainLink(window, event.url);
  };
  window.webContents.on("will-frame-navigate", navigate);
  window.webContents.on("will-redirect", navigate);
  window.webContents.setWindowOpenHandler(({ url }) => {
    void explainLink(window, url);
    return { action: "deny" };
  });
  window.webContents.session.on("will-download", (event, item) => {
    if (item.getURLChain().some((address) => URL.parse(address)?.origin !== origin)) event.preventDefault();
  });
  window.on("close", hold);
  // Windows sends these, and no before-quit, at shutdown, restart and logout.
  window.on("query-session-end", hold);
  window.on("session-end", sessionEnded);
  window.once("ready-to-show", () => window.show());
  return window;
}

function startDesktop() {
  const executable = process.platform === "win32" ? "rolecall.exe" : "rolecall";
  const binary = path.join(path.dirname(process.execPath), executable);
  const child = spawn(binary, ["desktop-pipe"], { stdio: "pipe", windowsHide: true });
  child.stderr.pipe(process.stderr, { end: false });

  let stopping = false;
  let failure; // settles when the Owner closes the message about what went wrong
  let signIn;
  let window;
  let saves;
  let queuedReload;
  let cancelPick;
  let pickerOpen = false;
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
    const detail = !signIn && childErrors.trim() ? `${advice}\n\n${childErrors.trim()}` : advice;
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
    const held = !stopping && saves?.hold();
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
  const send = (message) => {
    if (!stopping) child.stdin.write(JSON.stringify(message) + "\n");
  };

  async function redeemSignIn(url) {
    // A failed Chromium navigation can log its full URL. Use the window's
    // in-memory session to sign in, then navigate to the address without the token.
    const response = await window.webContents.session.fetch(url.href, {
      credentials: "include",
      redirect: "error",
      signal: AbortSignal.timeout(8000),
    });
    await response.body?.cancel();
    if (!response.ok) throw new Error("The desktop sign-in failed.");
    return url.origin + url.pathname;
  }

  function load(address) {
    if (stopping || window.isDestroyed()) return;
    window.loadURL(address).catch((error) => {
      if (!stopping && !window.isDestroyed() && error.code !== "ERR_ABORTED") stopped();
    });
  }

  async function confirmReload(reload) {
    try {
      const { response } = await dialog.showMessageBox(window, {
        type: "question",
        title: "Rolecall",
        message: "Your Workspace has changed.",
        detail: "Check the result of your other save before reloading.",
        buttons: ["Keep this page", "Reload Workspace"],
        defaultId: 0,
        cancelId: 0,
      });
      if (queuedReload !== reload) return;
      if (response === 1) {
        reload.confirmed = true;
        flushReload();
      } else queuedReload = undefined;
    } catch {
      if (queuedReload === reload) queuedReload = undefined;
    }
  }

  function flushReload() {
    const reload = queuedReload;
    if (!reload?.address || stopping || window.isDestroyed() || saves.saving()) return;
    if (reload.overlapped && !reload.confirmed) {
      if (!reload.asking) {
        reload.asking = true;
        void confirmReload(reload);
      }
      return;
    }
    queuedReload = undefined;
    load(reload.address);
  }

  async function queueReload({ url: raw, request_id }) {
    const url = signInURL(raw);
    if (!url || url.origin !== signIn.origin) return { error: "Invalid desktop sign-in link." };
    const id = Number(request_id);
    const reload = { id, overlapped: saves.overlapped(id) };
    queuedReload = reload;
    try {
      const address = await redeemSignIn(url);
      if (queuedReload === reload) {
        reload.address = address;
        // The switch is waiting for this reply before it can finish its POST.
        setImmediate(flushReload);
      }
      return {};
    } catch {
      if (queuedReload === reload) queuedReload = undefined;
      return { error: "Rolecall could not sign in again." };
    }
  }

  async function chooseFolder(message) {
    if (!textValue(message.title) || (Object.hasOwn(message, "initial") && !folderPath(message.initial))) {
      return { error: "Invalid folder picker options." };
    }
    if (pickerOpen) return { error: "Rolecall already has a folder picker open." };
    pickerOpen = true;
    const id = Number(message.request_id);
    saves.setPicking(id, true);
    const dialogResult = pickFolder(window, message).finally(() => { pickerOpen = false; });
    const lostWindow = new Promise((resolve) => {
      cancelPick = () => resolve({ error: "The Rolecall window closed while choosing a folder." });
    });
    try {
      const result = await Promise.race([dialogResult, lostWindow]);
      if (result.path) saves.setPicking(id, false);
      return result;
    } finally {
      cancelPick = undefined;
    }
  }

  async function nativeAction(message) {
    const request = ["type", "id", "action"];
    if (window.isDestroyed()) return { error: "The Rolecall window is closed." };
    if (Object.hasOwn(message, "request_id") &&
        (typeof message.request_id !== "string" || !/^[1-9][0-9]*$/.test(message.request_id) ||
         !Number.isSafeInteger(Number(message.request_id)))) return { error: "Invalid browser request ID." };
    switch (message.action) {
      case "pick_folder":
        if (fields(message, [...request, "title"], ["initial", "request_id"])) return chooseFolder(message);
        break;
      case "open_external":
        if (fields(message, [...request, "url"])) return openExternal(message.url);
        break;
      case "reload":
        if (fields(message, [...request, "url"], ["request_id"])) return queueReload(message);
        break;
      default:
        return { error: "This desktop action is not available yet." };
    }
    return { error: "Invalid desktop action fields." };
  }

  messages.on("line", (line) => {
    if (stopping) return;
    let message;
    try {
      message = JSON.parse(line);
    } catch {
      stopped();
      return;
    }
    if (Buffer.byteLength(line) >= 1 << 20 || message?.type !== expected) {
      stopped();
      return;
    }
    switch (message.type) {
      case "hello":
        if (!fields(message, ["type", "version"]) || !textValue(message.version)) {
          stopped();
          return;
        }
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
        signIn = fields(message, ["type", "url"]) && signInURL(message.url);
        if (!signIn) {
          stopped();
          return;
        }
        expected = "request";
        window = openWindow(signIn.origin, hold, finish);
        saves = guardSaves(window, signIn.origin, (id) => {
          if (queuedReload) {
            queuedReload.overlapped ||= queuedReload.id !== id;
            setImmediate(flushReload);
          }
        });
        window.webContents.on("render-process-gone", () => {
          queuedReload = undefined;
          cancelPick?.();
        });
        window.on("closed", () => cancelPick?.());
        redeemSignIn(signIn).then(load, () => {
          if (!stopping && !window.isDestroyed()) stopped();
        });
        break;
      }
      case "request":
        if (!Number.isSafeInteger(message.id) || message.id <= 0) {
          stopped();
          return;
        }
        nativeAction(message).then(
          (result) => send({ type: "reply", id: message.id, ...result }),
          () => send({ type: "reply", id: message.id, error: "The desktop action failed." }),
        );
        break;
    }
  });
}

app.whenReady().then(startDesktop);
