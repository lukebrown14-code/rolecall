# Desktop parity: keys, Move, Add, Edit, Detail and External programs

Review R4, 14 December 2026, on `Rewrite/MCP_Desktop` at `cca482d`. Every TUI feature in
[spec.md](../reference/spec.md) § Keys, Move popup, Add form, Edit form, Detail view and External programs is
listed with what the Desktop app (`rolecall serve`) does for it. Other areas (Stats, Profile,
Settings, Download beyond `d`, Live refresh) are left to the other parity reviews.

**Bottom line.** 118 features: **68 ported, 34 intentionally different, 16 missing or wrong.**
One is a data-safety defect: a Move dialog left open writes over a Status another program set
meanwhile (M10, fix-up 1). The rest are small. Fix-ups are ranked at the end.

## How this was checked

- Built `./cmd/rolecall` and ran `rolecall serve --no-open` on a copy of `fixtures/workspace` in
  a temp folder, with `HOME` pointed at a temp folder and `EDITOR=/bin/true`. Drove it with
  headless Chromium (Playwright). Ran the TUI in tmux at 150 × 45 on a second copy. No real
  Workspace was used. "Another program" was simulated by editing the copy's `meta.yml`.
- Read `internal/web`, `internal/app`, `internal/store/lock.go`, the TUI's `internal/ui/move.go`,
  `add.go` and `fetch.go`, ADR-0005, ADR-0010 to ADR-0012 and GLOSSARY.md.
- Design sources: [DESIGN.md](../../DESIGN.md) (approved 14 December 2026), the
  [decision log](../../design/DECISIONS.md), the [capability register](../../design/COVERAGE.md),
  the [approved prototype](../../design/approved/index.html) and its
  [screenshots](../../design/approved/screenshots). The brief's `design/explorations/desktop.md` does not
  exist; DESIGN.md is the authority it means. `design/explorations/desktop/references/*.png` are TUI
  captures (see its BASELINE.md), used here as the TUI reference.
- Owner decisions applied: the TUI goes after sign-off; no custom shortcuts or command palette
  (Help lives under Settings); Add omits location, work arrangement, salary and contacts; Edit
  has Undo; no Build button.

**Status words.** *Ported*: the desktop does it, possibly by pointer or a native control.
*Different*: deliberately not the TUI's way, with the source named. *Missing*: absent, or
present but wrong against the spec with no design reason.

## Keys (§ Keys)

