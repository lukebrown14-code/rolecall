---
status: accepted
supersedes: 0010 (the Lite TUI, the "no lock" consequence, the screens that stay in the TUI), 0011 (the `h` key, the plain-command `harness` setting, the Handoff reword, the script-porting stages for the scripts named below)
superseded-in-part-by: 0014
---
> **Superseded in part by ADR-0014.** "Settings hides Downloads" (and drawing no row for
> `config.toml`'s `downloads` key) is reversed now that the native window supports Downloads and
> Download all. The `rolecall serve` references below are superseded: `rolecall` opens the Desktop
> app in a native window, `rolecall serve` is removed, and browser mode stays as a fallback behind
> `--browser`. The rest stands.
# The terminal app is dropped, and AI clients reach Rolecall over MCP only

ADR-0010 kept a Lite TUI beside the Desktop app, and ADR-0011 gave the Owner an `h` key and a button to open the Harness. The Owner has decided against both. The Desktop app (`rolecall serve`, ADR-0012) is the one front end, and the MCP server (`rolecall mcp`, ADR-0011) is the one way an AI client works with a Workspace. We chose one front end over two because every screen built twice is a screen kept in line twice, and we chose MCP only over a Harness handoff because a handoff starts an agent Rolecall does not control, while a tool call is typed, checked and logged by the core.

> The terminal app was subsequently removed. Running `rolecall` opens the Desktop app. The decisions below record the original rollout plan.
> Superseded in part by ADR-0014: `rolecall serve` is removed; running `rolecall` opens the Desktop app in a native window, with browser mode behind `--browser`.

## Decisions

- **The terminal app is dropped after the Owner signs off desktop parity (Y4).** Until then the full TUI stays and `rolecall` opens it. There is no Lite TUI to build, no `h` key and no `terminal` setting. The terminal-only parts (glyph and colour modes, key legends, mouse mode) do not come across.
- **No Harness handoff in the Desktop app.** There is no Open Harness button, and Settings has no Harness, Plugin or Downloads row. An AI client calls Rolecall over MCP (stdio), and the Owner connects one with `claude mcp add rolecall -- rolecall mcp` or the equivalent. The TUI's `f`, `p` and `F` handoff keys and its `harness` setting stay only until the TUI goes, and are not replaced by `h`.
  *Superseded by ADR-0014 for Downloads: Settings shows the Downloads row again in the native window (hidden only when no native host is present, as in `--browser`).*
- **One Workspace lock serialises every writer.** `.rolecall-lock` is held with `flock` (#345, `internal/store/lock.go`) by the Desktop app, the TUI, `rolecall move` and the MCP server for each write, so there is no "front ends run with no lock". The MCP tools that replace text the Owner may have written (`write_document`, `update_jd`, `set_fit`, `write_cv`) and the Desktop app's Profile file editor first keep one copy of the old text in `.previous/` beside the file (SCHEMA.md). An Editor and the Plugin's scripts do not take the lock, so a write still checks that the file is unchanged just before it replaces it.
- **No keyboard shortcuts and no command palette in the Desktop app.** It uses ordinary Tab, Enter, Space and Escape. A Help page lives under Settings.
- **The Desktop app has a built-in editor** for `notes.md`, `jd.md`, `master-profile.md` and the other three Profile files (`projects.md`, `writing-preferences.md`, `phrasing-bank.md`). It has no Build button: PDFs are built by `build_documents` and `build_cv`. Resume and Cover letter text, `fit.md` and PDFs stay out of its reach.
- **A native app is wanted later**, so that Download all can work. Settings hides Downloads until then.
  *Superseded by ADR-0014: the Desktop app runs in a native window, Download all works, and Settings shows Downloads again.*
- **`adfacts.py`, `meta.py create` and `import_csv.py` stay until after sign-off**, and are then replaced by a Go CSV import. They are not ported tool by tool as ADR-0011's stages said. They take no Workspace lock, so none runs while `rolecall serve` or an MCP client is writing.
  *Superseded by ADR-0014 for `rolecall serve`: the Desktop app runs from `rolecall` (or `rolecall --browser`).*
  *Done: the Owner signed off, `import_applications` is the Go CSV import, and every script in `plugin/scripts/` is deleted, including `migrate.py` and `sync-github.py`, which nothing replaces. v0.9.0 is the last release with them.*
- **`location` and `work_arrangement` are `meta.yml` keys** (SCHEMA.md). Add and Edit in the Desktop app write them, and so does `capture_lead`.

## Consequences

- ADR-0010 and ADR-0011 are marked superseded in place where these decisions change them. Their other decisions stand: `internal/store` is the only code that writes the Workspace, the Desktop app is Go and HTMX, and MCP is the contract with the Harness.
- GLOSSARY.md loses **Lite TUI** and rewords **Handoff**. SCHEMA.md names the Desktop app and the MCP server as writers. `docs/reference/mcp.md` is no longer a draft and drops "Opening the Harness". `docs/reference/spec.md` specifies the terminal app until sign-off.
- The Desktop app draws no row for `config.toml`'s `harness`, `plugin` and `downloads` keys and leaves an existing value alone, so the TUI keeps working until sign-off.
  *Superseded by ADR-0014 for `downloads`: the Desktop app draws the Downloads row in the native window and writes `downloads` in `config.toml`.*
- State when this was recorded: `jd.md` is edited in the Edit form, `master-profile.md` by Contact and section, and the three other Profile files as whole files. `notes.md` has an Add note dialog and opens in the Owner's Editor; a built-in editor for the whole file is still to build.
- The TUI's removal is a separate change, made after sign-off. Until it is made, the code that serves the TUI stays and is tested as before.
