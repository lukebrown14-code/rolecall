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
- leaves an activity log record without file contents (ADR-0019), naming the Profile file and
  version it wrote;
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
- **A link is trusted only when the Owner or an import added it.** The builds fetch a Document's
  link only when `master-profile.md` or `projects.md` holds it now and a version that added it
  was the Owner's or the import's. Otherwise a steered client could plant an address that carries
  the Owner's details away, then build. Each file's versions are walked oldest first, and a
  version adds the links it holds that the version before it did not hold in any form. Owner
  writers clean text: the Contact form drops Markdown marks and `*(notes)*` from every row, and
  the section editor drops comments and hidden characters. So the version before is compared
  loosely, on purpose: without comments, entities, Markdown marks, control, format and combining
  characters, spaces or case, a link whose address appears anywhere in it was already there.
  Wrongly untrusting a link is safe; wrongly trusting one is not. The cost: a short address whose
  text already appears inside other text of the file, such as `ab.io` in `fab.io`, stays
  untrusted. A disguise therefore stays
  untrusted however many Owner saves clean it, one step at a time:
  - an Owner save or the import trusts the links it adds, and nothing else. The Desktop app saves
    `master-profile.md` a section or the Contact at a time but records the whole file, so a link
    that was already there stays untrusted, whichever part the Owner saved;
  - a client's version, by a whole-file or section replace, a Contact `LinkedIn` or `GitHub`, or
    `restore_profile_version`, trusts nothing, so a client re-adding a link the Owner removed
    gains nothing;
  - an undo, or a restore of a chosen version, in Desktop trusts nothing either: it brings back
    text, not trust. Its version's reason (`Undo`, `Restored version N`) says so, with no
    schema change. An Owner who undoes the removal of their own link keeps it trusted, as they
    added it earlier;
  - onboarding answers and professional facts never authorize a fetch.

  So an Owner who wants a client's link checked removes it in Desktop and saves, then adds it
  back and saves; the gate results say so for each link they skip. A link the Owner once added
  stays trusted whenever a file holds it, even one a client puts back after the Owner removed it:
  the Owner added that address themselves. A file with no version at all predates its history and
  counts as the Owner's.
- **The rule holds only for writes through the MCP server.** It rests on every client write
  being recorded as the `Harness`'s, through the MCP writer's Store. A client with shell access
  to the Owner's machine, or to `rolecall.sqlite`, can write the Profile or its history directly
  and bypass it, as it can bypass every rule here.
- The Owner sees `Harness` beside each version a client wrote, in Desktop and in
  `profile_history`, and can restore any earlier version.
- `docs/reference/mcp.md`, SCHEMA.md, `permissions.go` and the Plugin guides change with each
  stage's tools.
