// Plays Go for the hidden-display checks of Electron's end of the pipe.
const assert = require("node:assert/strict");
const { writeFileSync } = require("node:fs");
const { createServer } = require("node:http");
const { createInterface } = require("node:readline");

const foreign = createServer((_request, response) => {
  writeFileSync(process.env.ROLECALL_TEST_NATIVE_DONE + ".contacted", "");
  response.writeHead(200, { "Content-Disposition": 'attachment; filename="foreign.pdf"' });
  response.end("fictional foreign file");
});
foreign.listen(0, "127.0.0.1");

const server = createServer((request, response) => {
  const targets = {
    "/redirect": "https://example.test/from-redirect",
    "/refuse": "http://example.test/refused",
  };
  if (request.url === "/local-download") {
    response.writeHead(200, { "Content-Disposition": 'attachment; filename="local.pdf"' });
    response.end("fictional local file");
  } else if (request.url === "/foreign-download") {
    response.writeHead(302, { Location: `http://127.0.0.1:${foreign.address().port}/pdf` }).end();
  } else if (Object.hasOwn(targets, request.url)) {
    response.writeHead(302, { Location: targets[request.url] }).end();
  } else {
    response.writeHead(200, { "Content-Type": "text/html" }).end("<h1>Native actions test</h1>");
  }
});
const messages = createInterface({ input: process.stdin });
const send = (message) => console.log(JSON.stringify(message));

server.listen(0, "127.0.0.1", async () => {
  try {
    const parent = messages[Symbol.asyncIterator]();
    send({ type: "hello", version: "dev" });
    assert.deepEqual(JSON.parse((await parent.next()).value), { type: "start" });
    const address = `http://127.0.0.1:${server.address().port}`;
    send({ type: "ready", url: address + "/?t=test" });
    const requests = [
      { action: "open_external", url: "https://example.test/from-pipe" },
      { action: "open_external", url: "https://user:password@localhost/" },
      { action: "open_external", url: "https:example.test" },
      { action: "open_external", url: "https://example.test/", initial: "/unexpected" },
      { action: "open_external", url: 12 },
      { action: "pick_folder", title: "Choose Workspace", initial: "relative/path" },
      { action: "pick_folder", title: null },
      { action: "set_appearance", mode: "dark" },
      { action: "set_appearance", mode: "blue" },
      { action: "reload", url: "http://localhost:3000/?t=test" },
      { action: "reload", url: address + "/?t=test&other=invalid" },
      { action: "unknown" },
      // Go quotes each command, so the Owner can see every character of it.
      { action: "confirm_editor", command: "" },
      { action: "confirm_editor", command: "code\n--wait" },
      { action: "confirm_editor", command: "code \u202e" },
    ];
    for (const [index, request] of requests.entries()) {
      const id = index + 1;
      send({ type: "request", id, ...request });
      const reply = JSON.parse((await parent.next()).value);
      assert.equal(reply.type, "reply");
      assert.equal(reply.id, id);
      if (index === 0 || index === 7) assert.deepEqual(reply, { type: "reply", id });
      else assert.ok(reply.error, "an invalid action succeeded");
    }
    for (const [id, command] of [[50, '"code"'], [51, '"code ' + "x".repeat(591) + ' END"']]) {
      send({ type: "request", id, action: "confirm_editor", command });
      // The browser must not open over a question, which id 51 leaves open for over a second.
      if (id === 51) {
        send({ type: "request", id: 52, action: "open_external", url: "https://example.test/over-question" });
        const refused = JSON.parse((await parent.next()).value);
        assert.equal(refused.id, 52);
        assert.ok(refused.error, "a link opened over the Editor question");
      }
      const reply = JSON.parse((await parent.next()).value);
      assert.deepEqual(reply, id === 50 ? { type: "reply", id } : { type: "reply", id, approved: true });
    }
    writeFileSync(process.env.ROLECALL_TEST_NATIVE_DONE, "");
    await parent.next(); // Stay until the window and pipe close.
  } catch (error) {
    console.error(error.message);
    process.exitCode = 1;
  } finally {
    foreign.close();
    server.closeAllConnections();
    server.close();
    messages.close();
  }
});
