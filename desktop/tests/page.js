// What the tests that work a page inside Electron share.
const assert = require("node:assert/strict");
const { spawn } = require("node:child_process");
const { once } = require("node:events");
const path = require("node:path");
const { createInterface } = require("node:readline");
const { setTimeout: delay } = require("node:timers/promises");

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

async function until(check, message, limit = 15_000) {
  const deadline = Date.now() + limit;
  do {
    if (await check()) return;
    await delay(100);
  } while (Date.now() < deadline);
  assert.fail(message);
}

// Works the open Workspace as an AI client does, in a program of its own.
async function asClient(work) {
  const client = spawn(path.join(path.dirname(process.execPath), "rolecall"), ["mcp"]);
  const closed = once(client, "close");
  client.stderr.resume();
  const lines = createInterface({ input: client.stdout })[Symbol.asyncIterator]();
  let id = 0;
  const send = (message) => client.stdin.write(JSON.stringify({ jsonrpc: "2.0", ...message }) + "\n");
  async function request(method, params) {
    send({ method, params, id: ++id });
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
    await request("initialize", {
      protocolVersion: "2025-11-25", capabilities: {}, clientInfo: { name: "desktop-tests", version: "1" },
    });
    send({ method: "notifications/initialized", params: {} });
    await work((name, args) => request("tools/call", { name, arguments: args }));
  } finally {
    client.stdin.end();
    const [code] = await closed;
    assert.equal(code, 0, "MCP process exit status");
  }
}

module.exports = { asClient, until, waitFor };
