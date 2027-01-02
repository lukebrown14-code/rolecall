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
  if (process.env.ROLECALL_TEST_FAILED_NAVIGATION && options.message === "Open this link?") {
    console.log("LINK-QUESTION");
    return new Promise(resolve => options.signal?.addEventListener("abort", () => {
      console.log("LINK-ABORTED");
      resolve({ response: 0 });
    }, { once: true }));
  }
  // macOS holds up the whole program while an unparented message is open. Do the same for a
  // second, without one turn of the event loop, then see that Go has already been ended.
  const pause = (ms) => Atomics.wait(new Int32Array(new SharedArrayBuffer(4)), 0, 0, ms);
  pause(1000);
  // Go takes up to three seconds more to end when the browser holds a spare connection open.
  const deadline = Date.now() + 4000;
  while (options.type === "error" && !process.env.ROLECALL_TEST_READING && goRunning() && Date.now() < deadline) pause(50);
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
  let shown = "";
  let editorPart = 0;
  let retry;
  shell.openExternal = async (url) => {
    if (url.endsWith("/browser-failure")) throw new Error("browser unavailable");
    console.log("EXTERNAL " + url);
  };
  shell.showItemInFolder = (file) => console.log("REVEAL " + file);
  clipboard.writeText = (text) => console.log("COPIED " + text);
  dialog.showMessageBox = async (_window, options) => {
    if (options.message.includes("Editor command")) {
      const assert = require("node:assert/strict");
      assert.equal(options.defaultId, 0);
      assert.equal(options.cancelId, 0);
      assert.equal(options.buttons[0], "Cancel");
      const part = options.detail.replaceAll("\n", "");
      if (part === '"code"') return { response: options.defaultId };
      // Try Next and Approve immediately, then take time to read the same part.
      if (!retry) {
        retry = options;
        return { response: 1 };
      }
      assert.deepEqual(options, retry);
      retry = undefined;
      await delay(1100);
      shown += part;
      // The 600 characters and both quotes span four dialogs.
      assert.equal(options.buttons[1], ++editorPart === 4 ? "Approve" : "Next");
      if (options.buttons[1] === "Approve") assert.equal(shown, '"code ' + "x".repeat(591) + ' END"');
      return { response: 1 };
    }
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

if (process.env.ROLECALL_TEST_PENDING_EDITOR) {
  // It stays until a test closes it, also once it is asked to go.
  dialog.showMessageBox = (_window, { signal }) => {
    console.log("EDITOR-DIALOG");
    signal?.addEventListener("abort", () => console.log("EDITOR-ABORTED"), { once: true });
    return new Promise((resolve) => {
      commands.approveEditorQuestion = () => resolve({ response: 1 });
    });
  };
}

if (process.env.ROLECALL_TEST_PENDING_PICK) {
  dialog.showOpenDialog = () => {
    console.log("FOLDER-DIALOG");
    return new Promise(() => {});
  };
}

if (process.env.ROLECALL_TEST_CHOSEN_FOLDER) {
  dialog.showOpenDialog = async () => ({
    canceled: false,
    filePaths: [process.env.ROLECALL_TEST_CHOSEN_FOLDER],
  });
}

if (process.env.ROLECALL_TEST_LATE_WRITE || process.env.ROLECALL_TEST_CLOSE_REVIEW) {
  dialog.showOpenDialog = async () => {
    console.log("FOLDER-DIALOG");
    return { canceled: true };
  };
  let first = true;
  const closeAborted = Promise.withResolvers();
  const pageFree = Promise.withResolvers();
  dialog.showMessageBox = async (_window, { buttons, message, signal }) => {
    if (buttons.includes("Reload Workspace")) {
      console.log("LATE-WRITE-REVIEW");
      return new Promise(resolve => {
        commands.confirmReload = () => resolve({ response: 1 });
      });
    }
    if (buttons.includes("Close anyway")) {
      console.log("CLOSE-REVIEW");
      return new Promise(resolve => signal.addEventListener("abort", () => {
        console.log("CLOSE-ABORTED");
        resolve({ response: 0 });
        closeAborted.resolve();
      }, { once: true }));
    }
    if (buttons.includes("Approve")) {
      console.log("EDITOR-DIALOG");
      if (/computer was busy/.test(message)) console.log("EDITOR-BUSY");
      if (first && process.env.ROLECALL_TEST_CLOSE_REVIEW === "editor-first") {
        await closeAborted.promise;
        await delay(150);
      }
      if (first && process.env.ROLECALL_TEST_CLOSE_REVIEW === "page-stalls") {
        commands.stallPage = async (window) => {
          await inPage(window, "{ const end = Date.now() + 1200; while (Date.now() < end); }");
          pageFree.resolve();
        };
        await pageFree.promise;
      }
      const response = first ? 1 : 0;
      first = false;
      return { response };
    }
    console.log("LINK-DIALOG");
    return { response: 0 };
  };
}

const realSetTimeout = global.setTimeout;
if (process.env.ROLECALL_TEST_HELLO_TIMEOUT) {
  const wait = Number(process.env.ROLECALL_TEST_HELLO_TIMEOUT);
  global.setTimeout = (run, ms, ...args) => realSetTimeout(run, ms === 30_000 ? wait : ms, ...args);
}

if (process.env.ROLECALL_TEST_ACTIVATE_ON_START) {
  setTimeout(() => {
    app.emit("activate", {}, true);
    console.log("ACTIVATE-SENT");
  }, 100);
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
    // A live refresh can have just drawn the button again: htmx loses a click it is not yet ready for.
    (function click() {
      const button = document.querySelector('[hx-get$="/settings/track/new"]');
      if (button?.["htmx-internal-data"]?.initHash) button.click();
      else setTimeout(click, 10);
    })();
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

// Interest on an Application, whose answer is drawn in place of the form that sent it.
const interest = {
  page: `leads?app=${encodeURIComponent("SWE/kestrel-freight-backend-engineer-go-2026-11-14")}&tab=fit`,
  prepare: "void 0",
  send: `{
    const field = document.getElementById("owner-interest");
    field.value = "High";
    field.form.requestSubmit();
  }`,
};

// The page is slow: it holds each save back until "send".
const holdBack = `{
  const send = window.reallySend = XMLHttpRequest.prototype.send;
  window.heldBack = [];
  XMLHttpRequest.prototype.send = function (...args) { window.heldBack.push(() => send.apply(this, args)); };
}`;

function press(window, keyCode) {
  for (const type of ["rawKeyDown", "char", "keyUp"]) window.webContents.sendInputEvent({ type, keyCode });
}

async function followLink(window, href, target = "_self") {
  await inPage(window, `(() => {
    const link = Object.assign(document.createElement("a"), {
      href: ${JSON.stringify(href)}, target: ${JSON.stringify(target)}, textContent: "Example link",
    });
    document.body.append(link);
    link.focus();
  })()`);
  press(window, "Return");
}

async function open(window, { page, prepare }) {
  const contents = window.webContents;
  const loaded = finished(window, page);
  await inPage(window, `void location.assign(${JSON.stringify(page)})`);
  await loaded;
  await inPage(window, prepare);
  contents.session.webRequest.onSendHeaders((details) => {
    if (details.method === "POST" || details.url.includes("/files/history")) console.log(`SENT ${details.method}`);
    if (new URL(details.url).pathname.endsWith("/events")) console.log("FOLLOWING");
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

// Runs next between the page's answer to a close and what Electron does with it.
function afterAnswer(window, next) {
  const { mainFrame } = window.webContents;
  const ask = mainFrame.executeJavaScript;
  mainFrame.executeJavaScript = async function (script, ...rest) {
    const answer = await ask.call(this, script, ...rest);
    if (script.includes("rolecallSaving") && answer === false) {
      mainFrame.executeJavaScript = ask;
      await next();
      await delay(250);
    }
    return answer;
  };
}

const commands = {
  async markStorage(window) {
    const marker = await inPage(window, `(() => {
      localStorage.setItem("workspace", "FictionalCrashMarker508");
      return localStorage.getItem("workspace");
    })()`);
    // Give a persistent partition a chance to write before SIGKILL.
    window.webContents.session.flushStorageData();
    return marker;
  },
  submit: (window) => submit(window, track),
  history: (window) => submit(window, history),
  submitInterest: (window) => submit(window, interest),
  async submitHeldBack(window) {
    await open(window, track);
    await inPage(window, holdBack);
    await inPage(window, track.send);
  },
  send: (window) => inPage(window, "XMLHttpRequest.prototype.send = window.reallySend; void window.heldBack.forEach((send) => send())"),
  prepare: (window) => open(window, track),
  prepareInterest: (window) => open(window, interest),
  // A dialog with nothing typed yet, so leaving asks nothing. Then the name, and the save.
  async prepareEmpty(window) {
    await open(window, track);
    await inPage(window, `void (document.querySelector('#dialog input[name="name"]').value = "")`);
  },
  typeAndSubmit: (window) => inPage(window, `document.querySelector('#dialog input[name="name"]').value = "Robotics"; ${track.send}`),
  // The page is slow to say whether it holds typed text.
  slowTextCheck(window) {
    const { mainFrame } = window.webContents;
    const ask = mainFrame.executeJavaScript;
    mainFrame.executeJavaScript = async function (script, ...rest) {
      const answer = await ask.call(this, script, ...rest);
      if (script.includes("rolecallUnsaved")) {
        console.log("CHECKING-TEXT");
        await delay(1000);
      }
      return answer;
    };
  },
  // What Windows sends once the session does end.
  sessionEnd: (window) => void window.emit("session-end", { reasons: ["logoff"] }),
  // From here on the Owner picks the second button of each message.
  answerSecond: () => void (process.env.ROLECALL_TEST_ANSWER = "1"),
  // The page's own question, before a link leaves typed text.
  asksToLeave: (window) => inPage(window, 'document.getElementById("leave").open'),
  discard: (window) => inPage(window, `void document.querySelector('#leave [value="leave"]').click()`),
  submitAndClose: (window) => submitAndClose(window, track),
  uploadAndClose: (window) => submitAndClose(window, upload),
  // The Owner goes to another screen, or loads this one again.
  leave: (window) => inPage(window, `void document.querySelector('.masthead-link[href$="/today"]').click()`),
  reload: (window) => window.webContents.reload(),
  back: (window) => window.webContents.navigationHistory.goBack(),
  pageBack: (window) => inPage(window, "void history.back()"),
  // Closes the dialog, whose form then goes, and follows a link with the keyboard.
  async keyboard(window) {
    await inPage(window, `document.getElementById("dialog").close();
      document.querySelector('.masthead-link[href$="/today"]').focus()`);
    press(window, "Return");
  },
  // Live refresh, or the Owner, has put something else where the form was.
  redraw: (window) => inPage(window, `void document.getElementById("record-interest").remove()`),
  // The page is stuck, and answers nothing.
  hang: (window) => void inPage(window, "for (;;);").catch(() => {}),
  crash: (window) => window.webContents.forcefullyCrashRenderer(),
  // htmx gives up the form's request, as for a lost connection.
  abort: (window) => window.webContents.executeJavaScript(
    'void htmx.trigger(document.querySelector("#dialog form[hx-post]"), "htmx:abort")'),
  // The Owner closes before the title says that the answer has come.
  async abortAndClose(window) {
    await commands.abort(window);
    window.close();
  },
  state: async (window) => ({ title: window.getTitle(), ...await inPage(window, `({
    page: location.pathname.split("/").pop(),
    open: document.getElementById("dialog").open,
    error: document.querySelector("#dialog[open]")?.innerText ?? "",
    said: document.getElementById("feedback").innerText,
    value: document.querySelector('#dialog input[name="name"]')?.value,
  })`) }),
  async holdChosenFolder(window) {
    const contents = window.webContents;
    await new Promise((resolve) => {
      contents.session.webRequest.onHeadersReceived({ urls: ["*://127.0.0.1/*/recovery/choose"] }, (_details, release) => {
        commands.releaseChosenFolder = () => release({});
        resolve();
      });
      void commands.recoveryChoose(window);
    });
  },
  async retryWithLateWrite(window) {
    const { mainFrame } = window.webContents;
    const execute = mainFrame.executeJavaScript;
    mainFrame.executeJavaScript = async function (script, ...args) {
      const answer = await execute.call(this, script, ...args);
      if (answer !== false || !script.includes("rolecallSaving?.(false")) return answer;
      mainFrame.executeJavaScript = execute;
      // The recovery POST has already completed. Finish another POST before the
      // reload check can sample the request map a second time.
      await execute.call(this, 'fetch("late-save", { method: "POST" }).then((response) => response.text())');
      await delay(100);
      return answer;
    };
    await commands.recoveryRetry(window);
  },
  recoveryRetry: (window) => window.webContents.executeJavaScript(
    'void document.querySelector(\'[hx-post$="/recovery/retry"]\').click()'),
  requestEditor: (window) => window.webContents.executeJavaScript(
    'fetch("files/edit?kind=config", { method: "POST", headers: JSON.parse(document.body.getAttribute("hx-headers")) }).then((res) => res.text())'),
  duplicateRecoveryChoose: (window) => window.webContents.executeJavaScript(
    'fetch("recovery/choose", { method: "POST", headers: JSON.parse(document.body.getAttribute("hx-headers")) }).then((res) => res.text())'),
  async holdRecoverySave(window) {
    const contents = window.webContents;
    await new Promise((resolve) => {
      contents.session.webRequest.onHeadersReceived({ urls: ["*://127.0.0.1/*/held-save"] }, (_details, release) => {
        commands.releaseRecoverySave = () => release({});
        resolve();
      });
      void inPage(window, 'void fetch("held-save", { method: "POST" })');
    });
  },
  recoveryEdit: (window) => window.webContents.executeJavaScript(
    `void document.querySelector('[hx-post*="/files/edit?"]').click()`),
  recoveryChoose: (window) => window.webContents.executeJavaScript(
    'void document.querySelector(\'[hx-post$="/recovery/choose"]\').click()'),
  title: (window) => window.getTitle(),
  heading: (window) => window.webContents.executeJavaScript('document.querySelector("h1")?.textContent.trim()'),
  async loadChildFrame(window) {
    // The pipe stand-in serves HTML without Go's frame policy. Navigate a blank
    // child through Chromium so the session has to reject a same-origin request.
    const contents = window.webContents;
    await inPage(window, 'void document.body.append(document.createElement("iframe"))');
    contents.debugger.attach();
    try {
      const { frameTree } = await contents.debugger.sendCommand("Page.getFrameTree");
      const result = await contents.debugger.sendCommand("Page.navigate", {
        frameId: frameTree.childFrames[0].frame.id,
        url: new URL("/child", contents.getURL()).href,
      });
      return result.errorText;
    } finally {
      contents.debugger.detach();
    }
  },
  followHTTPS: (window) => followLink(window, "https://example.test/from-page"),
  followRedirect: (window) => followLink(window, "/redirect"),
  followRefusedRedirect: (window) => followLink(window, "/refuse"),
  followBrowserFailure: (window) => followLink(window, "https://example.test/browser-failure", "_blank"),
  alert: (window) => inPage(window, 'alert("over the question")'),
  pickFile(window) {
    const refused = new Promise((resolve) => window.webContents.debugger.on("message", (_event, method) => {
      if (method === "Page.fileChooserOpened") resolve("refused");
    }));
    void inPage(window, '{ const file = document.createElement("input"); file.type = "file"; file.click(); }');
    return Promise.race([refused, delay(5000, "opened")]);
  },
  askAboutLink: (window) => inPage(window, 'void window.open("https://example.test/job")'),
  failNavigationRecovery(window) {
    let handlingFailure = false;
    window.webContents.prependOnceListener("did-fail-load", () => {
      handlingFailure = true;
      queueMicrotask(() => { handlingFailure = false; });
    });
    const loadURL = window.loadURL.bind(window);
    window.loadURL = (address) => {
      if (handlingFailure) console.log("RECOVERY REENTERED");
      return loadURL(address);
    };
    window.webContents.session.webRequest.onBeforeRequest({ urls: ["http://127.0.0.1/*"] },
      ({ resourceType }, reply) => reply({ cancel: resourceType === "mainFrame" }));
    void window.loadURL("about:srcdoc").catch(() => {});
  },
  // A second blank page cancels the recovery from the first while it is still loading.
  async blankTwice(window) {
    const { webContents } = window;
    let asked;
    const recovering = new Promise((resolve) => { asked = resolve; });
    webContents.session.webRequest.onBeforeRequest({ urls: ["http://127.0.0.1/*"] }, ({ resourceType }, reply) => {
      if (resourceType !== "mainFrame") return reply({});
      asked();
      setTimeout(() => reply({}), 500);
    });
    const blank = () => window.loadURL("about:blank").catch(() => {});
    void blank();
    await recovering;
    await blank();
  },
  downloadLinks: (window) => {
    window.webContents.downloadURL(new URL("/local-download", window.webContents.getURL()).href);
    window.webContents.downloadURL(new URL("/foreign-download", window.webContents.getURL()).href);
  },
  close: (window) => window.close(),
  minimise(window) {
    window.minimize();
    window.isMinimized = () => true; // only a window manager can say so
  },
  // What macOS sends when a running app is opened again.
  activate: () => void app.emit("activate", {}, true),
  // What opens next must not work through these steps again.
  forgetSteps: () => void delete process.env.ROLECALL_TEST_STEPS,
  recoveryCreate: (window) => window.webContents.executeJavaScript(
    'void document.querySelector(\'[hx-post$="/recovery/create"]\').click()'),
  text: (window) => inPage(window, "document.body.innerText"),
  // Two closes in one turn, so the second comes before the page has answered the first.
  closeTwice(window) {
    window.close();
    window.close();
  },
  quitTwice() {
    app.quit();
    app.quit();
  },
  // A save starts just after the page has said that nothing is unanswered, while Electron, which
  // is slow, has not acted on it yet. The page then has a quarter of a second to send it.
  async closeThenSubmit(window) {
    await open(window, track);
    afterAnswer(window, () => inPage(window, track.send));
    window.close();
  },
  // The same, and the page is loaded again before Electron acts.
  async closeSubmitReload(window) {
    await open(window, track);
    afterAnswer(window, async () => {
      await inPage(window, track.send);
      window.webContents.reload();
    });
    window.close();
  },
  // The page is on its way out when the save is held back, and Electron then backs off.
  async reloadSubmitCallOff(window) {
    await open(window, track);
    await inPage(window, `window.rolecallSaving(true); location.reload(); ${track.send}`);
    await delay(500);
    await inPage(window, "window.rolecallSaving(false)");
  },
  // A link in the list puts another Application where the form was, while its save is held back.
  // Electron then backs off.
  async submitSwapCallOff(window) {
    await open(window, interest);
    await inPage(window, `new Promise((resolve) => {
      const form = document.getElementById("owner-interest").form;
      window.rolecallSaving(true);
      ${interest.send}
      document.querySelector('.queue-row:not([aria-current]) a[href], a.queue-row:not([aria-current])').click();
      const swapped = setInterval(() => {
        if (form.isConnected) return;
        clearInterval(swapped);
        resolve();
      }, 20);
    })`);
    await inPage(window, "window.rolecallSaving(false)");
  },
  // The page goes without answering, and another comes. Says how long that one held the window.
  async closeAsThePageGoes(window) {
    const contents = window.webContents;
    const { mainFrame } = contents;
    const ask = mainFrame.executeJavaScript;
    mainFrame.executeJavaScript = () => new Promise(() => {});
    let ready = Infinity;
    let replacementAnswer = "not asked";
    contents.prependOnceListener("dom-ready", () => {
      mainFrame.executeJavaScript = async function (script, ...args) {
        const answer = await ask.call(this, script, ...args);
        if (script.includes("rolecallSaving?.(true")) replacementAnswer = answer;
        return answer;
      };
      ready = Date.now();
    });
    const closed = new Promise((resolve) => window.once("closed", resolve));
    window.close();
    contents.reload();
    await closed;
    return { held: Date.now() - ready, replacementAnswer };
  },
  // A read that will be slow, on a page with a form to save.
  async slowRead(window) {
    await open(window, interest);
    await inPage(window, history.send);
  },
  submitInterestNow: (window) => inPage(window, interest.send),
  // The same as closeThenSubmit, but Electron does not go through with the close.
  async callOffThenSubmit(window) {
    await open(window, track);
    await inPage(window, "window.rolecallSaving(true)");
    await inPage(window, track.send);
    await delay(500);
    const { open: before } = await commands.state(window);
    await inPage(window, "window.rolecallSaving(false)");
    return { before };
  },
  // The same, but a busy computer is slow to tell Electron.
  slowCrashAndClose(window) {
    // Counted from the close, as a busy machine can already take a second or two to say so.
    const heard = Date.now() + 1_500;
    for (const source of [app, window.webContents]) {
      const emit = source.emit;
      source.emit = function (name, ...args) {
        if (name !== "render-process-gone") return emit.call(this, name, ...args);
        // Electron says nothing of a window that has gone.
        setTimeout(() => window.isDestroyed() || emit.call(this, name, ...args),
          Math.max(0, heard - Date.now()));
      };
    }
    commands.crashAndClose(window);
  },
  // An error is not an answer, and comes before Electron hears of the crash.
  errorAndClose(window) {
    const { mainFrame } = window.webContents;
    mainFrame.executeJavaScript = () => Promise.reject(new Error("fictional"));
    window.close();
    setTimeout(() => window.isDestroyed() || window.webContents.forcefullyCrashRenderer(), 500);
  },
  // The page crashes while Electron waits for its answer.
  crashAndClose(window) {
    void inPage(window, "for (;;);").catch(() => {});
    window.close();
    window.webContents.forcefullyCrashRenderer();
  },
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
  const steps = process.env.ROLECALL_TEST_STEPS;
  for (let number = 1; ; number++) {
    const file = path.join(steps, String(number));
    while (!existsSync(file)) await delay(50);
    const name = readFileSync(file, "utf8");
    const result = window.isDestroyed() && name !== "quit" ? { gone: true } : await commands[name](window);
    console.log(`DONE ${number} ${JSON.stringify(result ?? {})}`);
  }
}

// A window of notice is not the Rolecall window, which the tests work.
let worked = false;
let noticeWindow;
app.on("browser-window-created", (_event, window) => {
  const title = window.getTitle();
  // A hidden display has no window manager, so record what is asked of a window.
  for (const method of ["restore", "focus"]) {
    const real = window[method].bind(window);
    window[method] = () => {
      console.log(`RAISED ${method} ${title}`);
      real();
    };
  }
  if (title !== "Rolecall") {
    noticeWindow = window;
    if (process.env.ROLECALL_TEST_ACTIVATE_LATER) {
      window.once("ready-to-show", () => {
        window.minimize();
        window.isMinimized = () => true;
        setTimeout(() => {
          app.emit("activate", {}, true);
          console.log("ACTIVATE-LATER-SENT");
        }, 100);
      });
    }
    if (process.env.ROLECALL_TEST_CLOSE_NOTICE) window.once("ready-to-show", () => window.close());
    return console.log(`NOTICE ${title}`);
  }
  if (process.env.ROLECALL_TEST_PROXY_FAILURE) {
    const { session } = window.webContents;
    session.setProxy = async () => {
      await delay(100);
      throw new Error("Proxy unavailable");
    };
    const fetch = session.fetch.bind(session);
    session.fetch = (...args) => {
      console.log("SIGN-IN");
      return fetch(...args);
    };
  }
  if (worked) return;
  worked = true;
  // The window is made and never shown, and the Owner closes the notice that is still there.
  if (process.env.ROLECALL_TEST_HOLD_WINDOW) {
    window.show = () => {
      console.log("SHOW-HELD");
      noticeWindow.close();
    };
  }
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
