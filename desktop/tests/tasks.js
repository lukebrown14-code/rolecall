// The main tasks, worked as an Owner works them: with a real mouse, in the real window. Each case
// is a fault that an Owner met (issue #567). smoke.sh runs this in Electron, on the hidden display.
const assert = require("node:assert/strict");
const { cpSync, existsSync, mkdirSync, writeFileSync } = require("node:fs");
const path = require("node:path");
const { setTimeout: delay } = require("node:timers/promises");
const { app, dialog } = require("electron");
const { asClient, until, waitFor } = require("./page");

// Its own Workspace: the tests before this one have changed theirs.
const workspace = path.join(__dirname, "..", "tasks-workspace");
const kestrel = "SWE/kestrel-freight-backend-engineer-go-2026-11-14";
const mallee = "SWE/mallee-robotics-software-engineer-fleet-tools-2026-11-03";
const paperbark = "SWE/paperbark-software-backend-engineer-2026-10-22";
const address = (page, id, tab = "") => `${page}?app=${encodeURIComponent(id)}${tab && `&tab=${tab}`}`;

let contents;
const inPage = (script) => contents.executeJavaScript(script);
const ready = (expression, message) => waitFor(contents, expression, message);
const company = () => inPage('document.querySelector("#record-body h1")?.textContent');
// An event stays on the page. "Event saved." goes at the next live refresh.
const hasEvent = (title) => `[...document.querySelectorAll("article.application-event h2")].some((event) => event.textContent === "${title}")`;

// Opens a page afresh, with nothing typed in it.
async function open(page) {
  await inPage(`void (window.rolecallUnsaved?.(true), window.old = true, location.assign(${JSON.stringify(page)}))`);
  await ready("!window.old && !!window.htmx && document.readyState === 'complete'", `${page} did not load`);
}

// Where the middle of an element is, once it has been scrolled to. Chromium drops a click on what
// it has not drawn yet, so the element must be in the same place two frames later.
const placeOf = (selector) => inPage(`(async () => {
  if (document.readyState !== "complete" || document.querySelector(".htmx-added, .htmx-settling")) return null;
  const find = () => document.querySelector(${JSON.stringify(selector)});
  const place = () => {
    const { x, y, width, height } = find()?.getBoundingClientRect() ?? {};
    return width ? { x: Math.round(x + width / 2), y: Math.round(y + height / 2) } : null;
  };
  const frame = () => new Promise((resolve) => requestAnimationFrame(resolve));
  find()?.scrollIntoView({ block: "nearest" });
  const before = place();
  await frame();
  await frame();
  const now = place();
  return now && now.x === before?.x && now.y === before.y ? now : null;
})()`);
async function middle(selector) {
  let place;
  await until(async () => (place = await placeOf(selector)), `${selector} did not appear`);
  return place;
}

// A real click. count is 2 for the second of a double-click, as Chromium counts it.
function clickAt(place, count = 1) {
  for (const type of ["mouseDown", "mouseUp"]) {
    contents.sendInputEvent({ ...place, type, button: "left", clickCount: count });
  }
}
// A live refresh can redraw an element just as it is pressed, and then no click reaches it, or
// htmx has not read it yet. Says whether the click counted.
async function press(selector) {
  const place = await placeOf(selector);
  if (!place) return false;
  await inPage(`void (window.pressed = false, window.addEventListener("click", ({ target }) => {
    const hit = target.closest(${JSON.stringify(selector)});
    window.pressed = Boolean(hit && (!hit.matches("[hx-get], [hx-post]") || hit["htmx-internal-data"]?.initHash));
  }, { capture: true, once: true }))`);
  clickAt(place);
  for (let i = 0; i < 20; i++, await delay(50)) {
    if (await inPage("window.pressed !== false")) return true; // or another page has come
  }
  return false;
}
const click = (selector) => until(() => press(selector), `${selector} could not be pressed`);

// Opens a tab. One pressed while a live refresh is on its way is lost, so press it until it opens.
const openTab = (tab) => until(async () => {
  await press(`#tab-${tab}`);
  for (let i = 0; i < 40; i++, await delay(50)) {
    if (await inPage(`document.querySelector("#tab-${tab}")?.getAttribute("aria-pressed") === "true"`)) return true;
  }
  return false;
}, `The ${tab} tab did not open`);

const textOf = (selector) => inPage(`document.querySelector(${JSON.stringify(selector)})?.textContent.replace(/\\s+/g, " ").trim() || ""`);
const valueOf = (selector) => inPage(`document.querySelector(${JSON.stringify(selector)}).value`);
const asked = () => inPage('document.getElementById("leave").open');
const asks = (message) => ready('document.getElementById("leave").open', message);

// A live refresh can redraw a field just before it is typed in, so that the click or the text
// misses it, or fold an empty form away. Try again.
const type = (selector, text) => until(async () => {
  const field = `document.querySelector(${JSON.stringify(selector)})`;
  await inPage(`${field}?.closest("details")?.setAttribute("open", "")`);
  if (!await press(selector) || !await inPage(`document.activeElement === ${field}`)) return false;
  await contents.insertText(text);
  return inPage(`${field}?.value.includes(${JSON.stringify(text)})`);
}, `${selector} could not be typed in`);

// Draws a part of the page again, as a live refresh does. htmx hears nothing of one for a part
// that it has not read yet, which it does just after drawing it.
async function refresh(selector, message) {
  await askForRefresh(selector);
  await ready("!window.old.isConnected", message);
}
const askForRefresh = (selector) => ready(`(() => {
  window.old = document.querySelector(${JSON.stringify(selector)});
  if (!window.old?.["htmx-internal-data"]?.initHash) return false;
  htmx.trigger(window.old, "rolecall:refresh");
  return true;
})()`, `${selector} is not there to be refreshed`);

const scrolled = (selector) => inPage(`document.querySelector(${JSON.stringify(selector)}).scrollTop`);

// Another program changes an Application, and the page hears of it.
const captureLeads = (names) => asClient(async (call) => {
  for (const name of names) {
    const result = await call("capture_lead", {
      title: `Fictional role ${name}`, company: `Example Company ${name}`, track: "SWE",
      url: `https://example.test/jobs/${name}`, jd_markdown: `Fictional ad ${name}.\n\n${"A long line of a job ad.\n\n".repeat(200)}`,
      jd_completeness: "full", allow_duplicate: true,
    });
    assert.ok(!result.isError, `MCP refused a fictional Lead: ${JSON.stringify(result.content)}`);
  }
});

// The same, seen in Leads. Waiting for it there keeps its live refresh from redrawing a row just
// as the test clicks it.
async function openLeadsWith(names) {
  await open("leads");
  await captureLeads(names);
  for (const name of names) {
    await ready(`[...document.querySelectorAll("#rows .queue-row")].some((row) => row.textContent.includes("Example Company ${name}"))`,
      `${name} did not appear in Leads`);
  }
  await delay(500);
}

// F8
async function theListStaysWhereItWasOnALiveRefresh() {
  await openLeadsWith(Array.from({ length: 80 }, (_, i) => `list-${i}`));
  await inPage('void (document.getElementById("rows").scrollTop = 1500)');
  // A row in the middle of what is on the screen.
  await inPage(`void (() => {
    const list = document.getElementById("rows").getBoundingClientRect();
    [...document.querySelectorAll("#rows .queue-row")]
      .find((row) => row.getBoundingClientRect().top > list.top + list.height / 2).setAttribute("data-test-row", "");
  })()`);
  await click("[data-test-row]");
  const chosen = `document.querySelector('#rows .queue-row[aria-current="true"]')?.getBoundingClientRect().top`;
  await ready(`${chosen} > 0`, "No row was chosen");
  const before = await inPage(chosen);
  await captureLeads(["elsewhere", "a-first"]); // one of them above it
  await ready('document.getElementById("rows").textContent.includes("Example Company a-first")', "The list was not refreshed");
  await delay(300);
  assert.ok(Math.abs(await inPage(chosen) - before) < 5, `The chosen row went from ${before} to ${await inPage(chosen)}`);
}