| # | TUI feature | Desktop | Status | Source or evidence |
|---|---|---|---|---|
| K1 | `1`–`6` switch screen | Masthead: Today, Leads, Drafts, Pipeline, Search all; More › Stats, Profile, Settings | Different | DESIGN.md Interaction "Avoid custom global shortcuts"; DECISIONS "Calendar and shortcuts"; Owner |
| K2 | `←` `→` / `s` change view | View select in the queue (Leads · Dismissed · Filtered, Drafts · Deadlines, Pipeline · Applied · Interviewing · Offer · Closed · Follow-up due) | Different | DESIGN.md Search and filters |
| K3 | `Tab` / `Shift-Tab` next pane | Browser focus order | Different | DESIGN.md "Prefer ordinary Tab, Shift+Tab, Enter, Space and Escape" |
| K4 | `↑↓` `j` `k` `g` `G`, `pgup` `pgdn` | Pointer, Tab and page scroll | Different | COVERAGE Help and commands: no vi bindings |
| K5 | `J` / `K` next row's detail on the same tab | Queue stays beside the record; choosing a row keeps the tab (Fit stayed Fit) | Ported | Verified |
| K6 | `a` Add from lists and Stats | ＋ Add on every list and on Stats | Ported | Verified |
| K7 | `v` / `Enter` detail | Row opens the record; Enter on a row focuses Move | Ported | Verified |
| K8 | `e` Edit | Edit button; each rail block's pencil opens its own field | Ported | Verified |
| K9 | `e` on an unreadable row opens `meta.yml` at the line | Open in editor (at the line) and Rescan on the error state | Ported | Verified |
| K10 | `o` opens the tab's file in the Editor | Open in editor under JD, Fit, Gaps and Notes | Ported | Verified |
| K11 | `n` opens `notes.md` (created if missing) | Open in editor on Notes (`EnsureNotes`, locked); also ＋ Note | Ported | Verified |
| K12 | `m` Move; on an unreadable row, the parse error | Move button; none on an unreadable record, and a direct request answers with path and line | Ported | Verified |
| K13 | `u` undo stack for the session | One named Undo: in the message, then More › Undo last change; shared by every tab | Different | DESIGN.md Feedback; DECISIONS "Secondary details" |
| K14 | `x` Dismiss a Lead or Draft; in detail, next row opens | Dismiss on Lead and Draft only; next row chosen; Undo | Ported | Verified |
| K15 | `*` / `V` marks, bulk `x` / `m`, one undo, marks cleared on scope change | Select mode: checkboxes, Select all, Move (n), Cancel; dialog lists every record; scope change clears marks | Ported | Verified; `static/screens/bulk.js` |
| K16 | `l` followed up today (Applied, Interviewing) | Record follow-up; Today moves to the next; Undo | Ported | Verified |
| K17 | `d` copy every PDF to Downloads, ask on a clash, reveal | **Download all PDFs** on records with built PDFs (native host), copying every built PDF into Settings › Downloads with skip, replace, replace all (batch-only) or stop on clash, summary toast and Reveal | Ported | Verified (#380, #381); `internal/web/downloads.go`, `internal/web/tests/downloads_test.go` |
| K18 | `w` / `c` open or copy the ad link | Job ad › Open ad, Copy link ("Link copied") | Ported | Verified |
| K19 | `t` / `T` Track filter | Track select: All, `workspace.json` Tracks, then others in use | Ported | Verified |
| K20 | `o` Leads order: deadline ↔ newest added | Sort select, Newest added included | Ported | Verified |
| K21 | `z` compact rows | Settings › Appearance › List density | Ported | Verified |
| K22 | `/` filter; `Esc` clears it | Filter box (search input) | Ported | Verified |
| K23 | `backspace` clears every filter | Clear filters | Ported | Verified (no message naming what was cleared) |
| K24 | `enter` on an empty view jumps to a match elsewhere | Empty result offers Clear filters and Search all applications | Different | COVERAGE Search and filters |
| K25 | `r` rescan on every screen | Live refresh; Rescan in Settings, Refresh in Profile, Rescan on an unreadable record | Different | COVERAGE Rescan and watcher |
| K26 | `,` Settings | More › Settings | Different | Owner: no shortcuts |
| K27 | `h` connect a Harness | No Harness controls | Different | Owner; DECISIONS Materials; ADR-0011 |
| K28 | `?` help with keys | Settings › Help: words, glyphs, where things are | Different | Owner |
| K29 | `space` / `:` / `Ctrl-K` command finder | None; its "edit next step", "add person", "set close reason" are the rail pencils | Different | Owner; DESIGN.md Identity "no shortcut hints" |
| K30 | `q` / `Ctrl-C` quit; asks over typed text | Close the tab; `Ctrl-C` stops `rolecall serve`; dialogs ask before dropping typed text (see A10, E13) | Different | ADR-0012 browser-first |
| K31 | Key line and notes for keys that do not apply | Actions that do not apply are not drawn | Different | DESIGN.md: no shortcut legends |
| K32 | Mouse: tabs, views, rows, wheel, × clears search | Native | Ported | Verified |
| K33 | `f` `p` `F` Handoffs, `b` Build | None | Different | Owner: no AI actions, no Build button; AI clients call Rolecall over MCP (ADR-0011) |

## Move popup (§ Move popup)

| # | TUI feature | Desktop | Status | Source or evidence |
|---|---|---|---|---|
| M1 | Every Status but the current, likely ones first, per the table | Same order from `internal/app.MoveTargets`; the rest under Other statuses | Ported | Verified for all eight Statuses |
| M2 | Dismissed offered for a sent Application | Left out for Applied and later | Different | GLOSSARY: Dismissed is "an unsent Application"; same rule as bulk (`SkipWhy`). TUI confirmed in tmux. Owner to confirm |
| M3 | Dismissed: the Status before it is the default | Same | Ported | Verified |
| M4 | A fixed letter per Status | Radio list | Different | Owner: no shortcuts |
| M5 | Pick writes `status_log`; the row moves | Commit "Move to X"; list redrawn, next row chosen | Ported | Verified |
| M6 | Message `Moved to X · Title (Company)` with undo | `Company · Moved to X` with Undo | Ported | Verified |
| M7 | `i go to it` when the row left the view; undo says where it is now | Not offered; Undo names the change, not where the record is | Missing | `move.go` `answerChange` |
| M8 | Not Ready: `y` / `n` question | Unticked "Mark as Applied anyway" in the dialog, focused on refusal | Different | DESIGN.md: Move to Applied and "I've applied" share one confirmation |
| M9 | Applied freezes `sent/` (temp then rename, never overwrite) | Same store code; files listed first; "earlier sent copy kept" | Ported | Verified |
| M10 | Re-read before writing; one changed elsewhere is left: `Not moved · changed to X elsewhere` | **Moves from whatever is on disk.** The dialog does not carry the Status it showed | Missing | Verified: dialog opened on a Lead, another program moved it to Applied, Move wrote Draft over it. Bulk Move gets this right (`fieldSeen`) |
| M11 | `Already X` when it is there | `Company · Already X. Nothing more was written.` | Ported | `move.go` |
| M12 | PDFs gone since the row was read → Not Ready question | `NotReadyError` → the box | Ported | `move.go` |
| M13 | Bulk: others move, the rest counted apart | Same | Ported | `bulk.go` |
| M14 | Rejected / Withdrawn: optional reason pop-up after the move (1–6) | Optional Close reason field in the same dialog: six suggestions or free text | Different | DESIGN.md Move; approved `1440-appointment.png`. Verified `close_reason: "salary"` |
| M15 | Reason travels with the Status; undo restores it; Edit changes it | Same Session | Ported | `internal/app` |
| M16 | Reason not saved → says so | "close reason not saved: …" | Ported | `move.go` |
| M17 | Undo appends the previous Status | Same | Ported | Verified |
| M18 | Undo of Applied sets `sent/` aside | `sent.undone-<date>/`; "its sent copy set aside" | Ported | Verified |
| M19 | Follow-up undo; "Not undone" when changed since or folder gone | Same messages | Ported | `move.go` `sessionUndo` |
| M20 | Bulk undo counts; a failed undo can be retried | Same | Ported | `bulk.go`, `move.go` |
| M21 | Moved out of view: the centre says where it went and how to get there | Notice "X is no longer in this list." only | Missing | `lists.go` |

## Add form (§ Add form, § URL fetch in Add)

| # | TUI feature | Desktop | Status | Source or evidence |
|---|---|---|---|---|
| A1 | URL, Title\*, Company\*, Track, Closes, Fit | Same fields (`internal/app.AddFields`), in the design's order | Ported | Verified |
| A2 | Closes forms; no year means next occurrence | Same parser | Ported | Verified: `fri` → 18 Dec, `31 Feb` refused |
| A3 | Parsed date echoed beside Closes | No echo (Edit and Move have one) | Missing | `add.html` uses the plain field part |
| A4 | Placeholders in words | Same text | Ported | Verified |
| A5 | Opens on Title (on URL with a Plugin) | Focus lands on the ✕ button | Missing | Verified; Move and Edit focus their first field |
| A6 | A non-web URL is refused when the field is left | Refused on Add or Fetch | Different | Native form checks on submit; DESIGN.md Selection and editing |
| A7 | No Tracks: `Track*` text, added before the Lead | Same | Ported | `TestAddWithNoTracksAddsTheFirst` |
| A8 | `Enter` next field, `ctrl+s`, arrows, `ctrl+u` | Native form keys | Different | Owner: no shortcuts |
| A9 | Error under the field, red `*`, `* required` | Error under the field and a summary; the browser's own required check; no `*` | Different | Approved prototype has no `*` |
| A10 | `Esc` with typed values asks "Discard changes?" | Asks on a fresh form, but **not after any server redraw** (refusal, duplicate warning, fetch): Escape and Cancel drop the values | Missing | Verified; Edit gets this right |
| A11 | URL duplicate warning; open the match; save anyway; values kept | "A saved Application looks like this one" with links; "This is a different role" to add anyway; matches on company, title and ad too | Ported | Verified |
| A12 | Folder, `meta.yml` with one Lead entry, empty `jd.md` | Same; private modes | Ported | Verified |
| A13 | Open `jd.md` in the Editor after save | Job description field in the dialog writes `jd.md`; no Editor | Different | COVERAGE Add and import; approved prototype |
| A14 | Select the new row (from any screen) | Selected from Leads only; from Today, Drafts, Pipeline, Search and Stats, a message with no link | Missing | Verified from Drafts |
| A15 | Save fails → form stays with values and the error | Same | Ported | Verified |
| A16 | `Enter` on the URL fetches (needs a Plugin) | "Fetch the ad"; Go fetcher, no Plugin needed | Different | Owner: no shortcuts; ADR-0012 |
| A17 | Duplicate check before fetching | Fetch runs first; duplicates found only on save | Missing | `add.go` `fetchAdd` |
| A18 | Fetch in the background with a spinner | No progress or disabled state for up to 45 s | Missing | `add.html` Fetch button has no indicator |
| A19 | Fills empty Title, Company, Closes; keeps the ad; visa and clearance signals shown, not stored | Same | Ported | `TestAddFetchFillsOnlyEmptyFields` |
| A20 | Save after a fetch writes the ad to `jd.md` | Same | Ported | `add.go` |
| A21 | Fetch failure: one line why, go on by hand | Same | Ported | `TestAddFetchFailuresSayWhy` |

## Edit form (§ Edit form)

| # | TUI feature | Desktop | Status | Source or evidence |
|---|---|---|---|---|
| E1 | Add's fields plus Resume only | Same, plus "Listing, pay and description": source, recruiter, terms, sponsorship, pay, expected salary, ad completeness, `jd.md` | Ported | Verified |
| E2 | Next step When (date, optional time) and What | Same, with the date echoed (`→ Fri 18 Dec 2026 09:00`) | Ported | Verified |
| E3 | First Person; the rest kept | Every Person: add, remove, reorder | Ported | Verified |
| E4 | Close reason on Rejected / Withdrawn; none removes it | Same | Ported | Verified |
| E5 | Opens on the field its card row edits, saved value selected | Header Edit opens on Company; each rail pencil opens its field (Closes, When, Reason, People); value not pre-selected | Different | DESIGN.md Timing and person |
| E6 | What needs a date | "Add a date, or clear What" | Ported | Verified |
| E7 | Their role needs a name or address | Same | Ported | Verified |
| E8 | Address is an email or an `https://` link | Same | Ported | Verified |
| E9 | Clearing the date removes `next_step` | Same `internal/app` plan | Ported | `editplan.go` |
| E10 | Saving the list drops legacy `contact` | Same | Ported | Verified |
| E11 | Only changed keys are written | Same; comments and unknown keys kept | Ported | Verified |
| E12 | Changing Track does not move the folder | Same | Ported | `internal/app` |
| E13 | `Esc` with typed values asks first | Asks, also after a refused save | Ported | Verified |
| E14 | Unreadable `meta.yml` | Path and line, with Open in editor | Ported | `edit.go` |

Also in the desktop, not in the TUI: Edit Undo (Owner decision; verified byte-for-byte from another
tab) and a "changed since you opened this" comparison before saving over another program's write.

## Detail view (§ Detail view, § Reading)

| # | TUI feature | Desktop | Status | Source or evidence |
|---|---|---|---|---|
| D1 | One-line header with dates | Lede (Status, Track, company, title, ad facts) and a timing block in the rail | Different | DESIGN.md Shell and layout |
| D2 | Applied date only while Applied or later | A Draft moved back from Applied still shows "Applied 1 Jan 2025" | Missing | Verified on `status-draft`; `record.go` `timingOf` |
| D3 | A timeline over several years gives every stop its year | The current year's stops have none ("About 1 Jan · Draft" beside "About 1 Jan 2025 · Applied") | Missing | Verified; `detail.go` `historyOf` |
| D4 | Tabs JD · Fit · Notes · Docs, plus Resume, Letter, Gaps readers | Overview, JD, Fit, Gaps (when written), Notes, Activity; other Markdown under Markdown files › Read | Different | DESIGN.md Reading tabs |
| D5 | Wide card: Status, next step, facts, documents, timeline, notes, link | Rail (timing, documents, people), Activity tab, Job ad dialog | Different | DESIGN.md Record |
| D6 | Narrow full-screen with a strip | Pane switch below 57rem (not exercised) | Different | DESIGN.md Stacked |
| D7 | Opens on the last tab chosen | Same; the tab is in the address | Ported | Verified |
| D8 | JD rendered; open `jd.md` | Same | Ported | Verified |
| D9 | Notes rendered; open `notes.md` | Same, plus Add note with Undo | Ported | Verified |
| D10 | Fit value and `fit.md` | Same, with the first gap | Ported | Verified |
| D11 | Docs: inputs, documents, PDFs, not built, `sent/` | Files and inputs dialog with the same groups | Ported | Verified |
| D12 | `Enter` on a PDF opens the system viewer | Browser Download | Different | COVERAGE "Per-file Download uses the browser" |
| D13 | `Enter` on a `.md` opens the Editor, written or not | Read in the app, or Open in editor (a missing file is allowed) | Ported | Verified |
| D14 | `Esc` / `q` back to the list | The queue stays; Focus hides it | Different | DESIGN.md Shell |
| D15 | Next step with today / tomorrow in words | Rail heading Interview, Decision or Next step, date, time, relative day, What | Ported | Verified |
| D16 | Past next step struck through (`next was …`, `· closed`) | Not shown anywhere but Edit | Missing | `rows.go` `upcomingStep` drops past steps |
| D17 | People row, one line each | People block with mail or web links | Ported | Verified |
| D18 | Unreadable: path, line, fix in Editor, rescan, no tabs | Same | Ported | Verified |
| D19 | Unreadable: the rule the line breaks | Path and line only | Missing | Spec: `meta.yml line 4: indented lines must be status_log entries` |
| D20 | Resume only: cover letter "not needed" | "Resume only · Cover letter not required" | Ported | Verified |
| D21 | A reader's file deleted or emptied → Docs with "\<file\> is gone" | Falls back to Overview without a word | Missing | `detail.go` |
| D22 | Live refresh keeps the tab | Same (scroll anchor not re-checked) | Ported | `events.go`, `events_test.go` |

## External programs (§ External programs, § Config and the process seam)

| # | TUI feature | Desktop | Status | Source or evidence |
|---|---|---|---|---|
| X1 | Programs start only through `internal/process` | `process.Start` behind `External` | Ported | `external.go`; `scripts/check-go.sh` |
| X2 | Interactive: suspend, run, resume, rescan the folder | Started without waiting; the watcher redraws when the Editor saves | Different | ADR-0012: no terminal to suspend |
| X3 | Editor from config, `$VISUAL`, `$EDITOR`, `vi`; line arguments | Same `internal/app.EditFile`; `meta.yml` opens at the failing line | Ported | Verified |
| X4 | Terminal Editors (vi, nano, Helix…) run in the terminal | Only through `xdg-terminal-exec`; otherwise "A terminal editor needs a terminal window". None on macOS, and an unset Editor falls back to `vi` | Missing | `external.go` `terminalCommand`; W10's terminal setting was dropped |
| X5 | Handoffs `f` `p` `F` in interactive mode | None | Different | Owner; ADR-0011 |
| X6 | Captured Build `b` | None | Different | Owner: no Build button; MCP has a build tool |
| X7 | Captured URL fetch, one at a time | Fetched inside the request with the Go fetcher | Different | ADR-0012; the missing progress is A18 |

## Each screen against the approved design

| Screen | Reference | Matches | Differs |
|---|---|---|---|
| Lists and record | `1440-leads.png`, `1440-drafts.png`, `1440-pipeline.png`, `1440-today.png` | Masthead, Today count, Filter, Add, View, Track, Sort, notch and yellow selection, foot with count, Clear filters, Select | A Lead's header adds Dismiss (the TUI's `x`), which pushes Focus to a second line at 1440. The prototype's primary rail action per Status (Review opportunity, Start draft, Prepare for interview, Add or Edit next step, Restore lead) is not built; Record follow-up and I've applied are |
| Move | `1440-appointment.png` | Title, Currently, likely options with yellow fill, Other statuses, Close reason, Keep · Reschedule · Clear, new date with echo, Cancel and commit | Nothing material |
| Add | Prototype Add dialog | Compact grid, Fetch, job description behind a disclosure | "Add Lead" not "Add a Lead"; focus on ✕ not URL; no resolved-year hint under Closes; Closes placeholder is cut off; Location, Work arrangement, Salary, Person, Person's role and Resume only left out (Owner; Resume only to confirm) |
| Edit | Prototype Edit dialog | Compact grid, optional details behind a disclosure, discard question, date errors at the field | When and What are two fields (spec) not one; full People list; no Location or Work arrangement, which are not SCHEMA keys |
| Detail | `1440-jd.png`, `1440-facts.png`, `1440-files.png` | Lede, tabs, rail, Job ad dialog, Files and inputs | Job ad dialog shows raw values (`not-offered`) and regular-weight labels where the reference uses words and bold |
| Help | DESIGN.md Help and commands | Settings › Help | Matches the Owner's decision |

