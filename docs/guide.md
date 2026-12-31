# Using Rolecall

A tour of the desktop app, the CLI and the settings. To install, see [Install Rolecall](install.md).

## Workspaces

Rolecall keeps your data in a Workspace, `~/.rolecall/workspace` by default.

- Switch to another Workspace, or create a new one, from **More › Settings › Folders and
  editor** (**Switch Workspace…**).
- Open another Workspace for one run with `rolecall --dir ~/other-jobs`.

Until you add a Lead, the app lists the setup steps left. Add Tracks and a Search area later
under **More › Settings**. `rolecall doctor` checks your setup and `rolecall --help` lists the
remaining CLI commands.

### This disk cannot lock files

On Windows, Rolecall locks the Workspace while it saves. Some network and removable disks
cannot do that, so Rolecall does not open a Workspace there, and changes nothing. To move it:

1. Close Rolecall and your AI client.
2. Copy the whole Workspace folder, hidden files too, to a disk on this computer.
3. Open the copy: **Choose folder…** on the screen that reports the problem. From a terminal,
   use `rolecall --dir` with the copy, or set `workspace` in `config.toml`.
4. Connect your AI client again if its command names the old folder.

Keep working in the copy. The old folder does not get your later changes.

### Move from WSL to Windows

Rolecall for Windows does not open a Workspace inside WSL (a `\\wsl$` or `\\wsl.localhost`
folder, or a drive or link that leads there), and changes nothing in it. To move:

1. Close your AI client. In WSL, open Rolecall and go to **More › Settings › Backup and
   export**. Under **Back up**, choose a parent folder and use **Save backup**.
   In Browser mode, enter the full path to a new local folder instead.
2. Copy the whole backup folder to Windows, to a folder that does not exist yet. From a WSL
   terminal, put your own two paths in the quotes. This keeps file names and times, and stops
   if the destination is already there:

   ```sh
   from="/home/YOU/rolecall-backup"
   to="/mnt/c/Users/YOUR-NAME/Documents/rolecall-backup-from-wsl"
   [ ! -e "$to" ] && cp -r --preserve=timestamps "$from" "$to"
   ```

3. In Rolecall for Windows, go to **More › Settings › Backup and export**. Under **Restore a
   copy**, use **Choose existing backup…** to select that folder. Use **Choose restore parent…**
   to select a local Windows folder, then **Restore a copy**.
   If the app shows no Settings, use **Create new Workspace** first.
4. Open the restored folder with **More › Settings › Folders and editor › Switch
   Workspace…**, then connect your AI client to the Windows app.

The copy in WSL stays as it is, so keep working in only one of the two.

Windows cannot keep some names that Linux can, such as `notes:old.md`, `CON` or a name ending
in a dot. Restore gives a safe name only to a file Rolecall does not use, and saves the list of
every rename in a `-renamed-files.txt` file beside the restored folder. A Track keeps its name,
such as `Go: Backend`, and only its folder is renamed.

Restore never renames a file Rolecall uses, such as a CV, a Document or a sent file. If two of
them clash, or Windows cannot keep one's name, restore makes nothing and names them. Rename one
in your WSL Workspace, save another backup and restore that.

