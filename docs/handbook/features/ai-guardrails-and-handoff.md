# AI guardrails, activity log and handoff

Rolecall mediates all AI client access through `rolecall mcp` ([Connect a Harness](../../harnesses.md)), giving you per-category guardrails, automatic rollback copies, a local audit log, and an optional one-click task handoff from the Desktop app.

## AI guardrails

Under **Settings › What it may change**, configure six Workspace categories ([ADR-0024](../../adr/0024-guardrails-on-what-a-client-may-change.md), [mcp.md](../../reference/mcp.md#guardrails)):

| Guardrail | What it governs |
| --- | --- |
| **Profile** | Editing or restoring Profile files/sections, recording or retiring facts, and onboarding after the first recorded fact |
| **Form answers** | Adding, editing, removing, or restoring answers in `profile/form-answers.yml` |
| **Applications** | Updating or restoring Application fields, Interest, `notes.md`, events, Status moves, and `apply_rules` |
| **Documents and files** | Deleting or restoring Documents/CVs and attaching or removing files |
| **Tracks** | Creating, renaming, reordering, pausing, or deleting Tracks, target roles, and positioning |
| **Search and settings** | Changing search preferences, Workspace settings, or Template presets |

- **Ask each time** *(default)* prompts you via MCP elicitation showing exact cleared and changed values before writing. Because some clients can auto-accept prompts, **Block** is stronger than **Ask each time**.
- **Block** refuses guarded calls immediately (`blocked:`).
- **Allow** writes without prompting after you accept the Desktop risk dialog; restoring a backup always resets `Allow` back to `Ask each time`.
- **Everyday work**—capturing Leads, updating `jd.md`, assessing Fit, writing drafts, running Sweeps, building PDFs, and recording what was entered in an employer's form—runs without a guardrail prompt (`browser_submission` enforces its own mandatory approval in every mode).

Every MCP replacement saves previous drafts in `.previous/` and SQLite Document/Profile history, while deleted Tracks, target roles, and CVs stay recoverable in `deleted_items` (`restore_deleted_item`).

## Audit `.rolecall-activity.log`

Rolecall appends one private (`0600`) JSON line per MCP write, web fetch (`fetch_ad`, `check_listings`, `run_sweep`, `build_documents`), guardrail prompt/refusal, and Desktop error to `<workspace>/.rolecall-activity.log` (rotating to `.1` at 256 KiB). It logs tool names, Application IDs, contacted hostnames, changed setting keys, and guardrail outcomes—never file contents or full URLs—and no MCP tool can read or alter it.

## Opt-in Desktop handoff

To launch **Assess Fit**, **Draft Documents**, **Prepare for an interview**, or **Draft a follow-up** directly with **Send a task to your AI client** on an Application's page ([mcp.md](../../reference/mcp.md#opt-in-desktop-handoff)), install a trusted adapter outside your Workspace and export `ROLECALL_HANDOFF_ADAPTER` to its absolute path before starting `rolecall`.

To use the bundled non-interactive Codex CLI adapter (requires Python 3, `rolecall` on `PATH`, and `codex login status` signed in):

```sh
mkdir -p "$HOME/.local/lib/rolecall"
install -m 755 scripts/codex-handoff "$HOME/.local/lib/rolecall/"
install -m 644 scripts/codex-handoff.json "$HOME/.local/lib/rolecall/"
export ROLECALL_HANDOFF_ADAPTER="$HOME/.local/lib/rolecall/codex-handoff"
rolecall
```

Desktop allows one active handoff at a time, passes only the Workspace path, Application ID, and task name (never submission approval), and refreshes views automatically when the adapter exits. Unset `ROLECALL_HANDOFF_ADAPTER` and restart Rolecall to disable it.
