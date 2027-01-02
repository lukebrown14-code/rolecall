const assert = require("node:assert/strict");
const { spawn } = require("node:child_process");
const { once } = require("node:events");
const { cp, readFile, writeFile } = require("node:fs/promises");
const { existsSync, mkdirSync, readFileSync, readdirSync, rmSync } = require("node:fs");
const path = require("node:path");
const { createInterface } = require("node:readline");
const { setTimeout: delay } = require("node:timers/promises");
const { createServer } = require("node:http");
const { app, crashReporter, dialog, nativeTheme, shell, session } = require("electron");

const lead = "Observatory Systems Engineer <b>Lead</b>";
const company = "Example Observatory <img src=x onerror=window.adRan=true>";
const leadRow = `[...document.querySelectorAll("tr[data-row]")].find(a =>
  a.textContent.includes(${JSON.stringify(lead)}) && a.textContent.includes(${JSON.stringify(company)}))`;
const compareAccelerationOn = !!process.env.ROLECALL_TEST_IDLE && process.env.ROLECALL_TEST_ENABLE_GPU === "1";
const disableHardwareAcceleration = app.disableHardwareAcceleration.bind(app);
let accelerationDisabled = false;
app.disableHardwareAcceleration = () => {
  if (compareAccelerationOn) return;
  disableHardwareAcceleration();
  accelerationDisabled = true;
};

async function captureLead() {
  const client = spawn(path.join(path.dirname(process.execPath), "rolecall"), ["mcp"]);
  const closed = once(client, "close");
  client.stderr.resume();
  const lines = createInterface({ input: client.stdout })[Symbol.asyncIterator]();
  const send = (method, params, id) => {
    client.stdin.write(JSON.stringify({ jsonrpc: "2.0", method, params, id }) + "\n");
  };
  async function response(id) {
    for (;;) {
      const { value, done } = await lines.next();
      assert.ok(!done, "MCP ended before replying");
      const message = JSON.parse(value);
      if (message.id === id) {
        assert.ok(!message.error, "MCP returned a protocol error");
        return message.result;
      }
    }
  }

  try {
    send("initialize", {
      protocolVersion: "2025-11-25",
      capabilities: {},
      clientInfo: { name: "desktop-smoke", version: "1" },
    }, 1);
    await response(1);
    send("notifications/initialized", {});
    const capture = {
      name: "capture_lead",
      arguments: {
        title: lead,
        company,
        track: "SWE",
        url: "https://example.test/jobs/observatory",
        jd_markdown: `# Observatory Systems Engineer

<script>window.adRan = true; window.open("https://example.test/ad")</script>
<img src=x onerror="window.adRan = true">
<form action="https://example.test/send"><button>Send</button></form>
<iframe src="file:///fictional"></iframe>
<meta http-equiv="refresh" content="0;url=https://example.test/redirect">
<a download href="file:///fictional">Save</a>

[File](file:///fictional) [Script](javascript:alert) [Data](data:text/plain,fictional)
[Insecure](http://example.test/job) [Mail](mailto:jobs@example.test)

EndOfFictionalAd508`,
        jd_completeness: "full",
      },
    };
    let id = 2;
    for (const url of ["javascript:alert(1)", "file:///fictional"]) {
      send("tools/call", { ...capture, arguments: { ...capture.arguments, url } }, id);
      assert.ok((await response(id++)).isError, "MCP accepted an unsafe ad address");
    }
    send("tools/call", capture, id);
    const result = await response(id);
    assert.ok(!result.isError, "MCP refused the fictional Lead");
  } finally {
    client.stdin.end();
    const [code] = await closed;
    assert.equal(code, 0, "MCP process exit status");
  }
}

async function waitFor(contents, expression, message) {
  const deadline = Date.now() + 15_000;
  do {
    if (!contents.isLoadingMainFrame()) {
      // Deferred scripts bind the initial controls, and HTMX binds replacement controls at settle.
      const result = await contents.executeJavaScript(
        `document.readyState === "complete" && !document.querySelector(".htmx-added, .htmx-settling") && (${expression})`);
      if (result) return result;
    }
    await delay(100);
  } while (Date.now() < deadline);
  assert.fail(message);
}

// Clicks in the same step as the check, so that a live refresh cannot replace the button between them.
const clickWhenReady = (contents, selector) => waitFor(contents, `(() => {
  const button = document.querySelector(${JSON.stringify(selector)});
  if (!button || document.readyState !== "complete") return false; // its scripts are not in yet
  button.click();
  return true;
})()`, `${selector} did not appear`);

async function until(check, message, limit = 15_000) {
  const deadline = Date.now() + limit;
  do {
    if (await check()) return;
    await delay(100);
  } while (Date.now() < deadline);
  assert.fail(message);
}