A Windows or Mac folder usually cannot hold two names that differ only in letter case, such as
`a.md` and `A.md`. Rename one of them before you save the backup, or the copy in step 2 keeps
only one and restore says which file is missing. If Rolecall uses neither file, you can instead
skip the copy. In the Windows app, use **Choose existing backup…** to select the backup
under `\\wsl.localhost\` or `\\wsl$\`. Only the native picker can select a WSL backup.
Restore only reads it and gives one of the two files another name.

## The desktop app

| Screen | What it shows |
| --- | --- |
| Today | What wants doing: closing soon, appointments (next steps), follow-ups due |
| Leads | Leads, with Dismissed and Filtered views |
| Drafts | Drafts, with a Deadlines view |
| Pipeline | Sent Applications: Applied, Interviewing, Offer and Closed, and follow-ups due |
| Search all | Every Application, by company, title or person |
| More › Stats | Funnel, response rate, applied per week, by Track, close reasons, and the gaps that would unlock most roles |
| Profile | Your Contact, sections, jobs, projects and courses, each editable on its own; your CVs and their PDFs |
| More › Settings | What you are looking for, job boards, listing limits, Tracks and document lengths; then this computer’s appearance, reminders, folders, backup and export. Each name shows its current value |
| More › Help | The words and marks the app uses |

- **Add** a Lead (Title and Company required); Fetch the ad fills in the rest from a URL.
- **Edit** details, a next step and a Person; **Move** an Application to another Status
  (moving to Rejected or Withdrawn asks why, optionally); **Dismiss** a Lead or Draft. Select
  several rows to move them together.
- **Undo** (under More) reverses the last change.
- Settings change where you see them. Buttons and switches save at once; typed text shows **Save**
  once you edit it. Change the theme from **More** on any screen.
- A resume, cover letter or other file opens in your Editor. Set it under **More › Settings ›
  Folders and editor**. A terminal Editor such as `vi` cannot open from a browser; use a GUI one with
  a wait flag, such as `code --wait`. Choose a local program and keep the command within
  300 characters.
- The first time you open a file after updating, review the whole Editor command. Approve
  only a command you recognise. Rolecall asks again when it changes. Cancel keeps your settings.
- In Browser mode, in the older desktop window or after two cancellations in one run,
  run `rolecall approve-editor` in a terminal. Type `yes` only if you recognise the command and
  chose it yourself, then open the file again. If not, press Enter and change the Editor in Settings.
  Repeated spaces appear as `\x20`. If the command differs from the one in the app, set the Editor in Settings so the app and terminal use the same command.
- The app has no Build button and no keyboard shortcuts. Your AI client builds documents
  (`build_documents`, `build_cv`); the app lists and downloads the PDFs.
- It updates as files in the Workspace change. **Help**, under More, explains the words and
  marks the app uses.

### Connect your AI client

An AI client (Claude Code, Codex, Gemini CLI, opencode 2) starts `rolecall mcp` itself. Open
**Settings → Connect your AI client**, choose your client, and copy the command into a terminal.

Install the Plugin to use the **Rolecall skill**. Ask in ordinary language or invoke
`/rolecall:rolecall` in Claude Code. [Connect a Harness](harnesses.md)
has the command for each client, how to point one at another Workspace, and the Plugin install.

### The MCP server

`rolecall mcp` serves one Workspace over stdio only, so it opens no port, and it has no account.
Its tools capture a Lead from an ad, read your Profile, set a Fit, write and build a Document,
sweep your Sources and record manual searches. What the client reads is sent to your own AI
provider, as any other AI work is. Moving an Application, and any write that replaces your own
text, is marked so the client asks you first; replaced text is kept in `.previous/`. Tools and
their permissions are in [docs/reference/mcp.md](reference/mcp.md).

### Use Rolecall without a Harness

An AI client is optional. Without one:

- Set your Editor first (**More › Settings › Folders and editor**). If unset, Rolecall uses `$VISUAL`,
  then `$EDITOR`, then `vi`.
- Add a Lead (Title and Company required). The first Lead asks for a Track, a kind of role such
  as Nursing or Marketing. Paste the job ad into `jd.md` or add a URL.
- Move Applications as they progress. Edit also sets a next step (date and what it is) and a
  Person. Next steps show on Applied, Interviewing and Offer rows and in Stats.
- Drafts › Deadlines lists open Leads and Drafts by closing date.
- An Application with no news for 14 days (set under Settings › Reminders) shows Follow-up due.
- Stats shows your funnel (how many ever reached each Status; the views count where they are
  now), Response rate and applications per week. Closed means Rejected or Withdrawn; Dismissed
  is counted on its own.
- Write your Profile by hand from **Profile**. Under Experience, Projects and Education, each job,
  project or course has its own box: open a part, change it and save it.
- To build PDFs, write `resume.md` and `cover-letter.md` in the Application's folder and ask an
  AI client to build them, or run the build through MCP. The desktop app does not build.
  Documents are checked against your Profile, so keep it current.

### Your CV

A CV is a resume for no particular job, kept as `cv/general.md` (add others beside it). Ask your
AI client to write one (`write_cv`) and build it (`build_cv`); download the PDF from
Profile. See [SCHEMA.md](reference/SCHEMA.md#cv-cvs).

### Make your documents yours

Copy `plugin/templates/brand.typ`, `resume.typ` or `cover-letter.typ` into your Workspace's
`templates/` folder and edit the copy. A copy overrides the bundled file but no longer gets
Plugin fixes. `rolecall doctor` lists the overrides in use. See
[SCHEMA.md](reference/SCHEMA.md#templates-optional-document-template-overrides).

### Reminders

In Settings → Reminders, choose a time for deadlines, follow-ups, interviews
and assessments. Each starts off. Dates without a time use 9 am local time.
Desktop checks every 30 seconds while running, including when its browser
tab is closed. Quitting the server stops checks. No background service runs.

On reopening, Desktop can still alert until the scheduled minute ends.
Missed reminders from the past day appear under Reminders in the header
with links to their Applications. This list works even if notifications
are blocked. Linux uses `notify-send` and macOS uses `osascript`. The OS
can silence a notification without reporting an error.

An alert shows only its category. Desktop records each attempt, including
denials, under `reminders/` beside this machine’s config file. Changing
the lead time won’t repeat it. Moving the scheduled date creates a new alert.

## The CLI

The CLI runs MCP, exports, diagnostics and restore without opening a window. MCP, export and doctor
accept `--dir PATH`.

```sh
rolecall mcp                                          # MCP server over stdio for an AI client
rolecall export --format csv --out applications.csv   # or --format json; stdout without --out
rolecall export --ics --out rolecall.ics              # next steps and close dates
rolecall doctor                                       # checks the Workspace, privacy and tools; --fix makes it private
rolecall restore BACKUP NEW-DIR                       # restores a full backup to a new folder
rolecall --version                                    # prints the build version
```

## The config file

`config.toml` lives at `$XDG_CONFIG_HOME/rolecall/config.toml`, otherwise
`~/.config/rolecall/config.toml`. Rolecall writes it on first run, and **More › Settings** edits the
desktop keys in place, keeping your comments. If it has an error, `rolecall` and
`rolecall doctor` name the line and the reason.

```toml
workspace = "~/job-search"
editor = ""            # empty = $VISUAL, then $EDITOR, then vi
follow_up_days = 14
theme = "system"       # system, light or dark
text_size = 100        # 100 or 120 (percent)
compact_rows = false   # one-line list rows
plugin = ""            # path to rolecall/plugin; falls back to $ROLECALL_PLUGIN
```

`plugin` matters only when the executable is not beside its `plugin` folder.
`--dir` overrides `workspace` for one run. Running `rolecall` opens the desktop app.

## Browser mode (`--browser`)

If the native window or WebView misbehaves on your machine, or if you are running the `nogui`
build without GUI libraries, you can open the desktop app in your web browser using the hidden
`--browser` flag (omitted from `--help`):

```sh
rolecall --browser                # opens the desktop app in your default browser
rolecall --browser --no-open      # prints the link without opening a browser
rolecall --browser --dir ~/jobs   # opens another Workspace in your browser
```

Browser mode listens only on `127.0.0.1` until you press `Ctrl+C`. The printed link signs in
once; press Enter in the terminal for a new one, for example after closing the browser. Keep an
unused link private: it holds a secret that opens your Workspace.

## Privacy

Rolecall has no telemetry, hosted server, account or sync. Your data stays in your local
Workspace; keep it private. When your Harness works on your Profile, CV or job text, it sends
that content to your AI provider. See [ADR-0005](adr/0005-owner-data-never-leaves-the-workspace.md).

The Workspace is yours alone on this machine: folders `0700`, files `0600`. Rolecall runs with a
private umask, so what the app, the MCP server, the Editor and the build write stays private.
An AI client that writes files itself, or a script you run, uses your shell's umask;
`rolecall doctor` lists anything left readable by other users, and `rolecall doctor --fix` makes
it private.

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

