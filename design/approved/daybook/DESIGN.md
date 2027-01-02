# Daybook: design specification

**Status: approved by the owner on 2 January 2027. Being built on the branch `v1-redesign`.** The [build plan](docs/08-build-plan.md) has the steps, and the root [DESIGN.md](../../../DESIGN.md) says which are done.

Exact values live in [styles/tokens.css](styles/tokens.css). See the parts live in [design-system/index.html](design-system/index.html), and the whole app in [index.html](index.html).

## 1. Philosophy

**A private daybook. It writes down what is booked, marks where you are, and never tells you how to feel about it.**

One person runs their own job search on their own computer, often tired, for months. The app answers one question on opening: what must happen today? Example: "Osprey Rail Systems at 13:30, and Pelican Point Logistics closes today. One thing is late. Nine follow-ups are due."

| Principle | In practice |
| --- | --- |
| Name things before counting them | The day is a sentence with company names in it |
| Put the action beside the fact | "Closes today" sits next to "Record as applied" |
| Leave finished work in place | The row stays with a tick and Undo until you leave the page |
| Say it in words | "Booked", "Closes", "Strong". No squares, meters or scores |
| Be honest about evidence | "Too close to call", "5 sent in the last 10 days are not counted yet" |
| Never lose typing or position | Escape asks first. Back returns to the same row |

**Avoid:** cards, badges with tinted backgrounds, streaks, scores, praise, advice, illustrations, a calendar strip, and shortcut hints on buttons.

## 2. Identity

Recognisable from one crop: a green-black spine, warm paper, a double margin line, "13:30" on a slanted yellow stroke, and a company name in Literata.

| Part | Rule |
| --- | --- |
| The margin | Two 1 px lines, 3 px apart. **When** on the left, **what** on the right. Used on Today, every list, the top of a record, its dates, the briefing, How it's going, first run and loading |
| The stroke | Yellow, both ends cut 16°, the angle of the mark. One in the navigation ("here") and at most one on the page ("next") |
| The sentence | Literata 19 px. States facts from the records. No advice |
| The honest timeline | Spacing follows real days. Today is marked in ink, not yellow. Gaps of a week or more are labelled |
| The double end line | A closed record's date is ruled off twice, and its timeline ends in two short lines, as a ledger does |
| The moment | A record opens with the one date that matters, left of the margin: "14 Dec, reply due", "29 days, silent", "30 Sep, rejected". The words on the right never repeat it |

## 3. Protected decisions

Do not change these without asking the owner.

1. **No calendar strip on Today.** The owner asked for its removal. Put nothing in its place.
2. No keycaps, single-letter shortcuts or command palette ([ADR-0013](../../../docs/adr/0013-terminal-app-dropped-mcp-only.md)).
3. Today opens on booked work and closing dates, with follow-ups beside it.
4. Five places, one per question. One page per Application, with no tabs.
5. Literata for names and reading, Schibsted Grotesk for controls.
6. Solid yellow means here or next. Blue means you can press it. Red means past its date, or an error.
7. Rolecall never says it sent anything. "Record as applied", never "Apply".
8. Fit and Interest stay separate, and Fit is a word.

## 4. Information architecture

```text
Spine
├── Add a Lead
├── Search                 Names, people, notes, interviews, ads, Fit and gaps
├── Today            (n)   What is due?
├── Leads            (n)   Which ads deserve an application?   To decide · Dismissed · Filtered
├── Preparing              What is left to do before you send?  Shortlisted, Draft
├── Waiting to hear        Who has gone quiet?                  Applied
├── Interviews & offers    What is live?                        Interviewing, Offer → Compare
├── All applications       Everything · Closed
├── ─────
├── How it's going
├── Profile                13 pages, AI ones last
├── Settings               13 pages in three groups
├── Help
└── AI task progress · Undo last change · Stays on this computer · Backup

Application (one page) → Briefing (when an interview or assessment is booked)
```

**Navigation model**

- Every place has its own address. Dialogs opened from an address close back to it.
- Only Today and Leads carry a count, because only those are yours to act on.
- Opening a record remembers the list, its order, filter, scroll and focus. "Back" names that list and restores it. Previous and Next follow its order.
- Each list keeps its own filter for the session.
- With no Workspace open, the spine shows only the name.

## 5. Primary journeys

Steps are counted from Today: each click, filled field or key press is one.