async function switchWorkspace(window) {
  const contents = window.webContents;
  let lateResponse;
  const lateSave = new Promise((resolve) => { lateResponse = resolve; });
  let reloadPrompt;
  const prompted = new Promise((resolve) => { reloadPrompt = resolve; });
  dialog.showMessageBox = async (_parent, options) => {
    assert.match(options.message, /Workspace/);
    const response = options.buttons.indexOf("Reload Workspace");
    assert.ok(response >= 0, "There is no way to continue after checking the other save");
    // Model a close that the page had agreed to before the Owner chose Reload Workspace.
    const heldBack = await contents.executeJavaScript(`(() => {
      if (window.rolecallSaving(true)) return false;
      const form = document.createElement("form");
      form.setAttribute("hx-post", "late-save");
      form.setAttribute("hx-swap", "none");
      document.body.append(form);
      htmx.process(form);
      form.requestSubmit();
      return true;
    })()`);
    assert.ok(heldBack, "The page already had an unanswered save");
    reloadPrompt();
    return { response };
  };
  const next = path.join(__dirname, '..', 'Workspace café "quoted"\n');
  await cp(path.join(__dirname, '../untouched'), next, { recursive: true });
  const config = path.join(process.env.XDG_CONFIG_HOME, "rolecall/config.toml");
  const previous = await readFile(config, "utf8");
  let picks = 0;
  dialog.showOpenDialog = async (parent, options) => {
    assert.equal(parent, window);
    assert.deepEqual(options, {
      title: "Switch Workspace",
      defaultPath: path.join(__dirname, "../workspace"),
      properties: ["openDirectory"],
    });
    if (++picks === 1) return { canceled: true, filePaths: [] };
    return { canceled: false, filePaths: [next] };
  };

  await contents.executeJavaScript('void location.assign("settings?page=folders-and-editor")');
  await waitFor(contents, '!!document.querySelector(\'[hx-post$="/settings/workspace/switch"]\')',
    "The Workspace switch control did not load");
  const clickSwitch = `document.querySelector('[hx-post$="/settings/workspace/switch"]').requestSubmit()`;
  const status = await contents.executeJavaScript(`new Promise((resolve) => {
    document.body.addEventListener("htmx:afterRequest", function answered(event) {
      if (!event.detail.pathInfo.requestPath.endsWith("/settings/workspace/switch")) return;
      document.body.removeEventListener("htmx:afterRequest", answered);
      resolve(event.detail.xhr.status);
    });
    setTimeout(() => resolve(0), 5000);
    ${clickSwitch};
  })`);
  assert.equal(status, 204, "Cancelling did not return 204");
  assert.equal(picks, 1, "The picker API was not called");
  assert.equal(await readFile(config, "utf8"), previous, "Cancelling changed the Workspace setting");

  // Hold a second POST at the browser's network API. The switch's own 204 must arrive
  // while this request is unanswered, with the window still on Settings.
  let holdResponse;
  const held = new Promise((resolve) => { holdResponse = resolve; });
  const switched = new Promise((resolve) => {
    contents.session.webRequest.onHeadersReceived({
      urls: ["*://127.0.0.1/*/held-save", "*://127.0.0.1/*/late-save", "*://127.0.0.1/*/settings/workspace/switch"],
    }, ({ url, statusCode, responseHeaders }, continueResponse) => {
      if (url.endsWith("/held-save")) holdResponse(() => continueResponse({}));
      else if (url.endsWith("/late-save")) lateResponse(() => continueResponse({}));
      else {
        continueResponse({});
        resolve({ statusCode, responseHeaders });
      }
    });
  });
  await contents.executeJavaScript('void fetch("held-save", { method: "POST" })');
  const release = await held;
  let signedIn = false;
  contents.session.webRequest.onSendHeaders(({ url }) => {
    if (new URL(url).searchParams.has("t")) signedIn = true;
  });
  const opening = [];
  const origin = new URL(contents.getURL()).origin;
  const record = ({ url, isMainFrame }) => {
    if (isMainFrame && new URL(url).origin === origin) opening.push(url);
  };
  contents.on("did-start-navigation", record);
  try {
    await contents.executeJavaScript(clickSwitch);
    const response = await switched;
    assert.equal(response.statusCode, 204);
    assert.ok(!Object.keys(response.responseHeaders).some((key) => key.toLowerCase() === "hx-redirect"));
    await delay(100);
    assert.equal(opening.length, 0, "The window navigated while another POST was unanswered");
    const opened = [];
    shell.openExternal = async (url) => { opened.push(url); };
    await contents.executeJavaScript(`(() => {
      const link = Object.assign(document.createElement("a"), {
        href: "https://example.test/while-saving",
        textContent: "Example job",
      });
      document.body.append(link);
      link.focus();
    })()`);
    contents.sendInputEvent({ type: "keyDown", keyCode: "Enter" });
    contents.sendInputEvent({ type: "keyUp", keyCode: "Enter" });
    await until(() => opened.length > 0, "The external link did not open while saving");
    assert.deepEqual(opened, ["https://example.test/while-saving"]);
    assert.ok(new URL(contents.getURL()).pathname.endsWith("/settings"), "An outside link left the app page");
    assert.ok((await readFile(config, "utf8")).includes(JSON.stringify(next)), "The chosen path was altered");
  } finally {
    release();
  }
  await Promise.race([prompted, delay(5000).then(() => assert.fail("Reload skipped review of the other save"))]);
  const releaseLate = await Promise.race([lateSave, delay(5000).then(() => assert.fail("The held-back save was never sent"))]);
  try {
    assert.equal(opening.length, 0, "The window navigated before the held-back save was answered");
  } finally {
    releaseLate();
  }
  await waitFor(contents, '(document.querySelector("#today") ? "Today" : document.querySelector("h1")?.textContent.trim()) === "Today"',
    "Today did not load after switching Workspace");
  contents.off("did-start-navigation", record);
  assert.ok(signedIn, "Reload did not use a sign-in link");
  assert.ok(opening.length, "The window did not navigate upon reload");
  assert.ok(opening.every((raw) => !new URL(raw).searchParams.has("t")), "A sign-in token reached a navigation");
  assert.ok(!await contents.executeJavaScript('new URL(location.href).searchParams.has("t")'));
  console.log("Folder cancel and selection worked. Reload waited for the unanswered POST.");
}

