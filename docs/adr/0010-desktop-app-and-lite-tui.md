---
status: accepted
supersedes: 0001
superseded-in-part-by: 0013
---
> **Superseded in part by ADR-0013.** The Lite TUI below was never built: the terminal app is
> dropped after the Owner signs off desktop parity. The "no lock" consequence is replaced by the
> Workspace lock. The rest stands: the Desktop app over one core, and no AI in either front end.
# A desktop app beside a lite TUI, over one core

ADR-0001 made Rolecall a terminal UI only. The TUI has since grown to about 20k lines of
`internal/ui` (as much again in tests), and much of it is screens a terminal draws poorly:
Stats, the Profile, Documents and form-heavy edits. Rolecall becomes two front ends over the
one core, `internal/store`. The Desktop app is the full UI. The Lite TUI keeps only what an
Owner does quickly from a terminal: the list of Applications, changing a Status, and opening
an Application's documents in the Editor. Both stay local and single-Owner, and AI work still
happens only in the Owner's Harness (ADR-0011), never in either front end.

> Superseded by ADR-0013: there is one front end, the Desktop app. The full TUI stays until
> sign-off, and no Lite TUI is made.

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
  *Superseded by ADR-0013: `.rolecall-lock` (`flock`, #345) serialises every writer, and each
  write still checks that its file is unchanged. SCHEMA.md, "The Workspace lock".*
- The TUI is trimmed only after the Desktop app covers a screen. No feature is removed before
  its new home ships.
  *Superseded by ADR-0013: the TUI is not trimmed but dropped as a whole, after the Owner signs
  off desktop parity (Y4). Nothing leaves it before then.*
- Screens leaving the TUI: Stats, Profile, Settings, the Docs and Inputs tabs, Add and Edit
  forms, bulk actions. Screens staying: Leads, Drafts and Pipeline lists, Move, open in
  Editor, follow-up marking, and `h` to open the Harness (ADR-0011).
  *Superseded by ADR-0013: no screen stays in the TUI, and there is no `h`.*
- The Owner-approved designs decide how each front end looks. The Desktop app's is
  `DESIGN.md` with `design/` (there is no `design/explorations/desktop.md`; `design/explorations/desktop/`
  holds the exploration behind it). The Lite TUI's is `design/explorations/tui.md`.
  *Superseded by ADR-0013: there is no Lite TUI, and `design/explorations/tui.md` does not exist.*
- No phone or remote access, as before. Still no account, sync or server reachable from
  another machine (ADR-0005).
- GLOSSARY.md gains **Desktop app** and **Lite TUI**; the opening line stops calling Rolecall
  a terminal job tracker.
  *Superseded by ADR-0013 for Lite TUI: GLOSSARY.md has no such term.*
