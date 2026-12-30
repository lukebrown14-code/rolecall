// smoke.sh runs from a temporary copy with all Electron folders under this root.
const assert = require("node:assert/strict");
const { existsSync, readdirSync, readFileSync } = require("node:fs");
const path = require("node:path");

module.exports = function checkProfile() {
  const scratch = path.resolve(__dirname, "../..");
  assert.equal(process.env.HOME, path.join(scratch, "home"));
  assert.ok(existsSync(path.join(scratch, "config/Electron")), "Missing test profile");
  const markers = ["Observatory Systems Engineer", "EndOfFictionalAd508", "FictionalCrashMarker508",
    "Corella Pay", path.join(scratch, "app/workspace"), path.join(scratch, "app/Workspace café")];
  const bytes = markers.flatMap((value) => [Buffer.from(value), Buffer.from(value, "utf16le")]);
  for (const folder of ["home", "config", "cache", "share", "state", "tmp"]) {
    const root = path.join(scratch, folder);
    if (!existsSync(root)) continue;
    for (const file of readdirSync(root, { recursive: true, withFileTypes: true })) {
      const name = path.join(file.parentPath, file.name);
      // Go records the chosen Workspace here. This file belongs to the test fixture.
      if (name === path.join(scratch, "config/rolecall/config.toml")) continue;
      assert.doesNotMatch(file.name, /\.dmp$/i, "Crash dump left behind");
      assert.ok(!markers.some((marker) => name.includes(marker)), "Workspace text in a file name");
      if (!file.isFile()) continue;
      const data = readFileSync(name);
      assert.ok(!bytes.some((marker) => data.includes(marker)), "Workspace text persisted");
    }
  }
};