// F8
async function aReadingTabOpensNearItsTop() {
  await openLeadsWith(["reading"]);
  await click('[id^="row-SWE/example-company-reading-"]');
  await ready('document.querySelector("#record-body h1")?.textContent.includes("reading")', "The record did not open");
  await inPage('void (document.getElementById("record").scrollTop = 60)');
  const before = await scrolled("#record");
  await openTab("jd");
  await delay(300);
  assert.ok(await scrolled("#record") <= before + 10, `The record went from ${before} to ${await scrolled("#record")}`);
  // Nor does a live refresh of what is being read lose the place.
  await inPage('void (document.getElementById("record").scrollTop = 900)');
  await refresh("#record-body", "The record was not refreshed");
  await delay(300);
  assert.equal(await scrolled("#record"), 900, "A live refresh lost the place in the record");
}

// F10
async function aSavedBackupIsNotAnUnsavedEdit() {
  const parent = path.join(__dirname, "..", "tasks-workspace-backups");
  mkdirSync(parent);
  const pick = dialog.showOpenDialog;
  dialog.showOpenDialog = async () => ({ canceled: false, filePaths: [parent] });
  try {
    await open("settings?page=backup-and-export");
    const folder = "#backup-destination";
    const choose = '[hx-post*="field=backup-destination"]';
    await click(choose);
    await ready(`document.querySelector("${folder}").value`, "No backup folder was chosen");
    const chosen = await valueOf(folder);
    // Someone else takes the name first, so the backup is refused.
    mkdirSync(chosen);
    await click("#f-backup [type=submit]");
    await ready('document.getElementById("backup-result").textContent.trim()', "The backup was not answered");
    assert.doesNotMatch(await textOf("#backup-result"), /Backup saved/);
    assert.equal(await valueOf(folder), chosen, "A refused backup lost the chosen folder");
    await click('.masthead-link[href*="/leads"]');
    await asks("A refused backup no longer counted as unsaved");
    await click('#leave [value="stay"]');

    await click(choose);
    await ready(`document.querySelector("${folder}").value !== ${JSON.stringify(chosen)}`, "No second folder was chosen");
    await click("#f-backup [type=submit]");
    await ready('document.getElementById("backup-result").textContent.includes("Backup saved")', "The backup was not saved");
    assert.ok(existsSync(await valueOf(folder)), "The page no longer says where the backup is");
    // What the backup said outlives a live refresh.
    await refresh("[data-keep-drafts]", "Settings was not refreshed");
    assert.match(await textOf("#backup-result"), /Backup saved/);
    await click('.masthead-link[href*="/leads"]');
    await ready('!!document.querySelector("#rows .queue-row") || document.getElementById("leave")?.open', "Leads did not open");
    assert.ok(!await asked(), "A saved backup was called an unsaved edit");
  } finally {
    dialog.showOpenDialog = pick;
  }
}

// F1. Chromium counts the second click of a double-click as 2, however much has changed under
// the pointer in between. The clicks here carry the count, so nothing hangs on the timing.
async function aDoubleClickChangesOneApplication() {
  for (const [page, button, done] of [
    ["leads", "#record-dismiss", "Dismissed"],
    ["today?sort=company", "#record-followed-up", "ollow"],
  ]) {
    await (page === "leads" ? openLeadsWith(["double-0", "double-1"]) : open(page));
    await inPage(`void (window.sends = [], document.addEventListener("htmx:beforeSend", (event) =>
      event.detail.requestConfig.verb === "post" && window.sends.push(event.detail.pathInfo.requestPath)))`);
    const sends = () => inPage("window.sends.length");
    const next = (now) => ready(`document.querySelector("#record-body h1").textContent !== ${JSON.stringify(now)} && !!document.querySelector("${button}")`,
      `${button} did not bring the next Application`);
    const first = await company();
    await click(button);
    await next(first);
    const second = await company();
    clickAt(await middle(button), 2);
    clickAt(await middle(button), 3);
    await delay(500);
    assert.equal(await company(), second, `The second click of a double-click on ${button} changed the next Application`);
    assert.equal(await sends(), 1);
    assert.match(await textOf("#feedback"), new RegExp(done));
    // A click of its own still works at once, and so does the keyboard.
    await click(button);
    await ready(`window.sends.length === 2 && document.querySelector("#record-body h1").textContent !== ${JSON.stringify(second)}`,
      `A separate click on ${button} did nothing`);
  }
  await open("leads");
  const first = await company();
  await inPage('document.getElementById("record-dismiss").focus()');
  for (const type of ["keyDown", "char", "keyUp"]) contents.sendInputEvent({ type, keyCode: type === "char" ? "\r" : "Enter" });
  await ready(`document.querySelector("#record-body h1").textContent !== ${JSON.stringify(first)}`, "Enter no longer dismisses");
}

// Opens the Add dialog with these fields typed, and waits until it can be sent.
async function addDialog(page, fields) {
  await open(page);
  await click(".queue-add button");
  await ready('!!document.querySelector(".add-form")', "The Add dialog did not open");
  for (const [id, text] of Object.entries(fields)) await type(`#add-${id}`, text);
}

// F7
async function aFormSentBeforeItIsReadyIsSentOnce() {
  for (const times of [1, 2]) {
    await open("leads");
    await inPage(`void (() => {
      window.sends = [];
      document.addEventListener("htmx:beforeSend", (event) => window.sends.push(event.detail.pathInfo.requestPath));
      // The form is on the page. htmx takes it over 20 ms later.
      new MutationObserver((_, watcher) => {
        watcher.disconnect();
        const form = document.querySelector(".add-form");
        form.elements.url.value = "https://example.test/jobs/gap-${times}";
        form.elements.title.value = "Gap ${times}";
        form.elements.company.value = "Example Gap ${times}";
        for (let i = 0; i < ${times}; i++) form.requestSubmit(form.querySelector(".button-primary"));
      }).observe(document.getElementById("dialog-body"), { childList: true });
    })()`);
    const visited = [];
    const visit = (event) => visited.push(event.url);
    contents.on("did-start-navigation", visit);
    await click(".queue-add button");
    await delay(1000);
    contents.off("did-start-navigation", visit);
    assert.ok(!visited.some((url) => /company=/.test(url)), "Typed text reached the address bar");
    await ready('document.getElementById("feedback").textContent.includes("Added Lead")', "The Lead was not added");
    assert.equal(await inPage('window.sends.filter((path) => path.endsWith("/leads/add")).length'), 2, "The form was not read once and sent once");
  }
}

// Holds the next request for a path. What it gives back says when the request is here, and
// answers it with a page of the test's own. Nothing leaves the computer.
async function hold(ending, resourceType = "XHR") {
  const cdp = contents.debugger;
  if (!cdp.isAttached()) cdp.attach();
  let paused;
  const heard = (_event, method, params) => {
    if (method === "Fetch.requestPaused") paused ||= params.requestId;
  };
  cdp.on("message", heard);
  await cdp.sendCommand("Fetch.enable", { patterns: [{ urlPattern: `*${ending}`, resourceType }] });
  const done = async (command, params) => {
    await cdp.sendCommand(command, { requestId: paused, ...params });
    cdp.off("message", heard);
    await cdp.sendCommand("Fetch.disable");
  };
  return {
    sent: () => until(() => paused, `Nothing was sent to ${ending}`),
    release: () => done("Fetch.continueRequest"),
    givenUp: () => done("Fetch.continueRequest").catch(() => cdp.sendCommand("Fetch.disable")), // by the page
    answer: (html) => done("Fetch.fulfillRequest", {
      responseCode: 200, body: Buffer.from(html).toString("base64"),
      responseHeaders: [{ name: "Content-Type", value: "text/html; charset=utf-8" }],
    }),
  };
}

// The Add form as the server draws it once it has read an ad. Rolecall reads no page on this
// computer, so a fetch of a local one is refused. add_test.go covers the server's own part.
const fetchedAd = (fields) => inPage(`fetch(new URL("leads/add", document.baseURI), { headers: { "HX-Request": "true" } })
  .then((answer) => answer.text()).then((text) => {
    const form = new DOMParser().parseFromString(text, "text/html");
    for (const [id, value] of Object.entries(${JSON.stringify(fields)})) {
      const field = form.getElementById("add-" + id);
      field.setAttribute("value", value);
      if (field.type === "textarea") field.textContent = value;
    }
    form.getElementById("add-description").open = true;
    form.querySelector("form").insertAdjacentHTML("beforeend", "<span data-draft hidden></span>");
    return form.body.innerHTML;
  })`);

