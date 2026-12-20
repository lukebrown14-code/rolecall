# Desktop parity, part 2: Stats, Profile, Settings, Live refresh, Keys, Empty states

Task R5 of `phase-1-mcp-and-desktop`. This file **continues `docs/archive/desktop-parity.md`** (R4: the list
screens and Application work, its own PR). It is a separate file so the two reviews do not conflict.
Nothing in the code was changed.

- **Reviewed:** `Rewrite/MCP_Desktop` at `cca482d`, 2026-12-14. Fresh read of the code, `docs/reference/spec.md`,
  the ADRs, `GLOSSARY.md`, `SCHEMA.md` and the approved design.
- **Design authority:** `design/explorations/desktop.md` (named in ADR-0010) **does not exist**. The approved design is
  [`DESIGN.md`](../../DESIGN.md) with `design/` (decisions, capability register, reference screenshots). See fix-up F17.
- **How it was run:** `rolecall serve --no-open` on temp copies of `fixtures/workspace` and of a fresh
  `rolecall init` Workspace, with a throwaway `HOME`. Headless Chromium (Playwright) at 1440x900, 1280x800,
  800x640 and 640x400, light and dark. The TUI ran in tmux at 150x45 and 120x36 on separate copies. No real
  Workspace was touched. Writes were tried only on the copies.

## Result

| Area | Ported | Intentionally different | Missing | Items |
|---|---:|---:|---:|---:|
| Stats screen | 11 | 7 | 1 | 19 |
| Profile screen | 9 | 5 | 4 | 18 |
| Settings screen | 16 | 6 | 4 | 26 |
| Live refresh | 5 | 1 | 0 | 6 |
| Keys (global) | 3 | 16 | 0 | 19 |
| Empty states | 5 | 2 | 2 | 9 |
| **Total** | **49** | **36** | **12** | **97** |

Plus **9 defects** that are not a missing TUI feature (section 8). Fix-ups are ranked in section 10.

**Bottom line:** the three screens work and are safe to write with (revision checks, byte-exact edits, named
Undo, errors that name a path and a line). The gaps are in the no-Harness start: an empty Profile section
cannot be edited, the first-run Contact form never opens, and empty states are blank. Tracking columns still
do not line up.

## Owner decisions used as the source for "different"

| Id | Decision | Where it is recorded |
|---|---|---|
| D1 | The terminal app is dropped after desktop sign-off. Terminal-only features (glyphs, mouse mode, key legends) do not come across. | R5 brief; ADR-0010 (the Lite TUI is the earlier plan) |
| D2 | No custom keyboard shortcuts and no command palette. Only ordinary Tab, Enter, Space, Escape, plus a Help page under Settings. | `design/DECISIONS.md` (Calendar and shortcuts), `DESIGN.md` (Interaction), `design/COVERAGE.md` (Help and commands) |
| D3 | Stats differs from the design on Closure, By Track columns, Now and the Add button. | PR #332 ("Departures from the design") |
| D4 | Appearance (theme, text size, compact rows) is saved in `config.toml` as `theme`, `text_size`, `compact_rows`. | R5 brief; `internal/web/settings_rest.go` |
| D5 | AI clients call Rolecall over MCP, never the reverse. No Harness setup, generation or handoff controls on the desktop. | ADR-0011; `design/COVERAGE.md` (Generation and assistance: excluded) |
| D6 | The desktop is Go `html/template` plus htmx, loopback only, no inline script or style. | ADR-0012; `internal/web/README.md` |

## 1. Stats screen

Spec: `docs/reference/spec.md` "Stats screen (`4`)". Page: `internal/web/stats.go`, `templates/stats.html`.

