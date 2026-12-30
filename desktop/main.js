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
// How long the page has to answer before a close. A page that is stuck cannot hold the window. A
// page that has crashed is as silent, and on a busy computer it can take a second to hear of that.
const checkTimeout = 3_000;

// Runs in every page, and is what says that a save is unanswered: the page knows from the moment
// it starts, before Electron sees a request. Until it is answered the page does not let
// itself be left, by a link, a key, Back or a reload.
//
// rolecallSaving(true) is Electron asking to close. If the page says that nothing is unanswered,
// it starts no save after that, so its answer stays true until the window has gone. Any other
// question says that the window stayed, and starts what was held back.
const watchPage = `(() => {
  const unanswered = new Map(); // to when each counts as a save
  let heldBack;
  let leaving = false; // the next page has been asked for
  const saving = () => heldBack?.length > 0 || unanswered.values().some((from) => Date.now() >= from);
  const stay = () => { // the next page must not come and take a save or its answer away
    if (leaving) window.stop();
    leaving = false;
  };
  window.rolecallSaving = (closing) => {
    const late = heldBack ?? [];
    heldBack = undefined;
    for (const start of late) start();
    if (closing && !saving()) heldBack = [];
    return saving();
  };
  document.addEventListener("htmx:confirm", (event) => {
    if (!heldBack || event.detail.verb === "get") return;
    event.preventDefault();
    heldBack.push(() => event.detail.issueRequest());
    stay();
  });
  // What is drawn next may remove the form of a save that is held back.
  document.addEventListener("htmx:beforeSwap", () => heldBack?.splice(0).forEach((start) => start()));
  document.addEventListener("htmx:beforeSend", ({ detail: { xhr, requestConfig } }) => {
    unanswered.set(xhr, requestConfig.verb === "get" ? Date.now() + ${slowRead} : 0);
    xhr.addEventListener("loadend", () => unanswered.delete(xhr));
    if (requestConfig.verb !== "get") stay();
  });
  window.addEventListener("beforeunload", (event) => {
    leaving = !saving();
    if (!leaving) event.preventDefault();
  });
})()`;

// Closes a window, but not while a save is unanswered, so a failed one is never lost unseen.
// The states and what can happen in each are a table in docs/reference/desktop-pipe.md.
function guardSaves(window) {
  const contents = window.webContents;
  // What Electron sees, for when the page cannot be asked: unanswered requests, each to when it
  // counts as a save.
  const requests = new Map();
  let checking = false; // finding out whether to close, or asking the Owner
  let again = false; // another close came meanwhile
  let waiting = false; // the title says "Saving…", for a close or a page that was not left
  let agreed = false; // the page's answer may close the window: nothing was held up since it was asked
  let held = false; // a close was held up, so the next one asks the Owner
  let failed = false;
  let answered; // closes the question
  let question;

  // A second window would need these registered once and routed by webContentsId: a session keeps one of each.
  const { webRequest } = contents.session;
  webRequest.onBeforeRequest(({ id, method, url }, callback) => {
    const read = method === "GET" || method === "HEAD";
    // The live refresh stream stays open as long as its page.
    const stream = read && /^\/[^/]+\/events$/.test(URL.parse(url)?.pathname);
    if (!stream) requests.set(id, read ? Date.now() + slowRead : 0);
    callback({});
  });
  // A request ends in one of these, whether it was answered, failed or was given up.
  const ended = ({ id }) => requests.delete(id);
  webRequest.onCompleted(ended);
  webRequest.onErrorOccurred(ended);
  contents.on("render-process-gone", () => requests.clear());

  // Before any question, so that the page can answer it.
  contents.on("dom-ready", () => contents.mainFrame.executeJavaScript(watchPage).catch(() => {}));

  const seen = () => requests.values().some((from) => Date.now() >= from);
  // If the next page takes this one's place it is asked instead.
  async function askPage(closing) {
    let ask;
    const answer = new Promise((resolve) => {
      ask = async () => {
        try {
          resolve(await contents.mainFrame.executeJavaScript(`Boolean(window.rolecallSaving?.(${closing}))`));
        } catch { /* An error is no answer. If the page has crashed, Electron will hear of it. */ }
      };
    });
    contents.on("dom-ready", ask);
    ask();
    try {
      return await Promise.race([answer, delay(checkTimeout)]);
    } finally {
      contents.off("dom-ready", ask);
    }
  }
  // A page that has not answered in time counts as having no save that Electron has not seen.
  async function unansweredSave(closing) {
    const start = Date.now();
    for (;;) {
      if (closing && seen()) return true;
      const last = Date.now() - start >= slowRead; // before asking, so that a read that old has counted
      const answer = await askPage(closing);
      if (answer) return true;
      // Before a close, a read that has just begun has a second to end, or to count as a save.
      // After one was held, Electron can hear a little later than the page that a request ended.
      const unsure = closing ? requests.size > 0 : seen();
      if (answer === undefined || !unsure || last) return seen();
      await delay(20);
    }
  }

  // Says "Saving…" in the title until nothing is unanswered, however that comes about.
  async function wait() {
    if (waiting) return;
    waiting = true;
    agreed = false;
    answered = new AbortController();
    window.setTitle("Saving… - Rolecall");
    do await delay(100);
    while (!window.isDestroyed() && await unansweredSave(false));
    waiting = held = false;
    answered.abort();
    if (!window.isDestroyed()) window.setTitle(contents.getTitle());
  }
  window.on("page-title-updated", (event) => {
    if (waiting) event.preventDefault();
  });
  contents.on("will-prevent-unload", wait); // the page did not let itself be left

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
    again = true;
    if (checking) return;
    checking = true;
    while (again && !failed && !window.isDestroyed()) {
      again = false;
      // While the title says "Saving…" the Owner has not seen the answer, so no close goes through.
      agreed = !waiting;
      const saving = await unansweredSave(agreed);
      if (failed || window.isDestroyed()) break;
      if (agreed && !saving) {
        window.destroy();
        break;
      }
      askPage(false); // the window stays, so the page sends what it held back
      if (!saving) continue;
      if (held) {
        question = ask().catch(() => {});
        await question;
        again = false; // the question answered every close until now
      } else {
        held = true;
        wait();
      }
    }
    checking = false;
  }

  // Something else went wrong: its message takes the place of the question.
  function giveUp() {
    failed = true;
    answered?.abort();
    return question;
  }
  return { saving: () => waiting || seen(), holdForSave, giveUp };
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
    failure = Promise.all(BrowserWindow.getAllWindows().map((window) => window.giveUp()))
      .then(() => dialog.showMessageBox({ type: "error", title: "Rolecall", message, detail, buttons: ["Close"] }))
      .catch(() => {});
  }
  const reinstall = "Install Rolecall again. This does not change your Workspace.";
  const incomplete = () => fail("Rolecall is not installed completely.", reinstall);
  const checkSaved = "Open Rolecall again, and check that your last change was saved. " +
    "If this keeps happening, install Rolecall again.";
  const stopped = () => fail("Rolecall stopped working.", checkSaved);

  app.on("window-all-closed", () => app.quit());
  // Every close, quit and held end of the session comes here. A Go program that was told to stop
  // can no longer be waited for.
  function hold(event) {
    if (stopping) return;
    event.preventDefault();
    for (const window of BrowserWindow.getAllWindows()) window.holdForSave();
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
