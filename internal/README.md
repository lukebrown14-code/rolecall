# Find code by feature

For an **Application edit**, start with the [screen handler](desktop/screens/application_edit.go)
and [form template](desktop/screens/templates/application/edit.html). The [edit plan](tracker/edit_plan.go)
decides what changes. The [store](store/record_edit.go) saves it. The [route tests](desktop/screens/tests/application_edit_test.go)
exercise the whole flow.

| I want to change… | Start here | Also see |
| --- | --- | --- |
| What a screen shows | [Desktop screens](desktop/screens/README.md) | [Routes](desktop/screens/routes.go) and [shared controls](desktop/screens/templates/shared/) |
| How the native window opens | [Window](desktop/window/window.go) | [Launch code](../cmd/rolecall/desktop.go) |
| How another program shows the window (Electron) | [Desktop pipe contract](../docs/reference/desktop-pipe.md) | [Pipe](desktop/pipe/pipe.go), [launch code](../cmd/rolecall/desktop_pipe.go) and [tests that play the parent](../cmd/rolecall/tests/desktop_pipe_test.go) |
| How `rolecall` opens the Electron app | [Desktop packaging](../docs/reference/desktop-packaging.md#the-two-programs) | [Launch code](../cmd/rolecall/desktop_app.go), [`main.js`](../desktop/main.js) and [tests](../cmd/rolecall/tests/desktop_app_test.go) |
| Which Applications appear in a list | [List rules](tracker/rows.go) | [Screen rows and selection](desktop/screens/list_rows.go) |
| Moving an Application or undoing a move | [Move rules](tracker/move.go) and [undo](tracker/undo.go) | [Desktop](desktop/screens/application_move.go) and [MCP](mcp/write_tools.go) |
| Profiles and CVs | [Profile screen](desktop/screens/profile.go) | [Jobs, projects and courses](store/profile_entries.go), [Profile files](store/profile_files.go), [CV files](store/cv.go), [MCP Profile tools](mcp/profile_tools.go), [form answer tools](mcp/form_answer_tools.go), [Document removal tools](mcp/document_tools.go), [delete and restore](store/deleted_items.go) with its [MCP tools](mcp/deleted_tools.go), [who a version names](store/actor.go) and [trusted links](documents/trust.go) |
| Settings | [Settings screen](desktop/screens/settings.go) | [Workspace settings](store/settings.go), [MCP settings tools](mcp/settings_tools.go) with [their checks and history](store/settings_changes.go), and [local configuration](config/) |
| What an AI client may change | [Guardrail checks](mcp/guardrails.go) and [asking the Owner](mcp/approvals.go) | [What the Owner reads](mcp/prompts.go), [the check before asking](store/rehearse.go), [the modes](store/guardrails.go), [Settings page](desktop/screens/settings_guardrails.go) with its [loosening warning and Set all](desktop/screens/settings_guardrails_warning.go) and [what each tool may write](mcp/permissions.go) |
| PDF output | [Document pipeline](documents/pipeline.go) | [Templates](../plugin/templates/) and [build tests](documents/tests/) |
| Job search and ad collection | [Sweep](sweep/run.go) | [Sources](sweep/sources.go) and [search settings](desktop/screens/settings_search.go) |
| Follow-ups and deadlines | [Scheduling](schedule/) | [Today](tracker/today.go) and [Stats](reporting/report.go) |
| Replacing or deleting a file safely | [Confirmed copies](store/replace.go) | [Another program's save at the same moment](store/outside_save.go) |
| Workspace creation, migration or backup | [Setup](store/workspace_init.go), [migration](store/cutover.go) and [backup](store/backup.go) | [Recovery screen](desktop/screens/recovery.go) |
| What happens when another program replaces the database or old records | [Database](store/database_file.go) and [old records](store/old_records.go) | [Notices](desktop/screens/templates/shared/replaced-files.html) |
| Removing a 0.x Linux install | [What may be removed](oldinstall/remove.go) | [Install script](../scripts/install.sh), [the released files](../scripts/tests/testdata/old-install/README.md) and [tests](../scripts/tests/old_install_linux_test.go) |
| Proof that an upgrade loses nothing | [Comparison](testenv/upgrade/compare.go) | [Old Workspaces](../fixtures/old-releases/README.md) |
| Live refresh | [Filesystem watcher](watch/watch.go) | [Server events](desktop/screens/live_refresh.go) and [browser updates](desktop/screens/static/live-refresh.js) |
| How a release is signed and trusted | [Release signature](releasesig/releasesig.go) | [Signer](../cmd/rolecall-update-signer/main.go), [update check](desktop/screens/update_prepare.go) and [release workflow](../.github/workflows/release.yml) |
| The update command an Owner copies | [Command for this install](desktop/screens/update_command.go) | [Install script](../scripts/install.sh) and [its test on real packages](../desktop/tests/update-command.py) |
| Browser submissions and form records | [Submission](store/submission.go) and [form record](store/form_record.go) | [MCP form record tools](mcp/form_record_tools.go) and the [submit guide](../plugin/skills/rolecall/references/submit.md) |
| AI tools | [MCP tool registration](mcp/tools.go) | [Plugin workflows](../plugin/skills/rolecall/) and [tool reference](../docs/reference/mcp.md) |

## Naming and tests

Use the feature first in filenames so related code sorts together. For example,
`application_edit.go`, `tests/application_edit_test.go` and `templates/application/edit.html`
belong to the same screen. Use underscores in Go filenames and hyphens in HTML, CSS and JavaScript filenames.

Public behaviour tests live in each package’s `tests/` folder. Tests that need private
Go names use `*_internal_test.go` beside the implementation. From the repository root,
run `go test ./internal/desktop/screens/...` to include both kinds of screen tests.
