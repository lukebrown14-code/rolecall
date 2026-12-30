const assert = require("node:assert/strict");
const { spawn } = require("node:child_process");
const { once } = require("node:events");
const { cp, readFile, writeFile } = require("node:fs/promises");
const path = require("node:path");
const { createInterface } = require("node:readline");
const { setTimeout: delay } = require("node:timers/promises");
const { app, dialog, shell } = require("electron");

const lead = "Observatory Systems Engineer";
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
    send("tools/call", {
      name: "capture_lead",
      arguments: {
        title: lead,
        company: "Example Observatory",
        track: "SWE",
        url: "https://example.test/jobs/observatory",
        jd_markdown: "# Observatory Systems Engineer\n\nBuild fictional telescope software.",
        jd_completeness: "full",
      },
    }, 2);
    const result = await response(2);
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
    if (!contents.isLoadingMainFrame() && await contents.executeJavaScript(expression)) return;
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

async function test(window) {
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

  await contents.executeJavaScript('document.querySelector(\'nav[aria-label="Work"] a[href$="/leads"]\').click()');
  await waitFor(contents, screen("Leads"), "Navigation to Leads did not work");
  console.log("Navigated to Leads.");

  const hasLead = `document.body.innerText.includes(${JSON.stringify(lead)})`;
  assert.ok(!await contents.executeJavaScript(hasLead), "The fictional Lead already exists");
  await captureLead();
  await waitFor(contents, hasLead, "The new Lead did not appear through live refresh");
  console.log("Leads refreshed after an MCP write.");
  await contents.executeJavaScript('document.querySelector(\'nav[aria-label="Work"] a[href$="/today"]\').click()');
  await waitFor(contents, screen("Today"), "Navigation back to Today did not work");
  await openJobLink(contents);
  await switchWorkspace(window);
  window.close();
}

app.once("browser-window-created", (_event, window) => {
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