async function openJobLink(contents) {
  const messages = [];
  let answer = 0;
  let held;
  dialog.showMessageBox = async (_window, options) => {
    messages.push(options);
    if (held) await held;
    return { response: answer };
  };
  const opened = [];
  shell.openExternal = async (url) => { opened.push(url); };
  let childWindows = 0;
  const countWindow = () => childWindows++;
  contents.on("did-create-window", countWindow);
  try {
    const target = await contents.executeJavaScript(`(() => {
      const link = Object.assign(document.createElement("a"), {
        id: "external-link-test",
        href: "https://example.test/jobs/observatory",
        target: "_blank",
        textContent: "Example job",
      });
      link.style.cssText = "position:fixed;top:0;left:0;z-index:10000;background:white";
      document.body.append(link);
      const { x, y, width, height } = link.getBoundingClientRect();
      return { x: Math.round(x + width / 2), y: Math.round(y + height / 2) };
    })()`);
    const link = 'document.getElementById("external-link-test")';
    const requestLink = () => contents.executeJavaScript(`void ${link}.click()`);
    let release;
    held = new Promise(resolve => { release = resolve; });
    await requestLink();
    await requestLink();
    assert.equal(childWindows, 0, "The app created a new window");
    assert.deepEqual(opened, [], "A link opened before confirmation");
    assert.deepEqual(messages.map(m => m.message), ["Open this link?"]);
    assert.equal(messages[0].buttons[messages[0].defaultId], "Cancel");
    assert.equal(messages[0].cancelId, messages[0].defaultId);
    assert.equal(messages[0].detail, "Host: example.test\nAddress: https://example.test/jobs/observatory");
    held = undefined;
    release();
    await requestLink();
    await requestLink();
    assert.equal(messages.length, 2, "Two refusals must suspend confirmations");

    async function expectLink(label, activate) {
      await activate();
      await until(() => opened.length > 0, label + " did not open the link", 2000);
      assert.deepEqual(opened.splice(0), ["https://example.test/jobs/observatory"], label);
      assert.equal(childWindows, 0, "The app created a new window");
    }
    function click(button, modifiers = []) {
      const event = { ...target, button, modifiers, clickCount: 1 };
      contents.sendInputEvent({ ...event, type: "mouseDown" });
      contents.sendInputEvent({ ...event, type: "mouseUp" });
    }
    await expectLink("Left click", () => click("left"));
    await expectLink("Ctrl+click", () => click("left", ["control"]));
    await expectLink("Middle click", () => click("middle"));
    await contents.executeJavaScript(`void (${link}.target = "_self")`);
    await expectLink("Same-window link", () => click("left"));
    await contents.executeJavaScript(`void (${link}.target = "_blank")`);
    await expectLink("Enter", async () => {
      await contents.executeJavaScript(`void ${link}.focus()`);
      contents.sendInputEvent({ type: "keyDown", keyCode: "Enter" });
      contents.sendInputEvent({ type: "keyUp", keyCode: "Enter" });
    });

    async function expectConfirmation(label) {
      const before = messages.length;
      await requestLink();
      assert.equal(messages.length, before + 1, label);
      assert.equal(messages.at(-1).message, "Open this link?", label);
      assert.deepEqual(opened, [], label);
    }
    const input = (key, isAutoRepeat = false) =>
      contents.emit("before-input-event", {}, { type: "keyDown", key, isAutoRepeat });
    await expectConfirmation("An input grant must be single use");
    input("Enter");
    await delay(1100);
    await expectConfirmation("Input must expire");
    contents.emit("input-event", {}, { type: "gestureTap" });
    await expectLink("Tap", requestLink);
    input("Enter", true);
    await expectConfirmation("Auto-repeat must not grant input");
    input("Enter");
    contents.emit("did-navigate", {}, contents.getURL());
    await expectConfirmation("Navigation must clear the input grant");
    input("Enter");
    await expectLink("Enter grant", requestLink);
    input("a");
    await expectConfirmation("Typing must not grant input");
    answer = 1;
    await expectLink("Confirmed link", requestLink);
    answer = 0;

    for (const address of [
      "https://example.test/" + "a".repeat(700),
      "https://example.test/" + "section/".repeat(100),
    ]) {
      input("Enter");
      await expectLink("Reset refusals", requestLink);
      await contents.executeJavaScript(`void (${link}.href = ${JSON.stringify(address)})`);
      await expectConfirmation("Confirm a long address");
      const lines = messages.at(-1).detail.split("\n");
      assert.equal(lines[0], "Host: example.test");
      assert.equal(lines.at(-1), "(Address shortened)");
      assert.ok(lines.every(line => line.length <= 80));
      assert.ok(lines.length <= 8, `The message has ${lines.length} lines`);
      await contents.executeJavaScript(`void (${link}.href = "https://example.test/jobs/observatory")`);
    }

    // The end of one long part of a host must not look like a host of its own.
    input("Enter");
    await expectLink("Reset refusals", requestLink);
    const host = `${"a".repeat(60)}.${"b".repeat(9)}.notbank.example`;
    await contents.executeJavaScript(`void (${link}.href = "https://${host}/")`);
    await expectConfirmation("Confirm a long host");
    assert.deepEqual(messages.at(-1).detail.split("\n").slice(0, 2),
      [`Host: ${"a".repeat(60)}.${"b".repeat(9)}.`, "notbank.example"]);
    input("Enter");
    await contents.executeJavaScript(`void (${link}.href = "https://" + "a.".repeat(3000) + "example/")`);
    await requestLink();
    assert.equal(messages.at(-1).message, "This link is too long to open.");
    assert.ok(messages.at(-1).detail.split("\n").length <= 11, "A long host makes the message too tall");
    await contents.executeJavaScript(`void (${link}.href = "https://example.test/jobs/observatory")`);

    input("Enter");
    await expectLink("Reset refusals", requestLink);
    const beforeRefusals = messages.length;
    for (const address of ["http://example.test/", "mailto:jobs" + "@example.test",
      "https://example.test/".padEnd(8001, "a")]) {
      await contents.executeJavaScript(`void (${link}.href = ${JSON.stringify(address)})`);
      await requestLink();
    }
    assert.equal(messages.length, beforeRefusals + 2, "Invalid links share the refusal limit");
    assert.ok(messages.slice(-2).every(message => message.buttons.includes("Copy address")));
    assert.deepEqual(opened, []);
    input("Enter");
    await contents.executeJavaScript(`void (${link}.href = "https://example.test/jobs/observatory")`);
    await expectLink("Reset refusals", requestLink);
    await contents.executeJavaScript(`void (${link}.href = "https://example.test/".padEnd(8001, "a"))`);
    await requestLink();
    assert.equal(messages.at(-1).message, "This link is too long to open.");

    for (const length of [8000, 8001]) {
      const url = "https://example.test/".padEnd(length, "a");
      await contents.executeJavaScript(`void (${link}.href = ${JSON.stringify(url)})`);
      click("left");
      if (length === 8000) {
        await until(() => opened.length > 0, "An 8,000-character link did not open");
        assert.equal(opened.pop().length, length);
      } else {
        await until(() => messages.at(-1).buttons.includes("Copy address"), "No long-link message");
        assert.deepEqual(opened, [], "An oversized link opened");
      }
    }

    // Keep checking the URL rules with input, so the input guard cannot mask a regression.
    for (const url of ["http://example.test/", "https://user:pass" + "@example.test/"]) {
      await contents.executeJavaScript(`void (${link}.href = ${JSON.stringify(url)})`);
      click("left");
      await delay(100);
      assert.deepEqual(opened, [], "An invalid external URL opened");
    }
    await contents.executeJavaScript(`void ${link}.remove()`);
  } finally {
    contents.off("did-create-window", countWindow);
  }
  console.log("External links respect input, confirmation, and the address limit.");
}

