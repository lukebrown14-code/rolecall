# Rolecall desktop, before Daybook

**Replaced on 2 January 2027** by [Daybook](../../DESIGN.md). Screens the redesign has not reached yet still follow this page.

**Approved by the owner · 14 December 2026.** This is the desktop design specification. The [approved prototype](../../design/approved/index.html), [interactive components](../../design/components/index.html), [decisions](../../design/DECISIONS.md) and [handoff](../../design/HANDOFF.md) form the approved design package. Historical specifications under design/explorations are exploration records. The Workspace contract ([SCHEMA.md](../../docs/reference/SCHEMA.md)) remains in force.

**Work list update · 20 December 2026.** The [compact desktop guide](../../design/compact/README.md) supersedes the earlier shell, queue and record examples below. Submitted follows Drafts. The record keeps the next action beside its facts, with full-width tabs above the reading area. Pipeline opens as a full-width comparison. Stats separates historical and current counts. Profile, Settings and Help share a directory and reading sheet.

**Settings update · 29 December 2026.** The [Settings and Profile prototype](../../design/settings/README.md) supersedes the earlier Settings groups, their edit dialogs and the order under More. Settings are changed where they are shown.

## Identity

One job seeker moves between checking a deadline, reading evidence and recording an outcome. Start with the next piece of work. Keep the company prominent, the queue visible and the relevant action near the record. Use the editorial serif for names and sustained reading. Give repeated actions short sans-serif labels. The yellow notch answers “which one?”, cobalt answers “what can I do?” and rules separate unlike tasks. Avoid decorative panels, invented scores, a calendar banner, shortcut hints and agent controls. No outgoing submission action.

[Today at 1440](../../design/approved/screenshots/1440-today.png) · [Today at 1280](../../design/approved/screenshots/1280-today.png) · [Dark](../../design/approved/screenshots/1280-dark.png) · [Larger text](../../design/approved/screenshots/1280-large.png)

## Foundations

[Tokens](../../design/tokens.css) are the machine-readable source of values. [Primitives](../../design/primitives.css) define shared selectors and responsive behaviour. The following values describe that CSS. Both local entries load those same files directly.

| Role and custom property | Light | Dark | Use |
|---|---|---|---|
| Canvas, --paper | #fffefa | #222528 | Reading area, dialogs, menu |
| Queue, --index | #f5f5ee | #17191b | List, code, inactive segments |
| Text, --ink | #252824 | #f3f1e9 | Content and major dividers |
| Secondary, --gray | #646962 | #b1b5b4 | Metadata, placeholders and control edges |
| Rule, --line | #e4e5df | #383c40 | Grouping only. Never the sole control boundary |
| Action, link and focus, --blue | #284acb | #a1b6ff | --action, --link and --focus reference this role |
| Hover, --hover | #e8ecfb | #30394e | Quiet controls and drop zones |
| Error, --red | #aa2911 | #ffa58e | Explain the problem in text |
| Selection, --selection | #ffed9f | #413b28 | Use --on-selection and --selection-muted for the current theme |
| Feedback, --feedback | --ink | --ink | Invert text to --paper. Keep Undo legible |

Use a 3px focus ring inset 2px. Filled primary buttons use paper inset 5px. Selection uses the contrasting foreground for focus. Selected rows also carry a notch and current state. Active navigation uses a raised surface. Reading tabs use a 3px underline. Alerts include a correction, and positive feedback names the outcome. Aim for WCAG 2.2 AA, 4.5:1 for normal text and 3:1 for large text and essential non-text boundaries. The muted rules are decorative.

### Type and rhythm

Use installed Liberation Serif → Georgia → serif, Hanken Grotesk → Liberation Sans → Arial → sans-serif and Liberation Mono → monospace. The app bundles three weights of [Hanken Grotesk](../../plugin/templates/fonts/OFL.txt). Confirm availability, embedding rights and fallback line breaks on each desktop platform before shipping. Set the base to 100% of the user default, normally 16px. Larger text uses 120%. Allow window zoom independently.