| # | TUI feature | Status | Notes |
|---|---|---|---|
| S1 | Now: counts as a statement, each with its screen (follow-ups, next steps within 7 days, closing within 7 days) | Ported | Same `schedule.NowFor` as `rolecall now`. Each phrase links to its screen. |
| S2 | Now hidden when nothing is due | Different | Shows "Nothing wants doing today." Source: D3 (#332). Also adds one row per item, which the spec says Stats does not (a "statement rather than a row to select"). |
| S3 | Funnel: ever reached, Lead to Offer, one bar per Status | Ported | Segmented strip scaled to the busiest rung, count as text. Glyph per Status dropped (D1). |
| S4 | Caption: ever reached; where they are now | Ported | Each rung also says "N now". A rung is never below its "now". |
| S5 | Funnel notes: `29% of Applied`, `1 from Leads · 2 started at Draft`, `11 never a Draft`, and "Any Status can be a start" | **Missing** | Not drawn. `reporting.FunnelStep` already holds `Through`, `Skipped`, `Conversion`. DESIGN and the capability register ask for skipped starts "as counts when known". TUI at 150 cols shows them; the desktop shows only the bare counts, so Applied 11 above Draft 2 reads oddly. |
| S6 | `Closed 4: Rejected 2 · Withdrawn 2`, `Dismissed 3, let go before applying` under the funnel | Different | Moved to a Closure section after Now. Source: D3. Dismissed is still never counted as Closed. |
| S7 | `Dropped off` by close reason, most first | Ported | In Closure. Adds "No close reason recorded." when none, which the TUI leaves out. |
| S8 | Response rate: reached Interviewing or Offer ÷ ever Applied, minus too new; "4 of 11"; too-new line | Ported | 36%, "4 of 11 eligible", "0 too recent · 14 day window". Matches the TUI on the fixture. |
| S9 | Applied per week: 12 Monday weeks, empty week on the baseline, this week, busiest, average, end dates | Ported | All 12 dates shown. "Peak" replaces "max". Bar heights are 8 steps (a class, because the CSP allows no inline style), not proportional to 80px. The fixture's Applied dates are all older than 12 weeks, so non-zero weeks were checked only through `stats_test.go`, not by eye. |
| S10 | Sparkline beside Stats in the tab bar | Different | Dropped. The approved header carries only the Today count (D1, DESIGN "Secondary details"). |
| S11 | By Track: Applied, Counted, Responses, Rate; busiest first; idle Tracks line; hidden on one Track; definitions line | Ported | Same column names as the TUI. The design says Sent and Eligible. Source: D3. |
| S12 | Insights: gaps `fit.md` names most, with unlock counts | Ported | Top 8, same `store.CommonGaps`. |
| S13 | `Not counted` line for unreadable Applications | Ported | "Not counted: 1 unreadable Application, listed as Can't read." |
| S14 | `t` / `T` Track filter: All, `workspace.json` Tracks, then others, options add up to All | Different | A select, kept in the URL (`?track=`). An unknown Track falls back to All. The TUI chips show a count per Track ("SWE 13"); the select does not. Source: D2. |
| S15 | `a` adds a Lead from Stats | Different | A "＋ Add" button opens the Add dialog. Source: D2, D3. The empty-state button is dark (`button-solid`); the design's empty Stats uses the blue primary button. Not recorded in #332 (defect W9). |
| S16 | `j`/`k`, `pgup`/`pgdn` scroll | Different | The page scrolls natively (D2). |
| S17 | Live: figures follow Application changes | Ported | Checked: `rolecall move` on the copy changed the Lead and Draft rungs within about 2 s, with no page load. |
| S18 | One counting rule (effective log, undo pairs, implied statuses) shared with the TUI | Ported | Both call `internal/reporting`. |
| S19 | Fits 80x24 without scrolling | Different | Not applicable to a window. No horizontal overflow at 640x400 to 1440x900, light or dark. |

Empty Stats is in section 6.

## 2. Profile screen

Spec: "Profile screen". Page: `internal/web/profile.go`, `templates/profile.html`.

| # | TUI feature | Status | Notes |
|---|---|---|---|
| P1 | Section list from the `##` headings, document order | Ported | Contact always first. |
| P2 | Short names `Key Skills`, `Never claim`; pane keeps the heading as written | Ported | The design says "Key skills" and "Evidence limits". Spec wins; see design table. |
| P3 | Other Profile files after a divider | Ported | `PROFILE FILES`: projects, writing-preferences, phrasing-bank. The design puts them in the right rail. |
| P4 | Selected section as Markdown; a bold-label line keeps its own line | Ported | `Dates:` and `Canonical title:` stay on separate lines. |
| P5 | Counts beside sections (entries, rows, bullets, items) | Ported | Number only. The unit word (entries, rows) is missing from the page and from the accessible name (W7). |
| P6 | Contact `✓`, or `○` with the reason when Name or Email is missing | Ported | `○` with hidden "Missing Name, Email", plus an in-pane warning that builds will fail. |
| P7 | `c`: Contact form; saving writes only the Contact table | Ported | Checked: Name and Email required; only two lines of `master-profile.md` changed; Undo restored the file byte for byte. |
| P8 | `e`: edit the current file in `$EDITOR` | Different | A `##` section is edited in a dialog (design: "edit one Markdown section"), written with a revision check. |
| P9 | `e`: edit the other Profile files, or open them in the Editor | Different | The Desktop app edits `projects.md`, `writing-preferences.md` and `phrasing-bank.md` in a dialog (Edit, or Create when the file is missing), as whole files, with a revision check, one kept copy in `profile/.previous/` and Undo. It does not open an external Editor. `SCHEMA.md` ("Who may change what") records the write. |
| P10 | An empty or comment-only section reads `Nothing here yet`; how-to for each expected section | **Missing** | Checked on a fresh `rolecall init` Workspace: a section holding only the starter `<!-- -->` comment draws an empty `<div class="prose">` and no hint. The cause is that `prose()` returns non-empty HTML, so the `.Empty` text never shows. |
| P11 | A Contact with no fields shows `No Contact details yet`, never an empty Field/Value table | **Missing** | The starter file's empty Contact table is drawn as headers with no rows. |
| P12 | A Profile with only a Contact lists each expected section with how to fill it | **Missing** | Checked with a Contact-only file: the directory shows Contact and nothing else. The Owner cannot add a section from the desktop. |
| P13 | No `master-profile.md`: `No Profile yet`, instruction, `c fill in your Contact` | Different | The message names the AI client and the MCP guide instead of the Harness (D5). |
| P14 | ...the Contact action on that screen | **Missing** | The missing-file state offers only the docs link. There is no way to start a Profile from the desktop. |
| P15 | Below 80 columns the list hides | Different | The directory wraps above the content (DESIGN, 57rem). No overflow at 640x400. |
| P16 | Focus brackets, `tab` between panes, `j`/`k`, `g`/`G` | Different | Native Tab order and links (D2). |
| P17 | Refresh on entering, after the Editor closes, and on `r`; `profile/` not watched | Ported | A "Refresh" button re-reads. The page says it does not update by itself. |
| P18 | The Contact table is a file contract | Ported | Edits keep every other byte. A changed file is refused with the draft kept (`TestProfileEditRefusesAChangedFileAndKeepsTheDraft`); a symlink is refused. |

Desktop-only (not counted): general CV attach, replace, remove, read and download (refuses empty and
unsupported files, stored in `cv/attached/`); CVs with a PDF mark in the directory; an Edit button per section.

## 3. Settings screen

Spec: "Settings screen". Pages: `internal/web/settings*.go`, `templates/settings*.html`.

| # | TUI feature | Status | Notes |
|---|---|---|---|
| T1 | Groups: Search, Rules, Sources, Documents, Tracking, This machine | Ported | A directory beside the rows. Adds Appearance (D4) and Help (D2). |
| T2 | About pane per focused setting: one sentence, an example, the file | Different | One note per group in the rail (the design's choice). Per-row examples live only in dialog placeholders. |
| T3 | Search: Places, Remote rule, read-only Blockers | Ported | |
| T4 | Rules: posting age, expiry warning, caps, ambiguous labels, contract length, sponsorship, visa cap | Ported | Each row shows its origin and unit. The TUI's `VISA` sub-heading is not drawn. |
| T5 | Sources: row, form, save keeps other keys, `o` on/off, `c` check, add, remove | Ported | Checked: saving a disabled Source kept `enabled:false` and its `notes` key; Turn on offered Undo. The network Check was not run. |
| T6 | Documents: four gates with defaults and units | Ported | |
| T7 | Tracking: add, rename (asks first, no undo), remove an unused Track | Ported | Rename shows "13 Applications change their Track in meta.yml... This cannot be undone." A case twin is refused. |
| T8 | `J`/`K` reorder | Different | "Move up" only (design). Moving a Track down means moving the next one up. |
| T9 | Track row count: `14 applications · 9 active · 2 closed · 2 dismissed · 1 unreadable` | **Missing** | Total only ("14 applications"). The rename dialog then says 13, which the page cannot explain. Listed in the capability register as "specified". |
| T10 | Remove a Track in use: a pop-up naming the first three and a way to open them (`f`) | **Missing** | A one-line message, "SWE is used by 14 Applications; move them to another Track first." The design has a "Track in use" dialog with a View applications button. |
| T11 | A Track Applications use but `workspace.json` lacks: `not listed`, Enter adds it | Ported | "Add to Tracks". |
| T12 | Follow-up days: 1 to 90, default 14, clamp warning | Ported | |
| T13 | Workspace path shown, never editable | Ported | "fixed this session". |
| T14 | Editor: the command in effect with its source, and `⚠ not found on PATH` | **Missing** | With nothing set the row reads "not set / default", although the effective Editor is `$VISUAL`, `$EDITOR` or `vi` (TUI: "vi default"). No PATH check for Editor, Harness or Plugin. |
| T15 | Downloads | Ported | |
| T16 | Harness and Plugin rows | Different | Kept from the TUI, but the approved design lists no Harness controls (D5). Needs an Owner call. |
| T17 | `ASCII glyphs`, `Inherit colours` rows | Different | Terminal only; dropped (D1). |
| T18 | One save model; says what and where (`Saved Editor: nano · config.toml`) | Ported | Checked: "Saved Editor: nano". |
| T19 | `u` puts the last Settings change back, named | Ported | More shows "Undo last change · Theme back to System". One shared Undo slot with moves and Profile edits. |
| T20 | `e` opens `workspace.json` / `config.toml` in the Editor, also to fix a broken one | **Missing** | The error states show path and line but offer only Rescan. No Open in editor. |
| T21 | Broken `config.toml`: old values stay, path, line and reason shown, writes refused | Ported | Checked: "Settings could not reload ... config.toml · line 2". Search and Stats still worked on defaults. |
| T22 | Broken `workspace.json`: path and parse error, nothing written, app still starts | Ported | Checked. |
| T23 | Refresh on entering, `r`, after the Editor | Ported | Files are re-read on each request. Rescan button. |
| T24 | `,` opens Settings from anywhere; Esc returns to the same screen state | Different | More, then Settings; the browser Back button returns (state is in the URL). |
| T25 | Inline field, `ctrl+u`, `Discard changes? y/n` on `ctrl+c` | Different | A dialog with Save; the discard question is in the dialog (DESIGN "Selection and editing"). |
| T26 | Appearance: theme, text size, `z` compact rows, saved in `config.toml` | Ported | Checked: Dark wrote `theme = "dark"`, the root class changed, and Undo was named. `compact_rows` is shared with the TUI. |

## 4. Live refresh

Spec: "Live refresh". Code: `internal/web/events.go`, `static/events.js`, `internal/watch`.

| # | TUI feature | Status | Notes |
|---|---|---|---|
| L1 | Watch `jobs/` and each Track and Application folder; add watches for new folders | Ported | Same `internal/watch` Watcher. |
| L2 | Debounce about 200 ms | Ported | `watchWindow = 200ms`. |
| L3 | Rescan only the affected folders | Ported | `changed` events name Application ids; Stats re-fetched itself (S17). |
| L4 | `r` rescans everything, on every screen | Different | A Rescan or Refresh button on Settings and Profile, and in error states. No key and no button on the list screens (D2). A full refresh also goes out on every reconnect. |
| L5 | `profile/` is not watched | Ported | Same, and the Profile page says so. |
| L6 | Settings re-read on entering and on `r` | Ported | `config.toml` is read afresh on each page, so Follow-up days take effect without a restart. |

R4 covers the open record and list refresh. Desktop-only: a swap is skipped while typed text or a draft
is in the target; the stream closes in a hidden tab and a full refresh is sent on return.

## 5. Keys (global)

D2 applies to nearly every row. **Checked:** pressing `1 2 4 5 6 , ? r u q Ctrl-K Space` on Today
does nothing, so no custom shortcut has crept in. `shell.js` binds only Escape in a dialog and
Arrows, Home and End in More. List-only keys (`x * V l d w c o n m e v s /` and Backspace) are R4's.

| # | TUI key | Status | Desktop home |
|---|---|---|---|
| K1 | `1` to `6` switch screen | Different | Masthead: Today, Leads, Drafts, Pipeline, Search all, More (Stats, Profile, Settings). |
| K2 | `←` `→` views, tabs, groups | Different | Links, selects and tab buttons. |
| K3 | `Tab` / `Shift-Tab` between panes | Different | Native tab order. |
| K4 | `↑↓`, `j` `k`, `g` `G` | Different | Native scroll; More uses Arrows, Home, End. |
| K5 | `a` Add (table screens, Stats) | Different | Add buttons. |
| K6 | `u` undo | Ported | "Undo last change" under More, and Undo in the message. |
| K7 | `t` / `T` Track filter | Different | A Track select. |
| K8 | `z` compact rows | Ported | Appearance, List density. |
| K9 | `/` filter; `Esc` clears it on Stats and Profile | Different | No filter on those screens; Search all is in the masthead. |
| K10 | `r` rescan | Different | See L4. |
| K11 | `,` open Settings | Different | More, then Settings. |
| K12 | `h` connect a Harness | Different | D5: the first-run summary gives the `claude mcp add` line. |
| K13 | `?` help for where you are | Different | Settings, then Help: words and glyphs, no keys because there are none (D2). |
| K14 | `space`, `:`, `Ctrl-K` command finder | Different | Rejected by the design (D2). |
| K15 | `q`, `Ctrl-C` quit; `Ctrl-C` over typed text asks first | Different | No Quit control; the server runs until Ctrl+C in its terminal. A dialog with typed text asks before closing, but closing the tab does not (W8). |
| K16 | Key line shows only valid keys; a key that does not apply says why | Different | No key line (D2). |
| K17 | One keymap behind key line, help and finder | Different | Not applicable (D1, D2). |
| K18 | `f`, `p` dimmed `(needs a Harness)` | Different | No Harness actions (D5). |
| K19 | Mouse: click a tab, row; wheel; click `×` on the search chip | Ported | Native pointer. |

## 6. Empty states

Spec: "First run" and "Search" in the v0.7 notes, plus each screen's empty text. Page: `internal/web/empty.go`.

| # | TUI feature | Status | Notes |
|---|---|---|---|
| E1 | The app opens on the Contact form while Name or Email is missing; Esc skips it until the next launch | **Missing** | Checked on a fresh Workspace: Today opens with no dialog, and no reminder shows outside the Profile screen. `DESIGN.md` ("Launch") and the approved first-run screenshot both want it. |
| E2 | Welcome in place of empty panes, `add your first Lead` | Ported | "No applications yet / Add your first role to get started / Add a lead". |
| E3 | "Set up" checklist of steps not done (Editor, Harness, Profile), ticked when done | Different | A "Set up Rolecall" disclosure listing missing dependencies from `doctor` (typst, pandoc, Plugin, Harness, MCP) and the `claude mcp add` line. No ticks. D5. |
| E4 | The Profile step: fill in your Contact, then write the rest | **Missing** | No step and no "Open Profile" action (the approved empty state has one). |
| E5 | Search and sort not offered while empty | Different | Filter, Track and Sort stay visible, as in the approved empty-state screenshot. |
| E6 | Stats: `No Applications yet · a to add a Lead` | Ported | "No Applications yet" and a "＋ Add a Lead" button; also for one Track with nothing in it. |
| E7 | An empty view says why; `enter go to Applied`; Clear filters; Search all | Ported | "N in Applied" links, Clear filters, Search all applications. |
| E8 | An unreadable Application: Can't read, path and line, left out of counts | Ported | Stats counts it separately; test `TestUnreadableRecordShowsPathAndLineOnly`. |
| E9 | No Workspace: one line naming the config path | Ported | `rolecall serve` prints the same message and exits. |

Not in the TUI spec but unhelpful: with no Sources or no Tracks the Settings group shows only its Add button and no sentence.

## 7. Comparison with the approved design

Reference: `DESIGN.md`, `design/approved/screenshots/*`, `design/DECISIONS.md`, `design/COVERAGE.md`.

| Screen | Matches | Differs | Source of the difference |
|---|---|---|---|
| Stats | Two-column grid, Now across, Closure and Insights below; 1.4rem strips; Monday weeks with dates; By Track hidden on one Track; counts as text; yellow current state; no overflow at 640x400 | Closure lists counts by reason, not reasons by employer. By Track uses Applied/Counted, not Sent/Eligible. Now is the spec's statement, not status counts. Closed and Dismissed moved out of the funnel. Bars are 8 steps. Empty-state button is dark. Funnel notes missing (S5). | D3 for the first four; S5 and W9 are not recorded |
| Profile | 12rem directory, flexible fact sheet, rail with the general CV; Contact first; one section at a time; Edit per section | Contact is the file's own table, not Name/Value lines with "Not set". Profile files are in the directory, not the rail. Names "Key Skills" and "Never claim" where the design says "Key skills" and "Evidence limits". No "Read a local .md file". No top banner "Complete Contact" (in-pane warning instead). First-run modal missing (E1). | Spec wins on names and counts; the rest is unrecorded |
| Settings | Same directory grid; seven design groups plus Help; row = label, value with unit, origin, local action; rail per group; Rename / Move up / Remove; Sources Edit / Turn off / Check; confirm before a rename | Appearance rows open an Edit dialog (design: switch buttons). Harness and Plugin rows (T16). "Track in use" dialog missing (T10). Rescan sits in the header, not under "Workspace tools". Tracking value columns do not line up (W3). | W3 and T10 are unrecorded |
| First run and empty | Wording "No applications yet / Add a lead" | No launch Contact form, no Open Profile (E1, E4) | unrecorded |

**Tracking columns (Owner asked):** *not fixed.* In the Tracking group the value column starts at about x=574, 540, 591
and 621 on four rows at 1440x900. `.fact` is a three-column grid per row (`app.css:1012`,
`minmax(0,1fr) minmax(0,1.25fr) auto`). The last column is `auto`, so each row sizes it to its own buttons
(Rename and Remove, or Rename, Move up and Remove, or one link), and the value column slides with it.

## 8. Defects (not a missing TUI feature)

| # | Defect | Where |
|---|---|---|
| W1 | Edit on an empty or comment-only section opens a form with **no textarea**, only Save. Checked on a fresh Workspace. The Owner cannot write a first section. | `templates/profile.html` (`{{- if .Text}}` around the field) |
| W2 | Every Profile selection ends "master-profile.md · Local preview": prototype wording, not true in the real app. | `profile.go` (`Origin`) |
| W3 | Tracking and other `.fact` rows: value columns do not line up. | `static/app.css:1012` |
| W4 | "Drop a file here" on the general CV does nothing: `detail.js` (the drop handler) is not loaded on Profile, and a `dragover` is not cancelled, so a dropped file would replace the page. DESIGN: "Picker and drop are equivalent". | `templates/profile.html`, `static/screens/detail.js` |
| W5 | Saving a Source that has no `access` key writes `access: unknown` (the form's default). Small, but it adds a key the Owner never set. | `settings_sources.go` |
| W6 | Stale text: `settings.go:16` and `templates/settings.html:3` say four groups "keep the honest placeholder until W13b"; they are built. ADR-0010 names the missing `design/explorations/desktop.md`. | as stated |
| W7 | Directory counts have no unit word, on screen or in the accessible name. | `templates/profile.html` |
| W8 | Closing the tab with an unsaved dialog draws no warning (no `beforeunload`). DESIGN allows only the browser's generic one, so this is a gap, not a breach. | `static/shell.js` |
| W9 | Empty Stats "Add a Lead" is `button-solid`; the design's is primary blue. | `templates/stats.html` |

## 9. Security and data safety

- **Held:** loopback only (`127.0.0.1`); no cookie gives 401; a wrong `Host` gives 403; a POST from another Origin, or
  with no page token, gives 403. Errors name a path and a line, never file contents. No script or style is inline,
  and the console stayed clean on every page at every size.
- **Profile writes are safe:** a revision check refuses a file changed since the form opened and keeps the draft; a
  symlink is refused; Contact and section saves left every other byte alone; Undo restored the file byte for byte.
- **CV attach** refused an empty file and an `.exe`, and stored the accepted file under `cv/attached/`.
- **Concern (low):** Settings can set `editor`, `harness` and `plugin` in `config.toml`, and "Open in editor"
  then runs the Editor command. That is command execution reachable from a page. It is behind the page token and
  the secret link, so the trust boundary is the Owner's own session. Removing the Harness and Plugin rows (T16, F8)
  would shrink it.
- **Concern (low):** a Track rename rewrites every `meta.yml` and cannot be undone. It is gated by a count and an
  explicit confirm, which is right; the count it shows (13) differs from the row (14) until T9 is built.
- **Concern (low):** removing an unused Track happens at once with no question. It is undoable, so acceptable.
- A third `rolecall` listener was open on this machine during the run. It was not started by this review.

## 10. Fix-ups, ranked

Each is one task. "Done when" always includes a test that fails without the change.

| Rank | Title | Files | Done when |
|---|---|---|---|
| F1 | Let an empty Profile section be edited (W1) | `internal/web/templates/profile.html`, `internal/web/tests/profile_test.go` | Edit on an empty or comment-only section shows the Markdown textarea; saving writes only that section; Undo restores the file. |
| F2 | Open the Contact form on launch while Name or Email is missing (E1, E4) | `internal/web/lists.go` or `layout.go`, `static/shell.js`, `internal/web/tests/empty_test.go` | A Workspace with no Name or Email opens Today with the Contact dialog; Cancel skips it until the next launch and leaves a reminder; the empty state offers Open Profile. |
| F3 | Fill in the Profile's empty states (P10, P11, P12, W2) | `internal/web/profile.go`, `templates/profile.html`, `profile_test.go` | A comment-only section says "Nothing here yet"; an empty Contact says "No Contact details yet"; a Contact-only file lists the expected sections with how to fill each; the origin line shows the file path with no "Local preview". |
| F4 | Make Tracking and Settings columns line up (W3) | `internal/web/static/app.css` (`.fact`), a CSS test | Value and action columns start at the same x on every row of a group at 1440, 1280 and 800 wide, and at 120% text. |
| F5 | Draw the funnel notes (S5) | `internal/web/stats.go`, `templates/stats.html`, `tests/stats_test.go` | Each rung shows its share of the previous rung, or how its Applications arrived (`2 started at Draft`), from `FunnelStep`; never `0% of`; text equals the TUI's on the fixture. |
| F6 | Open Profile files, `config.toml` and `workspace.json` in the Editor (P9, T20) | `internal/web/external.go`, `profile.go`, `settings.go`, `tests/external_test.go` | Profile files and the two config files have an Open in editor button, also in the broken-file error state; the start goes through `internal/process`. |
| F7 | Show the Editor in effect and warn when it is not on PATH (T14) | `internal/web/settings_rest.go`, `settings_rest_test.go` | With nothing set the row shows `$VISUAL`, `$EDITOR` or `vi` and its source; a command not on PATH adds a warning and never blocks a save. |
| F8 | Decide the Harness and Plugin rows (T16) | `settings_rest.go`, `docs/adr/0011-*` or `DESIGN.md` | The Owner decides: remove the rows, or record them in `design/DECISIONS.md` as kept. |
| F9 | Show each Track's breakdown and a Track-in-use dialog (T9, T10) | `settings_rest.go`, `templates/settings.html`, `settings_rest_test.go` | The row reads `14 applications · 9 active · 2 closed · 2 dismissed · 1 unreadable`; Remove on a used Track names the first three and links to the list filtered to that Track. |
| F10 | Make the Profile drop zone work or stop promising it (W4) | `templates/profile.html`, `static/screens/detail.js` | Dropping one file on General CV attaches it by the same checks as the picker; a drop elsewhere does not replace the page. |
| F11 | Let the Owner start a Profile from the desktop (P14) | `profile.go`, `templates/profile.html` | With no `master-profile.md` the state offers a Contact form that creates it with the starter headings. |
| F12 | Say something in empty Settings groups (E-note) | `settings.go`, `templates/settings.html` | A group with no Sources or no Tracks shows one sentence with the example and the Add button. |
| F13 | Warn before closing a tab with an unsaved dialog (W8) | `static/shell.js` | `beforeunload` asks only while a dialog holds a draft. |
| F14 | Name the unit in Profile counts (W7) | `templates/profile.html`, `profile.go` | Accessible name reads "Experience, 2 entries". |
| F15 | Stop adding `access: unknown` on a Source save (W5) | `settings_sources.go`, test | A Source saved with no `access` still has none. |
| F16 | Clear stale text and fix the Stats empty button (W6, W9) | `settings.go`, `templates/settings.html`, `templates/stats.html` | The W13b comments are gone; the empty Stats button matches the design. |
| F17 | Point ADR-0010 at the real design file (W6) | `docs/adr/0010-desktop-app-and-lite-tui.md` | It names `DESIGN.md` and `design/`, or `design/explorations/desktop.md` exists as a pointer. |

## 11. Not covered

- Non-zero weekly bars on real data (fixture dates are older than 12 weeks): only `stats_test.go`.
- Source Check against the network, the Editor launch itself, the 120% text size and forced colours: not run here.
- Screen readers, voice control and a native host: need manual checks on the Owner's machine (DESIGN, "State and accessibility contract").
- R4's areas: lists, Add, Edit, Move, bulk, detail tabs, attached files and keys that act on a row.
