// Read Chromium's process-wide NetLog through a FIFO. Never put the sign-in URL
// on disk or in a failure message. A FIFO can leave a trailing comma at EOF.
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import { text } from "node:stream/consumers";

let log;
try {
  log = JSON.parse((await text(process.stdin)).replace(/,\s*\]/g, "]"));
} catch {
  assert.fail("Incomplete Chromium network trace");
}
const { origin, control } = JSON.parse(await readFile(process.argv[2], "utf8"));
const types = log.constants.logEventTypes;
const requests = [];
const connections = [];
const proxyAttempts = new Set();
let refused = 0;
for (const { type, params, source, phase } of log.events) {
  if (type === types.URL_REQUEST_START_JOB && params?.url) requests.push(URL.parse(params.url)?.origin);
  if (type === types.TCP_CONNECT_ATTEMPT && params?.address) {
    // The WebRTC check must reach only the dead proxy and get a refusal.
    if (params.address === "127.0.0.1:1") proxyAttempts.add(source.id);
    else connections.push(params.address);
  }
  if (type === types.TCP_CONNECT && phase === log.constants.logEventPhase.PHASE_END && proxyAttempts.has(source.id)) {
    assert.equal(params?.net_error, log.constants.netError.ERR_CONNECTION_REFUSED, "The proxy did not refuse the connection");
    proxyAttempts.delete(source.id);
    refused++;
  }
  // Chromium checks IPv6 routing with UDP connect(), which sends no packet.
  assert.notEqual(type, types.UDP_BYTES_SENT, "Chromium sent a UDP datagram");
}
assert.ok(refused > 0 && !proxyAttempts.size, "Missing proxy refusal");
assert.ok(requests.includes(origin) && connections.includes(new URL(origin).host), "Missing server traffic");
assert.deepEqual(requests.filter((url) => url !== origin), [control], "Expected only the deliberate extra request");
assert.deepEqual(connections.filter((address) => address !== new URL(origin).host), [new URL(control).host]);
console.log("Chromium contacted only Rolecall and the test's second server.");
