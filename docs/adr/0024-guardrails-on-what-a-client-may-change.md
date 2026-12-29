---
status: accepted
supersedes: 0022 (in part: that the Owner's permission rests only on hints to the client)
---
# The Owner sets Guardrails on what an MCP client may change

## Context

ADR-0022 lets a client change most of what the Owner can, "when the Owner asks". The server
cannot check that: `destructiveHint` and `confirmed: true` are hints a client may ignore, and a
hostile job ad can mislead a client. Owners also differ in how much risk they accept.

## Decision

Six Guardrails cover a client's changes: Profile, Form answers, Applications, Documents and
files, Tracks, and Search and settings. The Owner sets each to **Block**, **Ask each time** or
**Allow**, per Workspace, and the MCP server enforces it on every call.

- **Every Guardrail starts at Ask each time**, in new and existing Workspaces.
- **Ask uses MCP elicitation**: the server has the client prompt the Owner, once per change. A
  client that cannot prompt is refused.
- **Only the Desktop app changes a Guardrail.** Loosening one needs the Owner to accept a
  warning. No MCP tool can write them, as for `trusted_links`.
- **Everyday work has no Guardrail**: saving Leads, assessing Fit, Sweeps, writing Documents and
  CVs, and builds. Neither does onboarding until the Workspace has Profile text or has recorded
  a professional fact, one since retired included. The session that made the first onboarding
  step may then answer or skip the interview's remaining questions at Ask each time without a
  prompt, so that first setup is not cut off. It may not import, confirm or discard, and Block
  stops it.
- **No Guardrail relaxes a fixed protection**: Trusted links, append-only Status history, no
  deleting of Applications, no backup, restore or Workspace switching, revision checks, kept
  copies, `confirmed: true` and the approval before a submission.
- **A restored backup never comes back at Allow.** Allow becomes Ask each time.

## Considered options

- **On or off only.** Simpler, but it forces a choice between refusing useful edits and
  approving all of them in advance.
- **Approve in the Desktop app.** Works with every client, but needs a queue of pending changes
  and the app open while the client waits.
- **Default to Allow.** Breaks nobody, but releases ADR-0022's wider access unguarded.

## Consequences

- **Upgrading is felt.** Changes that v0.10.1 let through, such as moving a Status, now prompt.
  Clients without elicitation are refused until the Owner chooses Allow.
- **Ask is weaker than Block.** The protocol does not guarantee that a person answers, and some
  clients can be set to answer automatically. Only Block rests on Rolecall alone.
- **Guardrails cover the MCP server only.** A client with shell access to the Workspace can
  bypass them, as it can every rule in ADR-0022.
- An older Rolecall ignores the Guardrails.
- A new tool that writes must be given a Guardrail or marked as everyday work. A test fails
  until it is.