// F5
async function aFetchedAdFillsOnlyWhatIsStillEmpty() {
  const ad = "https://example.test/jobs/slow";
  const fetched = { url: ad, title: "Fetched role", company: "Fetched company", location: "Fetched town", jd: "The fetched ad." };
  const field = (id) => valueOf(`#add-${id}`);
  await addDialog("leads", { url: ad, location: "Typed before" });
  let fetching = await hold("/leads/add/fetch");
  const answer = await fetchedAd({ ...fetched, location: "Typed before" });
  await click("#add-fetch");
  await fetching.sent();
  await type("#add-company", "Typed meanwhile");
  await type("#add-title", "Half a");
  await fetching.answer(answer);
  await ready('document.getElementById("add-jd").value === "The fetched ad."', "The ad did not arrive");
  await delay(200);
  await contents.insertText(" title");
  assert.deepEqual(
    [await field("url"), await field("company"), await field("title"), await field("location")],
    [ad, "Typed meanwhile", "Half a title", "Typed before"], "The ad replaced what was typed while it was fetched");

  // The Owner gave up on the ad, and is adding another Lead.
  await addDialog("leads", { url: ad });
  fetching = await hold("/leads/add/fetch");
  await click("#add-fetch");
  await fetching.sent();
  await click('.dialog-head [form="dialog-close"]');
  await click("#dialog [data-discard-confirm]");
  await ready('!document.getElementById("dialog").open', "The dialog did not close");
  await click(".queue-add button");
  await ready('!!document.querySelector(".add-form")', "The dialog did not open again");
  await type("#add-title", "Another Lead");
  await fetching.answer(answer);
  await delay(500);
  assert.equal(await field("title"), "Another Lead", "The ad arrived in another Lead's form");

  // A refused description keeps its first blank line.
  await type("#add-company", "Example Company");
  await type("#add-closes", "someday");
  await inPage('void (document.getElementById("add-jd").value = "\\nAfter a blank line")');
  await click("#dialog-body .button-primary");
  await ready('!!document.querySelector(".add-form [aria-invalid=true]")', "A date that is not one was not refused");
  assert.equal(await field("jd"), "\nAfter a blank line", "A refusal took the first blank line");
  await click('.dialog-head [form="dialog-close"]');
  await click("#dialog [data-discard-confirm]");
}

// Presses something that leaves what is typed. Rolecall must ask, and Keep editing must keep it.
async function keepsAfterAsking(leave, kept, what) {
  const before = contents.getURL();
  await (typeof leave === "function" ? leave() : click(leave));
  await asks(`${what} dropped what was typed without asking`);
  await click('#leave [value="stay"]');
  await delay(200);
  assert.ok(!await asked(), "Keep editing did not close the question");
  assert.ok(await inPage("document.activeElement !== document.body"), `Keep editing after ${what} lost the focus`);
  assert.equal(contents.getURL(), before);
  for (const [selector, text] of Object.entries(kept)) {
    assert.equal(await valueOf(selector), text, `Keep editing after ${what} lost the text`);
    assert.ok(await inPage(`document.querySelector(${JSON.stringify(selector)}).checkVisibility()`), `${what} hid the text`);
  }
}

// F2
async function interviewTextIsNotDroppedWithoutAsking() {
  const title = '#application-events > details [name="title"]';
  const notes = '#application-events > details [name="notes"]';
  const addEvent = async () => {
    await click("#application-events > details > summary");
    await type(title, "Half an event");
    await type(notes, "Half a note");
  };
  const half = { [title]: "Half an event", [notes]: "Half a note" };
  const other = '#rows .queue-row:not([aria-current="true"])';
  await open(address("submitted", mallee, "interviews"));

  // Nothing typed, nothing asked.
  await click("#application-events > details > summary");
  await openTab("overview");
  await openTab("interviews");
  await ready(`!!document.querySelector(${JSON.stringify(title)})`, "Interviews did not open again");

  await addEvent();
  await keepsAfterAsking("#tab-overview", half, "Another tab");
  await keepsAfterAsking(other, half, "Another Application");
  await keepsAfterAsking('.masthead-link[href*="/leads"]', half, "Another page");

  // Saving something else redraws the record, and a filter that hides it would bring another.
  await click("#edit-record");
  await ready('!!document.querySelector(".edit-form")', "Edit did not open");
  await type("#edit-location", "Example Town");
  await click(".edit-form .button-primary");
  await ready('!document.getElementById("dialog").open && document.getElementById("feedback").textContent.trim()', "The edit was not saved");
  await delay(200);
  for (const [selector, text] of Object.entries(half)) {
    assert.equal(await valueOf(selector), text, "Saving Edit dropped what was typed in the record");
    assert.ok(await inPage(`document.querySelector(${JSON.stringify(selector)}).checkVisibility()`), "Saving Edit folded the form away");
  }
  const name = await company();
  await type("#q", "zzzz");
  await ready('!document.querySelector("#rows .queue-row")', "The filter did nothing");
  assert.equal(await company(), name, "A filter took the record away");
  assert.equal(await valueOf(title), "Half an event", "A filter dropped what was typed");
  await click("[data-clear-filters]");
  await ready('!!document.querySelector("#rows .queue-row")', "The filter was not cleared");
  assert.equal(await valueOf(title), "Half an event", "Clearing the filter dropped what was typed");
  assert.equal(await inPage('document.querySelector(\'#rows .queue-row[aria-current="true"]\')?.id'), `row-${mallee}`);

  // Once saved it is no longer a draft.
  await inPage(`void (document.querySelector('#application-events > details [name="date"]').value = "2999-01-02")`);
  await click("#application-events > details .button-primary");
  await ready(hasEvent("Half an event"), "The event was not saved");

  // One of several open forms is saved.
  const question = '.application-event [name="question"]';
  await click(".application-event section details:last-of-type > summary");
  await type(question, "Half a question");
  await click("#application-events > details > summary");
  await type(title, "Second event");
  await click("#application-events > details .button-primary");
  await ready('document.querySelectorAll("article.application-event").length === 2', "The second event was not saved");
  await delay(200);
  assert.equal(await inPage(`[...document.querySelectorAll('${question}')].map((field) => field.value).join()`), "Half a question",
    "Saving one event dropped the preparation typed for another");
  // A refused save draws the text again, and it is still not saved.
  await click("#application-events > details > summary");
  await type(title, "No date");
  const part = (name) => `#application-events > details [name="${name}"]`;
  const set = (values) => inPage(`void Object.entries(${JSON.stringify(values)}).forEach(([field, value]) => { document.querySelector(field).value = value; })`);
  await set({ [part("time")]: "10:30", [part("deadline_time")]: "17:45" });
  await click("#application-events > details .button-primary");
  await ready('!!document.querySelector("#application-events > [role=alert]")', "A time without a date was not refused");
  await delay(200);
  await inPage(`void (document.querySelector('${question}').form.reset())`);
  const kept = { [title]: "No date", [part("time")]: "10:30", [part("deadline_time")]: "17:45" };
  await keepsAfterAsking("#tab-overview", kept, "A tab after a refusal");
  // With the dates it lacked, it is saved with the times typed before.
  await set({ [part("date")]: "2999-01-03", [part("deadline_date")]: "2999-01-02" });
  await click("#application-events > details .button-primary");
  await ready(hasEvent("No date"), "The corrected event was not saved");
  for (const at of ["2999-01-03T10:30", "2999-01-02T17:45"]) {
    assert.ok(await inPage(`!!document.querySelector('#application-events time[datetime="${at}"]')`), `The event is not at ${at}`);
  }
  await inPage('void document.getElementById("feedback").replaceChildren()'); // it lies over the fields below
  await click("#application-events > details > summary");
  await type(title, "Not wanted");

  // Discard goes where it was asked to.
  await click("#tab-overview");
  await asks("The second time, nothing was asked");
  await click('#leave [value="leave"]');
  await ready('document.querySelector("#tab-overview").getAttribute("aria-pressed") === "true"', "Discard did not open the tab");
  await openTab("interviews");
  await ready(`!!document.querySelector(${JSON.stringify(title)})`, "Interviews did not open again");
  await addEvent();
  await click('.masthead-link[href*="/leads"]');
  await asks("Another page was not asked about");
  await click('#leave [value="leave"]');
  await ready('location.pathname.endsWith("/leads")', "Discard did not open Leads");
}