| Journey | Path | Steps |
| --- | --- | --- |
| See what must happen today | Open the app | 0 |
| Prepare for the interview | Briefing | 1 |
| Record a follow-up, then undo | Followed up → Undo in the same row | 2 |
| Record an application | Record as applied → check the two files → confirm | 2 |
| Weigh an offer | Interviews & offers → Compare | 2 |
| Decide on two Leads | Leads → Shortlist → Dismiss | 3 |
| Dismiss several Leads | Leads → Show the 4 with low Fit or Interest → Tick all 4 → Dismiss 4 | 4 |
| Reschedule an interview | Reschedule → day → time → Reschedule | 4 |
| Record a rejection from a list | … → They said no → Save | 3 |
| Add a Lead by hand | Add → company → title → closes → Add Lead | 5 |

## 6. Tokens

Name tokens by job. Never use a raw colour or type size outside [tokens.css](styles/tokens.css). Contrast is measured on the page colour.

| Token | Light | Dark | Contrast (light / dark) | Job |
| --- | --- | --- | --- | --- |
| `--paper` | `#fbfaf3` | `#1d211f` | | The page |
| `--sheet` | `#fffefa` | `#252a27` | | Lists, fields, dialogs |
| `--sunk` | `#f1f0e5` | `#181c1a` | | Table heads, footers, disabled |
| `--hover` | `#f4f3e8` | `#2e342f` | | Row under the pointer |
| `--rule` | `#e0dfd1` | `#353c37` | | Between rows. Never the only edge of a control |
| `--margin-rule` | `#cdcbb8` | `#4b544c` | | The double line |
| `--edge` | `#888c7e` | `#737d72` | 3.3 / 3.8 | Edges of controls |
| `--ink` | `#222822` | `#eeece1` | 14.4 / 13.7 | Text, section rules |
| `--ink-2` | `#474f46` | `#c6c9be` | 8.1 / 9.7 | Second-level text |
| `--ink-3` | `#5f665b` | `#a2a89c` | 5.7 / 6.7 | Labels and small facts |
| `--act` | `#2343c0` | `#a6b8ff` | 7.6 / 8.5 | Anything you can press; focus |
| `--hi` | `#ffe761` | `#ecd54c` | 12.1 / 11.4 with `--on-hi` | Here, or next |
| `--red` | `#9f2a0f` | `#ffa68b` | 7.1 / 8.6 | Past its date, or an error |
| `--spine` | `#1f2b25` | `#121714` | | Navigation |

Seven stage colours (`--lead`, `--prep`, `--sent`, `--talk`, `--offer`, `--closed`, `--aside`) tint the Status word and its marks. The word is always present.

| Kind | Values |
| --- | --- |
| Space | 2, 4, 8, 12, 16, 24, 32, 48 px (`--s-0` to `--s-7`) |
| Radius | 2 px bars and marks, 5 px controls, 10 px dialogs. Switches are round |
| Elevation | None on the page. `--float` for menus, dialogs and messages only |
| Control height | 34 px; 28 px small. Nothing you press is under 24 px |
| Page width | 84 rem at most, held to the left. Reading text 66 characters at most |
| Icons | 24-unit box, 1.5-unit round stroke, 14 to 16 px, always with a name |

## 7. Typography

**Literata** (names, titles, reading) and **Schibsted Grotesk** (everything you operate). Both are open fonts, bundled with the app. Sizes below assume 16 px; Settings offers 120%.

| Role | Font | Size / line | Weight | Tracking | Use |
| --- | --- | --- | --- | --- | --- |
| Time | Literata | 48 / 52 | 600 | −.02em | Briefing time |
| Display | Literata | 40 / 44 | 600 | −.02em | Today's date, a record's company |
| Title | Literata | 30 / 36 | 600 | −.012em | Page titles |
| Heading | Literata | 22 / 28 | 600 | −.005em | Dialogs, large entries |
| Statement | Literata | 19 / 28 | 400 | 0 | Sentences the app writes |
| Name | Literata | 17 / 24 | 600 | 0 | Company in a row |
| Reading | Literata | 17 / 28, small 15 / 23 | 400 | 0 | Notes, ads, documents |
| Section | Schibsted | 15 / 20 | 600 | 0 | Section heads, over a 1 px ink rule |
| Body | Schibsted | 15 / 22 | 400 | 0 | Sentences, fields |
| Label | Schibsted | 13 / 16 | 600 | 0 | Buttons, column heads |
| Meta | Schibsted | 13 / 18 | 400 | 0 | Second lines |