## Security and data safety

- **Workspace lock: held.** Every write these screens make goes through a `store` method that
  takes the lock (`TestNoWriteSkipsTheWorkspaceLock` checks every exported writer) or through
  `app.Session`, whose `SaveEdit` holds `Store.Exclusively` across read, compare and write.
  Reached here: `Move`, `Dismiss`, `RecordFollowUp`, `SetCloseReason`, `MoveBulk`, `SaveEdit`,
  `Create`, `AddTrack`, `WriteDocument`, `AddNote`, `PutNotesBack`, `EnsureNotes`, `Attach`,
  `RemoveAttached`. The only file `internal/web` writes itself is the sign-in hand-off file in a
  private temp folder outside the Workspace. The unlocked `CopyPDF` is not called.
- **Stale Move overwrites (M10).** The lock makes each write whole, but the single Move dialog
  does not compare with the Status it showed, so it can undo another program's move without
  saying so. Dismiss acts on the current Status the same way (lower risk: it only ever reaches
  an unsent one). Bulk Move is correct. Fix-up 1.
- **Typed Add values lost (A10).** Only the Owner's typing is lost, not Workspace data.
- **Editor launches are safe.** POST with the page token; a fixed list of file kinds; ids go
  through `store.ResolveApplicationID`; `OpenKept` refuses links; no path comes from the browser;
  messages name paths, never contents (ADR-0005).
