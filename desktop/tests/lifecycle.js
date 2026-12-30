// Ways a run can end. Each must leave nothing running, and a failure must tell the Owner.
// smoke.sh runs this under Node, on the hidden display, with its temporary home and config.
const assert = require("node:assert/strict");
const { spawn } = require("node:child_process");
const { once } = require("node:events");
const { chmodSync, cpSync, existsSync, mkdtempSync, readdirSync, readFileSync, readlinkSync,
  realpathSync, renameSync, writeFileSync } = require("node:fs");
const path = require("node:path");
const { createInterface } = require("node:readline");
const { setTimeout: delay } = require("node:timers/promises");
const { DatabaseSync } = require("node:sqlite");

const root = path.join(__dirname, "..");
const dist = path.join(root, "node_modules/electron/dist");
const goProgram = path.join(dist, "rolecall");

async function until(check, message, limit = 20_000) {
  const deadline = Date.now() + limit;
  for (;;) {
    const found = check();
    if (found) return found;
    assert.ok(Date.now() < deadline, message);
    await delay(50);
  }
}

// Every process started from this Electron: itself, its helpers and the Go program.
function running() {
  return readdirSync("/proc").filter((name) => /^\d+$/.test(name)).flatMap((pid) => {
    try {
      const command = readFileSync(`/proc/${pid}/cmdline`, "utf8");
      return command.includes(dist) ? [{ pid: Number(pid), command }] : [];
    } catch {
      return []; // it ended while being read
    }
  });
}

const goProcess = () => running().find((p) => p.command.startsWith(`${goProgram}\0desktop-pipe`))?.pid;
const nothingRunning = () => until(() => running().length === 0,
  "A process was left running", 15_000);

let cases = 0;
function newWorkspace() {
  const workspace = path.join(root, `workspace-${++cases}`);
  cpSync(path.join(root, "untouched"), workspace, { recursive: true });
  writeFileSync(path.join(process.env.XDG_CONFIG_HOME, "rolecall/config.toml"),
    `workspace = ${JSON.stringify(workspace)}\n`);
  return workspace;
}

function start(env = {}) {
  const sandbox = process.env.ROLECALL_TEST_NO_SANDBOX === "1" ? ["--no-sandbox"] : [];
  const electron = spawn(path.join(dist, "electron"), [...sandbox, path.join(__dirname, "lifecycle-app.js")],
    { env: { ...process.env, ...env }, stdio: ["ignore", "pipe", "inherit"] });
  const lines = [];
  createInterface({ input: electron.stdout }).on("line", (line) => lines.push(line));
  let exit;
  electron.once("exit", (code, signal) => { exit = { code, signal }; });
  return {
    pid: electron.pid,
    exit: () => exit,
    exited: () => until(() => exit, "Electron did not exit"),
    line: (start) => until(() => lines.find((line) => line.startsWith(start)), `No ${start} from Electron`),
    has: (start) => lines.some((line) => line.startsWith(start)),
    async dialog() {
      return JSON.parse((await this.line("DIALOG ")).slice("DIALOG ".length));
    },
  };
}

// The Owner is told, Electron waits for them to read it, then nothing is left.
async function expectFailure(run, message, detail) {
  const shown = await run.dialog();
  assert.match(shown.message, message);
  assert.match(shown.detail, detail);
  assert.ok(!shown.goRunning, "The Go program was left running behind the message");
  await run.line("DIALOG-CLOSED");
  assert.equal((await run.exited()).code, 1, "Electron's exit status after a failure");
  await nothingRunning();
}

// Stands in for the Go program beside Electron while test runs.
async function insteadOfGo(standIn, test) {
  renameSync(goProgram, `${goProgram}.real`);
  try {
    standIn();
    await test();
  } finally {
    renameSync(`${goProgram}.real`, goProgram);
  }
}

function hasTrack(workspace) {
  const database = new DatabaseSync(path.join(workspace, "rolecall.sqlite"), { readOnly: true });
  try {
    return database.prepare("SELECT 1 FROM tracks WHERE name = 'Robotics'").get() !== undefined;
  } finally {
    database.close();
  }
}

// Another program holds the Workspace lock, as an AI client does while it writes.
async function holdLock(workspace) {
  const holder = spawn("flock", ["--no-fork", path.join(workspace, ".rolecall-lock"),
    "sh", "-c", "echo held; exec cat"], { stdio: ["pipe", "pipe", "inherit"] });
  await once(holder.stdout, "data");
  return () => holder.stdin.end();
}

