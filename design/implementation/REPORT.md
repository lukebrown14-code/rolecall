# Desktop work lists · 19 December 2026

The final version pairs B’s record with the original queue styling after the owner reviewed the compact queue. See the [desktop specification](../../DESIGN.md), [decisions](../DECISIONS.md) and [implementation plan](../IMPLEMENTATION.md). The implementation uses the existing Go, HTMX and CSS stack. It adds no dependency, workspace field or migration.

## What changed

| Area | Result | Implementation |
| --- | --- | --- |
| Work lists | The queue retains its original width and typography. The updated filters, selection and keyboard behaviour remain in place. The compact preference still tightens rows. | [Shared CSS](../../internal/desktop/screens/static/app.css), [list CSS](../../internal/desktop/screens/static/screens/lists.css), [rows](../../internal/desktop/screens/list_labels.go) |
| Today | Upcoming events and ready packets remain visible. More from Today groups quiet sections. A ready packet can open in place, even when the same application has an expired deadline. Its plain link still opens the files. | [Selection](../../internal/desktop/screens/list_rows.go), [dashboard](../../internal/desktop/screens/today_dashboard.go), [dashboard template](../../internal/desktop/screens/templates/lists/today-dashboard.html) |
| Record | The employer has its own line. The date, contact, context and action stay together above every tab. The files column follows reading on smaller screens. Pipeline keeps its table and board layouts. | [Record](../../internal/desktop/screens/templates/application.html), [timing](../../internal/desktop/screens/application.go), [detail](../../internal/desktop/screens/templates/application/detail.html) |
| Recovery | Clear filters resets the query, view, Track and sort. Enter focuses the task. Saving blocks duplicate input. A failure stays near retry. Success focuses the named Undo. Undo returns to the restored Today record when it matches the view. | [List interactions](../../internal/desktop/screens/static/screens/lists.js), [shell](../../internal/desktop/screens/static/shell.js), [follow-up](../../internal/desktop/screens/application_move.go), [Undo](../../internal/desktop/screens/undo.go) |

## Differences from the sample

- Preserve the live agenda, date pencil, past steps and dated facts. These can add a line to the strip. Real file, people and handoff controls remain available.
- Keep working files expanded unless all displayed slots have verified matching attachments. The store compares attachment names and bytes. An equal PDF filename alone cannot establish that the content is unchanged. Show the saved timestamp only when present.
- Apply the existing built-document rule to Ready and the existing file coverage rule to “I’ve applied”. Recording a follow-up or submission sends nothing externally.
- Keep actual filter counts, other matching views and Search all available for recovery. Keep the original prototype and screenshots as the earlier design record.

## Verification

Used Design Implementation and Writing Clearly and Concisely. One implementation lead integrated the approved work from the earlier three-agent exploration. Tests used disposable copies of the fictional example workspace.

- The baseline web suite passed. The new task placement test failed before the strip existed. Regression coverage includes placement across tabs, attachments versus built documents, missing files, matching working copies, scheduled events, packet selection and Undo.
- Passed the native Linux and nogui builds, `scripts/check-go.sh` with golangci-lint v2.15.0, `go test -race ./...`, the personal-data guard and `git diff --check`.
- [Playwright smoke check](../app.cjs) passed nine screens in both light and dark Chromium at 1280 × 800. It opens a real Today row by keyboard. The earlier fixture-specific address could silently show the default record.
- Additional Chromium checks covered a held Enter key, an intercepted HTTP 503, retry, one advance, Undo, disclosure state across tabs, filter recovery, agenda and edit dialogs, bulk selection, the Lead review action, long unbroken text, 120% text, reduced motion and pane switching. Checked widths from 480px to 1440px. Hovered primary actions use dark ink on yellow in both themes.
- Inspected the native GTK4 and WebKitGTK 6.0 window in an isolated Wayland session at 1280 × 800 and 800 × 640. Enter on Tidewater Analytics moved focus to Record follow-up in the native window. The separate Playwright WebKit executable required unavailable ICU 74 and libxml2 libraries. No screen reader or macOS verification was performed.

The local comparison includes before, approved and live captures where equivalent views exist. The PNGs and self-contained comparison stay outside the repository with the original exploration evidence.

## Seven priority fixes · 19 December 2026

The first review identified seven P1 issues. Design Implementation used two independent implementation agents for batch moves and Profile. The lead implemented the other five findings and integrated the work on main at `b0f1944`. The local [regression checks](../review.cjs) use a fresh disposable copy of the example workspace. They write one follow-up and undo it.

