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

- **Going back to an older build drops the link check.** It ignores `trusted_links` and fetches
  every current Profile link, including one a client added.
- **The server cannot verify the Owner's permission.** "When the Owner asks" is an instruction
  to the client, not a check. `destructiveHint` and `confirmed: true` are hints a client may
  ignore. A client misled by a hostile job ad can make any change these tools allow. Version
  history, restore tools and the activity log limit the harm to what the Owner can undo, once
  they notice it. Consents, declarations and diversity answers need the Owner's explicit
  instruction for that value, and the server cannot verify that either. Nothing here submits an
  application.
- **A link is fetched only when the Owner trusts it.** The builds fetch a Document's link only
  when `master-profile.md` or `projects.md` holds it now and it is on the Owner's trusted links,
  the `trusted_links` preference in `rolecall.sqlite`, keyed as a build keys a link. Otherwise a
  steered client could plant an address that carries the Owner's details away, then build.
  - The Owner trusts a link with **Trust this link** on the Desktop Profile screen's **Links to
    check**. It shows the exact address a build would fetch, and spells out each character
    outside ASCII as its code point, such as `[U+200B]`, so a hidden or lookalike character is
    plain to see. It trusts only an address the Profile holds now.
  - Nothing else grants trust: no save in Desktop or the Editor, no undo or restore, no
    onboarding answer or professional fact, and nothing a client does. An earlier rule compared
    each Owner save with the version before it; reviews found Owner writers that clean a
    client's disguised link into a real one (the Contact form drops Markdown marks and notes,
    the section editor hidden and tag characters and comments), so it was replaced, not patched.
  - No MCP tool, resource or settings tool reads or writes the list, and #468's settings
    allow-list must never include `trusted_links`. The store refuses a change from a Store a
    client writes through (`AsHarness`, `KeepingPrevious`).
  - Existing Workspaces need no clicks for the links they had. Until the Owner first trusts a
    link, the list is absent and the links of each file's versions recorded as `Owner` or
    `Import` before its first `Harness` version stand in for it: text no client wrote, as no
    Rolecall before this one let a client write a Profile file. A file with no version at all
    predates its history and counts too. The Owner's first **Trust this link** writes those links
    into the list, and from then on only the list counts. Until then, an Owner save of a file
    no client has written still adds its links. No text is compared.
  - A Workspace with no Profile history has no client edits and trusts every Profile link, as
    before. Backups carry the list; the portable export holds no settings and leaves it out.
- **The rule holds only for writes through the MCP server.** It rests on every client write
  being recorded as the `Harness`'s, through the MCP writer's Store. A client with shell access
  to the Owner's machine, or to `rolecall.sqlite`, can write the Profile or its history directly
  and bypass it, as it can bypass every rule here.
- The Owner sees `Harness` beside each version a client wrote, in Desktop and in
  `profile_history`, and can restore any earlier version.
- A client can attach a file, which counts toward Ready and can be sent. It is a destructive
  call, and the Owner still approves a submission.
- Deleting a Track, a role family, a CV or the general CV's attached file, which have no version
  history, keeps a copy first (ADR-0023).
- Application values and `notes.md` are kept as versions in the Document version store.
  `added_by` and `filter_overruled` stay Rolecall's to set, as rewriting them would hide who
  saved an Application or keep every Search rule off it.
- `docs/reference/mcp.md`, SCHEMA.md, `permissions.go` and the Plugin guides change with each
  stage's tools.
