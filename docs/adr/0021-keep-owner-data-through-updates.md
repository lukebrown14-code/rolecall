---
status: accepted
---
# Keep Owner data through updates

## Context

An upgrade step (ADR-0018) that succeeds but is wrong could damage records, and
the only way back was a backup the Owner had remembered to save. `install.sh`
also replaces the program folder as a whole, so a Workspace kept inside it
would be deleted by an update.

## Decision

- Before the first upgrade step, a writer saves a normal backup beside the
  Workspace, named `<workspace>-backup-v<version>-<date>-<time>`. If the backup
  fails, the upgrade does not run and the Workspace does not open.
- Rolecall never removes these backups.
- A Rolecall that was already open when a newer one upgraded the database, such
  as `rolecall mcp` in a running AI chat, refuses every write from then on and
  says to restart or reconnect. Each write checks the database version under the
  Workspace lock, which an upgrade also holds.
- A Workspace, backup or restored copy cannot be inside the program folder
  (`Rolecall.app` or `share/rolecall`). `install.sh` stops before changing
  anything if it finds Workspace data there.

## Consequences

The folder that holds the Workspace must be writable and have room for a copy
at upgrade time. A failed upgrade that is retried saves another backup each
time. Anyone who already keeps a Workspace in the program folder must move it
before Rolecall opens or updates. An open AI chat cannot save after an upgrade
until it is reconnected. Releases from before this check do not stop writing, so
quitting them before an update still matters.