- **F01 and F07**. List refreshes for a previous address can no longer replace the current employer. Undo uses the normal list update path. Review moves focus to the selected JD tab.
- **F02**. The Pipeline table keeps a sticky employer column and a keyboard-scrollable region. Full table and Show record switch between comparison and split reading. Short windows collapse secondary filters, giving the rows 179 px at 640 × 400, up from 73 px.
- **F03 and F04**. The batch picker starts blank. The Applied preview explains manual submission and counts eligible applications. Profile marks the displayed destination, including all five managed views. Updating the general CV refreshes the attachment rail without replacing the selected view.
- **F05 and F06**. Backup, restore and event forms use the shared field boundaries, focus treatment and named groups.
- **Checks**. Both builds, the complete race-enabled Go suite, Go formatting, vet, lint, the structural personal-data check and Chromium checks passed after integration. Chromium covered nine screens in both themes, 390–1440 px, keyboard use, larger text, simulated failure, a delayed response after Undo and mixed batch eligibility. Inspected the native Linux Pipeline on an isolated Wayland display at 1280 × 800 and 800 × 640. The separate Playwright WebKit runner lacked system libraries.

The comparison file `priority-fixes.html` contains the original and implemented screens. It stays with the review artifacts outside the source tree.

## Follow-up review and polish · 19 December 2026

Three independent Design Review agents assessed the same 104 Chromium captures, 25 component groups and ten journeys after the first seven fixes. They scored UI and UX separately. The component means were 7.8 and 7.5 out of ten. Both journey means were 7.8. These are the scores before the changes below. The final build received functional checks and visual comparison without another scoring round.

Design Implementation kept the typography, colour tokens, compact queue and task strip. After submitting their reviews, the three agents worked on separate areas covering records, Profile and supporting screens, and Settings. A server restart interrupted their final checks. The lead verified the surviving edits, completed the integration and ran the checks again.

### Findings addressed

The IDs below come from the follow-up review. They are separate from the seven earlier IDs.

| Findings | Changes | Evidence |
| --- | --- | --- |
| F01, F11 | Board starts on the first card unless the user chose a record. Both layouts support full width, scroll buttons and keyboard scrolling. | Board, rightmost columns, layout switch and explicit links |
| F02, F07, F28 | The masthead fits narrow windows. Returning to the list focuses the current row. Hide queue and Show queue describe the next action. | 320–1440 px masthead checks, narrow keyboard journey and tab swaps |
| F03, F13, F17 | Missing documents link to Attach. Past interviews and agenda buttons are labelled. Submission confirmation lists actual filenames and origins. | Bluegum, Tidewater and Corella, plus file and move tests |
| F04, F05 | Long forms have a scrollable body, one date refusal and a visible footer. A cross-screen save focuses a lasting link to the new lead. | Invalid and corrected dates at desktop and 390 px with larger text |
| F06, F08, F26 | Keyboard focus follows batch mode and pending requests. Blue check marks and a gutter distinguish the batch from the current record. | Select, Cancel, delayed duplicate activation, retry, stale refresh and Undo |
| F09, F10, F12, F27, F29 | Filter recovery respects an explicit selection. Results update a polite status. Today names its scope and distinguishes ready files from deadlines. Empty groups and repeated local salary estimates are omitted. | Corella Activity, Acacia, clear, ready packet and currency conversion checks |
| F14–F16 | Current Fit precedes earlier assessments. Reading shortcuts focus the selected tab. Fresh notes have a normal empty state. | Fit, Activity, new Lead and record tests |
| F18–F21, F30 | Dates fit the weekly chart. Optional setup starts closed. Profile has a compact directory, named editing focus and bounded previews with full source. Help explains file counts and keyboard recovery. | Narrow Stats, first use, Profile versions, Help and editing checks |
| F22–F25 | Theme opens on its field. Discard isolates the decision. Preferences show current values and contextual action names. Track actions are grouped. Native folder selection suggests editable paths and requires explicit submission. | Theme, Search, Sources, Tracking, backup and restore tests using a scripted host |

### Checks and limitations

- The complete race-enabled Go suite passed, along with formatting, vet, golangci-lint v2.15.0, the personal-data guard and the whitespace check. The guard ran its generic and structural checks. No local owner terms were configured.
- Chromium passed the nine-screen smoke test in both themes. The [desktop regression script](../review.cjs) now creates a fictional lead as well as recording and undoing a follow-up. Use a fresh copy of the example workspace for every run.
- All 104 review states were captured again. The comparison uses 17 matched pairs. The Linux GTK and WebKitGTK app ran on an isolated Wayland display. Native inspection covered Pipeline at two widths. The scripted folder chooser tested suggested destinations, cancellation and failure without creating a backup.
- No new dependencies, schema changes or external submissions. The OS folder chooser, screen-reader speech and macOS remain unverified by hand. Playwright’s standalone WebKit build lacked compatible libraries. The Chromium runs used CSS text scaling and emulated preferences.
- The local review dashboard, JSON export, two comparisons and captured evidence stay outside the repository. The review dashboard records conditions before the second pass. The final comparison shows the resulting UI.
