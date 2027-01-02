// Ways a run can end. Each must leave nothing running, and a failure must tell the Owner.
// smoke.sh runs this under Node, on the hidden display, with its temporary home and config.
const assert = require("node:assert/strict");
const { spawn } = require("node:child_process");
const { once } = require("node:events");
const { chmodSync, cpSync, existsSync, mkdirSync, mkdtempSync, readdirSync, readFileSync, readlinkSync,
  realpathSync, renameSync, rmSync, writeFileSync } = require("node:fs");
const path = require("node:path");
const { createInterface } = require("node:readline");
const { setTimeout: delay } = require("node:timers/promises");
const { DatabaseSync } = require("node:sqlite");
const checkProfile = require("./profile");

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

const sandbox = process.env.ROLECALL_TEST_NO_SANDBOX === "1" ? ["--no-sandbox"] : [];
const appScript = path.join(__dirname, "lifecycle-app.js");

function start(env = {}, program = path.join(dist, "electron"), args = [...sandbox, appScript]) {
  const electron = spawn(program, args, { env: { ...process.env, ...env }, stdio: ["ignore", "pipe", "pipe"] });
  let errors = "";
  electron.stderr.on("data", (text) => {
    errors += text;
    process.stderr.write(text);
  });
  const lines = [];
  createInterface({ input: electron.stdout }).on("line", (line) => lines.push(line));
  let exit;
  electron.once("exit", (code, signal) => { exit = { code, signal }; });
  return {
    pid: electron.pid,
    exit: () => exit,
    errors: () => errors,
    exited: () => until(() => exit, "Electron did not exit"),
    line: (start) => until(() => lines.find((line) => line.startsWith(start)), `No ${start} from Electron`),
    all: (start) => lines.filter((line) => line.startsWith(start)),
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
async function startWorking(env = {}, args = []) {
  const steps = mkdtempSync(path.join(root, "steps-"));
  const run = start({ ...env, ROLECALL_TEST_STEPS: steps }, undefined, [...sandbox, appScript, ...args]);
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
async function unansweredSave(env, command = "submit", args = []) {
  const workspace = newWorkspace();
  // A folder the run is opened with takes the place of the configured one.
  const named = args.find((arg) => arg.startsWith("--rolecall-dir="))?.slice("--rolecall-dir=".length);
  const run = await startWorking(env, args);
  const go = goProcess();
  assert.ok(go, "The Go program is not running");
  const lockFile = realpathSync(path.join(named ?? workspace, ".rolecall-lock"));
  const release = await holdLock(named ?? workspace);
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
  return { workspace: named ?? workspace, run, go, release };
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

// Electron asks the page several times a second whether it is still waiting.
async function assertTitlePutBack(run) {
  for (const deadline = Date.now() + 3_000; ; await delay(100)) {
    const { title } = await run.do("state");
    if (/^(?!Saving).+ - Rolecall$/.test(title)) return;
    assert.ok(Date.now() < deadline, `The title was not put back: ${title}`);
  }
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
  await assertTitlePutBack(run);
}

async function assertEnded(run) {
  assert.equal((await run.exited()).code, 0, "Electron's exit status");
  await nothingRunning();
}

// The window has stayed to show the answer; the next close goes through.
async function assertSavedThenCloses(workspace, run) {
  await until(() => hasTrack(workspace), "The change was not saved");
  await delay(1_500);
  const state = await run.do("state");
  assert.ok(!state.gone, "The window closed before the next close");
  assert.ok(!state.open, "The saved form is still open");
  await assertTitlePutBack(run);
  await run.do("close");
  await assertEnded(run);
}

// What was typed is still in its form, so a close asks about it. The Owner discards it.
async function discardAndClose(run, command = "close") {
  const before = run.all("DIALOG ").length;
  await run.do("answerSecond");
  await run.do(command);
  await assertEnded(run);
  const asked = run.all("DIALOG ").slice(before);
  assert.equal(asked.length, 1, "Closing did not ask once");
  assert.match(asked[0], /Close without saving\?/);
}

// The Owner keeps what they typed, then discards it.
async function typedTextIsAskedAbout(command) {
  const workspace = newWorkspace();
  const run = await startWorking();
  await run.do("prepare");
  for (const times of [1, 2]) {
    await run.do(command);
    await until(() => run.all("DIALOG-CLOSED").length === times, "Closing did not ask about typed text");
    const { title, value } = await run.do("state");
    assert.equal(value, "Robotics", "Keep editing lost the typed text");
    assert.doesNotMatch(title, /^Saving/);
  }
  const asked = await run.dialog();
  assert.equal(asked.message, "Close without saving?");
  assert.deepEqual([asked.buttons, asked.defaultId, asked.cancelId], [["Keep editing", "Discard"], 0, 0]);
  await discardAndClose(run, command);
  assert.ok(!hasTrack(workspace), "The discarded text was saved");
}

const closingWithTypedTextAsks = () => typedTextIsAskedAbout("close");
const quittingWithTypedTextAsks = () => typedTextIsAskedAbout("quit");

// Two quick closes are one question.
async function twoQuickClosesAskAboutTextOnce() {
  newWorkspace();
  const run = await startWorking();
  await run.do("prepare");
  await run.do("closeTwice");
  await run.line("DIALOG-CLOSED");
  await delay(1_500);
  assert.equal(run.all("DIALOG ").length, 1);
  await discardAndClose(run);
}

// Nobody may be there to answer when the computer shuts down, even if the question is open.
async function endingTheSessionDoesNotWaitForTypedText() {
  for (const reading of [false, true]) {
    newWorkspace();
    const run = await startWorking(reading ? { ROLECALL_TEST_READING: "1" } : {});
    await run.do("prepare");
    assert.ok(!(await run.do("logoff")).held, "Typed text held up the end of the session");
    if (reading) {
      await run.do("close");
      await run.line("DIALOG ");
    }
    process.kill(run.pid, "SIGTERM");
    await assertEnded(run);
    assert.equal(run.all("DIALOG ").length, reading ? 1 : 0, "The end of the session asked a question");
  }
}

// The session ends while the page is being asked, so the question must not open at all.
async function endingTheSessionDuringTheCheckAsksNothing() {
  newWorkspace();
  const run = await startWorking({ ROLECALL_TEST_READING: "1" });
  await run.do("prepare");
  await run.do("slowTextCheck");
  await run.do("close");
  await run.line("CHECKING-TEXT");
  process.kill(run.pid, "SIGTERM");
  await assertEnded(run);
  assert.ok(!run.has("DIALOG "), "The question opened after the session had ended");
}

// Windows ends the session while the question is open.
async function theEndOfTheSessionClosesTheQuestion() {
  newWorkspace();
  const run = await startWorking({ ROLECALL_TEST_READING: "1" });
  await run.do("prepare");
  await run.do("close");
  await run.line("DIALOG ");
  void run.do("sessionEnd");
  await run.line("DIALOG-CLOSED");
  await assertEnded(run);
}

// A page that is stuck cannot say what was typed in it.
async function aStuckPageWithTypedTextDoesNotTrapTheWindow() {
  newWorkspace();
  const run = await startWorking();
  await run.do("prepare");
  await run.do("hang");
  const asked = Date.now();
  await run.do("close");
  await assertEnded(run);
  assert.ok(Date.now() - asked < 6_000, "A stuck page held up closing");
}

async function aCrashReplacesTheQuestionAboutText() {
  newWorkspace();
  const run = await startWorking({ ROLECALL_TEST_READING: "1" });
  await run.do("prepare");
  await run.do("close");
  await run.dialog();
  await run.do("crash");
  await until(() => run.all("DIALOG").length >= 3, "The crash was not told");
  const [question, closed, failure] = run.all("DIALOG");
  assert.match(question, /Close without saving/);
  assert.equal(closed, "DIALOG-CLOSED", "The message opened on top of the question");
  assert.match(failure, /window stopped working/);
  process.kill(run.pid, "SIGKILL"); // the Owner is still reading
  await nothingRunning();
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
  await discardAndClose(run);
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
    assert.ok((await run.do("logoff")).held, "The end of the session was not held again");
    await run.line("DIALOG-CLOSED");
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
    await discardAndClose(run);
  } finally {
    release();
  }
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
  await delay(300);
  assert.ok(await run.do("asksToLeave"), "The text of the failed save was dropped without asking");
  await run.do("discard");
  await delay(1_000);
  assert.equal((await run.do("state")).page, "today", "The page could not be left after the answer");
  await run.do("close");
  await assertEnded(run);
}

const leavingThePageWaitsForASave = () => leavingWaitsForASave("leave");
const reloadingWaitsForASave = () => leavingWaitsForASave("reload");
const leavingAfterAHeldCloseWaitsForASave = () => leavingWaitsForASave("close", "leave");

const followingALinkByKeyboardWaitsForASave = () => leavingWaitsForASave("keyboard");
const goingBackWaitsForASave = () => leavingWaitsForASave("back");
const goingBackFromThePageWaitsForASave = () => leavingWaitsForASave("pageBack");

// The page has begun the save, and is slow to send it, so Electron has seen no request.
async function heldBackSave(env) {
  const workspace = newWorkspace();
  const run = await startWorking(env);
  await run.do("submitHeldBack");
  return { workspace, run };
}

async function aSaveNotYetSentKeepsThePage() {
  const { workspace, run } = await heldBackSave();
  for (const command of ["leave", "reload", "back"]) {
    await run.do(command);
    await delay(500);
    const state = await run.do("state");
    assert.equal(state.page, "settings", `${command}: the page was left before the save was sent`);
    assert.equal(state.value, "Robotics", `${command}: the typed text was lost`);
    assert.match(state.title, /^Saving…/, "The title does not say why the page stays");
  }
  await run.do("send");
  await assertSavedThenCloses(workspace, run);
}

// A save that never leaves the page, or a page that is wrong about it, cannot trap the window.
async function aSaveNeverSentDoesNotTrapTheWindow(command) {
  const { run } = await heldBackSave({ ROLECALL_TEST_ANSWER: "1" });
  await run.do(command);
  await until(() => goProcess(), "The Go program ended");
  await delay(1_500);
  assert.match((await run.do("state")).title, /^Saving…/, "The title does not say why the window is still open");
  assert.ok(!run.has("DIALOG "), "The first try asked a question");
  await run.do(command);
  assert.match((await run.dialog()).message, /still saving your change/);
  await assertEnded(run);
}

const closingWithASaveNeverSentAsks = () => aSaveNeverSentDoesNotTrapTheWindow("close");
const quittingWithASaveNeverSentAsks = () => aSaveNeverSentDoesNotTrapTheWindow("quit");

// The second close comes while the page is still being asked about the first.
async function twoQuickTriesAsk(command) {
  const { workspace, run } = await heldBackSave();
  await run.do(command);
  assert.match((await run.dialog()).message, /still saving your change/);
  await run.line("DIALOG-CLOSED");
  await assertHeld(run, goProcess());
  await run.do("send");
  await assertSavedThenCloses(workspace, run);
}

const twoQuickClosesAsk = () => twoQuickTriesAsk("closeTwice");
const twoQuickQuitsAsk = () => twoQuickTriesAsk("quitTwice");

// The Owner cannot have seen an answer that came only just before the second close.
async function closingAsTheAnswerComesKeepsTheWindow() {
  const { run, release } = await unansweredSave();
  try {
    await run.do("close");
    await run.do("abortAndClose");
    await assertTitlePutBack(run);
    assert.ok(!run.has("DIALOG "), "Closing asked about a save that was answered");
    await discardAndClose(run);
  } finally {
    release();
  }
}

// The page gets stuck after its save held up a close.
async function gettingStuckWhileHeldDoesNotTrapTheWindow() {
  const { run } = await heldBackSave();
  await run.do("close");
  await run.do("hang");
  await delay(4_500); // longer than the page is given to answer
  await run.do("close");
  await assertEnded(run);
}

// The Owner has begun to leave, and saves before the next screen has come.
async function aSaveWhileLeavingKeepsThePage() {
  const workspace = newWorkspace();
  const run = await startWorking();
  await run.do("prepareEmpty");
  const go = goProcess();
  process.kill(go, "SIGSTOP");
  const release = await holdLock(workspace);
  try {
    await run.do("leave");
    await delay(300);
    await run.do("typeAndSubmit");
    await run.line("SENT");
    process.kill(go, "SIGCONT");
    await assertFailureShown(run);
    await run.line("FOLLOWING"); // live refresh goes on
  } finally {
    process.kill(go, "SIGCONT");
    release();
  }
  await discardAndClose(run);
}

// The same for a choice, which is saved from the record.
async function aChoiceSavedWhileLeavingKeepsThePage() {
  const workspace = newWorkspace();
  const run = await startWorking();
  await run.do("prepareInterest"); // nothing typed, so leaving asks nothing
  const go = goProcess();
  process.kill(go, "SIGSTOP");
  const release = await holdLock(workspace);
  try {
    await run.do("leave");
    await delay(300);
    await run.do("submitInterestNow");
    await run.line("SENT");
    process.kill(go, "SIGCONT");
    await until(async () => /Owner Interest could not be saved/.test(await run.do("text")), "The refusal was lost");
    assert.equal((await run.do("state")).page, "leads", "The page was left before the save was answered");
    await run.line("FOLLOWING"); // live refresh goes on
  } finally {
    process.kill(go, "SIGCONT");
    release();
  }
  await run.do("close");
  await assertEnded(run);
}

// The page that was asked is replaced before it answers, so the next one is asked.
async function closingAsThePageGoesAsksTheNext() {
  newWorkspace();
  const run = await startWorking();
  const { held, replacementAnswer } = await run.do("closeAsThePageGoes");
  assert.equal(replacementAnswer, false, "The replacement page did not agree to close");
  assert.ok(!(held > 1_500), `The next page was not asked, and held the window for ${held} ms`);
  await assertEnded(run);
}

// Two quick closes with nothing to save are one.
async function twoQuickIdleClosesClose() {
  newWorkspace();
  const run = await startWorking();
  await run.do("closeTwice");
  await assertEnded(run);
  assert.ok(!run.has("DIALOG "), "Closing asked a question");
}

// Once the page agrees to close it starts no save, so none is cut off by the window going.
async function noSaveStartsOnceThePageAgreesToClose() {
  const workspace = newWorkspace();
  const run = await startWorking({ ROLECALL_TEST_ANSWER: "1" }); // discard what was typed
  await run.do("closeThenSubmit");
  await assertEnded(run);
  assert.ok(!run.has("SENT"), "A save was sent from a window that was closing");
  assert.ok(!hasTrack(workspace));
}

// Loading the page again in that moment may not throw the save away either.
async function reloadingKeepsASaveHeldBack(command) {
  const workspace = newWorkspace();
  const run = await startWorking();
  await run.do(command);
  await run.line("SENT POST");
  await assertSavedThenCloses(workspace, run);
}

const reloadingAfterASaveHeldBackKeepsIt = () => reloadingKeepsASaveHeldBack("closeSubmitReload");
const savingAfterAReloadHeldBackKeepsIt = () => reloadingKeepsASaveHeldBack("reloadSubmitCallOff");

async function aSwapSendsASaveHeldBack() {
  newWorkspace();
  const run = await startWorking();
  await run.do("submitSwapCallOff");
  await delay(500);
  assert.ok(run.has("SENT POST"), "The save went with its form");
  await assertTitlePutBack(run);
  await run.do("close");
  await assertEnded(run);
}

// The close backs off for a slow read. A save made after that is sent at once, though the read
// goes on.
async function aSaveIsSentWhileASlowReadHoldsTheWindow() {
  const { run, go, release } = await unansweredSave({}, "slowRead");
  try {
    await run.do("close"); // while the read is too young to count
    await assertHeld(run, go);
    await run.do("submitInterestNow");
    await delay(500);
    assert.ok(run.has("SENT POST"), "The save was held back until the read ended");
  } finally {
    release();
  }
  await assertTitlePutBack(run);
  await run.do("close");
  await assertEnded(run);
}

// If the window stays after all, what was held back is saved.
async function aSaveHeldBackIsMadeWhenTheWindowStays() {
  const workspace = newWorkspace();
  const run = await startWorking();
  assert.ok((await run.do("callOffThenSubmit")).before, "The form closed before the save was made");
  await run.line("SENT");
  await assertSavedThenCloses(workspace, run);
}

// Go is stalled for far longer than it goes on answering once its pipe closes. An ordinary
// close does not close the pipe until the save is answered, so that limit cannot cut it off.
async function closingWaitsForAStalledGo() {
  const workspace = newWorkspace();
  const run = await startWorking();
  const go = goProcess();
  // Opening the form needs Go, so it stops once the page holds the save back.
  await run.do("submitHeldBack");
  process.kill(go, "SIGSTOP");
  try {
    await run.do("send");
    await run.line("SENT");
    await run.do("close");
    await delay(3_000);
    await assertHeld(run, go);
  } finally {
    process.kill(go, "SIGCONT");
  }
  await assertSavedThenCloses(workspace, run);
}

// The answer to a save is a normal page that says it was refused, and where that would be
// drawn has gone.
async function aRefusalIsSaidWhenItsFormHasGone() {
  const { run, release } = await unansweredSave({}, "submitInterest");
  try {
    await run.do("redraw");
    await run.do("close");
    let state;
    await delay(9_000);
    for (const deadline = Date.now() + 10_000; Date.now() < deadline; await delay(500)) {
      state = await run.do("state");
      if (state.said) break;
    }
    assert.match(state.said, /Owner Interest could not be saved/, "The refusal was lost");
    await assertTitlePutBack(run);
  } finally {
    release();
  }
  await run.do("close");
  await assertEnded(run);
}

// A held close whose save is given up: nothing more will come, so the title goes back.
async function theTitleIsPutBackAfterADroppedRequest() {
  const { run, release } = await unansweredSave();
  try {
    await run.do("close");
    await delay(500);
    assert.match((await run.do("state")).title, /^Saving…/);
    await run.do("abort");
    await assertTitlePutBack(run);
    assert.ok(!run.has("DIALOG "), "The dropped save asked a question");
    await discardAndClose(run);
  } finally {
    release();
  }
}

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
  const state = await run.do("state");
  assert.ok(state.open, "The history is not shown");
  await assertTitlePutBack(run);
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
    assert.equal(await run.do("markStorage"), "FictionalCrashMarker508");
    await run.do("crash");
    const shown = await run.dialog();
    assert.match(shown.message, /window stopped working/);
    assert.match(shown.detail, /check that your last change was saved/);
  } finally {
    release();
  }
  assert.equal((await run.exited()).code, 1, "Electron's exit status after a failure");
  await nothingRunning();
  checkProfile();
}

// Something goes wrong while the Owner reads the question, whose answer no longer matters. The
// message takes its place, and Go has been ended before it shows.
async function aFailureReplacesTheQuestion(fault, message) {
  const { workspace, run, go, release } = await unansweredSave({ ROLECALL_TEST_READING: "1", ROLECALL_TEST_ANSWER: "1" });
  try {
    await run.do("close");
    await run.do("close");
    await run.dialog();
    await fault(run, go);
    await until(() => run.all("DIALOG").length >= 3, "The failure was not told");
  } finally {
    release();
  }
  const [question, closed, failure] = run.all("DIALOG");
  assert.match(question, /still saving/);
  assert.equal(closed, "DIALOG-CLOSED", "The message opened on top of the question");
  assert.match(failure, message);
  await until(() => !goProcess(), "The Go program was not ended");
  process.kill(run.pid, "SIGKILL"); // the Owner is still reading
  await nothingRunning();
  return workspace;
}

async function aCrashReplacesTheQuestion() {
  const workspace = await aFailureReplacesTheQuestion((run) => run.do("crash"), /window stopped working/);
  assert.ok(hasTrack(workspace), "The write in progress was cut short");
}

const goEndingReplacesTheQuestion = () => aFailureReplacesTheQuestion(
  (_run, go) => process.kill(go, "SIGKILL"), /Rolecall stopped working/);

async function aCrashDuringACloseIsExplained(command = "crashAndClose") {
  newWorkspace();
  const run = await startWorking();
  await run.do(command);
  await expectFailure(run, /window stopped working/, /check that your last change was saved/);
}

const aCrashHeardOfLateIsExplained = () => aCrashDuringACloseIsExplained("slowCrashAndClose");
const anErrorIsNotThePagesAnswer = () => aCrashDuringACloseIsExplained("errorAndClose");

async function killingElectronEndsGo() {
  newWorkspace();
  const run = await startWorking();
  assert.equal(await run.do("markStorage"), "FictionalCrashMarker508");
  assert.ok(goProcess(), "The Go program is not running");
  process.kill(run.pid, "SIGKILL");
  await nothingRunning();
  checkProfile();
}

async function goStoppingFirstIsExplained() {
  newWorkspace();
  const run = start();
  await run.line("LOADED");
  process.kill(goProcess(), "SIGKILL");
  await expectFailure(run, /stopped working/, /Open Rolecall again/);
}

async function aFailedRecoveryReplacesTheLinkQuestion() {
  newWorkspace();
  const run = await startWorking({ ROLECALL_TEST_FAILED_NAVIGATION: "1" });
  await run.do("askAboutLink");
  await run.line("LINK-QUESTION");
  await run.do("failNavigationRecovery");
  await run.line("DIALOG ");
  assert.ok(run.has("LINK-ABORTED"), "The link question still blocks the failure message");
  await expectFailure(run, /stopped working/, /Open Rolecall again/);
  assert.ok(!run.has("RECOVERY REENTERED"), "Recovery started inside the failed navigation event");
  assert.equal(run.all("DIALOG ").length, 1, "The failed recovery showed more than one message");
}

async function aSecondBlankPageIsRecoveredFrom() {
  newWorkspace();
  const run = await startWorking({ ROLECALL_TEST_FAILED_NAVIGATION: "1" });
  await run.do("blankTwice");
  await until(async () => (await run.do("heading")) === "Today", "The window stayed blank");
  assert.equal(run.all("DIALOG ").length, 0, "A recovery that worked showed a message");
  await run.do("close");
  await assertEnded(run);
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

async function aFailureBeforeReadyUsesStartupAdvice() {
  newWorkspace();
  const earlyFailure = () => {
    writeFileSync(goProgram, '#!/bin/sh\necho \'{"type":"hello","version":"dev"}\'\nread start\nexit 1\n');
    chmodSync(goProgram, 0o755);
  };
  await insteadOfGo(earlyFailure, async () => {
    const run = start();
    const shown = await run.dialog();
    assert.match(shown.message, /stopped working/);
    assert.match(shown.detail, /Open Rolecall again/);
    assert.doesNotMatch(shown.detail, /last change was saved/);
    await run.line("DIALOG-CLOSED");
    assert.equal((await run.exited()).code, 1);
    await nothingRunning();
  });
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
    assert.equal(await run.do("loadChildFrame"), "net::ERR_BLOCKED_BY_CLIENT");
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
    await run.line("DOWNLOAD local cancelled");
    await run.line("DOWNLOAD foreign cancelled");
    assert.ok(!existsSync(done + ".contacted"), "A download contacted a second server");
    await run.do("close");
    await assertEnded(run);
  });
}