| Element | Family and weight | Size / line height | Tracking |
|---|---|---|---|
| Wordmark | Serif 700 | 2rem / 1 | −.045em |
| Company | Serif 400 | Up to 3.5rem / 1.04 in records | −.047em |
| Role | Sans 400 | 1.25rem / 1.2 | −.035em |
| Section | Sans 700 for record groups | 1.1875rem / 1.35 | −.035em |
| Reading | Serif 400 | 1.18rem / 1.37 in records | normal |
| Controls and lists | Sans 400, 600 actions, 700 emphasis | 1rem / 1.35, controls .9375rem, row names 1.125rem | names −.035em |
| Metadata | Sans 400, Mono for numbers | .875rem small, .8rem tabular, .76rem bold status | status .07em |

Keep record prose within 61ch and other Markdown within 66ch. Paragraphs end with .68em space, lists use 1.32em inset. Preserve heading levels, lists, emphasis, quotes, code and tables. Scroll wide tables and code locally. Show entire names in detail. Keep role titles on one line in the queue, with the full title in the record. Let due tasks wrap. Wrap unbroken text, including filenames. Avoid forced truncation of actions and dates.

Use .25, .5, .75, 1, 1.5 and 2rem for recurring spaces. Use fine internal rules. Round selected rows and give the record sheet a subtle shadow. SVGs use 1.28em boxes, 24-unit view boxes and 1.6-unit strokes. Slant meter segments −14°. Reserve absolute positioning for the notch, underline and temporary UI.

## Shell and layout

| Region | Rule |
|---|---|
| Shell | Full window, fixed-height header above flexible main. Desktop header 4.75rem, horizontal padding 2.5vw. Wordmark → five work destinations → Search all → Profile → More. No header date. |
| Queue | Width clamp(23rem, 30.86vw, 26rem). Pipeline uses the full width for both layouts. Fixed filter area and totals around a separately scrolling row list. Only Today has a global count. Use Filter for local scope and Search for global scope. |
| Record | Independently scrolling spread up to 86rem including padding. Desktop padding and gap clamp(1.5rem, 3.05vw, 2.5rem). Status and actions share a line above the full-width company. Files use 20.375rem while side by side, then stack below the content. Lead documents follow the reading area. |
| Compact through 84rem | Reduce gutters. Through 57rem use a 3.65rem header. Through 30rem give work destinations their own line. |
| Stacked | Through 75rem, or 90rem with larger text, place the action below the instruction. Documents and people follow reading. Through 33rem stack the task vertically. Through 57rem, switch between full-height queue and record. The header can scroll. No draggable divider in this reference. |
| Special views | Stats, Profile and Settings use the full content region with an 83rem limit. Focus hides the queue and keeps the current record, field value and selection. |

## Component contracts

Use the [showcase](../../design/components/index.html) to exercise controls and the reference for integrated navigation. Each family has one intended job.

