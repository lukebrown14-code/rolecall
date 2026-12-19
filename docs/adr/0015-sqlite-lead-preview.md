---
status: superseded
superseded-by: 0016
supersedes: 0002 (Status storage in the disposable preview only)
---
# Preview one Lead in SQLite

For #389, the Owner approved modernc.org/sqlite v1.64.0 and a narrow,
typed schema. The pure Go driver keeps the headless test independent of
native SQLite libraries. Only the test registers it. Normal Desktop and MCP
startup still use ADR-0002, even beside a preview database.

The preview copies workspace.json and imports one schema 1 Lead with
history into a fresh temporary directory. Its jobs folder preserves the
relative Application ID without a meta.yml marker. Other Applications,
Profile files and Documents are outside this experiment. Unsupported
metadata stops the import. Never use the preview as a backup or cutover.

Both tables are STRICT. The single applications row has id 1, a unique
relative folder, schema_version 1, required title, company and Track,
optional URL, Source, posted date, posted label and non-negative applicant
count, and a positive revision. status_history references that row and
uses the Application ID and sequence as its key. Each entry keeps the
existing Status, timestamp and approximate flag. Sequence determines
order even when dates repeat.

ADR-0002's append-only rule survives. The latest entry supplies Status.
Updates and deletes of entries are rejected. A move checks the revision,
increments it and appends in one transaction under the Workspace lock.
No second copy of Status is written. Failed imports cannot be reopened.
Retry in a fresh directory.

Run the Desktop handler and in-memory MCP client round trip and failure test
with `go test ./internal/web/tests -run 'Test(WorkspaceRestart|FailedLeadPreview)' -count=1`.
Each interface reopens the copy. This exercises Status changes only.
Production migration and live refresh remain separate work.

## Application migration on disposable copies (#390)

Call `store.MigrateApplications(root)` on a private copy, then
`store.OpenApplications(root)` to use it. Normal startup still uses the file
contract. The driver now registers in Store. The one-Lead preview remains a
separate experiment.

In the copy, SQLite supersedes ADR-0002 for all Applications. Each integer
identity has a unique Workspace-relative folder. Desktop and MCP keep their
existing addresses even after Track reassignment. Tracks use the shared
settings table. Contacts retain their order. Status changes append entries
in the same transaction as the revision check. Metadata edits and undo use
a temporary schema 1 representation of those rows. The original metadata
files stay untouched and no longer supply values.

The archive stays out of scans. A migrated archived Application can be read
by its original ID through Desktop and MCP. Its files and record are read-only.
Ads and sent artifacts remain managed files. Sent references include a SHA-256
digest checked when opening the file. Import stops on an invalid record,
unsupported field, unresolved Track, missing history or incomplete listed
sent file. Fix the named entry on a copy and retry. Cutover and combined
settings operations belong to #392.

The preview code (`PreviewLead`, `OpenLeadPreview`) was removed once ADR-0016
shipped; its tests now run against a Workspace opened through `OpenWorkspace`.
