---
status: accepted
supersedes: 0001
---
# A desktop app beside a lite TUI, over one core

ADR-0001 made Rolecall a terminal UI only. The TUI has since grown to about 20k lines of
`internal/ui` (as much again in tests), and much of it is screens a terminal draws poorly:
Stats, the Profile, Documents and form-heavy edits. Rolecall becomes two front ends over the
one core, `internal/store`. The Desktop app is the full UI. The Lite TUI keeps only what an
Owner does quickly from a terminal: the list of Applications, changing a Status, and opening
an Application's documents in the Editor. Both stay local and single-Owner, and AI work still
happens only in the Owner's Harness (ADR-0011), never in either front end.

We chose two front ends over one core rather than a desktop-only app because the terminal
remains the fastest place for the quick actions, and rather than keeping the full TUI because
every screen would then be built twice.

## Consequences

- `internal/store` is the only code that reads or writes the Workspace. The Desktop app, the
  Lite TUI, the CLI commands and the MCP server (ADR-0011) all call it; none writes files of
  its own.
- Front ends may run at the same time as each other and as the MCP server, with no lock. A
  `meta.yml` write already checks, just before it saves, that the file has not changed since
  it was read. `workspace.json` and Contact writes do not yet; they gain the same check
  before the Desktop app can edit them.
- The TUI is trimmed only after the Desktop app covers a screen. No feature is removed before
  its new home ships.
- Screens leaving the TUI: Stats, Profile, Settings, the Docs and Inputs tabs, Add and Edit
  forms, bulk actions. Screens staying: Leads, Drafts and Pipeline lists, Move, open in
  Editor, follow-up marking, and `h` to open the Harness (ADR-0011).
- The Owner-approved designs decide how each front end looks. The Desktop app's is
  `DESIGN.md` with `design/` (there is no `docs/design/desktop.md`; `docs/design/desktop/`
  holds the exploration behind it). The Lite TUI's is `docs/design/tui.md`.
- No phone or remote access, as before. Still no account, sync or server reachable from
  another machine (ADR-0005).
- GLOSSARY.md gains **Desktop app** and **Lite TUI**; the opening line stops calling Rolecall
  a terminal job tracker.