async function changeTheme(window, mode) {
  const contents = window.webContents;
  await clickWhenReady(contents, `#f-config-theme button[value="${mode}"]`);
  await until(async () => nativeTheme.themeSource === mode &&
    await contents.executeJavaScript(`document.documentElement.classList.contains(${JSON.stringify(mode)}) === ${mode !== "system"}`),
  `The window did not apply the ${mode} theme`);
  const dark = mode === "dark" || mode === "system" && nativeTheme.shouldUseDarkColors;
  assert.equal(window.getBackgroundColor().toLowerCase(), dark ? "#1d211f" : "#fbfaf3",
    `The window background did not follow the ${mode} theme`);
}

async function downloadFiles(window) {
  const contents = window.webContents;
  await contents.executeJavaScript('document.querySelector(\'nav[aria-label="Work"] a[href$="/preparing"]\').click()');
  await waitFor(contents, 'document.querySelector("h1")?.textContent.trim() === "Preparing"', "Preparing did not load");
  const href = await contents.executeJavaScript(`(async () => {
    for (const row of document.querySelectorAll("#row-list a[href*='app=']")) {
      const response = await fetch(row.href);
      const html = await response.text();
      if (html.includes('id="download-every-pdf"')) return row.href;
    }
    return "";
  })()`);
  assert.ok(href, "No fictional Application with built PDFs was available");
  await contents.executeJavaScript(`location.assign(${JSON.stringify(href)})`);
  const builtPDF = '#documents .menu-list button[hx-post*="/files/download?"][hx-post*="kind=pdf"]';
  await waitFor(contents, `!!document.querySelector('${builtPDF}')`, "The Application PDFs did not load");
  const details = await contents.executeJavaScript(`(() => {
    const button = document.querySelector('${builtPDF}');
    return { name: button.title, href: button.getAttribute("hx-post") };
  })()`);
  assert.ok(details.name, "There was no built PDF to download");
  const selected = process.env.ROLECALL_TEST_DOWNLOADS;
  const downloadPDF = async () => {
    await contents.executeJavaScript(`void (document.querySelector('${builtPDF}').closest("details").open = true)`);
    await clickWhenReady(contents, builtPDF);
  };

  // A missing folder gives a clear reason and offers the native folder picker.
  await downloadPDF();
  await waitFor(contents, '!!document.querySelector("#dialog-body .error-text")', "The missing Downloads folder was not explained");
  const folderError = await contents.executeJavaScript('document.querySelector("#dialog-body .error-text").textContent');
  assert.match(folderError, /does not exist/);
  dialog.showOpenDialog = async (_parent, options) => {
    assert.equal(options.title, "Choose Downloads folder");
    return { canceled: false, filePaths: [selected] };
  };
  await clickWhenReady(contents, "#dialog-body button.button-primary");
  await waitFor(contents, 'document.querySelector("#feedback")?.textContent.includes("Saved Downloads:")',
    "The Downloads folder picker did not save the chosen folder");
  const savedPath = path.join(selected, details.name);
  await downloadPDF();
  await until(() => existsSync(savedPath), "The chosen folder did not receive the PDF");
  await waitFor(contents, 'document.querySelector("#feedback")?.textContent.includes("Saved ")',
    "The downloaded PDF did not report a save");
  const original = readFileSync(savedPath);

  // A clash pauses for the Owner and Skip keeps the existing bytes.
  await downloadPDF();
  await waitFor(contents, 'document.querySelector("#dialog-body")?.textContent.includes("already exists")',
    "A single-file name clash was not shown");
  await clickWhenReady(contents, '#dialog-body button[name="action"][value="skip"]');
  await waitFor(contents, 'document.querySelector("#feedback")?.textContent.includes("Skipped")',
    "The Owner could not keep the existing file");
  assert.deepEqual(readFileSync(savedPath), original, "Skip replaced the existing file");

  // Download all warns about the same name, then records the Owner's choice.
  await contents.executeJavaScript('void (document.getElementById("all-files").open = true)');
  await clickWhenReady(contents, "#download-every-pdf");
  await waitFor(contents, 'document.querySelector("#dialog-body")?.textContent.includes("already exists")',
    "Download all did not warn about a name clash");
  await clickWhenReady(contents, '#dialog-body button[name="action"][value="skip"]');
  await waitFor(contents, 'document.querySelector("#feedback")?.textContent.includes("Skipped")',
    "Download all did not finish after the clash choice");
  await clickWhenReady(contents, '#feedback button[aria-label^="Reveal"]');
  await until(async () => existsSync(process.env.ROLECALL_TEST_REVEAL_LOG) ||
    await contents.executeJavaScript('document.querySelector("#feedback")?.textContent.includes("Could not reveal file")'),
  "Show in folder did not reach the file manager");
  assert.ok(existsSync(process.env.ROLECALL_TEST_REVEAL_LOG),
    await contents.executeJavaScript('document.querySelector("#feedback")?.textContent || "Show in folder failed"'));
  const revealLog = readFileSync(process.env.ROLECALL_TEST_REVEAL_LOG, "utf8");
  assert.ok(readdirSync(selected).some((name) => revealLog.includes("file://" + encodeURI(path.join(selected, name)))),
    "Show in folder did not reach the file-manager stand-in");
  assert.deepEqual(readFileSync(savedPath), original, "Download all replaced a file without the Owner choosing Replace");

  // Hold the native download response after Go has copied the file. Closing must wait
  // until the page has received the answer to its POST.
  rmSync(selected, { recursive: true, force: true });
  mkdirSync(selected, { recursive: true });
  let release;
  const held = new Promise((resolve) => {
    contents.session.webRequest.onHeadersReceived({ urls: ["http://127.0.0.1/*"] }, (details, callback) => {
      if (new URL(details.url).pathname.endsWith("/files/download")) {
        resolve(() => callback({}));
      } else callback({});
    });
  });
  await downloadPDF();
  release = await held;
  const closed = once(window, "closed");
  window.close();
  await delay(250);
  assert.ok(!window.isDestroyed(), "The window closed while a download POST was unanswered");
  assert.match(window.getTitle(), /^Saving…/, "The window did not show that the download was still in progress");
  release();
  await until(() => !window.isDestroyed() && !window.getTitle().startsWith("Saving"),
    "The window did not clear its saving state after the download answer");
  window.close();
  await Promise.race([closed, delay(5000).then(() => assert.fail("The window stayed open after the download answer"))]);
  assert.ok(existsSync(savedPath), "The held download did not finish saving before close");
  console.log("Theme changes, one-file and all-file downloads, clash choices, folder picking and close during a download worked.");
}