- 13 px is the smallest text. Dates, pay and counts use even-width figures in columns.
- Write ranges as `$155k – $170k`, with thin spaces around the dash.
- Headings balance their lines; paragraphs avoid one-word last lines.

## 8. Layout

| Part | Rule |
| --- | --- |
| Spine | 14.5 rem. Words only, no icons |
| Today | Agenda, then a 22 rem side column: Offer to answer (while a reply is due within 7 days), Follow-ups due (five, then "See all"), Ready to send, Leads to decide |
| Margin | When column 8.5 rem on every page, so the line never moves between places. Briefing 10.5 rem, 28 px gutter, the double line inside it |
| Lists | Full-width tables on `--sheet`. Head sticks. Foot holds the count and bulk actions |
| Leads | Full-width list, 20 to a page. Clicking a Lead opens a quick summary under it: the job, your fit and gaps, the details, then Shortlist and Dismiss. One is open at a time. No side panel (owner's choice, 31 December 2026) |
| Record | The moment and the job, facts, timeline, then two columns: dates, notes, fit, ad / files, people, prompts, history |
| Dialog | 32 rem wide, 44 rem for documents. Commit on the right of the footer |

**Order of Today:** Today, Late, Tomorrow, This week, then Missed (folded). On a day with nothing booked, "Next" comes first.

**Sizes**

| Window | Change |
| --- | --- |
| Over 1088 px | Full spine, two columns |
| 704 to 1088 px | Spine 7.25 rem with short words ("Waiting", "Interviews"). Pay moves under the role in Leads. The Leads summary drops to two columns, then one |
| Under 704 px | Spine 6.25 rem, 12 px page edge. Side columns follow the main column |
| List under 36 rem wide | The action goes under the role, on every list. Names take two lines at most |
| Filtered under 72 rem wide | "Why" moves under the role, which keeps 16 rem |
| Height under 544 px | Smaller titles. Filters stay on one line and scroll sideways. Privacy line hidden |

Tested at 640 × 400, 900 × 700, 1280 × 800, 1440 × 900 and 1920 × 1080, and at 120% text.

## 9. Components

| Component | Anatomy and rule | Use for | Not for |
| --- | --- | --- | --- |
| Primary button | Solid blue, one per record or dialog. On Today, one per entry due today | The next real step | A repeated row action |
| Button | 1 px `--edge` outline, blue label | Row actions, second choices | Navigation in text |
| Quiet button | No outline. Aligned to the text edge | Reschedule, Edit, More | The only action on a page |
| Danger button | Red label; solid red only inside a confirmation | Removing a Track, a job or a file | Dismiss, which can be undone |
| Link | Underlined in running text | Going somewhere | Changing something |
| Text field | Label above, hint or date read back below | All typing | |
| Date field | Accepts "next friday", "+7d", "18 dec". Reads back "Friday 18 December, in 8 days", and offers the other Friday when the phrase is unclear | Every date | A date picker is not needed |
| Select | Chevron on the right. In tables, no outline until hover or focus | Interest, filters, Track | Two or three options in Settings |
| Segmented choice | Joined buttons; chosen has `--sunk`, an ink edge and bold text | Two to four fixed options | On and off |
| Switch | Blue when on, with a word beside it | On and off, saved at once | Choices inside a dialog |
| Tick chip | A tick box in a chip | Filters; which roles to compare | Status |
| Search field | Magnifier, clear button, results as you type. Matches every word in any order, at the start of a word, with or without accents | Filtering a list; Search | |
| Table | Sticky head, 1 px rules, sortable heads with an arrow and `aria-sort` | Many records with the same facts | Today |
| Ledger entry | When, what, action. Large for today | Anything with a date | Undated lists |
| Status word | Stage colour, weight 600, no background | Status everywhere | Fit, which is ink only |
| Silence line | Solid from the last contact to the day a follow-up falls due, dashed after it. The day count is in words beside it | Waiting to hear | Any other list |
| List row | Date, double line, role, facts, action. The action stays at the right edge, or under the role in the narrowest window. A fact whose column does not fit moves under the role, in words | Every list of records | Settings and facts |
| Reply rule | A double line in Compare where your reply is due. Roles right of it come after your reply | Compare, with a dated offer | |
| Timeline | Marks spaced by real days. Hollow marks are in the future | Top of a record | Lists |
| Pay scale | One shared range, printed in the row head. An ink line shows the offer | Compare | |
| Tabs | Underlined, with counts | Views of one list | Parts of a record |
| Pages | "21 to 40 of 410", Previous, numbers, Next. Hidden at 20 rows or fewer | Any list of records over 20 | Lists of settings or facts |
| Fold for AI pages | "What your AI uses", last in the Profile and Settings lists. Folded when no AI client is connected | Pages only an AI client reads | Anything that works without AI |
| Menu | "…" or a word. Opens beside its button, flips near an edge, closes on scroll | Rare actions | The main action |
| Dialog | Title, fields, footer. Focus starts on the first field, or on the confirm button when nothing needs typing | Something that needs more than one fact | Messages |
| Confirmation | Says what will happen. Focus starts on Cancel | Loosening a guardrail; removing what cannot be undone | Anything Undo covers |
| Message | One at a time, bottom left, 9 seconds, with Undo. Pauses under the pointer | A change whose row has gone | A change its own row can show |
| Notice | Icon, sentence, one action | Possible duplicate, offer found in a note | Good news |
| Band | Ink, full width, stays | Read-only Workspace | Anything that passes |
| Empty | What goes here, and one action | Empty lists; no matches | |
| Loading | The blank ledger and "Opening your Workspace" | Start-up only | Changes, which draw at once |

There are no tooltips. If a control needs one, give it a word. There are no cards.

### States

| State | Look | Also |
| --- | --- | --- |
| Hover | Row `--hover`; button `--act-wash` with a blue edge | Never the only way to find an action |
| Focus | 2 px blue ring, 2 px off; inside the edge in rows | On the spine, the ring is yellow |
| Pressed | Moves 1 px | Off with reduced motion |
| Current row | `--hover` and a 3 px ink bar | `aria-current` |
| Ticked row | `--hover`, a 3 px ink bar and a ticked box | The foot shows "4 ticked" |
| Disabled | `--sunk`, `--ink-3` | Prefer hiding, or saying why |
| Loading | "Waiting to save. Your AI client is writing to the Workspace." | Only when a save really waits |
| Error | Red text under the field, joined to it for screen readers | Focus moves to the first fault. Typing is kept |
| Success | Tick, muted name, what happened, Undo | Announced once |

## 10. Interaction

- **Doing something** redraws at once, keeps scroll and focus, and is announced once.
- **Undo** sits in the row, in the message, and at the foot of the spine. Ctrl or Cmd Z works outside a field.
- **Double-click safety:** a second click within half a second on a list action is ignored.
- **Finished rows stay put** on Today and Waiting to hear, ticked, with Undo, until you leave or sort the list. Filtering keeps them. Nothing slides under the pointer.
- **A finished row says what is true now.** If the job's Status moves on, the line follows it. If the job closes, the line goes.
- **Focus goes back** to the menu button when a menu's dialog closes. If that has gone, it goes to the row's Undo, then the row, then the next row. Never to the top of the page.
- **Keyboard:** Tab, Enter, Space and Escape. Up, Down, Home and End move through a list, and an open Leads summary follows. Shift and a tick selects a range. Ctrl or Cmd F filters the list in view, or opens Search.
- **Escape** closes a menu, then a dialog. If you typed something, it asks: Keep editing or Discard.
- **Inline editing:** Interest, notes, questions and Profile lines change where they are shown.
- **Dropping a file** on Resume or Cover letter does the same as Attach. The button is always there.
- **After an interview's time passes**, "Briefing" stays the main button for 90 minutes, beside "How did it go?". Then recording how it went takes over.
- **An invitation** is one dialog: choosing Interviewing also asks for the day, time and place.
- **Change Status** never picks a Status for you, unless the button you pressed named it. Save stays off until you choose. The Status word on a record opens it.
- **Profile has 13 pages.** You: Contact, Reusable answers, General CV, Private notes, Import, History. What your AI uses: Headlines and summary, Experience, Projects, Education, Skills, Evidence, Writing rules. Files and storage do not change; some pages show two. A section or CV the Owner added keeps its own page after Writing rules; the prototype's data has none.
- **About your AI** is one page, in Settings. It lists everything an AI client can read, Reusable answers and Tracks included. Each AI page in Profile links to it, and says so when nothing is connected.
- **Career history stays under "What your AI uses".** The owner decided this on 2 January 2027.
- **The age limit** on Ads to skip also warns on Leads without AI. Say so there.
- **Private notes** never reach the AI client or a document. Say so on the page.
- **An offer never borrows a date.** With no reply date it says so, and offers "Add reply date".
- **Silence is not a no.** "No reply. Close it" is on the row, in the round and in the bulk bar. With no reason given, the record says "No reason recorded".
- **Follow-ups have one count.** Waiting to hear includes interviews that have gone quiet once a follow-up is due.
- **After you accept**, Today shows "Still open" and one action, "Close the search". Follow-ups, closing dates and Leads stop asking.
- **Past dates** accept "yesterday", "last tue", "-2d" and "2 days ago". In a past-only field, a weekday means the last one.
- **A figure on How it's going** opens exactly the jobs it counted.
- **Computed sentences** open each list. Write the rules in Go, with tests for 0, 1, 2 and many.
- **Reschedule** is for dates. No control is called Move.
- **The offer** can be taken from your own note: "Record $172,000".
- **Recorded by mistake** puts a job back to its earlier Status, even after other changes. The history keeps both entries.
- **A closed job** keeps its future dates in grey: "Not happening. Closed 10 Dec".
- **An accepted job** lists the applications still open, each with Withdraw.
- **A failed save** leaves the dialog open, with the reason above its buttons and your typing kept.
- **Read-only** turns off every button that writes. Reading, copying and searching still work.
- **Add a Lead** also takes one line: "Backend Engineer at Curlew Bay, closes next friday". It fills the boxes; you still press Add.
- **Go through the 9 due** shows one silent company at a time.

## 11. Motion

| What | How | Why |
| --- | --- | --- |
| Stroke | Wipes left to right, 180 ms, only when it moves | Shows where you went |
| Tick | Draws once, 180 ms | Confirms this row changed |
| Hover | 100 ms colour | Softens the change |
| Dialog, message | 160 to 180 ms fade and 8 px rise | Shows that it sits above the page |

Ease is `cubic-bezier(.2, .8, .2, 1)`. Pages, counts and charts never animate. With reduced motion, every duration is 0.

## 12. Accessibility

- Target: WCAG 2.2 AA. The scripted check found no contrast, naming, target-size, overflow or duplicate-id faults on 42 screens in 8 conditions.
- One `h1` per page, real tables, real lists, native dialogs, and labels on every control.
- Colour never carries meaning alone: Status, late dates and choices all have words or ticks.
- When a page changes, focus moves to it and its title is updated.
- **Not tested:** screen readers, voice control, forced colours with a person, or people with disabilities. This must happen before release.

## 13. Content

- Say what is so, then stop. "Ended Wed 30 Sep, after an interview. 32 days after you applied."
- Failures say what did not happen: "Not saved. The disk is full, and nothing changed."
- Buttons name the act: "Record as applied", "Mark as sent", "No reply. Close it".
- Numbers to nine as words in sentences; figures in tables. Dates as "Fri 11 Dec".

## 14. Edge cases

| Case | Behaviour |
| --- | --- |
| Very long company or title | Company wraps, two lines at most in Leads. Titles cut to one line in lists and are whole on the record |
| Missing pay, dates or Fit | "Not stated", "No date", "Not assessed" |
| 72 follow-ups due | Five on Today, then "See all 72 in Waiting to hear" |
| No AI client | No prompts anywhere. Attach is offered instead |
| Interview time has passed | "was at 13:30"; asks how it went |
| Same role saved twice | Flagged in the list and on the record. Never merged |
| Contract pay | Shown per day or hour, and left off Compare's yearly scale |
| Read-only, disk full, busy, missing folder | A band, a message with Try again, a wait, or a recovery page |
| A record changed while it was being edited | The dialog stays open. Load the new version, or save yours over it |
| A download already there, or no Downloads folder | One question, or a choice of folder |
| Records that can't be read | A notice on All applications, and a page naming each file, line and reason |
| News after an update | One band at a time, until "Got it". The facts stay in Settings |

## 15. Screens

At 1440 × 900 unless named.

| | | |
| --- | --- | --- |
| [Today](screenshots/final/today.png) | [Leads](screenshots/final/leads.png) | [A Lead](screenshots/final/lead.png) |
| [Preparing](screenshots/final/drafts.png) | [A ready draft](screenshots/final/draft.png) | [Record as applied](screenshots/final/applied.png) |
| [Waiting to hear](screenshots/final/submitted.png) | [Interviews & offers](screenshots/final/board.png) | [Compare](screenshots/final/compare.png) |
| [Interview record](screenshots/final/interview.png) | [Briefing](screenshots/final/briefing.png) | [Offer](screenshots/final/offer.png) |
| [Closed](screenshots/final/closed.png) | [Search](screenshots/final/search.png) | [All applications](screenshots/final/pipeline.png) |
| [How it's going](screenshots/final/stats.png) | [Profile](screenshots/final/profile.png) | [Settings](screenshots/final/guardrails.png) |
| [First run](screenshots/final/new.png) | [Dark](screenshots/final/dark-today.png) | [640 × 400](screenshots/final/small-today.png) |

**States, at 1280 × 800:** [row just done](screenshots/states/done-row.png), [menu](screenshots/states/row-menu.png), [hover and focus](screenshots/states/hover-focus.png), [bulk](screenshots/states/bulk.png), [save failed](screenshots/states/save-failed.png), [read-only](screenshots/states/read-only.png), [field error](screenshots/states/field-error.png), [no match](screenshots/states/no-match.png), [empty](screenshots/states/empty.png), [recovery](screenshots/states/recovery.png), [loading](screenshots/states/loading.png).

## 16. Building it

The prototype is plain HTML, CSS and JavaScript over made-up data. None of its script should ship: Rolecall's rules live in Go.

| Need | Status in Rolecall today |
| --- | --- |
| Offered pay | **New field.** Not in [SCHEMA.md](../../../docs/reference/SCHEMA.md) |
| Attach, sent copies, Interest, next step, guardrails | Exist |
| Earlier versions of a document | Partly: what a client deletes is kept ([ADR-0023](../../../docs/adr/0023-keep-what-a-client-deletes.md)). Confirm what is kept after an edit |
| "Leads new since yesterday" | Needs the date a Lead was added; confirm it is stored |
| Rows that stay in place, kept scroll and focus | HTMX partial updates, not full page swaps |
| Origin list, order and filter | Session state on the server or in the address |
| Finding a figure in a note | Small text rule. Must only suggest, never save |
| Two bundled fonts | Licence files needed beside them. Both are under the SIL Open Font License |
| Print | A4 print styles for the briefing |

**Build order:** see the [build plan](docs/08-build-plan.md).

**Must not change:** Status names, the file contract, guardrails, sent copies being read-only, and Rolecall never sending anything.

## 17. Deliberate differences

From the approved design: top bar → side spine; seven record tabs → one page; five overlapping lists → one place per stage; board → grouped table; Fit meter, document meter and monograms → words. From concept B: no calendar bar, marks, keycaps, palette, row threads, sidebar icons or status pills. Every addition and removal is in the [coverage checklist](docs/06-coverage.md); the reasons are in the [synthesis](docs/03-synthesis.md).

## 18. Notes for the build

- **Correcting a Status** adds a status log entry with `corrects`, naming the Status it replaces. Nothing is removed, as SCHEMA.md requires. Counts and "days since" skip the corrected entry. This is one new field in the file contract.
- **Lists fold by their own width**, with container queries in `rem`, so 120% text folds them sooner.
- **The stroke in a list** marks the soonest date, today or tomorrow only. Never on Waiting to hear or Closed.
- **Rare fields stay folded.** "More from the ad", "All files", "Another Status" and Filters hold what the app can do but few days need. An error in a closed part opens it.
- **A Track's own answers** start as a copy of the job search, so choosing "Different" changes nothing by itself.
- **`node tools/gaps.cjs`** checks what today's app does that the prototype once left out.
- **`node tools/fixes.cjs`** checks each fix from the 31 December reviews.
- **Lists turn into grids under 36 rem.** Chromium keeps their table meaning for screen readers. Check this in the real window, above all in WebKitGTK.

## 19. Unresolved

See [open decisions](docs/07-open-decisions.md). The main ones are offered pay, the Fit words, shortcuts and the mark.
