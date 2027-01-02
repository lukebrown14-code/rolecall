# The Desktop app's pages

Go `html/template` plus htmx. State lives in the Workspace and the URL, never in the page.
The design authority is [DESIGN.md](../../../DESIGN.md); `design/` holds the prototype, which
is a picture to match, not code to copy.

[Build the visual catalogue](../../../design/components/README.md) to inspect the desktop components and their template source.

[Browse all features](../../README.md) or open the [native window code](../window/).

## Files

| Path | What it holds |
|---|---|
| `templates/layout.html` | Page shell and content slot |
| `templates/split.html` | Frame: queue and record panes (Today, Leads, Drafts, Submitted, Pipeline and Search all) |
| `templates/desk.html` | Frame: full width with a directory (Settings, Profile, Help) |
| `templates/parts.html`, `templates/shared/`, `parts.go` | Navigation, controls, icons, queue rows, dialogs, feedback, states and their data |
| `templates/lists/` | Add and bulk dialogs, Today dashboard, filters, Pipeline table and board |
| `templates/application/` | Reading tabs, files, people, interviews, edit and move controls |
| `templates/profile-page/` | Selected part and its editor, boxes for jobs, projects and courses, CV, history and setup |
| `templates/settings/` | Settings and their controls, dialogs, backup, restore and export |
| `templates/stats/` | Report sections |
| `static/app.css` | Tokens, then every shared style |
| `static/shell.js` | The only shell script: More, panes, dialog, drafts, fields that save in place, errors |
| `static/live-refresh.js` | Live refresh |
| `static/submit-guard.js` | Holds back a form sent before htmx is ready, then sends it once |

The top-level templates compose named components. Register each screen’s template
patterns in `routes.go` or `listTemplates` in `lists.go`. Parse the frame before
the components that fill its blocks. Keep template names unique within each set
except for deliberate block overrides. Keep HTMX targets and swap boundaries
stable when moving markup.

## Where to make a change

| Feature | Go files | Templates |
|---|---|---|
| List routes and page assembly | `lists.go` | `list.html` and `lists/` |
| List filters and selection | `list_state.go`, `list_rows.go`, `list_labels.go` | `lists/filters.html` |
| Application details and actions | `application.go`, `application_detail.go`, `application_edit.go`, `application_move.go` | `application.html` and `application/` |
| Profile | `profile.go` (directory, pages, answers), `profile_edit.go` (sections, Contact), `profile_entries.go` (jobs, projects, courses), `profile_file.go`, `profile_cv.go`, `profile_history.go` | `profile.html` and `profile-page/` |
| Settings | `settings.go` (pages, answers), `settings_controls.go`, then one `settings_*.go` per page | `settings.html` and `settings/` |
| Live refresh | `live_refresh.go` | `layout.html` loads `static/live-refresh.js` |
| Downloads | `downloads.go`, `downloads_batch.go`, shared with MCP in [`downloads/`](../../downloads/downloads.go) | `downloads.html` |

Add a partial to its feature folder. The screen loads every HTML file there.
The list and Add routes share one parsed template set because adding a lead
can redraw the queue. Keep the page and frame at the top level.

Register a new screen in `routes.go` and exercise its routes in `tests/`.
Use the shared styles in `static/app.css` first. Screen-specific CSS goes
in `static/screens/` and uses the shared colour tokens.

`render` draws a whole page. Use `draw(w, t, "name", data)` for one named
template, such as a dialog form or feedback.

## Frames

**Queue and record** (`split.html`). Your data embeds `splitFrame`; define:

| Template | Holds |
|---|---|
| `queue-head` | `.queue-title-block` (h1, small), then a `form role="search"` with `search` and `.queue-selects` |
| `queue-rows` | `<ul class="queue-list">` of `queue-row`, or `state` |
| `queue-foot` | Count, Clear filters when active, Select on bulk lists and scroll controls when Pipeline overflows |
| `record-name` | The chosen record's name, shown in a narrow window |
| `record` | `.spread`: `.lede` (h1, h2, `.lede-facts`, `.lede-actions`), `section.record-task`, `section.spread-main`, `section.rail` of `.rail-block` |

