// smoke.sh runs from a temporary copy with all Electron folders under this root.
const assert = require("node:assert/strict");
const { existsSync, readdirSync, readFileSync } = require("node:fs");
const path = require("node:path");

const markers = ["Observatory Systems Engineer", "EndOfFictionalAd508", "FictionalCrashMarker508", "Corella Pay"];

module.exports = function checkProfile() {
  const scratch = path.resolve(__dirname, "../..");
  assert.equal(process.env.HOME, path.join(scratch, "home"));
  assert.ok(existsSync(path.join(scratch, "config/Electron")), "Missing test profile");
  for (const folder of ["home", "config", "cache", "share", "state"]) {
    const root = path.join(scratch, folder);
    if (!existsSync(root)) continue;
    for (const file of readdirSync(root, { recursive: true, withFileTypes: true })) {
      if (!file.isFile()) continue;
      const data = readFileSync(path.join(file.parentPath, file.name));
      for (const marker of markers) {
        assert.ok(!data.includes(marker) && !data.includes(marker, 0, "utf16le"), "Workspace text persisted");
      }
    }
  }
};