// Ends a run in the way named while a change waits for the lock. The change must be made
// before anything exits.
async function endingFinishesAWrite(how) {
  const workspace = newWorkspace();
  const steps = mkdtempSync(path.join(root, "steps-"));
  const step = (name) => writeFileSync(path.join(steps, name), "");
  const run = start({ ROLECALL_TEST_STEPS: steps, ROLECALL_TEST_END: how });
  await run.line("LOADED");
  const go = goProcess();
  assert.ok(go, "The Go program is not running");
  const lockFile = realpathSync(path.join(workspace, ".rolecall-lock"));
  const release = await holdLock(workspace);
  try {
    step("add");
    await run.line("SENT");
    await delay(500);
    await until(() => readdirSync(`/proc/${go}/fd`).some((fd) => {
      try {
        return readlinkSync(`/proc/${go}/fd/${fd}`) === lockFile;
      } catch {
        return false;
      }
    }), "The change never waited for the Workspace lock", 8_000);
    step("end");
    await run.line("ENDED");
    if (how === "logoff") await run.line("HELD");
    if (how === "signal") process.kill(run.pid, "SIGTERM");
    // Longer than the three seconds the Go program gives a request that writes nothing.
    await delay(4_000);
    assert.equal(goProcess(), go, "The Go program ended with a write still waiting");
    assert.equal(run.exit(), undefined, "Electron ended with a write still waiting");
    assert.ok(!hasTrack(workspace), "The change did not wait for the lock");
  } finally {
    release();
  }
  assert.equal((await run.exited()).code, 0, "Electron's exit status");
  await nothingRunning();
  assert.ok(hasTrack(workspace), "The change was lost");
}

const closingTheWindowFinishesAWrite = () => endingFinishesAWrite("close");
// Windows: shutdown, restart and logout.
const endingTheSessionFinishesAWrite = () => endingFinishesAWrite("logoff");
// Linux logout ends programs with this signal.
const stoppingElectronFinishesAWrite = () => endingFinishesAWrite("signal");

// Only hello has a time limit: a first import can take minutes to be ready.
async function aSlowStartIsNotCutShort() {
  const workspace = newWorkspace();
  writeFileSync(path.join(workspace, ".rolecall-lock"), "", { mode: 0o600 });
  const release = await holdLock(workspace);
  try {
    const run = start({ ROLECALL_TEST_HELLO_TIMEOUT: "2000" });
    await delay(4_000);
    assert.ok(!run.has("LOADED"), "Starting did not wait for the lock");
    assert.ok(!run.has("DIALOG "), "A slow start was taken for a failure");
    release();
    await run.line("LOADED");
    assert.ok(!run.has("DIALOG "), "A slow start was taken for a failure");
    process.kill(run.pid, "SIGTERM");
    assert.equal((await run.exited()).code, 0, "Electron's exit status");
    await nothingRunning();
  } finally {
    release();
  }
}

async function killingElectronEndsGo() {
  newWorkspace();
  const run = start();
  await run.line("LOADED");
  assert.ok(goProcess(), "The Go program is not running");
  process.kill(run.pid, "SIGKILL");
  await nothingRunning();
}

async function goStoppingFirstIsExplained() {
  newWorkspace();
  const run = start();
  await run.line("LOADED");
  process.kill(goProcess(), "SIGKILL");
  await expectFailure(run, /stopped working/, /Open Rolecall again/);
}

async function differentVersionsAreRefused() {
  const workspace = newWorkspace();
  const other = () => cpSync(path.join(root, "rolecall-other-version"), goProgram);
  await insteadOfGo(other, async () => {
    await expectFailure(start(), /different versions/, /Install Rolecall again/);
    assert.ok(!existsSync(path.join(workspace, "rolecall.sqlite")), "The Workspace was opened");
  });
}

async function aMissingGoProgramIsExplained() {
  newWorkspace();
  await insteadOfGo(() => {}, () =>
    expectFailure(start(), /not installed completely/, /Install Rolecall again/));
}

async function aSilentGoProgramIsExplained() {
  newWorkspace();
  const silent = () => {
    writeFileSync(goProgram, '#!/bin/sh\nexec tail -f "$0" >/dev/null\n');
    chmodSync(goProgram, 0o755);
  };
  await insteadOfGo(silent, () => expectFailure(
    start({ ROLECALL_TEST_HELLO_TIMEOUT: "1000" }), /did not start/, /install Rolecall again/i));
}

async function aGarbledGoProgramIsExplained() {
  newWorkspace();
  // Speaks out of turn after start, then waits for its stdin to close, as Go does.
  const garbled = () => {
    writeFileSync(goProgram, '#!/bin/sh\necho \'{"type":"hello","version":"dev"}\'\n' +
      'read start\necho garbled\nexec cat - "$0" >/dev/null\n');
    chmodSync(goProgram, 0o755);
  };
  await insteadOfGo(garbled, () => expectFailure(start(), /stopped working/, /Open Rolecall again/));
}

async function main() {
  for (const test of [closingTheWindowFinishesAWrite, endingTheSessionFinishesAWrite,
    stoppingElectronFinishesAWrite, aSlowStartIsNotCutShort, killingElectronEndsGo,
    goStoppingFirstIsExplained, differentVersionsAreRefused, aMissingGoProgramIsExplained,
    aSilentGoProgramIsExplained, aGarbledGoProgramIsExplained]) {
    await test();
    console.log(`${test.name}: passed.`);
  }
}

main().catch((error) => {
  console.error(error);
  process.exitCode = 1;
}).finally(() => {
  // A failed test must not leave its processes behind.
  for (const { pid } of running()) {
    try { process.kill(pid, "SIGKILL"); } catch { /* already ended */ }
  }
  process.exit();
});
