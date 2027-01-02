const { spawn } = require("node:child_process");
const { mkdirSync, rmSync, writeFileSync } = require("node:fs");
const path = require("node:path");
const { createInterface } = require("node:readline");
const { setTimeout: delay } = require("node:timers/promises");
const { app, BrowserWindow, clipboard, dialog, Menu, nativeTheme, shell } = require("electron");
const { installMenu } = require("./menu");

app.disableHardwareAcceleration(); // Keep idle memory under 350 MiB (docs/research/electron-ubuntu-24-04.md).

// The server has a numeric address. Avoid proxy discovery and speculative DNS
// for links in job ads. Never start crashReporter, even for local dumps.
app.commandLine.appendSwitch("no-proxy-server");
app.commandLine.appendSwitch("host-resolver-rules", "MAP * ~NOTFOUND, EXCLUDE 127.0.0.1");
app.commandLine.appendSwitch("disable-background-networking");
app.on("session-created", (session) => {
  // A fresh profile can start a dictionary request even with spellcheck off.
  session.setSpellCheckerDictionaryDownloadURL("data:,");
  session.setSpellCheckerEnabled(false);
});

// hello is the first thing the Go program does, before it opens any file. Later steps have no
// time limit, because importing an old Workspace can take minutes.
const helloTimeout = 30_000;

// Rolecall answers a page well within this. A GET that takes longer may be waiting to write, as
// opening a Document's history can, so it then counts as a save. No list of routes to keep.
const slowRead = 1_000;
// How long the page has to answer before a close. A page that is stuck cannot hold the window. A
// page that has crashed is as silent, and on a busy computer it can take a second to hear of that.
const checkTimeout = 3_000;
// A start slower than this says so in a small window, so that it does not look like nothing happened.
const startingAfter = 2_000;

