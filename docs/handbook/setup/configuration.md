# Workspaces, machine config and CLI

Rolecall separates your portable job-search data (the **Workspace**, `~/.rolecall/workspace` by default) from per-computer preferences (`config.toml`).

## Manage Workspaces

Launching `rolecall` creates `~/.rolecall/workspace` with private permissions (`0700` folders, `0600` files) on first run. Until you add a Lead, the home view shows remaining setup steps.

- **Switch or create a Workspace:** Open **More › Settings › Folders and editor** and choose **Switch Workspace…**.
- **Open another folder once:** Pass `--dir PATH` to `rolecall`, `rolecall mcp`, `rolecall doctor`, or `rolecall export`.
- **Configure a windowed Editor:** Set a GUI Editor command with a wait flag—such as `code --wait`—under **More › Settings › Folders and editor**. Terminal editors such as `vi` cannot open from the desktop window. If you leave the setting blank, Rolecall tries `$VISUAL`, `$EDITOR`, then `vi`. Choose a program on this computer.

## Approve your Editor

The first time you open a file after updating, Rolecall shows the whole Editor command and asks before it starts. Approve only a command you recognise. Rolecall remembers your approval and asks again whenever the command changes, including a change to `$VISUAL` or `$EDITOR`. **Cancel** keeps your settings and files as they are.

A long command appears in parts. If you choose **Next** or **Approve** in the first second, Rolecall shows the same part again to prevent an accidental click.

Keep the command within 600 characters as Rolecall shows it between the quotes. Plain letters, digits and single spaces count as one each. For example, Rolecall shows `é` as `\u00e9` (six characters) and `😀` as `\U0001f600` (ten). If two spaces occur together, Rolecall shows every space as `\x20` (four characters).

In [Browser mode](browser-mode.md), in the older desktop window or after two cancelled questions in one run, approve it from a terminal with this command.

```sh
rolecall approve-editor
```

Type `yes` only if you recognise the command and chose it yourself, then open the file again. If not, press `Enter` and change the Editor in Settings. If the terminal shows a different command from the app, set the Editor in Settings so both use the same one.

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
rolecall doctor [--fix] [--dir PATH]                  # check Workspace, privacy, Editor, Plugin, and tools
rolecall approve-editor                               # review and approve the Editor command
rolecall restore BACKUP NEW-DIR                       # verify and restore a backup to a new folder
rolecall --version                                    # print the build version
```

## Privacy permissions

Rolecall has no account, telemetry, hosted server, or sync ([ADR-0005](../../adr/0005-owner-data-never-leaves-the-workspace.md)). It runs with a restrictive umask so files created by the desktop app, `rolecall mcp`, and PDF builds stay `0600`. If an external script or shell command leaves files readable by other local users, run `rolecall doctor --fix` to restore private permissions. When an AI client reads your Profile or job ads through `rolecall mcp`, that client sends the text to your AI provider.

### On Windows

On Windows, only your Windows account, the system and the computer's administrators can read your
Workspace, its backups and Rolecall's settings. Windows lets administrators into every user's folders,
like root on Linux, so Rolecall does not try to keep them out. If you had shared the folder with
another account, opening it in Rolecall ends that each time, and Rolecall says whom it shut out. To
share your Applications, give people an exported copy instead. A USB stick formatted as FAT or exFAT
cannot limit who reads it, and a network drive decides for itself: Rolecall opens a Workspace there
and tells you. It also leaves alone, and tells you of, a file it cannot be sure is yours alone to
change.

If you can no longer open a Workspace after moving to a new account or computer, an administrator can
give it to you. In a terminal run as administrator, with your own folder and account name:

```bat
takeown /f "D:\rolecall" /r /d y
icacls "D:\rolecall" /grant "your-name:(OI)(CI)F" /t
```