- **Rendered Markdown** is goldmark without raw HTML, inside `hx-disable`, under a CSP with no
  inline script. **Fetch** is a token-checked POST to the Owner's own `https://` address, capped
  at 45 s. A one-use form token stops a double Add.

## For the Owner

1. M2: a sent Application can no longer be moved to Dismissed (GLOSSARY agrees). Keep?
2. K17: should Download all reach the browser build, or wait for the native host as COVERAGE
   says? Settings › Downloads does nothing in the desktop until then.
3. X4: with W10 dropped, terminal Editors have no route on macOS. Open the system terminal per
   OS, or require a windowed Editor and say so in Settings › This machine?
4. Location and work arrangement are in the design but not in SCHEMA, so Edit cannot hold them
   either; "Edit has them" is true for salary and People only.
5. The prototype's Add has Resume only; the TUI's does not; the Owner's omissions do not name
   it. Leave it out?
6. The prototype's per-Status primary rail action is not built. Wanted?

## Fix-up tasks, ranked

| Rank | Title | Files | Done when |
|---|---|---|---|
| 1 | Refuse a stale single Move or Dismiss | `internal/web/move.go`, `templates/move-dialog.html`, `tests/move_test.go` | The dialog and the Dismiss form carry the Status shown; a POST for an Application changed elsewhere writes nothing and says "Not moved · changed to X elsewhere · Company"; a test fails without it (M10) |
| 2 | Keep Add's draft after a server redraw | `internal/web/add.go`, `templates/add.html`, `tests/add_test.go` | After a refusal, duplicate warning or fetch, Escape and Cancel ask "Discard changes?" (A10) |
| 3 | Give terminal Editors a route, or say none exists | `internal/web/external.go`, `internal/process`, Settings › This machine | On macOS and Linux a terminal Editor opens, or Settings says to choose a windowed one before any Open in editor; an unset Editor does not fall back to `vi` with nowhere to run (X4; Owner question 3) |
| 4 | ~~Download all PDFs~~ (Done, #381) | `internal/web/downloads.go`, `internal/web/files.go`, `templates/detail.html`, `templates/downloads.html`, tests | A record with built PDFs offers Download all into Settings › Downloads with skip, replace, replace all or stop on a clash, and names what was saved (K17; Owner question 2) |
| 5 | Show fetch progress and check duplicates first | `internal/web/add.go`, `templates/add.html`, `tests/add_test.go` | Fetch says it is fetching and disables Fetch and Add Lead until it answers; a saved URL warns before any request (A17, A18) |
| 6 | Focus the first Add field | `templates/add.html`, `tests/add_test.go` | The dialog opens in URL (A5) |
| 7 | Echo the Closes date in Add | `internal/web/add.go`, `templates/add.html`, `tests/add_test.go` | Typing in Closes shows the parsed date as Edit does (A3) |
| 8 | Say where a moved record went | `internal/web/move.go`, `lists.go`, `tests/move_test.go` | After a move or Undo that takes the record out of view, the message names its screen and view and links to it there (M7, M21) |
| 9 | Hide the Applied date on unsent records | `internal/web/record.go`, `tests/detail_test.go` | A Draft moved back from Applied shows no Applied fact (D2) |
| 10 | Show past and closed next steps | `internal/web/record.go`, `rows.go`, `tests/detail_test.go` | A past next step shows struck through as "was …", and a closed one with "· closed" (D16) |
| 11 | Link the new Lead from any screen | `internal/web/add.go`, `tests/add_test.go` | Added from Today, Drafts, Pipeline, Search or Stats, the message links to the Lead on Leads (A14) |
| 12 | Years on a multi-year Activity | `internal/web/detail.go`, `tests/detail_test.go` | When stops span years, every stop shows its year (D3) |
| 13 | Name the broken rule on an unreadable record | `internal/web/record.go`, `templates/parts.html`, tests | The error state adds the store's reason, never file text (D19) |
| 14 | Say when a reading tab's file is gone | `internal/web/detail.go`, `tests/detail_test.go` | Opening a tab whose file is gone or empty says "\<file\> is gone" (D21) |
| 15 | Design polish on Add, Detail and the Job ad | `templates/add.html`, `record.html`, `detail.html`, CSS | "Add a Lead"; Closes placeholder fits; Focus stays on the action row; Job ad values in words with bold labels |