| Family | Anatomy and placement | Behaviour and accessible state |
|---|---|---|
| Navigation | Five equal-height work buttons, separate Search all, Profile and More. More opens a 17rem paper panel under the right edge. | Active navigation uses a raised surface. More contains Settings, Stats, Help, the theme and the last undoable action when present. Enter or Space opens. Arrows, Home and End traverse. Escape dismisses and restores focus. |
| Search and filters | Add beside the queue title where available. Keep the native search field above View, Track and Sort. | Filter current list by company or title. Submitted and global search include people. Focus field on entry. Show Clear filters only for active filters or a changed sort. Restore defaults, the first eligible record and input focus. Back restores the originating view and selection. |
| Queue row | Full-width link, 36px employer mark, company, status or meter, title, task or metadata. Use the same locally generated symbol or monogram across lists and Pipeline. Notch 8px deep at left. | Hover tints, current uses selection and aria-current. Keyboard activation focuses the relevant action. Blank results explain how to recover. |
| Buttons and links | 2.55em primary, solid and outline actions with .5em × .95em padding. Quiet controls 2.2em. Underline text links with 4px offset. | Use an outlined action beside record facts. Add uses ink. Secondary actions use an outline. Hover filled controls to yellow. Press moves 1px unless reduced motion. Disabled controls use native disabled and .52 opacity. Minimum standalone button target 24px. |
| Reading tabs | Overview, Description, Fit, Gaps, Notes, Activity and contextual Interviews. 2.85rem controls between rules. | Use native toggle buttons with pressed state and labelled group. Maintain open disclosures and inline fields when switching. |
| Record facts | Keep date, contact and action together above the reading tabs. Wrap facts in narrow windows. Deadline opens the same-day agenda. | Focus first input, preserve unfinished edits by application, Save or Cancel returns to trigger where available. Explain date parsing before save. Date errors reference the input and restore focus. |
| Attachments | Label, filename, Attach or Replace, Read where supported, Download, Remove. Meter uses 10 × 13px segments, 9px in rows, 2px gaps plus fraction. | Picker and drop are equivalent. Reject empty and unsupported files. An explicit Resume only choice removes the cover requirement. Read-only submitted records carry a date. Collapse identical working copies. |
| Dialog | Native modal, title, Close, body, error region and trailing Cancel and commit. Width 38rem, reader 46rem, capped at 95vw × 92dvh. | Keep keyboard focus inside. Escape cancels. Never preselect appointment handling. Highlight selected status with radio and fill. Scroll long Add and Edit fields between a visible heading and footer. During discard confirmation, make only Keep editing and Discard available. A warning before the Owner loosens protection names the risk, starts focus on Cancel, and commits with Accept the risk. Escape, Cancel and Close leave the page as it was. |
| Feedback | Inverse message 1rem above bottom centre. Action confirmation includes Undo. | Announce via status. After 4.5s retain named Undo under More. Keep Open on Leads available until followed, dismissed or replaced. Return to the same view after Undo. If a record no longer matches, select an available result. |
| Reports | Label and count flank a 1.4rem segmented strip. Equal segments share a denominator. | Counts are the accessible values. Distinguish ever reached from current status. Give response period, numerator, eligible denominator and exclusion window. Omit animation for counts. |

### Interaction and content

- Today selects the first due item on each entry. Order follow-ups first, then dated work through day six. Keep expired unsent deadlines in a collapsed group below active results. Show scheduled events and ready packets directly. More from Today holds quieter sections and Pipeline counts. Store other list context during navigation.
- Submitted includes current sent statuses. Keep Rejected and Withdrawn in a counted Closed disclosure, folded by default. Explicit status filters reveal those records directly.
- Fold Working files only when all required copies match the submission. Compare up to 2 MiB of built PDFs per set on each refresh. Keep larger sets and any missing, changed or unreadable copies expanded.
- Pipeline starts in Table and remembers a Board choice. Show Application, Stage, Fit, Next step and When. Columns adds Track, Interest, Salary, Arrangement, Deadline or Source. Keep the employer pinned when the table scrolls. Open a record from either layout and restore the comparison with Back to Pipeline.
- Recording a follow-up logs an action already taken. Enter on a due row focuses Record follow-up. Block repeat activation while saving and keep errors at the action. Advance once, name the employer, focus Undo and indicate completion of the group. Undo returns to the restored due item when it matches the Today view. A reminder is not an application status.
- Move requires an explicit Keep, Reschedule or Clear choice for any booked appointment. Preserve old and new values in Activity. Keep close reason independent even when the booking survives closure.
- “I’ve applied” and Move to Applied share a confirmation. The owner identifies files actually sent outside Rolecall. Mark missing files and preserve a separate historical copy. Neither action sends anything.
- Prefer ordinary Tab, Shift+Tab, Enter, Space and Escape. Avoid custom global shortcuts. Use descriptive names for icon buttons and preserve visible focus after rerendering. The desktop baseline uses pointer and keyboard. Dragging must always have a button alternative.
- Work list button backgrounds transition over 110ms. Meter hover scales filled segments to 1.22 over 140ms. More rotates its chevron over 140ms. Reduced motion removes interpolation and press displacement. Keep all state changes understandable without motion.