async function aProxyFailureStopsBeforeSignIn() {
  newWorkspace();
  const run = start({ ROLECALL_TEST_PROXY_FAILURE: "1" });
  await until(() => run.has("SIGN-IN") || run.has("DIALOG "), "No startup result");
  assert.ok(!run.has("SIGN-IN") && !run.has("LOADED"), "Signed in before the session was ready");
  await expectFailure(run, /stopped working/, /Open Rolecall again/);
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

async function closingWithTheEditorQuestionOpenEndsItsWait() {
  newWorkspace();
  writeFileSync(path.join(process.env.XDG_CONFIG_HOME, "rolecall/config.toml"), "workspace = \n");
  const run = await startWorking({ ROLECALL_TEST_PENDING_EDITOR: "1", ROLECALL_TEST_RECOVERY: "1", VISUAL: "true" });
  await run.do("recoveryEdit");
  await run.line("EDITOR-DIALOG");
  assert.ok(!(await run.do("logoff")).held, "An Editor question counted as a save");
  await run.do("close");
  await assertEnded(run);
}

// Another window could put Approve under a click meant for that one.
async function thePageOpensNothingOverTheEditorQuestion() {
  newWorkspace();
  writeFileSync(path.join(process.env.XDG_CONFIG_HOME, "rolecall/config.toml"), "workspace = \n");
  const run = await startWorking({ ROLECALL_TEST_PENDING_EDITOR: "1", ROLECALL_TEST_RECOVERY: "1", VISUAL: "true" });
  await run.do("recoveryEdit");
  await run.line("EDITOR-DIALOG");
  await run.do("askAboutLink");
  await delay(500);
  assert.equal(run.all("EDITOR-DIALOG").length, 1, "A link question opened over the Editor question");
  await Promise.race([run.do("alert"), delay(5000).then(() => assert.fail("A page message opened over the Editor question"))]);
  assert.equal(await run.do("pickFile"), "refused", "A file window opened over the Editor question");
  await run.do("close");
  await assertEnded(run);
}

// The question goes with the page that asked it. Until it has gone, no other can open, and an
// answer to it starts nothing.
async function reloadingThePageClosesTheEditorQuestion() {
  newWorkspace();
  writeFileSync(path.join(process.env.XDG_CONFIG_HOME, "rolecall/config.toml"), "workspace = \n");
  const run = await startWorking({ ROLECALL_TEST_PENDING_EDITOR: "1", ROLECALL_TEST_RECOVERY: "1", VISUAL: "true" });
  await run.do("recoveryEdit");
  await run.line("EDITOR-DIALOG");
  await delay(1100);
  await run.do("reload");
  await run.line("EDITOR-ABORTED");
  await until(async () => /Couldn’t read/.test(await run.do("heading")), "The page did not load again");
  assert.match(await run.do("requestEditor"), /already open/);
  await run.do("approveEditorQuestion");
  await until(async () => {
    await run.do("recoveryEdit");
    await delay(200);
    return run.all("EDITOR-DIALOG").length === 2;
  }, "No Editor question could open after the first had closed");
  await run.do("close");
  await assertEnded(run);
}

// The page's print window stops its script, as the loop here does. The Editor question has been
// open for over a second by then, and the click comes just after the page is free again.
async function uncoveringTheEditorFromThePageDoesNotApprove() {
  newWorkspace();
  writeFileSync(path.join(process.env.XDG_CONFIG_HOME, "rolecall/config.toml"), "workspace = \n");
  const run = await startWorking({ ROLECALL_TEST_CLOSE_REVIEW: "page-stalls", ROLECALL_TEST_RECOVERY: "1", VISUAL: "true" });
  await run.do("recoveryEdit");
  await run.line("EDITOR-DIALOG");
  await run.do("stallPage");
  await until(async () => /Opening config\.toml|Opening the Editor was cancelled/.test(await run.do("text")), "No Editor answer");
  assert.ok(run.has("EDITOR-BUSY"), "The repeated question did not say why");
  assert.equal(run.all("EDITOR-DIALOG").length, 2, "The uncovered Editor question did not repeat");
  assert.match(await run.do("text"), /Opening the Editor was cancelled/);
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

async function pickerDoesNotHideAnotherSaveFromClose() {
  newWorkspace();
  writeFileSync(path.join(process.env.XDG_CONFIG_HOME, "rolecall/config.toml"), "workspace = \n");
  const run = await startWorking({ ROLECALL_TEST_PENDING_PICK: "1", ROLECALL_TEST_RECOVERY: "1" });
  await run.do("recoveryChoose");
  await run.line("FOLDER-DIALOG");
  await run.do("holdRecoverySave");
  await run.do("close");
  await until(async () => (await run.do("title")).startsWith("Saving"), "The close did not wait for the save");
  assert.match(await run.do("heading"), /Couldn’t read/, "The window closed with a save pending");
  await run.do("close");
  assert.deepEqual((await run.dialog()).buttons, ["Wait", "Close anyway"], "A picker blocked the close question");
  await run.do("releaseRecoverySave");
  await run.line("DIALOG-CLOSED");
  await until(async () => !(await run.do("title")).startsWith("Saving"), "The title stayed on Saving");
  await run.do("close");
  await assertEnded(run);
}

async function theChosenFolderIsASaveAgain() {
  const workspace = newWorkspace();
  writeFileSync(path.join(process.env.XDG_CONFIG_HOME, "rolecall/config.toml"), "workspace = \n");
  const run = await startWorking({ ROLECALL_TEST_CHOSEN_FOLDER: workspace, ROLECALL_TEST_RECOVERY: "1" });
  await run.do("holdChosenFolder");
  await run.do("close");
  await until(async () => {
    const title = await run.do("title");
    assert.equal(typeof title, "string", "The window closed before the chosen folder was saved");
    return title.startsWith("Saving");
  }, "The chosen folder did not count as a save");
  await run.do("releaseChosenFolder");
  await until(async () => (await run.do("heading")) === "Today", "Today did not load after choosing a Workspace");
  await run.do("close");
  await assertEnded(run);
}

async function pendingCloseReview(order = "close-first") {
  newWorkspace();
  writeFileSync(path.join(process.env.XDG_CONFIG_HOME, "rolecall/config.toml"), "workspace = \n");
  const run = await startWorking({ ROLECALL_TEST_CLOSE_REVIEW: order, ROLECALL_TEST_RECOVERY: "1", VISUAL: "true" });
  if (order === "editor-first") {
    await run.do("recoveryEdit");
    await run.line("EDITOR-DIALOG");
    await delay(1100);
  }
  await run.do("holdRecoverySave");
  await run.do("close");
  await until(async () => (await run.do("title")).startsWith("Saving"), "Close did not wait for the save");
  await run.do("close");
  await run.line("CLOSE-REVIEW");
  return run;
}

async function aCloseQuestionKeepsOtherDialogsOut() {
  const run = await pendingCloseReview();
  await run.do("askAboutLink");
  const edit = await run.do("requestEditor");
  const pick = await run.do("duplicateRecoveryChoose");
  assert.deepEqual(["LINK-DIALOG", "EDITOR-DIALOG", "FOLDER-DIALOG"].filter(name => run.has(name)), []);
  assert.match(edit, /Could not confirm the Editor command/);
  assert.match(pick, /question open/);
  await run.do("releaseRecoverySave");
  await run.line("CLOSE-ABORTED");
  await run.do("close");
  await assertEnded(run);
}

async function anImmediateClickAfterCloseDoesNotApprove() {
  const run = await pendingCloseReview();
  await run.do("releaseRecoverySave");
  await run.line("CLOSE-ABORTED");
  const edit = await run.do("requestEditor");
  assert.equal(run.all("EDITOR-DIALOG").length, 2, "An immediate Approve did not repeat the question");
  assert.match(edit, /cancelled/);
  await run.do("close");
  await assertEnded(run);
}

// A close question covers an Editor question that has already been open for a second.
// The save finishes just before the click, uncovering Approve.
async function uncoveringTheEditorDoesNotApprove() {
  const run = await pendingCloseReview("editor-first");
  await run.do("releaseRecoverySave");
  await run.line("CLOSE-ABORTED");
  await until(async () => /Opening config\.toml|Opening the Editor was cancelled/.test(await run.do("text")), "No Editor answer");
  assert.equal(run.all("EDITOR-DIALOG").length, 2, "The uncovered Editor question did not repeat");
  assert.match(await run.do("text"), /Opening the Editor was cancelled/);
  await run.do("close");
  await assertEnded(run);
}

async function aFinishedLateWriteStillGetsReloadReview() {
  const workspace = newWorkspace();
  const config = path.join(process.env.XDG_CONFIG_HOME, "rolecall/config.toml");
  writeFileSync(config, "workspace = \n");
  const run = await startWorking({ ROLECALL_TEST_LATE_WRITE: "1", ROLECALL_TEST_RECOVERY: "1" });
  writeFileSync(config, `workspace = ${JSON.stringify(workspace)}\n`);
  await run.do("retryWithLateWrite");
  await run.line("LATE-WRITE-REVIEW");
  await run.do("askAboutLink");
  await delay(500);
  assert.ok(!run.has("LINK-DIALOG"), "A link opened over the reload question");
  await run.do("confirmReload");
  await until(async () => (await run.do("heading")) === "Today", "Today did not load after reviewing a late save");
  await run.do("close");
  await assertEnded(run);
}

const goPrograms = () => running().filter((p) => p.command.startsWith(`${goProgram}\0desktop-pipe`));

// Opens Rolecall while another copy runs. It must end at once, having started no Go program.
async function openAgain(env = {}, args = []) {
  const before = goPrograms().map((p) => p.pid);
  const second = start(env, path.join(dist, "electron"), [...sandbox, appScript, ...args]);
  const { code } = await second.exited();
  assert.ok(!second.has("STARTED"), "The second copy started a Go program");
  assert.deepEqual(goPrograms().map((p) => p.pid), before, "The second copy started a Go program");
  return { code, errors: second.errors() };
}

async function openingTwiceShowsTheFirstWindow() {
  newWorkspace();
  const run = await startWorking();
  assert.equal((await openAgain()).code, 0);
  await run.line("RAISED focus Rolecall");
  assert.ok(!run.has("RAISED restore"), "A window that was not minimised was restored");

  await run.do("minimise");
  await openAgain();
  await run.line("RAISED restore Rolecall");
  const raised = run.all("RAISED focus").length;
  await run.do("activate");
  await until(() => run.all("RAISED focus").length > raised, "macOS's opening did not show the window");

  const other = await openAgain({}, [`--rolecall-dir=${path.join(root, "untouched")}`]);
  assert.equal(other.code, 1, "Exit status when --dir was not used");
  assert.match(other.errors, /already open, so --dir was not used/);
  assert.ok(!existsSync(path.join(root, "untouched/rolecall.sqlite")), "The second copy opened the Workspace");
  await run.do("close");
  await assertEnded(run);
}

async function openingAgainWhileStartingSaysSo() {
  const workspace = newWorkspace();
  writeFileSync(path.join(workspace, ".rolecall-lock"), "", { mode: 0o600 });
  const release = await holdLock(workspace);
  try {
    const run = start();
    await run.line("STARTED");
    await openAgain();
    await run.line("NOTICE Starting Rolecall");
    await run.line("RAISED focus Starting Rolecall");
    release();
    await run.line("LOADED");
    assert.equal(run.all("NOTICE").length, 1);
    process.kill(run.pid, "SIGTERM");
    await assertEnded(run);
  } finally {
    release();
  }
}

async function firstActivateWaitsForTheStartingNoticeDelay() {
  const workspace = newWorkspace();
  writeFileSync(path.join(workspace, ".rolecall-lock"), "", { mode: 0o600 });
  const release = await holdLock(workspace);
  try {
    const run = start({ ROLECALL_TEST_ACTIVATE_ON_START: "1" });
    await run.line("ACTIVATE-SENT");
    await delay(500);
    assert.equal(run.all("NOTICE Starting Rolecall").length, 0, "The first activate showed the notice early");
    await run.line("NOTICE Starting Rolecall");
    release();
    await run.line("LOADED");
    process.kill(run.pid, "SIGTERM");
    await assertEnded(run);
  } finally {
    release();
  }
}

async function laterActivateRestoresTheStartingNotice() {
  const workspace = newWorkspace();
  writeFileSync(path.join(workspace, ".rolecall-lock"), "", { mode: 0o600 });
  const release = await holdLock(workspace);
  try {
    const run = start({ ROLECALL_TEST_ACTIVATE_LATER: "1" });
    await run.line("NOTICE Starting Rolecall");
    await run.line("ACTIVATE-LATER-SENT");
    await run.line("RAISED restore Starting Rolecall");
    release();
    await run.line("LOADED");
    process.kill(run.pid, "SIGTERM");
    await assertEnded(run);
  } finally {
    release();
  }
}

async function closingTheStartingNoticeEndsRolecall() {
  const workspace = newWorkspace();
  writeFileSync(path.join(workspace, ".rolecall-lock"), "", { mode: 0o600 });
  const release = await holdLock(workspace);
  try {
    const run = start({ ROLECALL_TEST_CLOSE_NOTICE: "1" });
    await run.line("NOTICE Starting Rolecall");
    await assertEnded(run);
    assert.ok(!existsSync(path.join(workspace, "rolecall.sqlite")), "The Workspace was opened");
  } finally {
    release();
  }
}

async function closingTheStartingNoticeBeforeTheWindowShowsEndsRolecall() {
  const workspace = newWorkspace();
  writeFileSync(path.join(workspace, ".rolecall-lock"), "", { mode: 0o600 });
  const release = await holdLock(workspace);
  try {
    const run = start({ ROLECALL_TEST_HOLD_WINDOW: "1" });
    await run.line("NOTICE Starting Rolecall");
    release();
    await run.line("SHOW-HELD");
    await assertEnded(run);
  } finally {
    release();
  }
}

async function aProfileThatCannotBeWrittenIsExplained() {
  const workspace = newWorkspace();
  const env = newHome();
  const profile = path.join(env.XDG_CONFIG_HOME, "Electron");
  mkdirSync(env.XDG_CONFIG_HOME);
  mkdirSync(profile, { mode: 0o500 });
  try {
    const run = start(env);
    const shown = await run.dialog();
    assert.match(shown.message, /could not open/);
    assert.ok(shown.detail.includes(profile), "The message does not name the folder");
    assert.equal((await run.exited()).code, 1, "Exit status with no window");
    await nothingRunning();
    assert.ok(!existsSync(path.join(workspace, "rolecall.sqlite")), "The Workspace was opened");
  } finally {
    chmodSync(profile, 0o700);
  }
}

async function openingAgainAsksNothingOfASaveQuestion() {
  const { workspace, run, go, release } = await unansweredSave({ ROLECALL_TEST_READING: "1" });
  try {
    await run.do("close");
    await run.do("close"); // asks whether to wait
    await openAgain();
    await run.line("RAISED focus Rolecall");
    await assertHeld(run, go);
  } finally {
    release();
  }
  await assertSavedThenCloses(workspace, run);
}

async function openingAgainBehindAMessageStartsNothing() {
  newWorkspace();
  const run = await startWorking({ ROLECALL_TEST_READING: "1" });
  process.kill(goProcess(), "SIGKILL");
  await run.dialog();
  assert.equal((await openAgain()).code, 0);
  assert.equal(run.exit(), undefined, "The message was lost");
  process.kill(run.pid, "SIGKILL"); // the Owner is still reading
  await nothingRunning();
}

// A save is under way and the Owner has chosen "Close anyway": the window has gone, and the Go
// program is still writing.
async function closedAnyway(args = []) {
  const save = await unansweredSave({ ROLECALL_TEST_ANSWER: "1" }, "submit", args);
  try {
    await save.run.do("forgetSteps");
    await save.run.do("close");
    await save.run.do("close"); // asks, and is answered "Close anyway"
    await save.run.line("DIALOG-CLOSED");
  } catch (error) {
    save.release();
    throw error;
  }
  return save;
}

// Ends the copy that Rolecall opened by itself, whose lines this test does not get.
async function endReopened(go) {
  const next = await until(() => goProcess() !== go && goProcess(), "Rolecall did not open again");
  const command = goPrograms().find((p) => p.pid === next).command;
  const opened = Number(readFileSync(`/proc/${next}/stat`, "utf8").split(") ")[1].split(" ")[1]);
  await delay(2_000);
  process.kill(opened, "SIGTERM");
  await nothingRunning();
  return command;
}

// The new copy waits for the old Go program to end, and opens what it was asked to, not what
// the first copy was.
async function openingAgainWhileClosingOpensAfterwards() {
  const named = mkdtempSync(path.join(root, "named-"));
  cpSync(path.join(root, "untouched"), named, { recursive: true });
  const { workspace, run, go, release } = await closedAnyway([`--rolecall-dir=${named}`]);
  try {
    await openAgain();
    await run.line("NOTICE Closing Rolecall");
    assert.deepEqual(goPrograms().map((p) => p.pid), [go], "Two Go programs ran");
  } finally {
    release();
  }
  assert.ok(!(await endReopened(go)).includes("--dir"), "The first run's folder came back");
  assert.ok(hasTrack(workspace), "The change was not saved");
}

async function aRefusedFolderOpensNothingAfterwards() {
  const { run, release } = await closedAnyway();
  try {
    const other = await openAgain({}, [`--rolecall-dir=${path.join(root, "untouched")}`]);
    assert.equal(other.code, 1, "Exit status when --dir was not used");
    assert.match(other.errors, /already open, so --dir was not used/);
  } finally {
    release();
  }
  await assertEnded(run);
  await delay(2_000);
  assert.equal(running().length, 0, "Rolecall opened again");
  assert.ok(!run.has("NOTICE Closing"), "The refused copy was told that Rolecall would open");
}

// The window has gone when the Go program dies, so only a message can say that the save may be
// lost. With another opening asked for, that comes after the message.
async function goDyingWhileClosingIsExplained(askAgain) {
  const { run, go, release } = await closedAnyway();
  try {
    if (askAgain) {
      await openAgain();
      await run.line("NOTICE Closing Rolecall");
    }
    process.kill(go, "SIGKILL");
    const shown = await run.line("DIALOG {\"type\":\"error\"");
    assert.match(shown, /stopped working/);
    assert.match(shown, /check that your last change was saved/);
    assert.ok(!goProcess(), "Rolecall opened again before the message was read");
  } finally {
    release();
  }
  assert.equal((await run.exited()).code, 1, "Electron's exit status after a failure");
}

async function goDyingAfterCloseAnywayIsExplained() {
  await goDyingWhileClosingIsExplained(false);
  await nothingRunning();
}

async function goDyingBeforeAReopenIsExplained() {
  await goDyingWhileClosingIsExplained(true);
  await endReopened(undefined);
}

// Everything the Owner has in the database, one row to a line.
function records(workspace) {
  const database = new DatabaseSync(path.join(workspace, "rolecall.sqlite"), { readOnly: true, timeout: 5_000 });
  try {
    return database.prepare("SELECT name FROM sqlite_master WHERE type = 'table' ORDER BY name").all()
      .flatMap(({ name }) => database.prepare(`SELECT * FROM "${name}"`).all()
        // Adding a Track gives the list of Tracks a new revision, on every row.
        .map((row) => `${name} ${JSON.stringify({ ...row, revision: name === "tracks" ? undefined : row.revision })}`));
  } finally {
    database.close();
  }
}

// Nothing keeps a new copy waiting for a Go program whose Electron was killed. For one
// Workspace, its lock keeps the two apart.
async function startingAtOnceAfterElectronIsKilledKeepsTheSave() {
  const { workspace, run, go, release } = await unansweredSave();
  let again;
  let before;
  try {
    before = records(workspace);
    process.kill(run.pid, "SIGKILL");
    await run.exited();
    again = startWorking();
    await until(() => goPrograms().some((p) => p.pid !== go), "The new copy did not start");
    assert.ok(goPrograms().some((p) => p.pid === go), "The old Go program had already ended");
  } finally {
    release();
  }
  again = await again;
  await until(() => hasTrack(workspace), "The change was not saved");
  const after = records(workspace);
  assert.deepEqual(before.filter((row) => !after.includes(row)), [], "Something else changed or was lost");
  const added = after.filter((row) => !before.includes(row));
  assert.ok(added.length && added.every((row) => row.includes("Robotics")), `More than the save: ${added}`);
  await again.do("close");
  await assertEnded(again);
}

async function startingAgainAfterGoStoppedKeepsTheWorkspace() {
  const { workspace, run, go, release } = await unansweredSave();
  try {
    process.kill(go, "SIGKILL");
    await expectFailure(run, /stopped working/, /check that your last change was saved/);
  } finally {
    release();
  }
  assert.ok(!hasTrack(workspace), "The change was saved after all");
  const again = await startWorking();
  assert.equal(await again.do("heading"), "Today");
  await again.do("close");
  await assertEnded(again);
}

// A home that Rolecall has never seen.
function newHome() {
  const home = mkdtempSync(path.join(root, "home-"));
  return { HOME: home, XDG_CONFIG_HOME: path.join(home, ".config"), XDG_CACHE_HOME: path.join(home, ".cache") };
}

async function theFirstRunCreatesAWorkspace() {
  const env = newHome();
  for (const opening of ["first", "second"]) {
    const run = await startWorking(env);
    assert.equal(await run.do("heading"), "Today", `The ${opening} opening`);
    assert.match(await run.do("text"), /Add your first role/);
    await run.do("close");
    await assertEnded(run);
  }
  const workspace = path.join(env.HOME, ".rolecall/workspace");
  assert.ok(existsSync(path.join(workspace, "rolecall.sqlite")), "No Workspace was made");
  assert.ok(readFileSync(path.join(env.XDG_CONFIG_HOME, "rolecall/config.toml"), "utf8").includes(workspace));
}

async function aMissingWorkspaceIsReplaced() {
  newWorkspace();
  const config = path.join(process.env.XDG_CONFIG_HOME, "rolecall/config.toml");
  writeFileSync(config, `workspace = ${JSON.stringify(path.join(root, "gone"))}\n`);
  const folder = mkdtempSync(path.join(root, "chosen-"));
  const run = await startWorking({ ROLECALL_TEST_RECOVERY: "1", ROLECALL_TEST_CHOSEN_FOLDER: folder });
  assert.match(await run.do("heading"), /Couldn’t open Workspace/);
  await run.do("recoveryCreate");
  await until(async () => (await run.do("heading")) === "Today", "Today did not load after creating a Workspace");
  await run.do("close");
  await assertEnded(run);
  assert.ok(readFileSync(config, "utf8").includes(folder), "The new Workspace was not remembered");
  const again = await startWorking();
  assert.equal(await again.do("heading"), "Today");
  await again.do("close");
  await assertEnded(again);
}

// As a package installs them: `rolecall` beside the Desktop app, each starting the other's part.
async function theRolecallCommandOpensTheApp() {
  newWorkspace();
  const other = mkdtempSync(path.join(root, "named-"));
  cpSync(path.join(root, "untouched"), other, { recursive: true });
  const app = path.join(dist, "rolecall-desktop");
  writeFileSync(app, `#!/bin/sh\nexec "$(dirname "$0")/electron" ${sandbox.join(" ")} '${appScript}' "$@"\n`);
  chmodSync(app, 0o755);
  try {
    const run = start({}, goProgram, ["--dir", other]);
    await run.line("LOADED");
    assert.ok(goPrograms()[0].command.includes(`--dir\0${other}\0`), "--dir did not reach the Go program");
    process.kill(run.pid, "SIGTERM");
    await assertEnded(run);
    assert.ok(existsSync(path.join(other, "rolecall.sqlite")), "The named Workspace was not opened");
  } finally {
    rmSync(app);
  }
}

async function main() {
  checkProfile(); // Immediately after the smoke test closed normally.
  const only = process.env.ROLECALL_TEST_ONLY; // for working on one case
  for (const test of [aProxyFailureStopsBeforeSignIn, nativeActionsRefuseBadMessagesAndFollowHTTPS, recoveringTheWorkspaceReloadsTheWindow,
    closingWithTheEditorQuestionOpenEndsItsWait, thePageOpensNothingOverTheEditorQuestion,
    reloadingThePageClosesTheEditorQuestion,
    uncoveringTheEditorFromThePageDoesNotApprove, closingWithThePickerOpenEndsItsWait, pickerDoesNotHideAnotherSaveFromClose,
    theChosenFolderIsASaveAgain, aCloseQuestionKeepsOtherDialogsOut, anImmediateClickAfterCloseDoesNotApprove,
    uncoveringTheEditorDoesNotApprove, aFinishedLateWriteStillGetsReloadReview, theRolecallCommandOpensTheApp,
    closingWithTypedTextAsks, quittingWithTypedTextAsks, twoQuickClosesAskAboutTextOnce, endingTheSessionDoesNotWaitForTypedText,
    endingTheSessionDuringTheCheckAsksNothing, theEndOfTheSessionClosesTheQuestion,
    aStuckPageWithTypedTextDoesNotTrapTheWindow, aCrashReplacesTheQuestionAboutText,
    theFirstRunCreatesAWorkspace, aMissingWorkspaceIsReplaced, openingTwiceShowsTheFirstWindow,
    openingAgainWhileStartingSaysSo, closingTheStartingNoticeEndsRolecall,
    openingAgainAsksNothingOfASaveQuestion, openingAgainBehindAMessageStartsNothing,
    openingAgainWhileClosingOpensAfterwards, aRefusedFolderOpensNothingAfterwards, goDyingAfterCloseAnywayIsExplained,
    goDyingBeforeAReopenIsExplained, startingAtOnceAfterElectronIsKilledKeepsTheSave,
    closingTheStartingNoticeBeforeTheWindowShowsEndsRolecall, aProfileThatCannotBeWrittenIsExplained,
    startingAgainAfterGoStoppedKeepsTheWorkspace, anIdleCloseIsInstant, aSlowSaveIsShownAfterClosing, aFailedSaveKeepsTheFormOpen,
    closingAgainAsksToWait, quittingAgainAsksToWait, closingAnywayStillSaves, theQuestionClosesOnceAnswered,
    endingTheSessionIsHeldForASave, stoppingElectronWaitsForASave, aDroppedRequestDoesNotTrapTheWindow,
    closingAsASaveIsSentIsHeld, closingAsAFileIsSentIsHeld, leavingThePageWaitsForASave,
    reloadingWaitsForASave, leavingAfterAHeldCloseWaitsForASave, openingHistoryIsHeld,
    followingALinkByKeyboardWaitsForASave, goingBackWaitsForASave, goingBackFromThePageWaitsForASave,
    aSaveNotYetSentKeepsThePage, closingWithASaveNeverSentAsks, quittingWithASaveNeverSentAsks,
    closingAsThePageGoesAsksTheNext, twoQuickClosesAsk, twoQuickQuitsAsk, twoQuickIdleClosesClose, noSaveStartsOnceThePageAgreesToClose,
    reloadingAfterASaveHeldBackKeepsIt, savingAfterAReloadHeldBackKeepsIt,
    aSaveIsSentWhileASlowReadHoldsTheWindow, aSaveHeldBackIsMadeWhenTheWindowStays, closingAsTheAnswerComesKeepsTheWindow,
    gettingStuckWhileHeldDoesNotTrapTheWindow, aSaveWhileLeavingKeepsThePage, aChoiceSavedWhileLeavingKeepsThePage, aCrashReplacesTheQuestion, goEndingReplacesTheQuestion,
    aCrashDuringACloseIsExplained, aCrashHeardOfLateIsExplained, anErrorIsNotThePagesAnswer,
    aSwapSendsASaveHeldBack, closingWaitsForAStalledGo, aRefusalIsSaidWhenItsFormHasGone, theTitleIsPutBackAfterADroppedRequest,
    aStuckPageDoesNotTrapTheWindow, aCrashedPageIsExplained,
    aSlowStartIsNotCutShort, killingElectronEndsGo, goStoppingFirstIsExplained, aFailedRecoveryReplacesTheLinkQuestion,
    aSecondBlankPageIsRecoveredFrom,
    differentVersionsAreRefused, aMissingGoProgramIsExplained, aSilentGoProgramIsExplained,
    aGarbledGoProgramIsExplained, aFailureBeforeReadyUsesStartupAdvice,
    firstActivateWaitsForTheStartingNoticeDelay, laterActivateRestoresTheStartingNotice]) {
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