// F2. A tab pressed while an event is being saved opens once the save is answered, and asks if
// it was refused.
async function aTabWaitsForAnEventBeingSaved() {
  const title = '#application-events > details [name="title"]';
  const save = "#application-events > details .button-primary";
  const overview = 'document.querySelector("#tab-overview").getAttribute("aria-pressed") === "true"';
  await open(address("submitted", paperbark, "interviews"));
  for (const refused of [true, false]) {
    await inPage('void (document.querySelector("#application-events > details").open = true)');
    await type(title, "Slow event");
    await inPage(`void (document.querySelector('#application-events > details [name="time"]').value = "${refused ? "10:00" : ""}")`);
    const saving = await hold("/record/interviews");
    await click(save);
    await saving.sent();
    await click("#tab-overview");
    await delay(300);
    assert.ok(!await inPage(overview) && !await asked(), "The tab did not wait for the save");
    await saving.release();
    if (refused) {
      await asks("A refused event was dropped without asking");
      await click('#leave [value="stay"]');
      assert.equal(await valueOf(title), "Slow event");
    } else {
      await ready(overview, "The tab did not open after the save");
    }
  }
}

// F2. Live refresh can draw the record again before the tab that was pressed in it is answered,
// as it does just after a save. The tab still opens.
async function aTabOpensThoughTheRecordIsRedrawn() {
  const pressed = (tab) => `document.querySelector("#tab-${tab}").getAttribute("aria-pressed") === "true"`;
  await open(address("submitted", paperbark, "interviews"));
  const redraw = async () => {
    await refresh("#record-body", "The record was not refreshed");
  };
  const opening = await hold("*tab=activity*");
  await click("#tab-activity");
  await opening.sent();
  await redraw();
  await opening.release();
  await ready(pressed("activity"), "The tab was lost in a live refresh");

  // One pressed since, and another record, are not taken over by a late answer.
  const late = await hold("*tab=interviews*");
  await click("#tab-interviews");
  await late.sent();
  await openTab("notes");
  await late.release();
  await delay(500);
  assert.ok(await inPage(pressed("notes")), "An earlier tab took the place of a later one");
}

// F4
async function profileTextIsNotDroppedWithoutAsking() {
  const summary = '.desk-nav a[href$="section=Summary"]';
  const onSummary = 'location.search.includes("Summary")';
  const answer = ".profile-step textarea";
  await open("profile?view=onboarding");
  await click(summary);
  await ready(onSummary, "Summary did not open with nothing typed");
  await open("profile?view=onboarding");
  await type(answer, "Half an answer");
  await keepsAfterAsking(summary, { [answer]: "Half an answer" }, "Another part of the Profile");
  await keepsAfterAsking('[hx-post$="/rescan"]', { [answer]: "Half an answer" }, "Refresh");

  // The two forms of the page, in both orders.
  const chosen = `document.querySelector('.profile-step [type="file"]').files.length`;
  await inPage(`void (() => {
    const files = new DataTransfer();
    files.items.add(new File(["Fictional facts."], "fictional.md", { type: "text/markdown" }));
    document.querySelector('.profile-step [type="file"]').files = files.files;
  })()`);
  await keepsAfterAsking('[hx-post*="/onboarding/import"] button', { [answer]: "Half an answer" }, "Importing a resume");
  await click('.profile-step button[value="answer"]');
  await ready(`document.querySelector(${JSON.stringify(answer)}).value === ""`, "The answer was not saved");
  assert.equal(await inPage(chosen), 1, "Saving an answer dropped the chosen file");
  await click('[hx-post*="/onboarding/import"] button');
  await ready('document.querySelector(".profile-step h3").textContent.includes("fictional.md")', "The file was not imported after an answer");
  await delay(1000); // the live refresh that follows a save redraws the links, and their focus with them
  await type(answer, "Corrected. ");
  await keepsAfterAsking(summary, { [answer]: await valueOf(answer) }, "Leaving the extracted facts");

  for (const view of ["evidence", "private"]) {
    await click(summary);
    await asks(`${view} lost the text before it`);
    // A live refresh draws the link again while the question is open. Discard still follows it.
    await refresh("[data-keep-drafts]", "The page was not refreshed");
    await click('#leave [value="leave"]');
    await ready(onSummary, "Discard did not open Summary");
    await open(`profile?view=${view}`);
    const add = ".profile-history details:first-of-type > form";
    await click(".profile-history summary");
    await type(`${add} [name="text"]`, "A fictional fact");
    await type(`${add} [name="source"]`, "A fictional source");
    await click(`${add} button`);
    await ready('!!document.querySelector(".profile-history article")', "The fact was not saved");
    await delay(200);
    const edit = ".profile-history article details:not(.version-source) > form";
    await click(".profile-history article details:not(.version-source) > summary");
    await type(`${edit} [name="reason"]`, "Half a reason");
    await click(".profile-history summary");
    await type(`${add} [name="text"]`, "Another fictional fact");
    await type(`${add} [name="source"]`, "Another source");
    await click(`${add} button`);
    await ready('document.querySelectorAll(".profile-history article").length > 1', "The second fact was not saved");
    await delay(200);
    const kept = await inPage(`[...document.querySelectorAll('${edit} [name="reason"]')].map((field) => [field.value, field.checkVisibility()]).filter(([value]) => value)`);
    assert.deepEqual(kept, [["Half a reason", true]], `Saving one ${view} form dropped another's text`);
  }
  await click(summary);
  await asks("The evidence form was dropped without asking");
  await click('#leave [value="leave"]');
  await ready(onSummary, "Discard did not open Summary");

  // Reload files reads the page again too.
  await open("settings?page=folders-and-editor");
  await type("#config-editor-value", "x");
  await keepsAfterAsking('[hx-post$="/rescan"] button', { "#config-editor-value": await valueOf("#config-editor-value") }, "Reload files");
  await click("[data-cancel]");
}

// F6
async function aLinkInADialogAsksFirst() {
  const typed = { company: "Kestrel Freight", title: "Backend Engineer (Go)", location: "Example Town" };
  const kept = Object.fromEntries(Object.entries(typed).map(([id, text]) => [`#add-${id}`, text]));
  await addDialog("leads", typed);
  await click(".add-form > .dialog-end .button-primary");
  await ready('!!document.querySelector(".add-form .warning a")', "A Lead that is already saved was not warned about");
  await keepsAfterAsking(".add-form .warning a", kept, "The link in the warning");
  assert.ok(await inPage('document.getElementById("dialog").open'), "Keep editing closed the dialog");
  // The dialog's own question works as before, after the page's.
  await click('.dialog-head [form="dialog-close"]');
  await ready('!document.querySelector("#dialog [data-discard]").hidden', "Closing the dialog no longer asks");
  await click("#dialog [data-keep-editing]");
  assert.equal(await valueOf("#add-company"), typed.company);
  await click(".add-form .warning a");
  await asks("The second time, nothing was asked");
  await click('#leave [value="leave"]');
  await ready('!document.getElementById("dialog").open && location.search.includes("kestrel")', "Discard did not open the saved Application");
}

// The mouse's own Back and Forward buttons. Electron can send only the other three.
async function mouse(button) {
  const cdp = contents.debugger;
  if (!cdp.isAttached()) cdp.attach();
  for (const type of ["mousePressed", "mouseReleased"]) {
    await cdp.sendCommand("Input.dispatchMouseEvent", { type, button, x: 640, y: 420, clickCount: 1 });
  }
}