- A row is a link to your screen's full page with that Application chosen. htmx takes
  `#record`, `#row-list`, `#pane-name` and `#queue-foot` from it, so one handler serves all.
- Set `splitFrame.Record` to the shown Application's id, and `ListFirst` when the URL
  chooses none.
- Keep the visible Application and filters in the canonical record URL. The list script
  remembers an explicit selection across temporary filters, including its tab and packet.
  The server checks that the selection still belongs to the list before restoring it.
- Pipeline uses one keyboard scroll region for both layouts. Board starts on the first
  visible card unless the owner chose an Application. Full view hides the record until a
  card or row is opened or the owner chooses Show record.
- Hooks: `data-row-focus` on the record's main action, `data-focus-record` on a button
  that shows the record alone. Timing and the primary action precede reading at every width.
- On Today, `packet=1` selects a ready packet independently of the same application’s
  deadline row. Only a matching ready application can keep this parameter.

**Desk** (`desk.html`). Define `desk`: a `.desk` holding a directory and a `.desk-sheet`, and
optionally `desk-actions`. `desk-nav` draws a directory with values that folds into a menu in a
narrow window. Stats defines `content` with `.scroll > .workspace`.

Settings and Profile share `static/screens/controls.css` and `templates/settings/controls.html`.
Profile keeps Refresh, in `desk-actions`: `{{template "rescan" .Screen.Rescan}}`.

## Settings

A page is a list of `setting`: a label, why it matters and its controls
(`settings_controls.go`). Each control is its own form with `hx-swap="none"`. Add a page to
`settingsSections` and a setting to its page's Build function.

- Answer a saved change with `a.answerSaved`. It redraws the page out of band and puts Saved
  and Undo beside the setting whose `ID` you give. An AI guardrail's mode uses
  `a.changeGuardrails` instead (`settings_guardrails_warning.go`): it offers no Undo, which
  could loosen it without a warning, and it draws that warning for any change to a looser mode.
- Answer a refused one with `refuse`. It fills the setting's status line and leaves the page
  alone, so what was typed stays.
- For a typed field, call `overtaken` first and `refuseOvertaken` when it is true, so a value
  someone else changed meanwhile is not lost.
