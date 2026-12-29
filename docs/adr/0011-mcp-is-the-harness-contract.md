---
status: accepted
supersedes: 0003
superseded-in-part-by: 0013, 0021
---
> **Superseded in part by ADR-0013.** There is no `h` key, no plain-command `harness` setting and
> no Harness handoff in the Desktop app: AI clients call Rolecall over MCP only. The script-porting
> stages change for `adfacts.py`, `meta.py create` and `import_csv.py`. The rest stands.
>
> **Superseded in part by ADR-0021.** The Agent row no longer limits a client to the narrow
> writes listed when this was decided: when the Owner asks, a client edits what the Owner can,
> through destructive, revision-checked tools that keep every replaced version.
# MCP is the contract with the Harness

ADR-0003 made files the only contract: the Plugin's Python scripts write the Workspace
directly, and the TUI re-reads it. That left the file rules implemented twice, in
`internal/store` and in about 8k lines of Plugin Python, kept in line by conformance tests.
Rolecall now ships an MCP server, `rolecall mcp`, over stdio. The Owner's Harness, or any MCP
client, connects to it and does its work through typed tools: capture a Lead, read the
Profile, set a Fit, write a Document, run a Sweep, build PDFs. The server is a thin adapter
over `internal/store`, so every Workspace write goes through Go. Rolecall itself still has
no AI and works fully without a Harness.

We chose MCP over keeping files as the contract because one implementation of the rules is
cheaper to keep correct than two, and because typed tools let the server enforce the "Who may
change what" table instead of trusting every skill to follow it. We chose it over an
embedded model in the app because that would need API keys, prompts and provider settings
inside Rolecall. ADR-0001 kept AI work "never in the app", and that still holds.

## Consequences

- The tool contract lives in `docs/reference/mcp.md`. Tool names, inputs and outputs are versioned
  with the app; a breaking change needs a major version.
- The server enforces the Agent row of SCHEMA.md's "Who may change what". A Status move is
  its own tool marked destructive, so the client asks the Owner before it runs.
- Transport is stdio only, started by the client as a child process. The server opens no
  port, so nothing else on the machine can reach it.
- Errors name paths, never file contents (ADR-0005). Data the client reads still goes to the
  Owner's own AI provider, as today.
- The Plugin keeps its skills, which now call tools in place of scripts. The Python scripts
  are ported to Go in stages (`docs/reference/mcp.md`, Migration) and deleted once no skill calls
  them. Until then the conformance tests stay.
  *Superseded by ADR-0013 for `adfacts.py`, `meta.py create` and `import_csv.py`: they stay until
  after sign-off and are then replaced by a Go CSV import.*
- One key, `h`, opens the Harness in the Workspace, and replaces the Handoff keys `f`, `p`
  and `F`. The Owner says what they want there, and the Harness finds the Application through
  the MCP server. While no Harness is set, `h` connects one, as it does today.
  *Superseded by ADR-0013: `h` was never added. The TUI keeps `f`, `p` and `F` until it is
  dropped, and the Desktop app has no handoff.*
- The `harness` setting becomes a plain command (`claude`), without `{skill}` and `{dir}`, so
  no folder name reaches a shell. A setting that still has a placeholder is not run: Rolecall
  and `rolecall doctor` say what to change it to.
  *Superseded by ADR-0013: the TUI's `harness` setting keeps its `{skill}` and `{dir}` templates
  until the TUI is dropped, and the Desktop app has no such setting.*
- Adds one dependency, the official MCP Go SDK (`github.com/modelcontextprotocol/go-sdk`).
- GLOSSARY.md: **Handoff** becomes opening the Harness, not passing one Application to a
  skill. **Bring your own agent** and **Plugin** are reworded (the Harness now meets
  Rolecall through MCP tools, not files), and **MCP server** is added.
  *Superseded by ADR-0013 for Handoff: it stays the TUI's keys until the TUI is dropped, and
  GLOSSARY.md says so.*
