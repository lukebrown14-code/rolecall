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
    const found = await check();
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
  const database = new DatabaseSync(path.join(workspace, "rolecall.sqlite"), { readOnly: true, timeout: 5_000 });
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

// A run that takes commands for its window.
async function startWorking(env = {}) {
  const steps = mkdtempSync(path.join(root, "steps-"));
  const run = start({ ...env, ROLECALL_TEST_STEPS: steps });
  let number = 0;
  run.do = async (command) => {
    const file = path.join(steps, String(++number));
    writeFileSync(`${file}.new`, command);
    renameSync(`${file}.new`, file);
    const done = `DONE ${number} `;
    return JSON.parse((await run.line(done)).slice(done.length));
  };
  await run.line("LOADED");
  return run;
}

// Sends a change from the window while another program holds the lock, so it is unanswered
// until release, or until Go gives up after ten seconds.
async function unansweredSave(env, command = "submit") {
  const workspace = newWorkspace();
  const run = await startWorking(env);
  const go = goProcess();
  assert.ok(go, "The Go program is not running");
  const lockFile = realpathSync(path.join(workspace, ".rolecall-lock"));
  const release = await holdLock(workspace);
  try {
    await run.do(command);
    await run.line("SENT");
    await until(() => readdirSync(`/proc/${go}/fd`).some((fd) => {
      try {
        return readlinkSync(`/proc/${go}/fd/${fd}`) === lockFile;
      } catch {
        return false;
      }
    }), "The change never waited for the Workspace lock", 8_000);
  } catch (error) {
    release();
    throw error;
  }
  return { workspace, run, go, release };
}

// Nothing may end, or close the window, while the save is unanswered.
async function assertHeld(run, go) {
  await delay(1_000);
  assert.equal(goProcess(), go, "The Go program ended with a save unanswered");
  assert.equal(run.exit(), undefined, "Electron ended with a save unanswered");
  const state = await run.do("state");
  assert.ok(!state.gone, "The window closed with a save unanswered");
  assert.match(state.title, /^Saving…/, "The title does not say why the window is still open");
}

// The save fails, because the lock is held for more than ten seconds, and the Owner sees it.
async function assertFailureShown(run) {
  const deadline = Date.now() + 20_000;
  let state;
  do {
    await delay(500);
    state = await run.do("state");
    assert.ok(!state.gone, "The window closed before the save was answered");
    assert.equal(state.page, "settings", "The page was left before the save was answered");
  } while (!/still writing/.test(state.error) && Date.now() < deadline);
  assert.match(state.error, /still writing.*try again/s, "The retry message is not shown");
  assert.equal(state.value, "Robotics", "The typed text was lost");
  assert.equal(state.title, "Settings - Rolecall", "The title was not put back");
}

async function assertEnded(run) {
  assert.equal((await run.exited()).code, 0, "Electron's exit status");
  await nothingRunning();
}

// The window has stayed to show the answer; the next close goes through.
async function assertSavedThenCloses(workspace, run) {
  await until(() => hasTrack(workspace), "The change was not saved");
  await delay(1_000);
  const state = await run.do("state");
  assert.ok(!state.gone, "The window closed before the next close");
  assert.ok(!state.open, "The saved form is still open");
  assert.equal(state.title, "Settings - Rolecall", "The title was not put back");
  await run.do("close");
  await assertEnded(run);
}

async function anIdleCloseIsInstant() {
  newWorkspace();
  const run = await startWorking();
  assert.ok(!(await run.do("logoff")).held, "An idle Rolecall held up the end of the session");
  const asked = Date.now();
  await run.do("close");
  await assertEnded(run);
  assert.ok(Date.now() - asked < 3_000, "Closing was not instant");
  assert.ok(!run.has("DIALOG "), "Closing asked a question");
}