// F3
async function goingBackAsksFirst() {
  const title = '#application-events > details [name="title"]';
  const half = { [title]: "Half an event" };
  const addEvent = async () => {
    await click("#application-events > details > summary");
    await type(title, "Half an event");
  };
  // Back loads the page again, and a button works once htmx has read it.
  const overview = `document.querySelector("#tab-overview")?.getAttribute("aria-pressed") === "true" &&
    !!window.htmx && document.readyState === "complete"`;
  await open("leads");
  await click("#rows .queue-row:not([aria-current])"); // Chromium goes back only to a page that was used
  await delay(500);
  await open(address("submitted", "SWE/mallee-robotics-software-engineer-fleet-tools-2026-11-03"));
  const interviews = `!!document.querySelector(${JSON.stringify(title)})`;
  await openTab("interviews");
  await ready(interviews, "Interviews did not open");

  // Nothing typed, nothing asked. This Back stays within the page.
  await mouse("back");
  await ready(overview, "Back did not open Overview with nothing typed");
  await openTab("interviews");
  await ready(interviews, "Interviews did not open again");
  await addEvent();
  await keepsAfterAsking(() => mouse("back"), half, "Back to another tab");
  await keepsAfterAsking(() => contents.reload(), half, "A reload");
  await mouse("forward"); // there is nowhere to go
  await delay(300);
  assert.ok(!await asked(), "Forward asked, with nowhere to go");
  await mouse("back");
  await asks("The second time, nothing was asked");
  await click('#leave [value="leave"]');
  await ready(overview, "Discard did not go back to Overview");

  // To another page.
  await open("leads");
  await click("#rows .queue-row:not([aria-current])");
  await delay(500);
  await open(address("submitted", "SWE/mallee-robotics-software-engineer-fleet-tools-2026-11-03", "interviews"));
  await addEvent();
  await keepsAfterAsking(() => mouse("back"), half, "Back to another page");
  await mouse("back");
  await asks("The second time, nothing was asked");
  await click('#leave [value="leave"]');
  await ready('location.pathname.endsWith("/leads")', "Discard did not go back to Leads");
}

// F3
async function switchingTheWorkspaceAsksFirst() {
  const other = path.join(__dirname, "..", "tasks-workspace-other");
  cpSync(path.join(__dirname, "..", "untouched"), other, { recursive: true });
  const editor = "#config-editor-value";
  const switchButton = '[hx-post$="/settings/workspace/switch"] button';
  const { showOpenDialog, showMessageBox } = dialog;
  let picks = 0;
  const questions = [];
  dialog.showOpenDialog = async () => {
    picks++;
    await type(editor, "z"); // something is typed after all, before the page goes
    return { canceled: false, filePaths: [other] };
  };
  dialog.showMessageBox = async (_window, options) => {
    questions.push(options);
    return { response: options.buttons.indexOf("Reload Workspace") };
  };
  try {
    await open("settings?page=folders-and-editor");
    await type(editor, "x");
    await keepsAfterAsking(switchButton, { [editor]: await valueOf(editor) }, "Switch Workspace");
    assert.equal(picks, 0, "The folder picker opened before the answer");
    await click(switchButton);
    await asks("The second time, nothing was asked");
    await inPage("void (window.old = true)");
    const next = await hold("*", "Document");
    await click('#leave [value="leave"]');
    await until(() => questions.length, "What was typed since was dropped without asking");
    assert.match(questions[0].detail, /typed on this page has not been saved/);
    assert.deepEqual([questions[0].buttons[0], questions[0].defaultId], ["Keep this page", 0]);
    // Yes was about the text there was. What is typed while the other Workspace loads is asked about.
    await next.sent();
    await whileLoading(`document.querySelector("${editor}").focus()`);
    await contents.insertText("y");
    await until(() => questions.length > 1, "What was typed after the answer was dropped without asking");
    await next.givenUp();
    await ready("!window.old && !!window.htmx", "The other Workspace did not load");
    await ready(`document.body.textContent.includes(${JSON.stringify(other)})`, "The other Workspace did not open");
    assert.equal(picks, 1);
    assert.equal(questions.length, 2, "The reload asked again");
  } finally {
    Object.assign(dialog, { showOpenDialog, showMessageBox });
  }
}

const newEvent = (field) => `#event-form-0 [name="${field}"]`;

// F2. Another Application has a form of the same name. What was typed for one is never put in, or
// saved for, the other.
async function aDraftStaysWithItsApplication() {
  await open(address("submitted", mallee, "interviews"));
  const name = await company();
  await type(newEvent("title"), "Only for Mallee");
  await type("#q", "Paperbark");
  await ready('document.querySelectorAll("#rows .queue-row").length === 1', "The filter did nothing");
  assert.equal(await company(), name, "A filter put the draft in another Application");
  assert.equal(await valueOf(newEvent("title")), "Only for Mallee");
  await click("#event-form-0 .button-primary");
  await ready(hasEvent("Only for Mallee"), "The event was not saved");
  for (const [id, events] of [[mallee, 1], [paperbark, 0]]) {
    await open(address("submitted", id, "interviews"));
    const titles = await inPage('[...document.querySelectorAll("article.application-event h2")].map((title) => title.textContent)');
    assert.equal(titles.filter((title) => title === "Only for Mallee").length, events, `${id} has the events ${titles}`);
  }

  // The next Application was asked for before anything was typed in this one, and comes after.
  const row = await inPage('document.querySelector("#rows .queue-row:not([aria-current])").id');
  const next = await hold(`*app=${encodeURIComponent(row.replace("row-", ""))}*`);
  await ready(`(() => {
    const row = document.getElementById("${row}");
    if (!row?.["htmx-internal-data"]?.boosted) return false; // a live refresh has just drawn it
    row.click();
    return true;
  })()`, "The next Application could not be chosen");
  await next.sent();
  const here = await company();
  await type(newEvent("title"), "Typed too late");
  await next.release();
  await ready('document.getElementById("feedback").textContent.includes("not redrawn")', "Nothing was said about the draft");
  assert.equal(await company(), here, "The next Application took the draft");
  assert.equal(await valueOf(newEvent("title")), "Typed too late");

  // Interest, and a button that moves the record on.
  await open("leads");
  const first = await company();
  await openTab("fit");
  await inPage('void (document.getElementById("owner-interest").value = "Low")');
  await click("#record-dismiss");
  await ready('document.getElementById("feedback").textContent.includes("Dismissed")', "The Lead was not dismissed");
  assert.equal(await company(), first, "The next Lead took the Interest that was chosen");
  assert.equal(await valueOf("#owner-interest"), "Low");
  await click("#feedback button"); // Undo
  await ready(`[...document.querySelectorAll("#rows .queue-row")].some((row) => row.textContent.includes(${JSON.stringify(first)}))`,
    "The Dismiss was not undone");
}

// F7. A choice pressed before htmx is ready is the one that is saved.
async function aChoicePressedEarlyIsTheOneSaved() {
  const choice = (value) => `document.querySelector('.choices button[name="value"][value="${value}"][id*="interest" i]')`;
  const pressed = (value) => `${choice(value)}?.getAttribute("aria-pressed") === "true"`;
  await open("settings?page=job-search");
  await inPage(`void ${choice("High")}.click()`);
  await ready(pressed("High"), "High was not saved");
  await delay(1000);
  const early = (then) => inPage(`void (() => {
    window.posts = 0;
    document.addEventListener("htmx:beforeSend", (event) => { if (event.detail.requestConfig.verb === "post") window.posts++; });
    const old = document.getElementById("settings-desk");
    new MutationObserver((_, watcher) => {
      if (document.getElementById("settings-desk") === old) return;
      watcher.disconnect();
      ${choice("Low")}.click(); // on the page, and htmx has not read it yet
      ${then}
    }).observe(old.parentElement, { childList: true });
    htmx.trigger(old, "rolecall:refresh");
  })()`);
  await early(`${choice("Low")}.remove();`); // what was pressed has gone, so nothing is sent
  await delay(1000);
  assert.equal(await inPage("window.posts"), 0, "A press that cannot be repeated was sent as another");
  await open("settings?page=job-search");
  assert.ok(await inPage(pressed("High")), "A press that cannot be repeated saved another choice");
  await until(async () => {
    await early("");
    await delay(1000);
    return await inPage(pressed("Low")); // else a live refresh took the button away, so press again
  }, "Low was not saved");
  await open("settings?page=job-search");
  assert.ok(await inPage(pressed("Low")), "Another choice was saved");
}

