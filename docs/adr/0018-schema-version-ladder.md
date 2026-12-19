---
status: accepted
---
# Number every database schema change

## Context

Up to f10a597 every `rolecall.sqlite` carried `user_version` 1. Writers
looked for each table and column on every open to decide what to add. Each
change added another probe, and a version-1 database could have several
shapes. A reader could not tell an older database from a damaged one. An
older binary did not notice a newer database until a query failed.

## Decision

`PRAGMA user_version` is the schema version. `internal/store/schema_version.go`
holds an ordered list of upgrade steps. A writer opening the Workspace holds
the Workspace lock and runs each step the database has not had, in order.
Each step runs once, in one transaction that also advances the version. A
failed step changes nothing.

- Version 1 is every database from before this decision, whatever its shape.
  Its one step finds that shape once, adds what is missing, and moves the
  database to version 2.
- A new import writes the current shape and starts at the current version.
- Add a step for each schema change. Never edit or reorder one that has
  shipped.
- A writer refuses a database newer than its build, with:
  `rolecall.sqlite was written by a newer Rolecall (Workspace version N;
  this Rolecall reads up to version M). Install that Rolecall again, or
  restore a backup made with this one`.
- Inspection (`rolecall doctor`, `rolecall export`) never upgrades. It
  refuses a newer database the same way, and an older one with: `rolecall.sqlite
  is from an older Rolecall (Workspace version N; this Rolecall uses version
  M). Open the Workspace once in Rolecall to upgrade it, then retry`.
- Restore accepts any version up to the current one; the next writer
  upgrades it.

## Consequences

Rolling back to an older Rolecall after a newer one has upgraded the
Workspace needs a backup made before the upgrade. The older build refuses
the upgraded database rather than misread it.