## Secondary workspaces

Use the same masthead, paper and selection semantics on every screen. These views use the full body width, up to --desk-width (83rem), with the same --pad gutters. Place a slim directory beside the main sheet. Separate the explanation or files with a fine rule. At 74rem or less, keep a 10rem directory, move contextual tools below the content and stack the reports. At 57rem or less, the directory wraps above the content.

| Workspace | Structure | Decisions |
|---|---|---|
| [Stats](../../design/approved/screenshots/1440-report.png) | Two sections in a 1 to 1.1 grid. Funnel and response to the left. Twelve weeks and By Track to the right. Now spans the row, followed by closure and insights. | Label counts in text. Use 1.4rem report strips with 3px gaps. Twelve equal weekly columns, 80px peak and a 2px baseline for zero. Week begins Monday. Read each count with its date. Empty denominators show a dash. Do not encode current status as a funnel stage. |
| [Profile](../../design/approved/screenshots/1280-profile.png) | The Settings directory, with groups About you, History, Skills, Writing rules, Other sections, CV, and Setup and evidence. It folds the same way. Contact first. A name says what it lacks: Not written yet, Email missing, PDF is out of date. | Experience, Projects and Education give each job, project or course its own box. Its menus (such as Job details, Job titles and What you did) each open in place, say what they hold while closed, and save on their own with Undo beside them. A closed menu with unsaved text says so. Add puts the new one first. Move up and Remove act on a box. An entry in another layout is edited as text in its box. Every other part is a sheet with Edit. Preserve every line that was not changed. The general CV holds its attached file and its working copy. State which file owns the selection. |
| [Settings](../../design/approved/screenshots/1280-rules.png) | Directory in two groups, Your search and This computer, with each page’s current value under its name. At 38.75rem, or 48.75rem with 120% text, it folds into one Go to menu. | A setting has a label, why it matters and a control that fits it: buttons for a short choice, a switch for on and off, removable entries for a list, a field for text. Buttons and switches save at once. A field shows Save and Cancel once edited; Enter saves one line and Escape cancels. Saved, with Undo, and any refusal appear beside the setting. AI guardrails offer no Undo ([decision](../../design/DECISIONS.md)). If the value changed meanwhile, show both and ask. Leaving with unsaved text asks first. “Where this is saved” names the store and path. Explain read-only and invalid values. Saving a Source must preserve its on/off state. Confirm a Track rename with affected count before committing. |

### Selection and editing

Select in a work list introduces a 2rem checkbox gutter. Row selection for reading stays distinct from membership in the batch. The footer changes to Select all, Move with count and Cancel. Zero marks disables Move. Select all covers the current results. A scope change clears marks. The batch dialog lists every record and only offers a common destination. Affected appointments require independent choices. Each sent file is chosen per application. An incomplete operation must name changed and untouched records and offer Undo for only the successful ones.

Use a compact form grid for related fields. Place optional listing and person details behind a disclosure. Keep a typed draft on validation failure. Confirm discard in place, with Keep editing focused before Discard. A modal has one labelled heading and a single commit action. In the production host, rejected writes return to the attempted field with the draft intact. Clicking outside never silently commits. Prefer a short status message for recoverable, reversible changes and a persistent decision for destructive or ambiguous ones.

## Window contract

The [browser-first proposal](../../docs/adr/0012-go-only-desktop-with-htmx.md) is the first target. A native host remains conditional. Use the operating system's own title bar, window buttons, file chooser and accessibility settings. Never draw duplicate window chrome. The browser controls its own outer geometry. All measurements below refer to the content area.