async function dropOnPage(contents) {
  const url = "https://example.test/drop";
  const link = { items: [{ mimeType: "text/uri-list", data: url }, { mimeType: "text/plain", data: url }] };
  const drop = async ({ x, y }, data) => {
    for (const type of ["dragEnter", "dragOver", "drop"]) {
      await contents.debugger.sendCommand("Input.dispatchDragEvent", {
        type, x, y, data: { ...data, dragOperationsMask: 1 },
      });
    }
  };
  const targets = await contents.executeJavaScript(`(() => {
    const input = document.createElement("input");
    input.id = "drop-test";
    input.style = "position: fixed; left: 50%; top: 50%";
    document.body.append(input); // outside the record, which a live refresh redraws
    const { left, top, bottom } = input.getBoundingClientRect();
    return { field: { x: left + 10, y: top + 10 }, page: { x: left + 10, y: bottom + 10 } };
  })()`);
  contents.debugger.attach();
  try {
    await drop(targets.field, link);
    assert.equal(await contents.executeJavaScript('document.querySelector("#drop-test").value'), url);
    await drop(targets.page, link);
    await drop(targets.page, { items: [], files: [__filename] });
  } finally {
    contents.debugger.detach();
  }
}

async function readAd(contents, href) {
  const opened = [];
  shell.openExternal = async (url) => { opened.push(url); };
  dialog.showMessageBox = async () => ({ response: 0 });
  const downloads = [];
  contents.session.on("will-download", (event) => {
    event.preventDefault();
    downloads.push(true);
  });
  await contents.executeJavaScript(`void location.assign(${JSON.stringify(href)})`);
  const ad = '[...document.querySelectorAll(".prose")].find(el => el.innerText.includes("EndOfFictionalAd508"))';
  await waitFor(contents, '!!' + ad, "The full job ad did not load");
  const before = contents.getURL();
  const links = await contents.executeJavaScript(`(() => {
    const ad = ${ad};
    if (ad.querySelector("script,img,form,iframe,meta,[onerror],[download]")) return null;
    const links = [...ad.querySelectorAll("a")];
    for (const link of links) link.click();
    return links.map(a => a.protocol);
  })()`);
  assert.deepEqual(links, ["http:", "mailto:"]);
  await dropOnPage(contents);
  await delay(100);
  assert.ok(contents.getURL() === before, "The ad replaced the page");
  assert.equal(await contents.executeJavaScript("Boolean(window.adRan)"), false);
  assert.deepEqual(opened, []);
  assert.deepEqual(downloads, []);
  console.log("The hostile job ad stayed text. No file, download or browser opened.");
}