// `rolecall --dir PATH` passes the folder on in this argument.
const dirFlag = "--rolecall-dir=";
const dirIn = (args) => args.find((arg) => arg.startsWith(dirFlag))?.slice(dirFlag.length);
const workspaceDir = dirIn(process.argv);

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
  let pickerPaths = [];
  const saving = () => {
    const ignored = new Set(pickerPaths);
    return heldBack?.length > 0 || unanswered.values().some(({ from, path }) =>
      !ignored.delete(path) && Date.now() >= from);
  };
  const stay = () => { // the next page must not come and take a save or its answer away
    if (leaving) window.stop();
    leaving = false;
  };
  window.rolecallSetPickers = (pickers) => { pickerPaths = pickers; };
  window.rolecallSaving = (closing, pickers = pickerPaths) => {
    pickerPaths = pickers;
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
    unanswered.set(xhr, {
      from: requestConfig.verb === "get" ? Date.now() + ${slowRead} : 0,
      path: new URL(requestConfig.path, location.href).pathname,
    });
    xhr.addEventListener("loadend", () => unanswered.delete(xhr));
    if (requestConfig.verb !== "get") stay();
  });
  window.addEventListener("beforeunload", (event) => {
    const held = saving();
    leaving = !held && !event.defaultPrevented; // the page may have unsaved text to ask about
    if (held) event.preventDefault();
  });
})()`;

function localAddress(raw, origin) {
  const url = URL.parse(raw);
  return url?.protocol === "http:" && url.origin === origin && !url.username && !url.password;
}

function windowBackground() {
  return nativeTheme.shouldUseDarkColors ? "#222528" : "#fffefa";
}

function applyAppearance(mode) {
  if (!["system", "light", "dark"].includes(mode)) return false;
  nativeTheme.themeSource = mode;
  for (const window of BrowserWindow.getAllWindows()) {
    if (!window.isDestroyed()) window.setBackgroundColor(windowBackground());
  }
  return true;
}

nativeTheme.on("updated", () => {
  for (const window of BrowserWindow.getAllWindows()) {
    if (!window.isDestroyed()) window.setBackgroundColor(windowBackground());
  }
});

// Closes a window, but not while a save is unanswered, so a failed one is never lost unseen.
// The states and what can happen in each are a table in docs/reference/desktop-pipe.md.
function guardSaves(window, origin) {
  const contents = window.webContents;
  // What Electron sees, for when the page cannot be asked: unanswered requests, each to when it
  // counts as a save.
  const requests = new Map();
  let writeSequence = 0;
  let checking = false; // finding out whether to close, or asking the Owner
  let again = false; // another close came meanwhile
  let waiting = false; // the title says "Saving…", for a close or a page that was not left
  let agreed = false; // the page's answer may close the window: nothing was held up since it was asked
  let held = false; // a close was held up, so the next one asks the Owner
  let failed = false;
  let silent = false; // the page did not answer the last check
  let sessionEnding = false; // nobody may be there to answer a question about typed text
  let answered; // closes the question
  let textAnswered; // closes the one about typed text
  let question;

  // A second window would need these registered once and routed by webContentsId: a session keeps one of each.
  const { webRequest } = contents.session;
  webRequest.onBeforeRequest(({ id, method, url, resourceType }, callback) => {
    // Electron keeps only the last listener. Check before counting saves, including on redirects.
    if (resourceType === "subFrame" || !localAddress(url, origin)) return callback({ cancel: true });
    const read = method === "GET" || method === "HEAD";
    // The live refresh stream stays open as long as its page.
    const stream = read && /^\/[^/]+\/events$/.test(URL.parse(url)?.pathname);
    if (!stream) {
      const writes = [...requests.values()].filter((request) => request.write);
      if (!read) {
        writeSequence++;
        for (const request of writes) request.overlapped = true;
      }
      requests.set(id, {
        from: read ? Date.now() + slowRead : 0,
        path: URL.parse(url)?.pathname,
        write: !read,
        overlapped: !read && writes.length > 0,
        picking: false,
      });
    }
    callback({});
  });
  webRequest.onBeforeSendHeaders(({ id, url, requestHeaders }, callback) => {
    if (requests.get(id)?.write && URL.parse(url)?.origin === origin) {
      for (const name of Object.keys(requestHeaders)) {
        if (name.toLowerCase() === "x-rolecall-request") delete requestHeaders[name];
      }
      requestHeaders["X-Rolecall-Request"] = String(id);
    }
    callback({ requestHeaders });
  });
  // A request ends in one of these, whether it was answered, failed or was given up.
  const ended = ({ id }) => requests.delete(id);
  webRequest.onCompleted(ended);
  webRequest.onErrorOccurred(ended);
  contents.on("render-process-gone", () => requests.clear());

  // Before any question, so that the page can answer it.
  const pickerPaths = () => [...requests.values()].filter((request) => request.picking).map((request) => request.path);
  contents.on("dom-ready", () => contents.mainFrame.executeJavaScript(watchPage).catch(() => {}));

  const countsAsSave = (request) => !request.picking && Date.now() >= request.from;
  const seen = () => requests.values().some(countsAsSave);
  // If the next page takes this one's place it is asked instead.
  async function askPage(script) {
    let ask;
    const answer = new Promise((resolve) => {
      ask = async () => {
        try {
          resolve(await contents.mainFrame.executeJavaScript(script()));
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
  const askSaving = (closing) => askPage(() =>
    `Boolean(window.rolecallSaving?.(${closing}, ${JSON.stringify(pickerPaths())}))`);
  // Whether the page holds typed text that is not saved. Discard drops that text first.
  const unsavedText = (discard = false) => askPage(() => `Boolean(window.rolecallUnsaved?.(${discard}))`);
  // A page that has not answered in time counts as having no save that Electron has not seen.
  async function unansweredSave(closing) {
    const start = Date.now();
    for (;;) {
      if (closing && seen()) return true;
      const last = Date.now() - start >= slowRead; // before asking, so that a read that old has counted
      const answer = await askSaving(closing);
      silent = answer === undefined;
      if (answer) return true;
      // Before a close, a read that has just begun has a second to end, or to count as a save.
      // After one was held, Electron can hear a little later than the page that a request ended.
      const unsure = closing ? requests.values().some((request) => !request.picking) : seen();
      if (silent || !unsure || last) return seen();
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
  // A refused navigation also cancels an agreed close and releases held-back saves. If the page
  // refused only because of typed text, it asks about that itself.
  contents.on("will-prevent-unload", async () => {
    agreed = false;
    if (await unansweredSave(false)) wait();
  });

  async function ask() {
    const { signal } = answered;
    const { response } = await askAboutSave(window, {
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

  // True once the Owner agrees to lose what they typed.
  async function askAboutText() {
    textAnswered = new AbortController();
    const { signal } = textAnswered;
    const { response } = await askAboutSave(window, {
      type: "question",
      title: "Rolecall",
      message: "Close without saving?",
      detail: "What you typed has not been saved.",
      buttons: ["Keep editing", "Discard"],
      defaultId: 0,
      cancelId: 0,
      signal,
    });
    return response === 1 && !signal.aborted;
  }

  // ending: the session ends, or something outside Rolecall stops it.
  async function holdForSave(ending = false) {
    again = true;
    if (ending) {
      sessionEnding = true;
      textAnswered?.abort();
    }
    if (checking) return;
    checking = true;
    while (again && !failed && !window.isDestroyed()) {
      again = false;
      // While the title says "Saving…" the Owner has not seen the answer, so no close goes through.
      agreed = !waiting;
      const saving = await unansweredSave(agreed);
      if (failed || window.isDestroyed()) break;
      if (agreed && !saving) {
        // A page that did not answer cannot be asked about its text, and must still close.
        let leave = sessionEnding || silent || !await unsavedText() || sessionEnding;
        if (failed || window.isDestroyed()) break;
        if (!leave && agreed) {
          question = askAboutText().catch(() => false);
          leave = await question;
          again = sessionEnding; // the question answered every close until now
          if (failed || window.isDestroyed()) break;
        }
        if (leave && agreed && !seen()) {
          window.destroy();
          break;
        }
        again ||= leave && agreed; // a read has come to count as a save meanwhile
      }
      askSaving(false); // the window stays, so the page sends what it held back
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
    checking = sessionEnding = false;
  }

  // Something else went wrong: its message takes the place of the question.
  function giveUp() {
    failed = true;
    answered?.abort();
    textAnswered?.abort();
    return question;
  }
  return {
    saving: () => waiting || seen(),
    holdForSave,
    unsavedText,
    giveUp,
    writeSequence: () => writeSequence,
    overlapped: (id) => requests.get(id)?.overlapped ||
      requests.entries().some(([other, request]) => other !== id && countsAsSave(request)),
    async readyToReload() {
      if (failed || checking || waiting || seen()) return false;
      // The window is staying. Send any save the page was holding back before navigating.
      return await askSaving(false) === false && !failed && !checking && !waiting && !seen();
    },
    setPicking(id, picking) {
      const request = requests.get(id);
      if (!request) return;
      request.picking = picking;
      void contents.mainFrame.executeJavaScript(
        `window.rolecallSetPickers?.(${JSON.stringify(pickerPaths())})`).catch(() => {});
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

// A page can ask only one question at a time. A close must still be able
// to ask, even during a reload review, so count both until they settle.
let questionOpen = false;
let saveQuestions = 0;
let lastSaveQuestionClosed = 0;

async function askAboutSave(window, options) {
  saveQuestions++;
  try {
    return await dialog.showMessageBox(window, options);
  } finally {
    saveQuestions--;
    lastSaveQuestionClosed = performance.now();
  }
}

const maxPageLinkLength = 8000;
const maxHostLength = 253; // the longest name DNS allows

// The host is broken after its dots, so that no line shows the end of one part as a name of its own.
function hostLines(host) {
  const shown = host.length > maxHostLength ? "…" + host.slice(-maxHostLength) : host;
  return `Host: ${shown}`.match(/.{1,79}(?:\.|$)|.{1,80}/gu).join("\n");
}

async function showPageLink(window, raw, confirm, refuse, signal) {
  const url = externalURL(raw);
  const addressURL = URL.parse(raw);
  const tooLong = raw.length > maxPageLinkLength || addressURL?.hostname.length > maxHostLength;
  if (addressURL) addressURL.username = addressURL.password = "";
  const address = (addressURL?.href ?? raw).replace(/[\p{Cc}\p{Cf}]/gu, "");
  const wrap = (text) => text.match(/.{1,80}/gu)?.join("\n") ?? "";
  const detail = [
    addressURL?.host && hostLines(addressURL.host),
    wrap(`Address: ${address.slice(0, 471)}`),
    address.length > 471 && "(Address shortened)",
  ].filter(Boolean).join("\n");
  if (confirm && url && !tooLong) {
    const { response } = await dialog.showMessageBox(window, {
      type: "question",
      title: "Rolecall",
      message: "Open this link?",
      detail,
      buttons: ["Cancel", "Open link"],
      defaultId: 0,
      cancelId: 0,
      signal,
    });
    if (response !== 1) {
      refuse();
      return;
    }
    if (signal.aborted || window.isDestroyed()) return;
  }

  const result = tooLong ? { error: "This link is too long to open." } : await openExternal(raw);
  if (!result.error || saveQuestions || signal.aborted || window.isDestroyed()) return;
  if (confirm && (!url || tooLong)) refuse();
  const { response } = await dialog.showMessageBox(window, {
    type: "info",
    title: "Rolecall",
    message: tooLong || url ? result.error : "Rolecall opens only secure https links without sign-in details.",
    detail,
    buttons: ["Close", "Copy address"],
    defaultId: 0,
    cancelId: 0,
    signal,
  });
  if (!signal.aborted && response === 1) clipboard.writeText(address);
}

// A page that takes longer than this to answer may have had a window of its own open.
const pageStalled = 250;

// Runs ask, which shows the Editor question, and keeps the page's own windows off it: closing one
// would uncover a message already old enough to accept. File windows do not open meanwhile. Electron
// cannot refuse the print window, but the page answers nothing while that is open. So ask is given a
// function that says when the page last came back from such a silence.
async function withPageBehind({ debugger: page }, ask) {
  page.attach();
  try {
    await page.sendCommand("Page.enable");
    await page.sendCommand("Page.setInterceptFileChooserDialog", { enabled: true });
    let answered = performance.now();
    let uncovered = answered;
    const stalled = () => performance.now() - answered > pageStalled;
    void (async () => {
      try {
        for (;;) {
          await page.sendCommand("Runtime.evaluate", { expression: "0" });
          if (stalled()) uncovered = performance.now();
          answered = performance.now();
          await delay(50);
        }
      } catch { /* The question or the page has gone. */ }
    })();
    return await ask(() => stalled() ? performance.now() : uncovered);
  } finally {
    if (page.isAttached()) page.detach();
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

function openWindow(origin, hold, sessionEnded, linkSignal) {
  const window = new BrowserWindow({
    title: "Rolecall",
    backgroundColor: windowBackground(),
    width: 1280,
    height: 840,
    minWidth: 420,
    minHeight: 480,
    show: false,
    autoHideMenuBar: true,
    webPreferences: {
      contextIsolation: true,
      sandbox: true,
      devTools: !app.isPackaged,
      nodeIntegration: false,
      navigateOnDragDrop: false,
      disableDialogs: true, // alert, confirm and prompt, which no page here uses
      webviewTag: false,
      partition: "rolecall",
      spellcheck: false,
    },
  });
  const contents = window.webContents;
  const { session } = contents;
  contents.setWebRTCIPHandlingPolicy("disable_non_proxied_udp");

  // Only input delivered by Electron can authorize an external navigation.
  let inputExpires = 0;
  let refusals = 0;
  const recordInput = () => {
    inputExpires = performance.now() + 1000;
    refusals = 0;
  };
  contents.on("before-input-event", (_event, input) => {
    if (input.type === "keyDown" && input.key === "Enter" && !input.isAutoRepeat) recordInput();
  });
  contents.on("before-mouse-event", (_event, input) => {
    if (input.type === "mouseUp" && ["left", "middle"].includes(input.button)) recordInput();
  });
  contents.on("input-event", (_event, input) => {
    if (input.type === "gestureTap") recordInput();
  });
  contents.on("did-navigate", () => { inputExpires = 0; });
  const openFromPage = async (url) => {
    if (questionOpen || saveQuestions || linkSignal.aborted) return;
    const confirm = performance.now() >= inputExpires;
    inputExpires = 0;
    if (confirm && refusals >= 2) return;
    questionOpen = true;
    try {
      await showPageLink(window, url, confirm, () => { refusals++; }, linkSignal);
    } catch {
      // The window may close while the message is opening.
    } finally {
      questionOpen = false;
    }
  };

  // Copy buttons write plain text. Pages need no other device or system access.
  session.setPermissionCheckHandler((_contents, permission) => permission === "clipboard-sanitized-write");
  session.setPermissionRequestHandler((_contents, permission, reply) => reply(permission === "clipboard-sanitized-write"));
  session.setDevicePermissionHandler(() => false);
  const navigate = (event) => {
    if (event.isMainFrame && localAddress(event.url, origin)) return;
    event.preventDefault();
    if (event.isMainFrame) void openFromPage(event.url);
  };
  contents.on("will-frame-navigate", navigate);
  contents.on("will-redirect", navigate);
  contents.setWindowOpenHandler(({ url }) => {
    void openFromPage(url);
    return { action: "deny" };
  });
  session.on("will-download", (event) => event.preventDefault());
  window.on("close", hold);
  // Windows sends these, and no before-quit, at shutdown, restart and logout.
  window.on("query-session-end", (event) => {
    if (window.saving()) hold(event, true);
  });
  window.on("session-end", () => {
    void window.holdForSave?.(true); // takes away a question that is open
    sessionEnded();
  });
  window.once("ready-to-show", () => window.show());
  return window;
}

// A small window of plain text, for when there is no Rolecall window to show. It runs no script.
function openNotice(title, text) {
  const notice = new BrowserWindow({
    title,
    backgroundColor: windowBackground(),
    width: 440,
    height: 180,
    resizable: false,
    autoHideMenuBar: true,
    webPreferences: {
      contextIsolation: true,
      sandbox: true,
      devTools: !app.isPackaged,
      nodeIntegration: false,
      javascript: false,
      partition: "notice",
      spellcheck: false,
    },
  });
  const page = `<!doctype html><meta charset="utf-8"><title>${title}</title>` +
    `<style>:root{color-scheme:light dark}body{font:15px/1.5 system-ui,sans-serif;margin:2rem;background:Canvas;color:CanvasText}</style><p>${text}</p>`;
  notice.loadURL("data:text/html;charset=utf-8," + encodeURIComponent(page)).catch(() => {}); // it may have closed
  return notice;
}

function startDesktop() {
  installMenu(app, Menu);
  const executable = process.platform === "win32" ? "rolecall.exe" : "rolecall";
  const binary = path.join(path.dirname(process.execPath), executable);
  const args = workspaceDir ? ["desktop-pipe", "--dir", workspaceDir] : ["desktop-pipe"];
  const child = spawn(binary, args, { stdio: "pipe", windowsHide: true });
  child.stderr.pipe(process.stderr, { end: false });

  let stopping = false;
  let failure; // settles when the Owner closes the message about what went wrong
  let signIn;
  let networkReady;
  let window;
  let saves;
  let queuedReload;
  let cancelPick;
  let editorQuestion; // the open one: its request's ID, and close, which takes it off the screen
  let notice; // says that Rolecall is starting or closing, while it has no window
  let reopen; // the arguments to open again with, asked for while this one was closing
  let childErrors = "";
  child.stderr.on("data", (text) => {
    childErrors = (childErrors + text).slice(-2000);
  });
  function stop() {
    stopping = true;
    child.stdin.end();
  }
  const open = (target) => target && !target.isDestroyed();
  function sayStarting() {
    if (stopping || open(window) || open(notice)) return;
    notice = openNotice("Starting Rolecall",
      "Rolecall is starting. Opening an older Workspace for the first time can take a few minutes.");
    // The Owner closed it, since destroy sends no close. A window may be there and not yet shown.
    notice.on("close", () => {
      finish();
      if (open(window)) window.destroy();
    });
  }
  const startingTimer = setTimeout(sayStarting, startingAfter);
  function closeNotice() {
    clearTimeout(startingTimer);
    if (open(notice)) notice.destroy();
  }

  // Rolecall was opened again, with these arguments. A second copy has already gone, without
  // starting a Go program.
  function openedAgain(args, activation = false) {
    if (failure) return app.focus({ steal: true }); // the message is what there is to see
    let target = open(window) ? window : undefined;
    if (!target && (stopping || window)) { // closing, so not starting
      // The Go program may still be finishing a write. Open again once it has ended. A copy that
      // named a folder was refused it, so nothing opens for that one.
      if (dirIn(args) !== undefined) return;
      reopen = args;
      if (!open(notice)) {
        notice = openNotice("Closing Rolecall", "Rolecall is finishing its work, then it will open again.");
      }
    } else if (!target) {
      if (activation && !open(notice)) return; // the first macOS activate leaves the timer in charge
      sayStarting();
    }
    target ??= notice;
    if (target.isMinimized()) target.restore();
    target.show();
    target.focus();
  }
  app.on("second-instance", (_event, _argv, _cwd, { args }) => openedAgain(args));
  // macOS sends this, and starts no second copy. It names no folder.
  app.on("activate", () => openedAgain(
    process.argv.slice(1).filter((arg) => !arg.startsWith(dirFlag)), true,
  ));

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
    closeNotice();
    failure = Promise.all(BrowserWindow.getAllWindows().map((window) => window.giveUp?.()))
      .then(() => dialog.showMessageBox({ type: "error", title: "Rolecall", message, detail, buttons: ["Close"] }))
      .catch(() => {});
  }
  const reinstall = "Install Rolecall again. This does not change your Workspace.";
  const incomplete = () => fail("Rolecall is not installed completely.", reinstall);
  const checkSaved = "Open Rolecall again, and check that your last change was saved. " +
    "If this keeps happening, install Rolecall again.";
  const startingAdvice = `Open Rolecall again. If this keeps happening: ${reinstall}`;
  const stopped = () => fail("Rolecall stopped working.", signIn ? checkSaved : startingAdvice);

  app.on("window-all-closed", () => app.quit());
  // Every close, quit and held end of the session comes here. A Go program that was told to stop
  // can no longer be waited for.
  function hold(event, ending = false) {
    if (stopping) return;
    event?.preventDefault();
    for (const window of BrowserWindow.getAllWindows()) window.holdForSave?.(ending);
  }
  // Ends Go, which finishes what it is writing and exits.
  function finish() {
    if (!stopping) stop();
  }
  app.on("before-quit", (event) => {
    event.preventDefault();
    if (open(window)) hold(event); // closing the last one quits again
    else finish();
  });
  // Linux ends programs with these at logout and shutdown. Electron would call it a quit, which
  // asks about typed text, and nobody may be there to answer.
  for (const signal of ["SIGTERM", "SIGINT", "SIGHUP"]) {
    process.on(signal, () => {
      if (open(window)) hold(undefined, true);
      else finish();
    });
  }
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
    // While closing too, an end by a signal or with an error may have lost the last save. Before
    // start there was nothing to lose.
    if (expected === "hello") {
      if (!stopping) incomplete();
    } else if (!stopping || code !== 0) stopped();
    await failure;
    if (reopen) app.relaunch({ args: reopen });
    app.exit(!failure && code === 0 ? 0 : 1);
  });
  const messages = createInterface({ input: child.stdout, crlfDelay: Infinity });
  const send = (message) => {
    if (!stopping) child.stdin.write(JSON.stringify(message) + "\n");
  };

  async function redeemSignIn(url) {
    await networkReady;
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

  async function confirmReload(reload, typed) {
    try {
      const { response } = await askAboutSave(window, {
        type: "question",
        title: "Rolecall",
        message: "Your Workspace has changed.",
        detail: (reload.overlapped ? "Check the result of your other save before reloading. " : "") +
          (typed ? "What you typed on this page has not been saved, and reloading drops it. " : "") +
          "If you keep this page to review it, reopen Rolecall before making another change.",
        buttons: ["Keep this page", "Reload Workspace"],
        defaultId: 0,
        cancelId: 0,
      });
      if (queuedReload !== reload) return;
      if (response === 1) {
        reload.confirmed = true;
      } else queuedReload = undefined;
    } catch {
      if (queuedReload === reload) queuedReload = undefined;
    }
  }

  async function flushReload(reload) {
    const current = () => queuedReload === reload && !stopping && !window.isDestroyed();
    while (current()) {
      reload.overlapped ||= saves.overlapped(reload.id) || saves.writeSequence() !== reload.sequence;
      if (saves.saving() || !(await saves.readyToReload())) {
        await delay(50);
        continue;
      }
      const typed = await saves.unsavedText(reload.confirmed);
      if (!current()) return;
      // A write can start and finish while the page is answering the reload check.
      reload.overlapped ||= saves.writeSequence() !== reload.sequence;
      if ((reload.overlapped || typed) && !reload.confirmed) {
        await confirmReload(reload, typed);
        continue;
      }
      let stayed = false;
      try {
        // The page cannot stop a load that began here. It says when something is typed meanwhile.
        void window.webContents.mainFrame.executeJavaScript(
          "new Promise((stay) => { window.rolecallStayed = () => stay(); })",
        ).then(() => {
          if (!current()) return;
          stayed = true;
          window.webContents.stop();
        }, () => {});
        await window.loadURL(reload.address);
        if (current()) queuedReload = undefined;
        return;
      } catch (error) {
        if (!stayed && error.code !== "ERR_ABORTED") {
          if (current()) stopped();
          return;
        }
        reload.confirmed = false; // that answer was not about what has been typed since
        await delay(50);
      }
    }
  }

  async function queueReload({ url: raw, request_id }) {
    const url = signInURL(raw);
    if (!url || url.origin !== signIn.origin) return { error: "Invalid desktop sign-in link." };
    const id = Number(request_id);
    const reload = { id, overlapped: saves.overlapped(id), sequence: saves.writeSequence() };
    queuedReload = reload;
    try {
      const address = await redeemSignIn(url);
      if (queuedReload === reload) {
        reload.address = address;
        // The switch is waiting for this reply before it can finish its POST.
        void flushReload(reload);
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
    return ownerDialog(message, () => pickFolder(window, message));
  }

  async function ownerDialog(message, open) {
    if (saveQuestions) return { error: "Rolecall already has a question open." };
    if (questionOpen) return { error: "Rolecall already has a folder picker open." };
    questionOpen = true;
    const id = Number(message.request_id);
    saves.setPicking(id, true);
    const dialogResult = open().finally(() => { questionOpen = false; });
    const lostWindow = new Promise((resolve) => {
      cancelPick = () => resolve({ error: "The Rolecall window closed during the dialog." });
    });
    try {
      const result = await Promise.race([dialogResult, lostWindow]);
      if (result.path || result.approved) saves.setPicking(id, false);
      return result;
    } finally {
      cancelPick = undefined;
    }
  }

  // Keep every character visible even on systems that clip long native messages.
  // Go sends quoted, printable ASCII. Only the last part offers approval.
  async function confirmEditor(command, uncovered, signal) {
    if (!textValue(command) || /[^ -~]/.test(command)) return { error: "Cannot review this Editor command." };
    const parts = command.match(/.{1,160}/g);
    for (const [i, part] of parts.entries()) {
      const last = i === parts.length - 1;
      const options = {
        type: "warning", title: "Rolecall", defaultId: 0, cancelId: 0,
        message: `Editor command (${i + 1} of ${parts.length}, escaped)\n` +
          (last ? "Allow Rolecall to run this command until it changes?" : "Review the entire command before approving."),
        detail: part.match(/.{1,32}/g).join("\n"),
        buttons: ["Cancel", last ? "Approve" : "Next"],
        signal,
      };
      const question = options.message;
      // A save question or the page can cover this one. Give the Owner a full second
      // after it becomes visible again. Cancel always works. A busy computer can look like a
      // covered question, so say why the answer did not count. The same question stays open.
      for (;;) {
        if (saveQuestions || signal.aborted) return {};
        const opened = performance.now();
        const { response } = await dialog.showMessageBox(window, options);
        if (response !== 1 || window.isDestroyed() || saveQuestions || signal.aborted) return {};
        const pageBack = uncovered();
        if (performance.now() - Math.max(opened, lastSaveQuestionClosed, pageBack) >= 1000) break;
        options.message = pageBack > opened
          ? `The computer was busy, so that answer did not count. Please try again.\n\n${question}` : question;
      }
    }
    return { approved: true };
  }

  async function nativeAction(message) {
    const request = ["type", "id", "action"];
    if (message.action !== "set_appearance" && (!window || window.isDestroyed())) {
      return { error: "The Rolecall window is closed." };
    }
    if (Object.hasOwn(message, "request_id") &&
        (typeof message.request_id !== "string" || !/^[1-9][0-9]*$/.test(message.request_id) ||
         !Number.isSafeInteger(Number(message.request_id)))) return { error: "Invalid browser request ID." };
    switch (message.action) {
      case "confirm_editor":
        if (fields(message, [...request, "command"], ["request_id"])) {
          return ownerDialog(message, () => {
            const closing = new AbortController();
            editorQuestion = { id: message.id, close: () => closing.abort() };
            return withPageBehind(window.webContents,
              (uncovered) => confirmEditor(message.command, uncovered, closing.signal));
          });
        }
        break;
      case "pick_folder":
        if (fields(message, [...request, "title"], ["initial", "request_id"])) return chooseFolder(message);
        break;
      case "open_external":
        if (questionOpen) return { error: "Rolecall already has a question open." }; // the browser would cover it
        if (fields(message, [...request, "url"])) return openExternal(message.url);
        break;
      case "reload":
        if (fields(message, [...request, "url"], ["request_id"])) return queueReload(message);
        break;
      case "set_appearance":
        if (fields(message, [...request, "mode"]) && applyAppearance(message.mode)) return {};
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
    const earlyAppearance = expected === "ready" && message?.type === "request" &&
      message.action === "set_appearance";
    const cancel = expected === "request" && message?.type === "cancel";
    if (Buffer.byteLength(line) >= 1 << 20 || (message?.type !== expected && !earlyAppearance && !cancel)) {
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
        const linkMessages = new AbortController();
        window = openWindow(signIn.origin, hold, finish, linkMessages.signal);
        // WebRTC TCP does not go through webRequest. Only Go's exact address
        // may connect directly, even on loopback. Keep UDP disabled as well.
        networkReady = window.webContents.session.setProxy({
          mode: "fixed_servers",
          proxyRules: "http://127.0.0.1:1",
          proxyBypassRules: `<-loopback>;${signIn.host}`,
        });
        saves = guardSaves(window, signIn.origin);
        Object.assign(window, saves, {
          giveUp() {
            linkMessages.abort();
            return saves.giveUp();
          },
        });
        window.once("show", closeNotice);
        let recovering = false;
        let recovery;
        // Another blank navigation cancels a recovery that is still loading, so each starts one.
        const recoverNavigation = () => {
          recovering = true;
          clearImmediate(recovery);
          recovery = setImmediate(() => load(signIn.origin + signIn.pathname));
        };
        window.webContents.on("did-navigate", (_event, url) => {
          if (localAddress(url, signIn.origin)) recovering = false;
          else recoverNavigation();
        });
        window.webContents.on("did-fail-load", (_event, code, _description, url, isMainFrame) => {
          if (!isMainFrame || code === -3 || !url) return;
          if (!localAddress(url, signIn.origin)) recoverNavigation();
          else if (recovering && !stopping) stopped();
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
        if (!Number.isSafeInteger(message.id) || message.id <= 0 ||
            (expected === "ready" && message.action !== "set_appearance")) {
          stopped();
          return;
        }
        nativeAction(message).then(
          (result) => send({ type: "reply", id: message.id, ...result }),
          () => send({ type: "reply", id: message.id, error: "The desktop action failed." }),
        );
        break;
      // The page that asked has gone. Its request is answered once the question has closed. If it
      // has been answered already, there is nothing to close.
      case "cancel":
        if (!fields(message, ["type", "id"])) stopped();
        else if (editorQuestion?.id === message.id) editorQuestion.close();
        break;
    }
  });
}

function canWrite(folder) {
  const probe = path.join(folder, `write-check-${process.pid}`);
  try {
    mkdirSync(folder, { recursive: true });
    writeFileSync(probe, "x");
    rmSync(probe);
    return true;
  } catch {
    return false;
  }
}

// The lock is refused when another copy holds it, and also when this one cannot write its own
// folder. Only the second leaves the Owner with no window at all.
async function refused() {
  const folder = app.getPath("userData");
  if (canWrite(folder)) {
    if (workspaceDir) console.error("Rolecall is already open, so --dir was not used. Close Rolecall, then try again.");
    app.exit(workspaceDir ? 1 : 0);
    return;
  }
  const message = "Rolecall could not open.";
  const detail = `It cannot write to its own folder: ${folder}\n\nCheck that the folder is yours and that ` +
    "the disk has room. If Rolecall is already open, use that window. This does not change your Workspace.";
  console.error(`${message} ${detail}`);
  await app.whenReady();
  await dialog.showMessageBox({ type: "error", title: "Rolecall", message, detail, buttons: ["Close"] }).catch(() => {});
  app.exit(1);
}

// Only one copy runs. A second one shows the first and ends here, before any Go program, so it
// never opens the Workspace.
if (app.requestSingleInstanceLock({ args: process.argv.slice(1) })) app.whenReady().then(startDesktop);
else void refused();
