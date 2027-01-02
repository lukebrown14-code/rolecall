# Workspaces, machine config and CLI

Rolecall separates your portable job-search data (the **Workspace**, `~/.rolecall/workspace` by default) from per-computer preferences (`config.toml`).

## Manage Workspaces

Launching `rolecall` creates `~/.rolecall/workspace` with private permissions (`0700` folders, `0600` files) on first run. Until you add a Lead, the home view shows remaining setup steps.

- **Switch or create a Workspace:** Open **More › Settings › Folders and editor** and choose **Switch Workspace…**.
- **Open another folder once:** Pass `--dir PATH` to `rolecall`, `rolecall mcp`, `rolecall doctor`, or `rolecall export`.
- **Configure a windowed Editor:** Set a GUI Editor command with a wait flag—such as `code --wait`—under **More › Settings › Folders and editor**. Terminal editors such as `vi` cannot open from the desktop window; unset falls back to `$VISUAL`, `$EDITOR`, then `vi`. Choose a program on this computer, and keep the command within 600 characters as Rolecall shows it. Plain letters, digits and single spaces count as one; an accented letter or symbol counts as six, an emoji as ten, and repeated spaces make every space count as four.

## Approve your Editor

The first time you open a file after updating, Rolecall shows the whole Editor command and asks before it starts. Approve only a command you recognise. Rolecall remembers the answer and asks again whenever the command changes, including a change to `$VISUAL` or `$EDITOR`. An approval given within a second of a message appearing does not count, and Rolecall shows the message again. **Cancel** keeps your settings and files as they are.

In [browser mode](browser-mode.md), or after two cancelled questions in one run, approve it from a terminal instead:

```sh
rolecall approve-editor
```

Type `yes` only if you recognise the command and chose it yourself, then open the file again. If not, press `Enter` and change the Editor in Settings. Special characters appear as codes, and repeated spaces as `\x20`. If the terminal shows a different command from the app, set the Editor in Settings so both use the same one.

## Machine config (`config.toml`)

Rolecall reads `$XDG_CONFIG_HOME/rolecall/config.toml` when `XDG_CONFIG_HOME` is an absolute path, or `~/.config/rolecall/config.toml` otherwise. **More › Settings** updates keys in place and preserves comments; see [SCHEMA.md](../../reference/SCHEMA.md#configtoml-machine-settings-outside-the-workspace) for validation rules.

```toml
workspace = "~/.rolecall/workspace"
editor = "code --wait"    # empty = $VISUAL, then $EDITOR, then vi
downloads = "~/Downloads" # target folder for downloaded PDFs
plugin = ""               # falls back to $ROLECALL_PLUGIN, then bundled plugin/
theme = "system"          # system, light, or dark
text_size = 100           # 100 or 120 (percent)
compact_rows = false      # true = single-line list rows on wide windows
follow_up_days = 14       # 1 to 90 days before a sent role needs a follow-up
deadline_alert = "off"    # off, 0, 15, 60, or 1440 (minutes before)
follow_up_alert = "off"
interview_alert = "off"
assessment_alert = "off"
```

## CLI commands

Every subcommand other than `rolecall` runs headlessly without initialising GTK or AppKit:

```sh
rolecall                                              # launch the native desktop app
rolecall mcp [--dir PATH]                             # run the stdio MCP server for an AI client
rolecall export --format csv --out applications.csv   # export Applications as csv or json (stdout without --out)
rolecall export --ics --out rolecall.ics              # export open next steps and Lead/Draft close dates
rolecall approve-editor                               # review and approve the current Editor command
rolecall doctor [--fix] [--dir PATH]                  # check Workspace, privacy, Editor, Plugin, and tools
rolecall restore BACKUP NEW-DIR                       # verify and restore a backup to a new folder
rolecall --version                                    # print the build version
```

## Privacy permissions

Rolecall has no account, telemetry, hosted server, or sync ([ADR-0005](../../adr/0005-owner-data-never-leaves-the-workspace.md)). It runs with a restrictive umask so files created by the desktop app, `rolecall mcp`, and PDF builds stay `0600`. If an external script or shell command leaves files readable by other local users, run `rolecall doctor --fix` to restore private permissions. When an AI client reads your Profile or job ads through `rolecall mcp`, that client sends the text to your AI provider.