// The questions about the Profile. Facts read from a file come before them.
async function openQuestions() {
  await open("profile?view=onboarding");
  if (await inPage('!!document.getElementById("f-facts")')) await click('#f-facts button[value="discard"]');
  await ready('!!document.getElementById("f-answer")', "The questions did not open");
}

// F2, F4. Nothing can be typed in a form while it is being saved, as its answer would drop it.
async function aFormBeingSavedCannotBeChanged() {
  const profile = "#f-answer textarea";
  for (const [prepare, path, typed, save, refused] of [
    [async () => {
      await open(address("submitted", paperbark, "interviews"));
      await type(newEvent("title"), "No date");
      await inPage(`void (document.querySelector('${newEvent("time")}').value = "10:00")`);
    }, "/record/interviews", newEvent("title"), "#event-form-0 .button-primary", "#application-events > [role=alert]"],
    [async () => {
      await openQuestions();
      await type(profile, "An answer");
    }, "/profile/onboarding", profile, '#f-answer button[value="answer"]', null],
    [async () => addDialog("leads", { title: "Held Lead", company: "Example Held", closes: "not a date" }),
      "/leads/add", "#add-title", ".add-form > .dialog-end .button-primary", ".add-form .error-text"],
  ]) {
    await prepare();
    const before = await valueOf(typed);
    const saving = await hold(path);
    await click(save);
    await saving.sent();
    await inPage(`document.querySelector(${JSON.stringify(typed)}).focus()`);
    await contents.insertText(" and more");
    await delay(100);
    assert.equal(await valueOf(typed), before, `${path}: text typed during the save would be lost`);
    assert.ok(await inPage(`document.activeElement === document.querySelector(${JSON.stringify(typed)})`), `${path}: the focus was lost`);
    const select = "#event-form-0 select";
    if (path === "/record/interviews") {
      await inPage(`document.querySelector("${select}").focus()`);
      for (const type of ["keyDown", "keyUp"]) contents.sendInputEvent({ type, keyCode: "Down" });
      await delay(100);
      assert.equal(await valueOf(select), "interview", "A choice changed during the save would be lost");
    }
    await saving.release();
    if (!refused) {
      await ready(`document.querySelector("${profile}").value === ""`, "The answer was not saved");
      continue;
    }
    await ready(`!!document.querySelector("${refused}")`, `${path} was not refused`);
    await type(typed, " and more"); // it can be corrected
  }
}

// F4. Skip question moves on without the answer that was begun.
async function skippingAQuestionAsksFirst() {
  const answer = "#f-answer textarea";
  const skip = '#f-answer button[value="skip"]';
  const question = () => inPage(`document.querySelector("${answer}").parentElement.textContent`);
  await openQuestions();
  const first = await question();
  await click(skip);
  await ready(`document.querySelector("${answer}").parentElement.textContent !== ${JSON.stringify(first)}`, "Skip asked with nothing typed");
  await delay(200);
  const second = await question();
  await type(answer, "Half an answer");
  await keepsAfterAsking(skip, { [answer]: "Half an answer" }, "Skip question");
  await click(skip);
  await asks("The second time, nothing was asked");
  await click('#leave [value="leave"]');
  await ready(`document.querySelector("${answer}").parentElement.textContent !== ${JSON.stringify(second)}`, "Discard did not skip the question");
}

// F5. The answer to a dialog that was discarded, or to a link that has changed, comes too late.
async function aLateAnswerLeavesTheDialogAlone() {
  await addDialog("leads", { title: "Given up", company: "Example Gone", closes: "not a date" });
  const saving = await hold("/leads/add");
  await click(".add-form > .dialog-end .button-primary");
  await saving.sent();
  await click('.dialog-head [form="dialog-close"]');
  await click("#dialog [data-discard-confirm]");
  await ready('!document.getElementById("dialog").open', "The dialog did not close");
  await saving.release();
  await ready('!!document.getElementById("feedback").textContent.trim()', "The refusal was not said");
  assert.ok(!await inPage('document.getElementById("dialog").open'), "The answer opened the discarded dialog again");

  await addDialog("leads", { url: "https://example.test/jobs/one" });
  const answer = await fetchedAd({ url: "https://example.test/jobs/one", title: "Role one", company: "Company one" });
  const fetching = await hold("/leads/add/fetch");
  await click("#add-fetch");
  await fetching.sent();
  await inPage('document.getElementById("add-url").select()');
  await contents.insertText("https://example.test/jobs/two");
  await fetching.answer(answer);
  await ready('/link/.test(document.querySelector("#dialog [data-dialog-error]").textContent)', "Nothing was said about the old ad");
  assert.deepEqual([await valueOf("#add-url"), await valueOf("#add-title"), await valueOf("#add-company")],
    ["https://example.test/jobs/two", "", ""], "The ad of one link filled the form of another");
}

// F4. An import draws the whole page again, and its answer form may be gone by then.
async function anImportLosesNoAnswer() {
  const answer = "#f-answer textarea";
  const choose = () => inPage(`void (() => {
    const files = new DataTransfer();
    files.items.add(new File(["Fictional facts."], "fictional-two.md", { type: "text/markdown" }));
    document.getElementById("import-file").files = files.files;
  })()`);
  await openQuestions();
  for (const refused of [true, false]) {
    await choose();
    const importing = await hold("/profile/onboarding/import*");
    await click("#f-import button");
    await importing.sent();
    await inPage(`document.querySelector("${answer}").focus()`);
    await contents.insertText("Typed during the import");
    await delay(100);
    assert.equal(await valueOf(answer), "", "An answer typed during the import would be lost");
    if (refused) {
      await importing.answer("");
      await type(answer, "Typed after a refusal");
      await inPage("void window.rolecallUnsaved(true)");
    } else {
      await importing.release();
      await ready('!!document.getElementById("f-facts")', "The file was not imported");
    }
  }
}

// A change can take another form of the page away: here a Track goes back to the shared salary
// while its own is being typed. The text stays, and the page says why.
async function aWiderRedrawLosesNoText() {
  await open("settings?page=tracks&track=SWE");
  const salary = 'form:has([name="category"][value="salary"])';
  const own = 'form[id$="salary"] input[type="text"]';
  await click(`${salary} button[value="different"]`);
  await ready(`!!document.querySelector('${own}')`, "The Track got no salary of its own");
  await delay(1000); // the live refresh that follows
  const changing = await hold("/settings/track/override");
  await click(`${salary} button[value="same"]`);
  await changing.sent();
  await type(own, "Typed meanwhile");
  await changing.release();
  await ready('document.getElementById("feedback").textContent.includes("not redrawn")', "Nothing was said about the text");
  assert.match(await valueOf(own), /Typed meanwhile/, "A wider redraw dropped what was typed");
}

// F4. Shift opens a link in another window. It does nothing to a button, which would go on.
async function aModifiedPressStillAsks() {
  const answer = "#f-answer textarea";
  const skip = '#f-answer button[value="skip"]';
  await openQuestions();
  await type(answer, "Half an answer");
  const typed = { [answer]: "Half an answer" };
  for (const modifier of ["shift", "control", "meta"]) {
    const clicked = async () => {
      const place = await middle(skip);
      for (const type of ["mouseDown", "mouseUp"]) {
        contents.sendInputEvent({ ...place, type, button: "left", clickCount: 1, modifiers: [modifier] });
      }
    };
    await keepsAfterAsking(clicked, typed, `${modifier} and a click on Skip question`);
  }
  await keepsAfterAsking(async () => {
    await inPage(`document.querySelector('${skip}').focus()`);
    for (const type of ["rawKeyDown", "char", "keyUp"]) {
      contents.sendInputEvent({ type, keyCode: type === "char" ? "\r" : "Enter", modifiers: ["shift"] });
    }
  }, typed, "Shift and Enter on Skip question");
}

