const assert = require("node:assert/strict");
const { spawn } = require("node:child_process");
const { once } = require("node:events");
const { writeFile } = require("node:fs/promises");
const path = require("node:path");
const { createInterface } = require("node:readline");
const { setTimeout: delay } = require("node:timers/promises");
const { app } = require("electron");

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
  window.close();
}

app.once("browser-window-created", (_event, window) => {
  test(window).catch((error) => {
    // Electron load errors can contain the single-use sign-in link.
    console.error(error instanceof assert.AssertionError ? error.message : "The desktop smoke test failed.");
    app.exit(1);
  });
});
require("../main.js");