async function aSlowSaveIsShownAfterClosing() {
  const { workspace, run, go, release } = await unansweredSave();
  try {
    await run.do("close");
    await assertHeld(run, go);
  } finally {
    release();
  }
  await assertSavedThenCloses(workspace, run);
  assert.ok(!run.has("DIALOG "), "One close asked a question");
}

async function aFailedSaveKeepsTheFormOpen() {
  const { workspace, run, release } = await unansweredSave();
  try {
    await run.do("close");
    await assertFailureShown(run);
  } finally {
    release();
  }
  assert.ok(!hasTrack(workspace), "The failed change was saved");
  await run.do("close");
  await assertEnded(run);
}

// The Owner closes again, or quits again, while the save is still unanswered.
async function asksToWait(command) {
  const { workspace, run, go, release } = await unansweredSave();
  try {
    await run.do(command);
    assert.ok(!run.has("DIALOG "), "The first try asked a question");
    await run.do(command);
    const asked = await run.dialog();
    assert.match(asked.message, /still saving your change/);
    assert.deepEqual([asked.buttons, asked.defaultId], [["Wait", "Close anyway"], 0]);
    await run.line("DIALOG-CLOSED");
    await assertHeld(run, go);
  } finally {
    release();
  }
  await assertSavedThenCloses(workspace, run);
}

const closingAgainAsksToWait = () => asksToWait("close");
const quittingAgainAsksToWait = () => asksToWait("quit");

async function closingAnywayStillSaves() {
  const { workspace, run, go, release } = await unansweredSave({ ROLECALL_TEST_ANSWER: "1" });
  try {
    await run.do("close");
    await run.do("close");
    await run.line("DIALOG-CLOSED");
    await delay(4_000);
    assert.ok((await run.do("state")).gone, "Close anyway left the window open");
    assert.equal(goProcess(), go, "The Go program ended with a write still waiting");
    assert.equal(run.exit(), undefined, "Electron ended with a write still waiting");
  } finally {
    release();
  }
  await assertEnded(run);
  assert.ok(hasTrack(workspace), "The change was lost");
}

// The answer comes while the Owner reads the question, which then no longer holds. The window
// stays to show the answer, even if the Owner had just pressed Close anyway.
async function theQuestionClosesOnceAnswered() {
  const { workspace, run, release } = await unansweredSave({ ROLECALL_TEST_READING: "1", ROLECALL_TEST_ANSWER: "1" });
  try {
    await run.do("close");
    await run.do("close");
    await run.dialog();
    await delay(1_000);
    assert.ok(!run.has("DIALOG-CLOSED"), "The question closed before the answer");
  } finally {
    release();
  }
  await run.line("DIALOG-CLOSED");
  await assertSavedThenCloses(workspace, run);
}

// Windows: shutdown, restart and logout.
async function endingTheSessionIsHeldForASave() {
  const { workspace, run, go, release } = await unansweredSave();
  try {
    assert.ok((await run.do("logoff")).held, "The end of the session was not held");
    await assertHeld(run, go);
  } finally {
    release();
  }
  await until(() => hasTrack(workspace), "The change was not saved");
  await delay(1_000);
  assert.ok(!(await run.do("logoff")).held, "The session was held with nothing unanswered");
  await run.do("close");
  await assertEnded(run);
}

// Linux logout ends programs with this signal.
async function stoppingElectronWaitsForASave() {
  const { workspace, run, go, release } = await unansweredSave();
  try {
    process.kill(run.pid, "SIGTERM");
    await assertHeld(run, go);
  } finally {
    release();
  }
  await assertSavedThenCloses(workspace, run);
}

// A request that ends without an answer must not keep the window open.
async function aDroppedRequestDoesNotTrapTheWindow() {
  const { run, release } = await unansweredSave();
  try {
    await run.do("abort");
    await delay(500);
    await run.do("close");
    assert.ok((await run.do("state")).gone, "The window could not be closed");
    assert.ok(!run.has("DIALOG "), "Closing asked a question");
  } finally {
    release();
  }
  await assertEnded(run);
}

