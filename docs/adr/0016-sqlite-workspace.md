---
status: accepted
supersedes: 0002 (Status storage), 0015 (preview scope)
---
# Share one SQLite database across Desktop and MCP

Desktop and headless MCP open the same Store under the Workspace
writer lock. A new Workspace starts with a verified database. A legacy
Workspace needs a one-time import before any production writer can edit it.
Doctor can inspect legacy files without starting an import.

## Recovery

Stop older writers first. Rolecall copies the original records and managed
files into a private staging directory, imports both domains, checks the
records, sent references, SQLite integrity and foreign keys, then compares
file hashes. It publishes the recovery directory as `.rolecall-original`
before moving the verified database to `rolecall.sqlite`.

Fix reported source errors and reopen. Startup ignores abandoned temporary
copies. Between the two renames it can resume from the recovery directory
if the original files still match. A missing database after publication or
an unsupported database requires restoring a complete backup. Never merge
old records into a live database. To recover the pre-import state, copy the
recovery files to a separate directory and keep the current Workspace intact.

## Concurrent edits

SQLite transactions protect structured changes. The Workspace lock also
coordinates managed files. Editors compare revisions under that lock, so
changing a value back cannot revive an old form. Desktop observes SQLite
commits on a dedicated connection and refreshes live views. Builds recheck
structured inputs and files before publishing. Back up the whole Workspace
in one run: Backup snapshots SQLite under the writer lock, then copies
managed files and fails if any changed meanwhile, so records and portable
files stay together (see ADR-0018 for the Workspace version).