// F10. The folder that is being saved to is the one the answer is about.
async function aBackupFolderStaysWhileItIsSaved() {
  const parents = ["a", "b"].map((name) => path.join(__dirname, "..", `tasks-workspace-backups-${name}`));
  parents.forEach((parent) => mkdirSync(parent));
  const pick = dialog.showOpenDialog;
  let picks = 0;
  dialog.showOpenDialog = async () => ({ canceled: false, filePaths: [parents[picks++]] });
  const folder = "#backup-destination";
  const choose = '[hx-post*="field=backup-destination"]';
  try {
    await open("settings?page=backup-and-export");
    await click(choose);
    await ready(`document.querySelector("${folder}").value`, "No backup folder was chosen");
    const chosen = await valueOf(folder);
    const saving = await hold("/settings/backup");
    await click("#f-backup [type=submit]");
    await saving.sent();
    clickAt(await middle(choose));
    await inPage(`document.querySelector('${choose}').focus()`);
    for (const type of ["rawKeyDown", "char", "keyUp"]) contents.sendInputEvent({ type, keyCode: type === "char" ? "\r" : "Enter" });
    await delay(500);
    assert.equal(picks, 1, "Another folder could be chosen during the save");
    await saving.release();
    await ready('document.getElementById("backup-result").textContent.includes("Backup saved")', "The backup was not saved");
    assert.equal(await valueOf(folder), chosen);
    assert.ok(existsSync(chosen), "The page names a folder without the backup");
    await click(choose); // and now it can be
    await ready(`document.querySelector("${folder}").value !== ${JSON.stringify(chosen)}`, "No other folder could be chosen after the save");
    assert.equal(await textOf("#backup-result"), "", "The new folder is said to hold the backup");
  } finally {
    dialog.showOpenDialog = pick;
  }
}

const isOpen = () => inPage('document.getElementById("dialog").open');

// A dialog asked for from one Application does not open over another.
async function aLateDialogDoesNotOpen() {
  await open(address("submitted", mallee, "notes"));
  for (const another of [true, false]) {
    const asking = await hold("/record/note*");
    const from = await company();
    await click("#add-note");
    await asking.sent();
    if (another) {
      await click("#rows .queue-row:not([aria-current])");
      await ready(`document.querySelector("#record-body h1").textContent !== ${JSON.stringify(from)}`, "Another Application did not open");
    } else { // a live refresh draws the same one again
      await refresh("#record-body", "The record was not refreshed");
    }
    await asking.release();
    await delay(500);
    assert.equal(await isOpen(), !another, another ? "Add note opened over another Application" : "Add note did not open after a live refresh");
    if (another) await openTab("notes");
  }
}

// F5. An ad does not open again a dialog that was closed, though nothing was left in it to ask about.
async function aClearedLinkOpensNothing() {
  await addDialog("leads", { url: "https://example.test/jobs/cleared" });
  const answer = await fetchedAd({ url: "https://example.test/jobs/cleared", title: "Cleared role", company: "Cleared company" });
  const fetching = await hold("/leads/add/fetch");
  await click("#add-fetch");
  await fetching.sent();
  await inPage('document.getElementById("add-url").select()');
  contents.delete();
  await ready('document.getElementById("add-url").value === ""', "The link was not cleared");
  await click('.dialog-head [form="dialog-close"]');
  await ready('!document.getElementById("dialog").open', "The empty dialog did not close");
  await fetching.answer(answer);
  await delay(500);
  assert.ok(!await isOpen(), "The ad opened the closed dialog again");
}

// Types or chooses while the next page is on its way. Electron answers no script of its own then.
const whileLoading = (script) => contents.mainFrame.executeJavaScript(script, true);
const key = (keyCode) => { for (const type of ["keyDown", "char", "keyUp"]) contents.sendInputEvent({ type, keyCode }); };

// Types with real keys, and again if a live refresh has just folded the form away. This works while
// a page is held back too.
const typeUntil = (field, typed, done, message) => until(async () => {
  await whileLoading(`(() => {
    const field = document.querySelector('${field}');
    field.closest("details")?.setAttribute("open", "");
    field.focus();
  })()`);
  await typed();
  await delay(200);
  return whileLoading(done);
}, message);

// F2, F4. The next page can take a while. What is typed before it comes keeps this one open, and
// pressing again asks. Nobody is kept: Discard goes on.
async function typingWhileAPageLoadsKeepsThisOne() {
  const leads = '.masthead-link[href*="/leads"]';
  for (const [show, field, typed] of [
    [openQuestions, "#f-answer textarea", () => contents.insertText("Typed while Leads loads")],
    [() => open(address("submitted", paperbark, "interviews")), newEvent("date"), () => key("2")],
  ]) {
    await show();
    const loading = await hold("/leads*", "Document");
    clickAt(await middle(leads)); // click would ask the page, and get no answer now
    await loading.sent();
    await typeUntil(field, typed, 'document.getElementById("feedback").textContent.includes("stayed open")', "The next page was not stopped");
    await loading.givenUp();
    await delay(500);
    assert.ok(!contents.getURL().includes("/leads"), "Leads opened over what was typed");
    await keepsAfterAsking(leads, {}, "Leads");
    await click(leads);
    await asks("The second time, nothing was asked");
    await click('#leave [value="leave"]');
    await ready('location.pathname.endsWith("/leads")', "Discard did not open Leads");
  }
}

// F4. A live refresh draws nothing again that is being saved, as the lock would go. It comes after.
async function aRefreshWaitsForWhatIsBeingSaved() {
  const answer = "#f-answer textarea";
  await openQuestions();
  await inPage(`void (() => {
    const files = new DataTransfer();
    files.items.add(new File(["Fictional facts."], "fictional-three.md", { type: "text/markdown" }));
    document.getElementById("import-file").files = files.files;
  })()`);
  const importing = await hold("/profile/onboarding/import*");
  await click("#f-import button");
  await importing.sent();
  await askForRefresh("#profile-desk");
  await delay(500);
  await inPage(`document.querySelector("${answer}").focus()`);
  await contents.insertText("Typed during the import");
  await delay(100);
  assert.equal(await valueOf(answer), "", "A live refresh took the lock off the answer");
  await importing.answer(""); // refused, so what comes now is the refresh that waited
  await ready("!window.old.isConnected", "The live refresh that waited never came");
  await type(answer, "Typed after it");
  await click('#f-answer button[value="answer"]');
  await ready(`!document.querySelector("${answer}")?.value`, "The answer could not be saved after the live refresh"); // or that was the last question

  // The same for a form in a record, which has nothing typed in it to hold a refresh off.
  await open(address("submitted", paperbark, "interviews"));
  await type(newEvent("title"), "Sent unchanged");
  await click("#event-form-0 .button-primary");
  await ready(hasEvent("Sent unchanged"), "The event was not saved");
  const edit = 'article.application-event form[id^="event-form-"]';
  const saving = await hold("/record/interviews");
  await ready(`(() => {
    const form = document.querySelector('${edit}');
    if (!form["htmx-internal-data"]?.initHash) return false; // a live refresh has just drawn it
    form.requestSubmit();
    return true;
  })()`, "The event could not be sent again");
  await saving.sent();
  await askForRefresh("#record-body");
  await delay(500);
  assert.ok(await inPage(`window.old.isConnected && document.querySelector('${edit} [name="title"]').readOnly`),
    "A live refresh took the lock off an event");
  await saving.release();
  await ready("!window.old.isConnected", "The live refresh of the record never came"); // so the save was answered
}

// F2. The browser says that half a date is an empty one.
async function halfADateIsTyping() {
  const date = newEvent("date");
  const half = `document.querySelector('${date}').validity.badInput`;
  await open(address("submitted", paperbark, "interviews"));
  await typeUntil(date, () => key("2"), half, "Half a date was not typed");
  await keepsAfterAsking("#tab-overview", {}, "A tab");
  assert.ok(await inPage(half), "Keep editing lost half a date");
  await type("#q", "zzzz");
  await ready('!document.querySelector("#rows .queue-row")', "The filter did nothing");
  assert.ok(await inPage(half), "A filter dropped half a date");
  await click("[data-clear-filters]");
  await ready('!!document.querySelector("#rows .queue-row")', "The filter was not cleared");
  assert.ok(await inPage("window.rolecallUnsaved()"), "Closing the window would not ask about half a date");
  await click("#tab-overview");
  await asks("The second time, nothing was asked");
  await click('#leave [value="leave"]');
  await ready('document.querySelector("#tab-overview").getAttribute("aria-pressed") === "true"', "Discard did not open the tab");
}