// The window must not even connect to a second local service. Count connections
// and datagrams without reading any data or answering the peer.
async function checkPeerTraffic(contents) {
  const traffic = new Set();
  const tcp = require("node:net").createServer((socket) => {
    traffic.add("TCP");
    socket.destroy();
  });
  const udp = require("node:dgram").createSocket("udp4");
  udp.on("message", () => traffic.add("UDP"));
  tcp.listen(0, "127.0.0.1");
  udp.bind(0, "127.0.0.1");
  await Promise.all([once(tcp, "listening"), once(udp, "listening")]);
  try {
    await contents.executeJavaScript(`(async () => {
      const peer = new RTCPeerConnection({
        iceTransportPolicy: "relay",
        iceServers: [{
          urls: ["turn:127.0.0.1:${tcp.address().port}?transport=tcp",
                 "turn:127.0.0.1:${udp.address().port}?transport=udp"],
          username: "fixture", credential: "fixture",
        }],
      });
      try {
        peer.createDataChannel("test");
        await peer.setLocalDescription(await peer.createOffer());
        await new Promise(resolve => setTimeout(resolve, 2000));
      } finally {
        peer.close();
      }
    })()`);
    assert.deepEqual([...traffic], [], "Unexpected WebRTC traffic over " + [...traffic].join(", "));
  } finally {
    tcp.close();
    udp.close();
  }
}

async function checkNetwork(window) {
  const contents = window.webContents;
  const server = createServer((_request, response) => response.end("control"));
  server.listen(0, "127.0.0.1");
  await once(server, "listening");
  try {
    const other = "http://127.0.0.1:" + server.address().port;
    // Main-process fetch uses the same session but bypasses the Go page's CSP.
    await assert.rejects(contents.session.fetch(other), /ERR_BLOCKED_BY_CLIENT/);
    if (process.env.ROLECALL_TEST_ORIGINS) {
      // A real extra request outside the window's partition must show up in NetLog.
      await (await session.defaultSession.fetch(other)).text();
      await writeFile(process.env.ROLECALL_TEST_ORIGINS, JSON.stringify({
        origin: new URL(contents.getURL()).origin, control: other,
      }));
    }
    assert.equal(contents.session.isPersistent(), false, "contents.session.isPersistent");
    assert.equal(contents.session.isSpellCheckerEnabled(), false, "contents.session.isSpellCheckerEnabled");
    assert.equal(crashReporter.getUploadToServer(), false, "crashReporter.getUploadToServer");
    assert.equal(await contents.executeJavaScript(
      'navigator.permissions.query({ name: "geolocation" }).then(p => p.state)'), "denied");
    assert.equal(await contents.executeJavaScript("Notification.requestPermission()"), "denied");
    assert.equal(await contents.executeJavaScript(
      'navigator.permissions.query({ name: "clipboard-read" }).then(p => p.state)'), "denied",
    "Clipboard reading must be denied");
    window.focus();
    contents.focus();
    assert.equal(await contents.executeJavaScript(
      'navigator.clipboard.readText().then(() => "allowed", error => error.name)', true),
    "NotAllowedError", "An activated page must not read the clipboard");
  } finally {
    server.close();
    server.closeAllConnections();
  }
}

