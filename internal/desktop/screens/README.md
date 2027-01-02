# The Desktop app's pages

Go `html/template` plus htmx. State lives in the Workspace and the URL, never in the page.
The design authority is [DESIGN.md](../../../DESIGN.md), which points at the Daybook specification and
prototype in `design/approved/daybook/`. The prototype is a picture to match, not code to copy.

[Browse all features](../../README.md) or open the [native window code](../window/).

## Files

| Path | What it holds |
|---|---|
| `templates/layout.html` | Page shell and content slot |
| `templates/list.html` | Frame: a list, or the one Application its address names (Leads and the lists of work) |
| `templates/search.html` | Search and its results |
| `templates/desk.html` | Frame: full width with a directory (Settings, Profile) |
| `templates/parts.html`, `templates/shared/`, `parts.go` | Navigation, controls, icons, dialogs, feedback, states and their data |
| `templates/help.html`, `templates/recovery.html`, `templates/handoff.html` | Help, a Workspace that will not open, and sending a task to the AI client |
| `templates/empty.html` | The first page (`welcome`) and what this computer still needs |
| `templates/lists/` | Add and bulk dialogs, the lists (`register.html`) and their pages, going through follow-ups and closing the search (`round.html`) |
| `templates/today/` | Today, drawn for the page, a live refresh and the answer to a change |
| `templates/record.html`, `templates/record/` | An Application's page: head, timeline, main column, side column, small dialogs and the briefing |
| `templates/application/` | Edit, Change Status and file dialogs |
| `templates/profile-page/` | Selected part and its editor, boxes for jobs, projects and courses, CV, history and setup |
| `templates/settings/` | Settings and their controls, dialogs, backup, restore and export |
| `templates/stats.html` | How it's going |
| `templates/compare.html` | Live Applications side by side |
| `static/app.css` | Tokens (a checked copy of the design's), then every shared style |
| `static/fonts/` | Literata and Schibsted Grotesk, with their licences |
| `static/shell.js` | The only shell script: dialog, drafts, fields that save in place, errors |
| `static/add-lead.js` | Puts what the Add dialog's one line says into its boxes |
| `static/live-refresh.js` | Live refresh |

The top-level templates compose named components. Register each screen’s template
patterns in `routes.go` or `listTemplates` in `lists.go`. Parse the frame before
the components that fill its blocks. Keep template names unique within each set
except for deliberate block overrides. Keep HTMX targets and swap boundaries
stable when moving markup.

## Where to make a change

| Feature | Go files | Templates |
|---|---|---|
| List routes and page assembly | `lists.go` | `list.html` and `lists/` |
| List filters and selection | `list_state.go`, `list_labels.go` | `lists/filters.html` |
| Preparing, Waiting to hear, Interviews & offers, All applications | `register.go` (page), `register_cells.go` (cells), `register_line.go` (the sentence), `register_routes.go` (bulk actions, old addresses), `held.go` (rows that stay, ticked) | `lists/register.html` |
| Add a Lead | `add.go` (dialog, fetch, save), `add_line.go` (reading the one line) | `lists/add.html` |
| The first page and empty lists | `empty.go` | `empty.html` |
| Follow-ups one at a time, and Close the search | `round.go` | `lists/round.html` |
| An Application's page | `record.go` (assembly), `record_run.go` (timeline), `record_actions.go` (buttons), `record_side.go` (columns), `record_brief.go` (briefing) | `record.html` and `record/` |
| Its small dialogs | `record_form.go` (one form, one way to save), `record_dialogs.go`, `record_events.go` (dates) | `record/form.html` |
| Edit, Change Status, files | `application_edit.go`, `application_move.go`, `application_files.go`, `application_detail.go` (reading files) | `application/` |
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

**List and record** (`list.html`). An address with `app=` draws that Application's page and no
list; without it, the list (`lists/register.html`, drawn from `registerPage`). One `listSpec` and one
`register` in `register.go` say what a list holds, its columns, orders and row actions.

- On Leads a row opens a summary under it (`open=`, `lead_summary.go`). A decision moves on to the
  next Lead. Elsewhere a row is a plain link.
- The rest of a link's address says which list it came from, so Back, Previous and
  Next follow that list, its filters and its order (`listMemory.order`).
- The record is one template, `record-body`, drawn for the page, a live refresh and the answer to a
  change. `recordPage` (`record.go`) is all it takes. `brief=` draws the briefing in its place.
- A small dialog is a `recordForm`. Register its two handlers in `recordRoutes` and save through
  `recordSave`, which redraws the page and records the Undo.
- Nothing recorded is deleted. A date taken off a record gets the outcome `store.EventTakenBack`.

**Lists of work** (`register`). Preparing, Waiting to hear, Interviews & offers and All applications
are one table with different columns, 20 rows a page. `internal/tracker/register.go` holds their rules.

- A new list is one more `register` in `register.go`. A new column needs a cell in `register_cells.go`.
- Ticks live in the page and carry from one page to the next. The server checks each one is still listed.
- The old addresses `/drafts`, `/submitted` and `/pipeline` redirect.

**Today** (`today.html`, `templates/today/body.html`). One column of dated work and one beside
it, with no selected record. A change made here redraws `#today` whole. Its row stays in
place, ticked, with its own Undo, until the Owner opens Today again (`todayVisit`, `today.go`).

**Desk** (`desk.html`). Define `desk`: a `.desk` holding a directory and a `.desk-sheet`, and
optionally `desk-actions`. `desk-nav` draws a directory with values that folds into a menu in a
narrow window. How it's going defines `content` with `.scroll > .review`.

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
| `data-settled` | Waits until the box has no other unsaved text. `rename`: only when the name changes |
| `data-once` | A `details` that folds away once its form is saved or cancelled |
| `data-abandon` | A link that may leave unsaved text behind |
| `data-field` | On a refusal: the one field at fault |

A live refresh with no place for a draft (its job was removed elsewhere) waits.

## Fragments

| Template | Takes | Use |
|---|---|---|
| `search` | `searchField` | A list's Filter box (one per page: its id is `q`) |
| `field` | `field` | Labelled input or textarea; `Error` marks it and takes focus |
| `choice-control` | `*choiceControl` | A short set of buttons that save at once, the chosen one ticked |
| `desk-nav` | `deskNav` | A desk's directory, with each page's value |
| `select` | `selectBox` | Native select; `Bare` hides the label |
| `dialog-head` | string | Dialog title and Close |
| `dialog-actions` | `dialogActions` | Error, discard question, Cancel, commit button |
| `feedback` | `feedback` | The message after a write, with Undo when set |
| `undo-button` | `*undoAction` | The "Undo last change" button |
| `state` | `emptyState` | Nothing to show; an optional `Primary` button and `Actions` links |
| `state-action` | `emptyAction` | A state's one primary action: a link, or a dialog button when `Get` is set |
| `error-state` | `errorState` | A file that could not be used: path and line, with Rescan |
| `rescan` | string | Rescan button; the string is its label |
| `icon-*` | nothing | `logo`, `search`, `chevron`, `edit`, `move`; the record's own are in `templates/record/icons.html` |

Today draws `welcome` (`welcomeSteps`, `empty.go`) in place of its page until the first record
is saved. An empty list draws `state` with `noneYet`.

## Notices

News about the Workspace is a `.band` above the page, in `layout.html`. They are listed most
urgent first and CSS shows only the first one left, so a new band needs a place in that order. Its one
line says what happened. Details fold away in `.fold-line`. The question about updates comes last.

Classes to use as they are:

- Buttons: `button-primary` (blue), `button-solid` (dark), `button-outline`, `button-wide`,
  `link`. A plain button is quiet. A link drawn as a button needs `button` too.
- Layout: `sub` (section heading with its action), `cluster`,
  `cluster-wrap`, `grow`, `stack`, `field-grid`.
- Content: `option`, `pick`, `note`, `warning`,
  `fold-line` (a `details` with a chevron), `muted`, `mono`, `visually-hidden`.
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
- Ids inside a dialog must differ from the ids on the page behind it.
- An Undo button posts with `hx-swap="none"`; answer it with `feedback` too.
- `feedback` without `Undo` leaves the slot in the spine as it is.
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
(application_move.go): it redraws the list under its filters, or the record when the change was made on one.

## Live refresh

Give an element an `hx-get`, `hx-trigger="rolecall:refresh"` and one of:

- `data-rolecall-app="SWE/fern"`: that Application changed.
- `data-rolecall-apps`: any Application changed.

`list.html` and `record.html` already do this. Rules:

- A page is not refreshed when it connects if nothing has changed since it was read. Draw
  what an element shows with the page; do not leave it for the first refresh to fill.
- A list screen answers an htmx request with the part it swaps, the list or the record, chosen by
  `HX-Target` (`fragment` in `lists.go`). Add a new target there.
- Never nest one opted-in element in another: the event bubbles.
- htmx attributes are inherited. Put `hx-disinherit="hx-target hx-select hx-swap"` on an
  opted-in element that has buttons inside.
- Give focusable elements a stable `id`, so htmx gives focus back after a swap.
- A new page takes the keyboard to its title, or to the row of the record just left (`arrive` in `static/shell.js`).
- No `autofocus` in a refreshed region, except on a field with an error.
- A swap is skipped while its target holds typed text or `data-draft`. Mark a refused
  draft with `data-draft`. Under `data-keep-drafts` the swap goes ahead and the forms with
  unsaved text are carried across it.
- `record.js` carries what is typed in one part of a record across a change to another.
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
- No external requests, fonts are embedded in the program. Test data is fictional.

## Seeing the parts

The showcase draws every fragment. It is test-only: no route serves it.

```sh
ROLECALL_SHOWCASE=/tmp/showcase go test ./internal/desktop/screens -run Showcase
python3 -m http.server -d /tmp/showcase --bind 127.0.0.1   # desk.html
```

The sources are `testdata/showcase_*.html` and `parts_internal_test.go`. A new shared part
goes there too. A plain file server answers no POST, so feedback does not show.