// Only hello has a time limit: a first import can take minutes to be ready.
async function aSlowStartIsNotCutShort() {
  const workspace = newWorkspace();
  writeFileSync(path.join(workspace, ".rolecall-lock"), "", { mode: 0o600 });
  const release = await holdLock(workspace);
  try {
    const run = start({ ROLECALL_TEST_HELLO_TIMEOUT: "2000" });
    await run.line("STARTED");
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

// The page has sent the save, and Electron does not know of it yet.
async function closingAtOnceIsHeld(command, assertAnswered) {
  const { workspace, run, go, release } = await unansweredSave({}, command);
  try {
    await assertHeld(run, go);
  } finally {
    release();
  }
  await assertAnswered(workspace, run);
  assert.ok(!run.has("DIALOG "), "One close asked a question");
}

const closingAsASaveIsSentIsHeld = () => closingAtOnceIsHeld("submitAndClose", assertSavedThenCloses);

const closingAsAFileIsSentIsHeld = () => closingAtOnceIsHeld("uploadAndClose", async (workspace, run) => {
  await until(() => readdirSync(path.join(workspace, "jobs"), { recursive: true, withFileTypes: true })
    .some((file) => file.isFile() && file.name === "resume.pdf" && /attached/.test(file.parentPath)),
  "The file was not attached");
  await delay(1_000);
  await run.do("close");
  await assertEnded(run);
});

// The Owner goes to another screen, or reloads, with a save unanswered. The page stays, so
// the failure is seen, whether or not a close was held first.
async function leavingWaitsForASave(...commands) {
  const { workspace, run, release } = await unansweredSave();
  try {
    for (const command of commands) await run.do(command);
    await delay(500);
    const state = await run.do("state");
    assert.equal(state.page, "settings", "The page was left before the save was answered");
    assert.match(state.title, /^Saving…/, "The title does not say why the page stays");
    await assertFailureShown(run);
  } finally {
    release();
  }
  assert.ok(!hasTrack(workspace), "The failed change was saved");
  await run.do("leave");
  await delay(1_000);
  assert.equal((await run.do("state")).page, "today", "The page could not be left after the answer");
  await run.do("close");
  await assertEnded(run);
}

const leavingThePageWaitsForASave = () => leavingWaitsForASave("leave");
const reloadingWaitsForASave = () => leavingWaitsForASave("reload");
const leavingAfterAHeldCloseWaitsForASave = () => leavingWaitsForASave("close", "leave");

// Opening a Document's history writes, though it is a GET.
async function openingHistoryIsHeld() {
  const { run, go, release } = await unansweredSave({}, "history");
  try {
    await run.do("close");
    await assertHeld(run, go);
  } finally {
    release();
  }
  await delay(1_000);
  assert.ok((await run.do("state")).open, "The history is not shown");
  await run.do("close");
  await assertEnded(run);
}

async function aStuckPageDoesNotTrapTheWindow() {
  newWorkspace();
  const run = await startWorking();
  await run.do("hang");
  const asked = Date.now();
  await run.do("close");
  await assertEnded(run);
  assert.ok(Date.now() - asked < 6_000, "A stuck page held up closing");
}

async function aCrashedPageIsExplained() {
  const { run, release } = await unansweredSave();
  try {
    await run.do("crash");
    const shown = await run.dialog();
    assert.match(shown.message, /window stopped working/);
    assert.match(shown.detail, /check that your last change was saved/);
  } finally {
    release();
  }
  assert.equal((await run.exited()).code, 1, "Electron's exit status after a failure");
  await nothingRunning();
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

async function nativeActionsRefuseBadMessagesAndFollowHTTPS() {
  const done = path.join(root, "native-actions-done");
  await insteadOfGo(() => {
    writeFileSync(goProgram, '#!/bin/sh\nexec node "$(dirname "$0")/../../../tests/native-peer.js"\n');
    chmodSync(goProgram, 0o755);
  }, async () => {
    const run = await startWorking({ ROLECALL_TEST_NATIVE_DONE: done });
    await until(() => existsSync(done), "The native request checks did not finish");
    await run.line("EXTERNAL https://example.test/from-pipe");
    assert.ok(!run.has("UNEXPECTED-FOLDER-DIALOG"));
    await run.do("followHTTPS");
    await run.line("EXTERNAL https://example.test/from-page");
    await run.do("followRedirect");
    await run.line("EXTERNAL https://example.test/from-redirect");
    await run.do("followRefusedRedirect");
    assert.equal(await run.do("heading"), "Native actions test");
    assert.ok(!run.has("EXTERNAL http:"));
    await run.line("LINK-MESSAGE https");
    await run.line("COPIED http://example.test/refused");
    await run.do("followBrowserFailure");
    await run.line("LINK-MESSAGE browser");
    await run.do("downloadLinks");
    await run.line("DOWNLOAD local completed");
    await run.line("DOWNLOAD foreign cancelled");
    await run.do("close");
    await assertEnded(run);
  });
}

async function recoveringTheWorkspaceReloadsTheWindow() {
  const workspace = newWorkspace();
  const config = path.join(process.env.XDG_CONFIG_HOME, "rolecall/config.toml");
  writeFileSync(config, "workspace = \n");
  const run = await startWorking({ ROLECALL_TEST_RECOVERY: "1" });
  assert.match(await run.do("heading"), /Couldn’t read/);
  writeFileSync(config, `workspace = ${JSON.stringify(workspace)}\n`);
  await run.do("recoveryRetry");
  await until(async () => (await run.do("heading")) === "Today", "Today did not load upon recovery");
  await run.do("close");
  await assertEnded(run);
}

async function closingWithThePickerOpenEndsItsWait() {
  newWorkspace();
  writeFileSync(path.join(process.env.XDG_CONFIG_HOME, "rolecall/config.toml"), "workspace = \n");
  const run = await startWorking({ ROLECALL_TEST_PENDING_PICK: "1", ROLECALL_TEST_RECOVERY: "1" });
  await run.do("recoveryChoose");
  await run.line("FOLDER-DIALOG");
  assert.match(await run.do("duplicateRecoveryChoose"), /already has a folder picker open/);
  assert.ok(!(await run.do("logoff")).held, "An open picker counted as a save");
  await run.do("close");
  await assertEnded(run);
}

async function main() {
  const only = process.env.ROLECALL_TEST_ONLY; // for working on one case
  for (const test of [nativeActionsRefuseBadMessagesAndFollowHTTPS, recoveringTheWorkspaceReloadsTheWindow,
    closingWithThePickerOpenEndsItsWait, anIdleCloseIsInstant, aSlowSaveIsShownAfterClosing, aFailedSaveKeepsTheFormOpen,
    closingAgainAsksToWait, quittingAgainAsksToWait, closingAnywayStillSaves, theQuestionClosesOnceAnswered,
    endingTheSessionIsHeldForASave, stoppingElectronWaitsForASave, aDroppedRequestDoesNotTrapTheWindow,
    closingAsASaveIsSentIsHeld, closingAsAFileIsSentIsHeld, leavingThePageWaitsForASave,
    reloadingWaitsForASave, leavingAfterAHeldCloseWaitsForASave, openingHistoryIsHeld,
    aStuckPageDoesNotTrapTheWindow, aCrashedPageIsExplained,
    aSlowStartIsNotCutShort, killingElectronEndsGo, goStoppingFirstIsExplained,
    differentVersionsAreRefused, aMissingGoProgramIsExplained, aSilentGoProgramIsExplained,
    aGarbledGoProgramIsExplained]) {
    if (only && !test.name.match(only)) continue;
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
