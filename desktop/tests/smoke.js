const assert = require("node:assert/strict");
const { spawn } = require("node:child_process");
const { once } = require("node:events");
const { cp, readFile, writeFile } = require("node:fs/promises");
const path = require("node:path");
const { createInterface } = require("node:readline");
const { setTimeout: delay } = require("node:timers/promises");
const { createServer } = require("node:http");
const { app, crashReporter, dialog, shell, session } = require("electron");

const lead = "Observatory Systems Engineer <b>Lead</b>";
const company = "Example Observatory <img src=x onerror=window.adRan=true>";
const leadLink = `[...document.querySelectorAll("a.queue-row")].find(a =>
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
      const result = await contents.executeJavaScript(expression);
      if (result) return result;
    }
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
    await contents.executeJavaScript('void location.assign("https://example.test/while-saving")');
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
  await waitFor(contents, 'document.querySelector("h1")?.textContent.trim() === "Today"',
    "Today did not load after switching Workspace");
  contents.off("did-start-navigation", record);
  assert.ok(signedIn, "Reload did not use a sign-in link");
  assert.ok(opening.length, "The window did not navigate upon reload");
  assert.ok(opening.every((raw) => !new URL(raw).searchParams.has("t")), "A sign-in token reached a navigation");
  assert.ok(!await contents.executeJavaScript('new URL(location.href).searchParams.has("t")'));
  console.log("Folder cancel and selection worked. Reload waited for the unanswered POST.");
}

async function openJobLink(contents) {
  dialog.showMessageBox = async () => ({ response: 0 });
  const opened = [];
  shell.openExternal = async (url) => { opened.push(url); };
  await contents.executeJavaScript(`void (() => {
    const link = Object.assign(document.createElement("a"), {
      href: "https://example.test/jobs/observatory",
      target: "_blank",
    });
    document.body.append(link);
    link.click();
    for (const url of ["http://example.test/", "file:///tmp/fictional", "javascript:void(0)",
      "data:text/html,fictional", "custom:fictional", "https://user:pass@localhost/"]) window.open(url);
    window.open("https://example.test/another");
  })()`);
  assert.deepEqual(opened, ["https://example.test/jobs/observatory", "https://example.test/another"]);
  console.log("HTTPS links opened in the browser stand-in. Other schemes and credentials were refused.");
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
  await contents.executeJavaScript(`void (() => {
    const url = new URL(${JSON.stringify(href)});
    url.searchParams.set("tab", "jd");
    location.assign(url);
  })()`);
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

async function checkNetwork(contents) {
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
  const screen = (name) => `document.querySelector("h1")?.textContent.trim() === ${JSON.stringify(name)}`;
  await waitFor(contents, screen("Today"), "Today did not load");
  assert.ok(await contents.executeJavaScript('typeof require === "undefined" && typeof process === "undefined"'),
    "The page has access to Node");
  const { sandbox, contextIsolation, nodeIntegration } = contents.getLastWebPreferences();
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

  const hasLead = `Boolean(${leadLink})`;
  assert.ok(!await contents.executeJavaScript(hasLead), "The fictional Lead already exists");
  await checkNetwork(contents);
  await captureLead();
  const href = await waitFor(contents, `${leadLink}?.href`, "The Lead link did not appear through live refresh");
  console.log("Leads refreshed after an MCP write.");
  await readAd(contents, href);
  await contents.executeJavaScript('document.querySelector(\'nav[aria-label="Work"] a[href$="/today"]\').click()');
  await waitFor(contents, screen("Today"), "Navigation back to Today did not work");
  await openJobLink(contents);
  await switchWorkspace(window);
  window.close();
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
    console.error(error instanceof assert.AssertionError ? error.message : "The desktop smoke test failed.");
    app.exit(1);
  });
});
require("../main.js");
