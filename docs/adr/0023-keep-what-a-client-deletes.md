---
status: accepted
---
# Keep what a client deletes in the database

## Context

ADR-0022 lets a client delete only what can be restored. Tracks, role families, CVs and the
general CV's attached file had no history, and `.previous/` holds one copy of a CV.

## Decision

Workspace version 3 adds one table, `deleted_items`. Its upgrade step only creates the table.
Before a client removes or replaces one of these, `internal/store` saves it there, and
`restore_deleted_item` puts it back. Rows are never removed.

- A Track or role family is database rows, so the copy and the removal share one transaction. A
  Track takes its role families, positioning, pause state, search preferences and remembered
  skips with it.
- A CV and the general CV's attached file are files, which cannot share a transaction with the
  database. The copy is committed first, then each file is removed only while it still holds what
  was copied. A failure or crash in between leaves the file, the copy or both.
- A restore never overwrites silently. A Track or role family is refused while its name or ID is
  taken. A file restore names what is there now, and keeps it as a new item first.

A Source an MCP client removes on its own (`edit_source`) is kept there too. The settings history
already holds it, but restoring that would also undo later changes to other Sources.

The Desktop app's own removals do not write to the table.

## Consequences

- Upgrading is one-way, as for any schema step (ADR-0018). The writer saves a backup first
  (ADR-0021), and older builds refuse the upgraded database.
- What a client deletes stays in `rolecall.sqlite` and in backups, attached files included, so
  the database grows and deleting is not erasing. The portable export leaves it out.
- A new table that refers to `tracks` must be added to the Track snapshot, or its rows go with a
  deleted Track. A test fails until it is.
