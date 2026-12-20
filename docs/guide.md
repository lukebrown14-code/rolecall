# Using Rolecall

A tour of the desktop app, the CLI and the settings. To install, see [Install Rolecall](install.md).

## Workspaces

Rolecall keeps your data in a Workspace, `~/rolecall` by default.

- Switch to another Workspace, or create a new one, from **More › Settings › This machine**
  (**Switch Workspace…**).
- Open another Workspace for one run with `rolecall --dir ~/other-jobs`.

Until you add a Lead, the app lists the setup steps left. Add Tracks and a Search area later
under **More › Settings**. `rolecall doctor` checks your setup and `rolecall --help` lists the
remaining CLI commands.

## The desktop app

| Screen | What it shows |
| --- | --- |
| Today | What wants doing: closing soon, appointments (next steps), follow-ups due |
| Leads | Leads, with Dismissed and Filtered views |
| Drafts | Drafts, with a Deadlines view |
| Pipeline | Sent Applications: Applied, Interviewing, Offer and Closed, and follow-ups due |
| Search all | Every Application, by company, title or person |
| More › Stats | Funnel, response rate, applied per week, by Track, close reasons, and the gaps that would unlock most roles |
| More › Profile | Your Contact, Profile sections and CVs, each editable; PDFs of a CV download here |
| More › Settings | Appearance, Search, Rules, Sources, Documents, Tracking, This machine, and Help |

- **Add** a Lead (Title and Company required); Fetch the ad fills in the rest from a URL.
- **Edit** details, a next step and a Person; **Move** an Application to another Status
  (moving to Rejected or Withdrawn asks why, optionally); **Dismiss** a Lead or Draft. Select
  several rows to move them together.
- **Undo** (under More) reverses the last change.
- A resume, cover letter or other file opens in your Editor. Set it under **More › Settings ›
  This machine**. A terminal Editor such as `vi` cannot open from a browser; use a GUI one with
  a wait flag, such as `code --wait`.
- The app has no Build button and no keyboard shortcuts. Your AI client builds documents
  (`build_documents`, `build_cv`); the app lists and downloads the PDFs.
- It updates as files in the Workspace change. **Help**, under Settings, explains the words and
  marks the app uses.

### Connect your AI client

An AI client (Claude Code, Codex, Gemini CLI, opencode) starts `rolecall mcp` itself. Each adds
it with one command:

```sh
claude mcp add rolecall -- rolecall mcp     # also: codex, gemini, opencode; see below
```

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

- Set your Editor first (**More › Settings › This machine**). If unset, Rolecall uses `$VISUAL`,
  then `$EDITOR`, then `vi`.
- Add a Lead (Title and Company required). The first Lead asks for a Track, a kind of role such
  as Nursing or Marketing. Paste the job ad into `jd.md` or add a URL.
- Move Applications as they progress. Edit also sets a next step (date and what it is) and a
  Person. Next steps show on Applied, Interviewing and Offer rows and in Stats.
- Drafts › Deadlines lists open Leads and Drafts by closing date.
- An Application with no news for 14 days (set under Settings › Tracking) shows Follow-up due.
- Stats shows your funnel (how many ever reached each Status; the views count where they are
  now), Response rate and applications per week. Closed means Rejected or Withdrawn; Dismissed
  is counted on its own.
- Write your Profile by hand from **More › Profile**.
- To build PDFs, write `resume.md` and `cover-letter.md` in the Application's folder and ask an
  AI client to build them, or run the build through MCP. The desktop app does not build.
  Documents are checked against your Profile, so keep it current.

### Your CV

A CV is a resume for no particular job, kept as `cv/general.md` (add others beside it). Ask your
AI client to write one (`write_cv`) and build it (`build_cv`); download the PDF from More ›
Profile. See [SCHEMA.md](reference/SCHEMA.md#cv-cvs).

### Make your documents yours

Copy `plugin/templates/brand.typ`, `resume.typ` or `cover-letter.typ` into your Workspace's
`templates/` folder and edit the copy. A copy overrides the bundled file but no longer gets
Plugin fixes. `rolecall doctor` lists the overrides in use. See
[SCHEMA.md](reference/SCHEMA.md#templates-optional-document-template-overrides).

### Reminders

In Settings → Tracking, choose a time for deadlines, follow-ups, interviews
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

### Python scripts

A few Plugin scripts remain for folders from before v1. They need Python 3.9 or later: `import_csv.py`
(import a spreadsheet of past applications), `meta.py` (including `meta.py create`), `migrate.py` (a
one-time upgrade of an old Workspace) and `sync-github.py`. See [plugin/README.md](../plugin/README.md).

**They do not work on a v1 Workspace.** Every script refuses a folder that has `rolecall.sqlite` or
`.rolecall-original/`, and stops with `SQLite Workspace detected. Use rolecall mcp or Desktop.`
Rolecall creates both on the first v1 start, so run a script only on a pre-v1 folder, before that
start. In v1 use Desktop or `rolecall mcp` instead: Add or `capture_lead` for `meta.py create`,
`import_applications` for `import_csv.py`. Nothing replaces `sync-github.py` yet, so the GitHub
fact table in `profile/projects.md` is not refreshed in a v1 Workspace.

**Warning:** on a pre-v1 folder these scripts take no Workspace lock. Stop `rolecall` and any AI
client using `rolecall mcp` while they run, so nothing else writes to the folder meanwhile.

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
private umask, so what the app, the MCP server, the Editor, git and the build write stays private.
An AI client that writes files itself, or a script you run, uses your shell's umask;
`rolecall doctor` lists anything left readable by other users, and `rolecall doctor --fix` makes
it private.