| Event | Browser and native behaviour | Native design target |
|---|---|---|
| Launch | Open Today on the first due role. Missing Contact opens a skippable setup form. Explain unavailable folders before offering recovery. | Initial 1280 × 800 if available. Restore last normal bounds clamped to the current display work area, otherwise centre. |
| Resize or zoom | Retain selected record, form text, reading tab and scroll anchor. Collapse record tools first. At ≤57rem, one pane is visible. A labelled strip switches to the other. Do not reset Today on a resize. | Minimise, maximise and restore through the host. Treat 640 × 400 as a tested tight viewport, not a mandatory OS minimum. |
| Focus or resume | Revalidate changes by application identity. Keep pending edits. Surface updated values before a conflicting write. Do not move focus for routine refresh. | Restore focus to the active field. Avoid raising a background window for reminders. |
| Open or save file | Honor cancellation, selection ownership and per-file failure. The browser may choose its own download destination. Display completed and skipped names. | Use native picker and reveal where supported. Resolve collisions before replacement. |
| Close or quit | Never imply a save on window close. Offer Keep editing or Discard for dirty forms. Browser tab close may only support the browser's generic warning. No prompt for clean dismissal. | Intercept dirty close through host support. Wait for active writes to resolve. Return to the affected field after failure. |
| Reopen | Reload authoritative local files. Reset transient selections, dialogs, batch marks and Undo. Appearance and density may persist only with an approved preference owner. | Remember geometry separately from user documents. No account, sync or cloud recovery. |

Native geometry, quit handling, durable preferences and real OS handoffs are design targets awaiting implementation and host validation. Storage changes require independent approval.

## State and accessibility contract

[Desktop states](../../design/states.html) runs the same reference in a sized frame. Open an example directly for unscaled keyboard review. The basic component reference uses specimen data. The state reference exercises the full application surface with explicit local simulations.

| Family | Rest and interaction | Failure, empty and recovery |
|---|---|---|
| Navigation and list | Current item has notch or underline plus programmatic state. Hover tint never replaces selection. Visible focus follows keyboard activation. | Filtered empty results offer clear or global search. Empty workspace offers Add. Unreadable records show path, line and recovery without edits. |
| Text and date fields | Label remains visible. Keep original text while editing. Show resolved year and day offset. | Invalid input stays focused with text correction. Link hint or error by accessible description. Keep values after a duplicate warning. |
| Buttons and disclosures | Support native Enter, Space and Escape where applicable. Pressed and expanded describe separate states. Inactive actions explain prerequisites. | While saving, show the operation in words and prevent duplicate commits. Return focus when a dialog closes. Restore the nearest valid target if the invoking row is gone. |
| Attachments | Picker and drop share validation. State filename, type and action in the accessible name where ambiguous. Preserve the historic copy on replacement. | Handle empty, unsupported, unreadable and same-name content. Failed submission snapshot leaves Draft intact. Avoid claiming unsupported file previews. |
| Batch and long work | Show the affected set before commit. Use labelled progress with total where known. Let cancellation stop future work. | Partial results name the failures. Preserve already saved items, restrict Undo and offer targeted retry. |
| Background changes | Use polite status announcements for completion. Announce a conflict once. Compare draft and on-disk values, with neither silently overwritten. | Block edits to an unavailable folder. Preserve other readable views. Offer retry or reselect. Keep old settings if reload fails. |
| Analytics | Publish every quantity as text or table content. Use equal bucket widths and date labels. A zero remains distinguishable from missing data. | Show an explicit zero cohort, unanswered period and excluded count. Omit comparisons when only one Track is selected. |

Follow linear reading order within each pane. Returning to the list focuses its current visible row, with the filter as a fallback. Switching to the record focuses the detail. More supports keyboard traversal. Use forced-colour system outlines, a text underline on active navigation and explicit control borders. Preserve text labels when SVGs or fills disappear. Screen-reader announcements, voice control, real browser zoom and OS-level focus restoration require manual host verification. The [capability register](../../design/COVERAGE.md) distinguishes implemented examples from host-only acceptance criteria.

## Change control

Obtain owner approval before production implementation. Update the decision log for exceptions, change tokens once in the shared source, and demonstrate a new primitive in the showcase before using it in the reference. Recheck both desktop sizes, themes and larger text, and update affected captures and handoff notes. This document is the desktop design authority. Domain and file-contract changes require separate decisions.