// A row chosen just before a dialog opens waits until the dialog has closed.
async function aRowWaitsForTheDialog() {
  await open(address("submitted", mallee, "notes"));
  const from = await company();
  const row = await inPage('document.querySelector("#rows .queue-row:not([aria-current])").id');
  const opening = await hold(`*app=${encodeURIComponent(row.replace("row-", ""))}*`);
  await ready(`(() => {
    const row = document.getElementById("${row}");
    if (!row?.["htmx-internal-data"]?.boosted) return false; // a live refresh has just drawn it
    row.click();
    return true;
  })()`, "The next Application could not be chosen");
  await opening.sent();
  await click("#add-note");
  await ready('document.getElementById("dialog").open', "Add note did not open");
  await opening.release();
  await delay(500);
  assert.equal(await company(), from, "Another Application came under the dialog");
  await click('.dialog-head [form="dialog-close"]');
  await ready(`document.querySelector("#record-body h1").textContent !== ${JSON.stringify(from)}`, "The row did not open after the dialog");
}

// Nor does the answer to a change made just before it opened bring another Application under it.
// The record is read again once the dialog has closed, and the change is not sent again.
// It needs Mallee to be due a follow-up, so it runs before the cases that change Mallee.
async function aChangeWaitsForTheDialog() {
  await open("today?sort=company");
  await click(`[id="row-${mallee}"]`);
  await ready('document.querySelector("#record-body h1").textContent.includes("Mallee")', "Mallee did not open");
  await openTab("notes");
  await inPage(`void (window.sends = 0, document.addEventListener("htmx:beforeSend", ({ detail }) => {
    if (detail.requestConfig.path.includes("/move/followed-up")) window.sends++;
  }))`);
  const from = await company();
  const changing = await hold("/move/followed-up");
  await click("#record-followed-up");
  await changing.sent();
  await click("#add-note");
  await ready('!!document.querySelector("#note-text")', "Add note did not open");
  await type("#note-text", "Typed under it");
  await inPage('void (window.old = document.getElementById("record-body"))');
  await changing.release();
  await ready('!!document.getElementById("feedback").textContent.trim()', "The change was not said");
  await delay(300);
  assert.equal(await company(), from, "Another Application came under the dialog");
  assert.equal(await valueOf("#note-text"), "Typed under it");
  assert.ok(await inPage("window.old.isConnected"), "The record was drawn again under the dialog");
  await click('.dialog-head [form="dialog-close"]');
  await click("#dialog [data-discard-confirm]");
  await ready("!window.old.isConnected", "The record was not read again after the dialog");
  assert.equal(await inPage("window.sends"), 1, "The change was sent again");
}

// Nor does a live refresh.
async function aLiveRefreshWaitsForTheDialog() {
  await open(address("submitted", mallee));
  const from = await company();
  await click("#edit-record");
  await ready('!!document.querySelector(".edit-form")', "Edit did not open");
  const refreshing = await hold("/submitted*");
  await askForRefresh("#record-body");
  await refreshing.sent();
  await refreshing.answer('<div id="record-body" data-rolecall-app="SWE/another"><h1>Another</h1></div>');
  await delay(300);
  assert.equal(await company(), from, "A live refresh took the record from under the dialog");
  await click('.dialog-head [form="dialog-close"]');
  await ready("!window.old.isConnected", "The record was not read again after the dialog");
}

// A live refresh that typed text turned down comes once the text is saved or cleared.
async function aRefreshComesOnceTheTextHasGone() {
  const title = newEvent("title");
  await open(address("submitted", mallee, "interviews"));
  for (const go of [
    async () => {
      await inPage(`void (() => {
        const field = document.querySelector('${title}');
        field.value = "";
        field.blur();
      })()`);
    },
    () => click("#event-form-0 .button-primary"),
  ]) {
    await typeUntil(title, () => contents.insertText("Held"), `document.querySelector('${title}').value.includes("Held")`, "Nothing was typed");
    await askForRefresh("#record-body");
    await delay(700);
    assert.ok(await inPage("window.old.isConnected"), "A live refresh drew over typed text");
    await go();
    await ready("!window.old.isConnected", "The live refresh that was turned down never came");
  }
}

// A button in a dialog can draw its form again. Nothing typed meanwhile is lost to that.
async function aDialogBeingRedrawnCannotBeChanged() {
  await open(address("submitted", mallee));
  await click("#edit-record");
  await ready('!!document.querySelector(".edit-form")', "Edit did not open");
  const field = '.edit-form input[type="text"]';
  const before = await valueOf(field);
  const adding = await hold("/edit*");
  await click("#person-add");
  await adding.sent();
  await inPage(`document.querySelector('${field}').focus()`);
  await contents.insertText("Lost");
  await delay(100);
  assert.equal(await valueOf(field), before, "Text typed while the dialog is drawn again would be lost");
  await adding.release();
  await ready(`!document.querySelector('${field}').readOnly && document.querySelectorAll(".edit-person").length > 0`, "No person was added");
  await type(field, "Kept");
  await click('.dialog-head [form="dialog-close"]');
  await click("#dialog [data-discard-confirm]");
}

async function test(window) {
  contents = window.webContents;
  await ready('document.querySelector("h1")?.textContent.trim() === "Today"', "Today did not load");
  const only = process.env.ROLECALL_TEST_ONLY; // for working on one case
  for (const task of [
    theListStaysWhereItWasOnALiveRefresh, aReadingTabOpensNearItsTop,
    aSavedBackupIsNotAnUnsavedEdit,
    aFormSentBeforeItIsReadyIsSentOnce, aChangeWaitsForTheDialog, aDoubleClickChangesOneApplication,
    aFetchedAdFillsOnlyWhatIsStillEmpty, interviewTextIsNotDroppedWithoutAsking,
    aTabWaitsForAnEventBeingSaved, aTabOpensThoughTheRecordIsRedrawn, profileTextIsNotDroppedWithoutAsking,
    aLinkInADialogAsksFirst, goingBackAsksFirst, aDraftStaysWithItsApplication,
    aChoicePressedEarlyIsTheOneSaved, aFormBeingSavedCannotBeChanged, skippingAQuestionAsksFirst,
    aLateAnswerLeavesTheDialogAlone, anImportLosesNoAnswer, aWiderRedrawLosesNoText, aModifiedPressStillAsks,
    aBackupFolderStaysWhileItIsSaved, aLateDialogDoesNotOpen, aClearedLinkOpensNothing,
    typingWhileAPageLoadsKeepsThisOne, aRefreshWaitsForWhatIsBeingSaved, halfADateIsTyping,
    aRowWaitsForTheDialog, aLiveRefreshWaitsForTheDialog,
    aRefreshComesOnceTheTextHasGone, aDialogBeingRedrawnCannotBeChanged, switchingTheWorkspaceAsksFirst]) {
    if (only && !task.name.match(only)) continue;
    try {
      await task();
    } catch (error) {
      error.message = `${task.name}: ${error.message}`;
      throw error;
    }
    console.log(`${task.name}: passed.`);
  }
  await open("today");
  window.close();
}

app.on("browser-window-created", function mainWindow(_event, window) {
  if (window.getTitle() !== "Rolecall") return;
  app.off("browser-window-created", mainWindow);
  test(window).catch((error) => {
    // Electron load errors can contain the single-use sign-in link.
    console.error(error.message.replace(/http:\/\/127\.0\.0\.1:[^\s'"`]+/g, "[local address]"));
    app.exit(1);
  });
});
cpSync(path.join(__dirname, "..", "untouched"), workspace, { recursive: true });
writeFileSync(path.join(process.env.XDG_CONFIG_HOME, "rolecall/config.toml"), `workspace = ${JSON.stringify(workspace)}\n`);
require("../main.js");