async function checkUpdateCorner(contents) {
  // The dev build has no published release. Fake the loopback fragments while exercising
  // the real scripts, layout and page navigation in the sandboxed renderer.
  await contents.executeJavaScript(`(() => {
    const corner = document.getElementById("update-corner");
    document.getElementById("update-notice").remove();
    const trigger = document.createElement("button");
    trigger.id = "update-trigger";
    trigger.dataset.updateOpen = "";
    trigger.dataset.version = "v1.2.0";
    trigger.textContent = "Update";
    const wrapper = document.getElementById("update-button");
    wrapper.hidden = false;
    wrapper.append(trigger);

    const fetchPage = window.fetch;
    window.fetch = (url, options) => {
      if (String(url).startsWith(new URL(corner.dataset.cardUrl, location.href).href)) {
        const version = new URL(url).searchParams.get("version");
        return Promise.resolve(new Response('<section id="update-card" data-version="' + version + '"><h2 tabindex="-1">Changes</h2></section>'));
      }
      return fetchPage(url, options);
    };

    trigger.click();
  })()`);
  await waitFor(contents, 'document.activeElement?.textContent === "Changes"', "Update did not open and focus the card");
  await contents.executeJavaScript(`(() => {
    const trigger = document.getElementById("update-trigger");
    trigger.dataset.version = "v1.3.0";
    trigger.dispatchEvent(new Event("htmx:afterSettle", { bubbles: true }));
  })()`);
  await waitFor(contents, 'document.getElementById("update-card")?.dataset.version === "v1.3.0"',
    "A newer release did not refresh the open card");
  assert.equal(await contents.executeJavaScript(`(() => {
    const input = document.createElement("input");
    document.getElementById("main").prepend(input);
    input.focus();
    input.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true }));
    const kept = document.activeElement === input && Boolean(document.getElementById("update-card"));
    input.remove();
    document.getElementById("update-trigger").focus();
    document.getElementById("update-trigger").dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true }));
    return kept && !document.getElementById("update-card");
  })()`), true, "Escape must affect the card only from an update control or the body");

  await contents.executeJavaScript(`(() => {
    const notice = document.createElement("section");
    notice.dataset.cornerPopUp = "";
    const message = document.createElement("p");
    message.dataset.popUpMessage = "";
    message.textContent = "Fictional update";
    notice.append(message);
    document.getElementById("corner-pop-ups").dispatchEvent(
      new CustomEvent("rolecall:show-pop-up", { detail: notice }));
  })()`);
  await waitFor(contents, 'document.getElementById("corner-announcement").textContent === "Fictional update"',
    "The pop-up was not announced");
  await contents.executeJavaScript('void location.assign("leads")');
  await waitFor(contents, 'location.pathname.endsWith("/leads") && document.querySelector("[data-corner-pop-up]")?.textContent === "Fictional update"',
    "Navigation lost the pop-up");
  assert.equal(await contents.executeJavaScript('document.getElementById("corner-announcement").textContent'), "",
    "Navigation announced the same pop-up twice");
  await contents.executeJavaScript('document.getElementById("corner-pop-ups").dispatchEvent(new Event("rolecall:dismiss-pop-up"))');
}

