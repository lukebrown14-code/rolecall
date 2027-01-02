# Build plan

**Status: approved by the owner on 2 January 2027, with the three changes below. Being built on the branch `v1-redesign`.**

**The redesign ships in v1.0.** The owner said on 2 January 2027 that it is part of V1. The work goes on `v1-redesign`, a branch cut from `v1`, as the owner asked. It merges into `v1` once step 9 is done and before Gate D (#547), so `v1` never holds a half-finished design.

This changes what some V1 tickets say. Update them when the build starts:

| Ticket | Change |
| --- | --- |
| #502, the V1 spec | It promises the same screens and layout. Say that v1.0 has the new design |
| #567, UI faults | F1 to F10 are being fixed now. Let them merge first, then keep each fix in the new screens |
| #711, later polish | Close what the redesign replaces |
| #545, guides; #514, real Linux computers; #547, Gate D | Wait for step 9 |
| ADR-0025 | "The move changes no design" still holds for the window. Note that the redesign follows it |

## What the build starts from

Checked against `v1` at c2732745:

- The desktop screen tests pass.
- The screens are Go templates with HTMX. Every rule and save lives in Go, so the work is mostly templates, CSS and page data.
- `v1` is 364 commits ahead of the branch the prototype was drawn on.

## Steps

Each step is a set of commits on `v1-redesign`, with tests, before and after screenshots, and both themes and text sizes.

| # | Step | What changes | Main files |
| --- | --- | --- | --- |
| 1 | Foundations | Colours, fonts, buttons, fields, dialogs, messages, and the side menu in place of the top bar. Replace the root `DESIGN.md` | `app.css`, `shell.js`, `layout.html`, `shared/` |
| 2 | Today | The day as a sentence, the timeline, follow-ups, rows that stay with Undo | `today_dashboard.go`, `lists/today-dashboard.html` |
| 3 | The record | One page in place of seven tabs. Briefing, dates, files, Change Status | `application*.go`, `application/` |
| 4 | Lists | Preparing, Waiting to hear, Interviews & offers, All applications. 20 rows a page, filters, bulk actions | `lists.go`, `list_*.go`, `lists/` |
| 5 | Leads and Search | Summary opens in the row. To decide, Dismissed, Filtered | `lists.go`, `lists.js`, `lists/` |
| 6 | How it's going and Compare | The report, and comparing offers | `stats.go`, `stats/`, new Compare page |
| 7 | Profile and Settings | 13 pages each, with "What your AI uses" folded away | `profile*.go`, `settings*.go` |
| 8 | Help, first run, recovery, notices | The remaining screens, then remove old styles | `help.go`, `recovery.go`, `empty.go` |
| 9 | Full design review | Independent reviewers use the built app. Fix what they find before Gate D | |

Record comes before lists because every list opens it.

## Reused

Routes and save handlers, Undo, live refresh, the dialog host, the draft keeper in `shell.js`, downloads, reminders, updates, and the request checks that protect saves. Old addresses redirect to their new page.

## Must keep working

- Every save, and every guardrail on what an AI client may change.
- Status names. Sent copies stay read-only. Rolecall never sends an application.
- Typed text survives a live refresh, an error and an accidental Escape.
- The Content-Security-Policy: no inline styles or scripts, nothing loaded from the internet.
- Keyboard use, both themes, 120% text and 640 px windows.
- The Electron window, the current window and Browser mode.

Many of the screen tests look for today's markup. Those checks change with their screen. Checks on saving, security and data do not get weaker.

## Changes the owner approved

| Change | Why | Risk |
| --- | --- | --- |
| Store offered pay | Compare can show the real number | New field in the file contract and database |
| Mark a Status as recorded by mistake | Counts stay honest. Today only a correction within 15 minutes is left out | New field in the file contract and database |
| Bundle Literata and Schibsted Grotesk | They carry the design's character | About 530 KB more to download |

Both new fields are optional and go in with the step that uses them, through the normal versioned upgrade and backup. Older Rolecall versions cannot open an upgraded Workspace.

**Already settled by the glossary:** Fit reads High, Medium or Low, written in full as "High fit". The prototype and some of today's screens still show the older Strong, Good, Marginal and Poor. The follow-up default stays at 14 days.

**Left out, as recommended:** single-key shortcuts, the board view and compact rows. "Took another offer" joins the reasons an application ended; it needs no new field. A new logo is a separate job.

## Added to V1 since the prototype was drawn

Each keeps working and takes the new style in the step that owns its screen. Its screenshot goes to the owner with that step.

| Feature | Step |
| --- | --- |
| Years of experience worked out from job dates, and a part-time field | 7 |
| Comparing a job board's results with the site, to trust a search | 7 |
| Old details Rolecall does not use, on a record | 3 |
| Warnings that the database was replaced, or old files changed | 8 |
| Longer backup and file privacy reports | 7 |
| Asking before an editor starts | 3 |
| Release notes inside Settings | 7 |

## Not covered

Rolecall's window on Windows and macOS, a real screen reader, and use by real people. Those need hands the build does not have.
