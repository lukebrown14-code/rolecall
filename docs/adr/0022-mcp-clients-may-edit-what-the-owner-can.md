---
status: accepted
supersedes: 0011 (in part: the narrow Agent row as the limit of what a client may change)
---
# MCP clients may edit what the Owner can, when the Owner asks

## Context

ADR-0011 made the MCP server enforce the Agent row of SCHEMA.md's "Who may change what". That
row kept most of the Workspace out of a client's reach: it could add evidence but not remove a
claim from `master-profile.md`, so a stale claim stayed available to later Documents and the
Owner copied every change into the Desktop app by hand (#464).

## Decision

A client may create, change and remove the parts of the Workspace the Owner can, through typed
MCP tools, when the Owner asks for that change in the session. The work lands in stages:
the Profile files and professional facts first (#465), then form answers, Tracks, CVs and files
(#466), Application details (#467) and settings (#468). Every new tool:

- is marked `destructiveHint` when it replaces or removes anything, so the client asks first;
- requires the revision or version the client read, and refuses a stale write;
- keeps a recoverable copy of what it replaces or removes, and refuses if it cannot. Profile
  files and facts use their SQLite version history, and a tool restores any version;
- takes the Workspace lock, goes through `internal/store`, and takes names from an allow-list in
  `internal/mcp/permissions.go`, never a free-form path;
- leaves an activity log record without file contents (ADR-0019);
- records a Profile version it writes as the `Harness`'s, never the `Owner`'s.

Status history stays append-only, Applications are never deleted or archived, `_archive/` stays
read-only, and backup, restore, Workspace switching and app config stay out of reach.

This supersedes ADR-0011 only where it made the narrow Agent row the limit of a client's
writes. The server still enforces SCHEMA.md's table, which now lists the wider access.

## Consequences

- **The server cannot verify the Owner's permission.** "When the Owner asks" is an instruction
  to the client, not a check. `destructiveHint` and `confirmed: true` are hints a client may
  ignore. A client misled by a hostile job ad can make any change these tools allow. Version
  history, restore tools and the activity log limit the harm to what the Owner can undo, once
  they notice it. Consents, declarations and diversity answers need the Owner's explicit
  instruction for that value, and the server cannot verify that either. Nothing here submits an
  application.
- **A link a client adds is not trusted until the Owner saves it.** The builds fetch a Document's
  link only when `master-profile.md` or `projects.md` holds it now, and a version of that file the
  Owner saved or that was imported holds it too. Otherwise a steered client could plant an address
  that carries the Owner's details away, then build. So:
  - a whole-file or section replace, or a Contact `LinkedIn` or `GitHub`, through MCP is a
    `Harness` version and trusts nothing new;
  - a client's edit on top of an Owner version keeps the Owner's links and adds none;
  - `restore_profile_version` appends a `Harness` version too, so restoring a client's version
    cannot launder its links, and restoring an Owner's version only brings back links the Owner
    saved;
  - onboarding answers and professional facts never authorize a fetch.

  An Owner save in Desktop of a file that holds the link, a section edit, an undo or a restore
  included, counts as the Owner adding it, as does the text a file held at import. A file with no
  version at all predates its history and counts as the Owner's. The gate results name an
  untrusted link as not checked until the Owner saves it, and the rule rests on MCP writes being
  recorded as the `Harness`'s, so every client write must go through the MCP writer's Store.
- The Owner sees `Harness` beside each version a client wrote, in Desktop and in
  `profile_history`, and can restore any earlier version.
- A client can attach a file, which counts toward Ready and can be sent. It is a destructive
  call, and the Owner still approves a submission.
- What has no history stays out of a client's reach until it can be restored: deleting a Track,
  a role family, a CV or the general CV's attached file.
- `docs/reference/mcp.md`, SCHEMA.md, `permissions.go` and the Plugin guides change with each
  stage's tools.