async function test(window) {
  assert.ok(app.commandLine.hasSwitch("no-proxy-server"));
  assert.ok(app.commandLine.hasSwitch("disable-background-networking"));
  assert.equal(app.commandLine.getSwitchValue("host-resolver-rules"), "MAP * ~NOTFOUND, EXCLUDE 127.0.0.1");
  assert.equal(accelerationDisabled, !compareAccelerationOn, "Hardware acceleration must default to off");
  const contents = window.webContents;
  // Today's own heading is the date.
  const screen = (name) => `(document.querySelector("#today") ? "Today" : document.querySelector("h1")?.textContent.trim()) === ${JSON.stringify(name)}`;
  await waitFor(contents, screen("Today"), "Today did not load");
  assert.equal(nativeTheme.themeSource, "dark", "The saved theme was not set before the window opened");
  assert.equal(window.getBackgroundColor().toLowerCase(), "#1d211f", "The dark window background flashed light");
  await contents.executeJavaScript('void location.assign("settings?page=appearance")');
  await waitFor(contents, screen("Settings"), "Settings did not load");
  await changeTheme(window, "light");
  await changeTheme(window, "system");
  await changeTheme(window, "dark");
  await contents.executeJavaScript('void location.assign("today")');
  await waitFor(contents, screen("Today"), "Today did not load again");
  // Exercise the same nativeTheme event Electron receives when the system appearance changes.
  nativeTheme.themeSource = "light";
  nativeTheme.emit("updated");
  assert.equal(window.getBackgroundColor().toLowerCase(), "#fbfaf3", "The system theme update did not refresh the window background");
  nativeTheme.themeSource = "dark";
  nativeTheme.emit("updated");
  assert.equal(window.getBackgroundColor().toLowerCase(), "#1d211f", "The dark system update did not refresh the window background");
  assert.ok(await contents.executeJavaScript('typeof require === "undefined" && typeof process === "undefined"'),
    "The page has access to Node");
  const { sandbox, contextIsolation, nodeIntegration, webviewTag } = contents.getLastWebPreferences();
  assert.equal(webviewTag, false, "The webview tag must be disabled");
  // Electron omits the window preload path from getLastWebPreferences().
  assert.ok(!contents._getPreloadScript(), "The app page must have no preload script");
  assert.deepEqual(contents.session.getPreloadScripts(), [], "The app session must have no preload scripts");
  assert.equal(contents.getWebRTCIPHandlingPolicy(), "disable_non_proxied_udp",
    "The app window must disable non-proxied WebRTC UDP");
  assert.deepEqual({ sandbox, contextIsolation, nodeIntegration },
    { sandbox: true, contextIsolation: true, nodeIntegration: false }, "A page protection is off");
  assert.ok(await contents.executeJavaScript('!new URL(location.href).searchParams.has("t")'),
    "The sign-in token is still in the page address");
  if (process.env.ROLECALL_TEST_SCREENSHOT) {
    await contents.executeJavaScript("document.fonts.ready.then(() => true)");
    await writeFile(process.env.ROLECALL_TEST_SCREENSHOT, (await contents.capturePage()).toPNG());
  }
  console.log("Today loaded.");

  if (process.env.ROLECALL_TEST_IDLE) {
    await writeFile(process.env.ROLECALL_TEST_IDLE, JSON.stringify({
      renderer: contents.getOSProcessId(),
      compositing: app.getGPUFeatureStatus().gpu_compositing,
    }));
    process.stdin.once("data", () => window.close());
    return;
  }

  await checkUpdateCorner(contents);
  await waitFor(contents, screen("Leads"), "Navigation to Leads did not work");
  console.log("Navigated to Leads.");

  const hasLead = `Boolean(${leadRow})`;
  assert.ok(!await contents.executeJavaScript(hasLead), "The fictional Lead already exists");
  await checkNetwork(window);
  await checkPeerTraffic(contents);
  await captureLead();
  await waitFor(contents, hasLead, "The Lead did not appear through live refresh");
  console.log("Leads refreshed after an MCP write.");
  await contents.executeJavaScript(`${leadRow}.querySelector("button.row-title").click()`);
  const href = await waitFor(contents, 'document.querySelector(".summary > a")?.href', "The Lead did not open in its row");
  await readAd(contents, href);
  contents.emit("before-input-event", {}, { type: "keyDown", key: "Enter", isAutoRepeat: false });
  await contents.executeJavaScript('document.querySelector(\'nav[aria-label="Work"] a[href$="/today"]\').click()');
  await waitFor(contents, screen("Today"), "Navigation back to Today did not work");
  await openJobLink(contents);
  const today = new URL(contents.getURL());
  const isToday = (address) => {
    const url = new URL(address);
    return url.origin === today.origin && url.pathname === today.pathname;
  };
  const blankNavigation = once(contents, "did-navigate");
  const blankLoad = window.loadURL("about:blank").catch(error => {
    if (error.code !== "ERR_ABORTED") throw error;
  });
  assert.equal((await blankNavigation)[1], "about:blank");
  await blankLoad;
  await until(() => isToday(contents.getURL()), "The window did not return to Today", 2000);
  await waitFor(contents, screen("Today"), "Today did not render after recovery");
  let recovered = false;
  const recordRecovery = (_event, url) => { recovered ||= isToday(url); };
  contents.on("did-navigate", recordRecovery);
  try {
    await assert.rejects(window.loadURL("about:srcdoc"));
    await until(() => recovered, "The window did not recover from a failed navigation", 2000);
    await waitFor(contents, screen("Today"), "Today did not render after a failed navigation");
  } finally {
    contents.off("did-navigate", recordRecovery);
  }
  await switchWorkspace(window);
  await downloadFiles(window);
}

app.on("browser-window-created", (_event, window) => {
  if (window.getTitle() !== "Rolecall") return; // a notice that Rolecall is starting
  window.webContents.on("did-start-navigation", ({ url }) => {
    if (new URL(url).searchParams.has("t")) {
      console.error("A sign-in token reached a navigation.");
      app.exit(1);
    }
  });
  test(window).catch((error) => {
    // Electron load errors can contain the single-use sign-in link.
    const message = error instanceof assert.AssertionError ? error.message : `${error.name}: ${error.message}`;
    console.error(message.replace(/http:\/\/127\.0\.0\.1:[^\s'"`]+/g, "[local address]"));
    app.exit(1);
  });
});
require("../main.js");
