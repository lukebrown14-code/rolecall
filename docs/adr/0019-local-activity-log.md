---
status: accepted
---
# Keep a private activity log in the Workspace

## Context

Up to this decision Rolecall wrote no log. An MCP client misled by a hostile
job ad left no trace beyond its effect on the records. Background failures
(the live-refresh watcher, Document capture after an outside edit, the commit
poll) were dropped. The Owner saw stale pages and had nothing to attach to a
bug report. The native window hides stderr.

## Decision

Rolecall appends one JSON line per event to `.rolecall-activity.log` in the
Workspace folder. It records:

- each MCP call that writes or reaches the web (`mcp_tool`), with the tool,
  the Application id, the outcome code and the error the client saw, and for
  a tool that reaches the web (`check_listings`, `run_sweep`,
  `build_documents`) the hosts its requests went to, redirects included;
- on such a call, the AI guardrail that refused it or had the Owner asked
  (ADR-0024). A call that ended with a prompt has the outcome `asked`, so an
  unanswered prompt leaves a trace;
- each `fetch_ad` call (`fetch`), with the host it named;
- each Desktop response with a server error (`http_error`), by route
  pattern and status;
- each change the Owner makes to the mode of an AI guardrail (`guardrail`,
  ADR-0024), with its name and the new mode;
- each background failure (`background`): `live_refresh`,
  `document_capture` and `commit_watch`.

A record never holds Workspace contents, Profile text, what a client sent,
page bodies, or an address beyond its scheme and host (ADR-0005). Errors are
cut to one line of 300 characters.

The file is private (`0600`) and only appended to. A writer appends without
the Workspace lock, so a record never holds up a write. At 256 KiB the log is
renamed to `.rolecall-activity.log.1`, replacing the one before, so the two
stay under about 512 KiB. Two processes rotating at once can lose a few
lines; the log is diagnostic, not a record the database depends on.

## Consequences

- The log is Owner data. A backup copies and seals it with the Workspace,
  outside the check that files did not change since the database snapshot,
  and a restore brings it back.
- No MCP tool or resource serves it, and the portable export leaves it out:
  it does not reach the Harness.
- The personal-data guard already refuses any tracked `.rolecall-*` file
  outside `fixtures/` and `examples/`.
- Read-only inspection (`doctor`, `export`) records nothing.
