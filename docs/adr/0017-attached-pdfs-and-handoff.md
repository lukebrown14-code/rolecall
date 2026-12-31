---
status: accepted
supersedes: 0004 (PDF sources and Cover letter requirement), 0013 (Desktop handoff prohibition)
---
# Accept current attached PDFs and allow an opt-in Desktop handoff

## Context

Owners sometimes prepare a final PDF outside Rolecall. A job can require a
Cover letter, leave it optional or say nothing about it. Owners also want to
start a specific Harness task from the Application they are viewing.

## Decision

Keep Ready derived on each read. Require a current Resume PDF and, unless
omitted, a current Cover letter PDF. Each can be a build or a valid attached
PDF. A manual PDF can stand alone. When a draft changes, compare its content
with the source recorded for the PDF, even within one file clock tick.
Restoring a PDF keeps its original source and appends a version. Sent copies
remain immutable.

Record the Cover letter as required by the employer, requested by the Owner,
omitted or unclear. Omit it when neither asks for one. Keep unclear visible
and check the letter until resolved. Preserve explicit legacy Resume only
choices. An empty draft alone cannot decide the requirement.

Allow the Owner to configure a compatible adapter and explicitly launch a
supported task for a selected Application. Desktop sends only task and
identifier metadata and shows intervention status. The Harness runs the task
and interacts with the Owner. MCP remains the only Harness interface to
Workspace data. See the [handoff contract](../reference/mcp.md#opt-in-desktop-handoff).

On an Application, offer a copy prompt for each supported task as a manual path
beside the adapter handoff. A prompt contains only its task and Application ID;
copy feedback is announced, and a failed copy reveals selectable prompt text.

## Consequences

Existing Workspaces import attached PDFs into Document history. Replacing
or removing the active file retains its private snapshots in full backups.
Browser submission checks the prepared bytes again at approval. A handoff
grants no permission to submit or bypass any Owner confirmation.