- Another form's unsaved text survives the redraw because `#settings-desk` has
  `data-keep-drafts` and each form a stable `id` (`cssID` makes one from the Owner's words).

## Profile

A part's address names it (`?section=Experience`, `?file=projects.md`, `?cv=general`), and
`&edit=1` opens its editor. A saved change answers with `a.answerProfile`, which redraws
`#profile-desk` out of band and puts Saved and Undo beside the part or menu whose id the change gave.

Experience, Projects and Education are boxes of small forms, all posted to `/profile/entry`.
`store.ParseProfileEntries` reads and patches their Markdown. A box's ids come from the entry's
name (`entryKeys`), so an open menu or a draft stays with its job when the order changes.

What `shell.js` does for these forms:

| Attribute | Effect |
|---|---|
| `data-typed` | Shows `data-save` once edited. Empty: Escape cancels. `keep`: Escape does not, as there is more than one field to lose |
| `data-list-box` | Holds a `data-list`, a `template` for a new item, and `data-list-add`, `-up` and `-remove` buttons. Nothing is saved until Save |
| `data-settled` | For a form whose answer may leave no place for the others in its `data-settled-box`. It waits until they have no unsaved text, and locks them while it is sent. `rename`: waits only when the name changes |
| `data-once` | A `details` that folds away once its form is saved or cancelled |
| `data-abandon` | A link that may leave its own form's unsaved text behind |
| `data-leaves` | A button that redraws the page without the other forms' text, so it asks first as a link does. `own`: it drops its own form's text, as Skip question does |
| `data-carry-fields` | A form drawn afresh by each answer. Only its changed fields are carried across, by their `id` |
| `data-field` | On a refusal: the one field at fault |

A form that stays on the page once it has worked, such as Save backup, answers with
`answersDraft`, so what it sent no longer counts as unsaved.

While a form is being saved, `shell.js` lets nobody change it, because the answer draws it again.
Text fields are read-only and keep the focus. A button that only reads, such as Fetch the ad, is
outside this rule. In a dialog, a button that redraws the whole dialog, such as Add person, locks
it too. A live refresh that would draw a form being saved runs once the form is answered.

A form of a record that holds a draft needs an `id` and a hidden `app` field with its Application's
id. `shell.js` carries the form across a redraw only for that Application, and keeps the old record
open otherwise. The server saves to the posted `app`.

A live refresh with no place for a draft (its job was removed elsewhere) waits. So does the part of
an answer, such as an Undo's, that would redraw a region with such a draft in it.

## Fragments

| Template | Takes | Use |
|---|---|---|
| `search` | `searchField` | The queue's Filter box (one per page: its id is `q`) |
| `field` | `field` | Labelled input or textarea; `Error` marks it and takes focus |
| `choice-control` | `*choiceControl` | A short set of buttons that save at once, the chosen one ticked |
| `desk-nav` | `deskNav` | A desk's directory, with each page's value |
| `select` | `selectBox` | Native select; `Bare` hides the label |
| `tabs` | `tabStrip` | Reading tabs; a tab swaps `Target`, which contains the tabs |
| `queue-row` | `queueRow` | One Application in a queue |
| `meter` | `meter` | Done of total, segmented |
| `report-row` | `reportRow` | Label, strip and count |
| `dialog-head` | string | Dialog title and Close |
| `dialog-actions` | `dialogActions` | Error, discard question, Cancel, commit button |
| `feedback` | `feedback` | The message after a write, with Undo when set |
| `undo-button` | `*undoAction` | The "Undo last change" button |
| `state` | `emptyState` | Nothing to show; an optional `Primary` button, `Actions` links and the first-run `Setup` summary |
| `state-action` | `emptyAction` | A state's one primary action: a link, or a dialog button when `Get` is set |
| `error-state` | `errorState` | A file that could not be used: path and line, with Rescan |
| `rescan` | string | Rescan button; the string is its label |
| `icon-*` | nothing | `logo`, `search`, `chevron`, `edit`, `move`, `expand` |

`state` asks for `setup-summary` (`setupSummary`, `empty.go`) when `Setup` is set: the
first-run doctor summary. A list screen that draws `state` must parse
`templates/empty.html`, which defines it, and `state-action`.

Classes to use as they are:

- Buttons: `button-primary` (blue), `button-solid` (dark), `button-outline`, `button-wide`,
  `link`. A plain button is quiet. A link drawn as a button needs `button` too.
- Layout: `sub` (section heading with its action), `cluster`, `cluster-between`,
  `cluster-wrap`, `grow`, `stack`, `field-grid`.
- Content: `fact` (label, value, action), `option`, `pick`, `note`, `warning`, `origin`,
  `caps`, `muted`, `mono`, `visually-hidden`.
- Workspace Markdown: `prose`.

## Dialogs and feedback

One native `<dialog>` serves every screen. Swap a form into `#dialog-body` and it opens.

```
<button type="button" hx-get="{{path "/leads/add"}}" hx-target="#dialog-body">Add</button>

{{define "add-lead"}}
<form hx-post="{{path "/leads/add"}}" hx-target="#dialog-body">
{{template "dialog-head" "Add Lead"}}
{{template "field" .URL}}
{{template "dialog-actions" .Actions}}
</form>
{{end}}
```

| The POST | Answers with status 200 and |
|---|---|
| Worked | `feedback` alone: the empty remainder closes the dialog |
| Was refused | The form again, `dialogActions.Error` set and the typed values kept |

- htmx does not swap a 4xx or 5xx: shell.js shows the response's text instead, so keep
  that text short, plain and free of file contents. A 204 swaps nothing.
- Draw each field of a refused form from what was sent, never from a parsed value: a time with no
  date, an unknown date or a removed Track must come back as typed. `asTyped` does this for Settings.
- When the form cannot be drawn again, such as when its Application has gone, answer with `keepForm`.
  It is a 409, so the dialog stays as typed. `feedback` alone would close it.
- Call `tooMuchText` before reading a form that a refusal draws again.
- Start a `<textarea>` with a line break before its value. HTML drops the first one.
- Ids inside a dialog must differ from the ids on the page behind it.
- An Undo button posts with `hx-swap="none"`; answer it with `feedback` too.
- `feedback` without `Undo` leaves the slot under More as it is.
  For a full page, `render` in `layout.go` sets `page.Undo` and `page.DueToday`.

## Changes that can be undone

One `tracker.Session` per run (`a.session`) makes Status changes and changes to attached files.
Record its Undo in the same step, so buttons are drawn in the order the Session stacked
the changes:

```go
undo := a.undoLog.change(func() (string, undoFunc) {
    // write through a.session; return "", nil when nothing was written
    return "Fern · Dismissed", a.sessionUndo("Fern")
})
```

On a list screen, read `a.viewing(r)` before the write and answer with `a.answerChange`
(application_move.go): it redraws the list, keeps the filters and chooses the next row when theirs left.

## Live refresh

Give an element an `hx-get`, `hx-trigger="rolecall:refresh"` and one of:

- `data-rolecall-app="SWE/fern"`: that Application changed.
- `data-rolecall-apps`: any Application changed.

`split.html` already does both for its panes. Rules:

- A page is not refreshed when it connects if nothing has changed since it was read. Draw
  what an element shows with the page; do not leave it for the first refresh to fill.
- A list screen answers an htmx request with `list-parts`: only the queue, the record or
  both, chosen by `HX-Target` (`partsFor` in `lists.go`). Add a new target there.
- Never nest one opted-in element in another: the event bubbles.
- htmx attributes are inherited. Put `hx-disinherit="hx-target hx-select hx-swap"` on an
  opted-in element that has buttons inside.
- Inside `#row-list`, anything that is not a row sets its own `hx-target`, `hx-select` and
  `hx-swap`: rows are boosted into `#record`.
- Give focusable elements a stable `id`, so htmx gives focus back after a swap.
- No `autofocus` in a refreshed region, except on a field with an error.
- A swap is skipped while its target holds typed text or `data-draft`. Mark a refused
  draft with `data-draft`. Under `data-keep-drafts` the swap goes ahead and the forms with
  unsaved text are carried across it.
- A form in the record with text to lose needs an `id` that names what it changes, such as
  `event-form-12`, and a `data-draft` mark when a refusal draws it again. Then another row, tab
  or page asks first (`#leave`), and an answer that redraws the record carries the form across.
  If the answer brings another record, the one with the text stays.
- The same forms are asked about when the page or the window goes. `unsaved()` in `shell.js` is the
  one list of them. A field drawn with `aria-invalid="true"` in a dialog counts as unsaved.
  So does half a date, though the browser gives its value as empty.
- Typing while the next page loads stops the load, and the page says so.
- No answer brings another Application under an open dialog, except one to the dialog's own form.
  Once the dialog closes, a row chosen earlier opens. After a change, the record is read again and
  the change is not sent again.
- A refresh that typed text turned down runs once that text is saved or cleared.
- Give a `details` element an `id`, and it stays open across swaps.

## Security rules

- The Content-Security-Policy allows no inline script or style: no `<script>` or `<style>`
  blocks, no `style=`, no `on…=`, no `hx-on`, no eval. Behaviour goes in our static files.
- Build every address with `path` (`a.path` in Go). Escape ids: `url.PathEscape` in a path,
  `url.QueryEscape` in a query.
- A GET changes nothing. Register changes with `r.post`; `security.go` checks Host, Origin,
  session and page token.
- Wrap rendered Workspace Markdown in `<div class="prose" hx-disable>`, or a saved job ad
  could send a POST with this page's token.
- Errors name files and lines, never their contents.
- No external requests, no bundled fonts. Test data is fictional.

## Seeing the parts

The showcase draws every fragment in both frames. It is test-only: no route serves it.

```sh
ROLECALL_SHOWCASE=/tmp/showcase go test ./internal/desktop/screens -run Showcase
python3 -m http.server -d /tmp/showcase --bind 127.0.0.1   # queue.html, desk.html
```

The sources are `testdata/showcase_*.html` and `parts_internal_test.go`. A new shared part
goes there too. A plain file server answers no POST, so feedback does not show.
