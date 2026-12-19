# Rolecall

Track job applications, deadlines and follow-ups in your browser. Rolecall runs locally, with or without an AI client.

<p align="center">
    <a href="https://github.com/lukebrown14-code/rolecall/releases"><img src="https://img.shields.io/github/release/lukebrown14-code/rolecall.svg" alt="Latest Release"></a>
    <a href="https://github.com/lukebrown14-code/rolecall/actions/workflows/go.yml"><img src="https://github.com/lukebrown14-code/rolecall/actions/workflows/go.yml/badge.svg" alt="Build Status"></a>
    <a href="LICENSE"><img src="https://img.shields.io/github/license/lukebrown14-code/rolecall.svg" alt="MIT licence"></a>
</p>

## What is it?

Rolecall tracks each Application from Lead to Draft to Applied and on to an Interview, an Offer
or a close, and shows where everything stands: what is due for a follow-up, which interviews are
booked, and how your search is converting. Every Application is a plain folder of Markdown and
YAML in a private git repository on your machine. It comes as two commands:

- **`rolecall serve`** opens the desktop app in your browser, served on this machine only. You
  read, add, edit, move and dismiss Applications there.
- **`rolecall mcp`** is an [MCP](https://modelcontextprotocol.io) server over stdio that an AI
  client starts itself. Through it the client captures a Lead from a job ad, sets a Fit, writes a
  tailored resume and cover letter checked against your Profile, and builds them to PDF.

Rolecall has no AI of its own: you bring your own AI client, called the Harness (Claude Code,
Codex, Gemini CLI or opencode). It sees only what its tools return, and can write only what
[SCHEMA.md](SCHEMA.md#who-may-change-what) lets an agent write. Without an AI client, Rolecall is
a tracker you fill in yourself.

```mermaid
flowchart LR
    You((You))
    App["rolecall serve<br/>desktop app"]
    Client["Your AI client<br/>+ Rolecall Plugin"]
    MCP["rolecall mcp<br/>stdio"]
    WS[("Workspace<br/>Markdown and YAML")]

    You -->|browser| App
    You -->|chat| Client
    Client -->|tool calls| MCP
    App <-->|reads, writes| WS
    MCP <-->|reads, writes| WS
```

Both programs lock the Workspace while they write, so the app and a client can run together.

## Installation

macOS and Linux are supported. On Windows, use WSL.

**No release yet ships the desktop app and the MCP server.** The install script and
`go install ...@latest` below give v0.7.4: the terminal app only, with no `rolecall serve` or
`rolecall mcp`. To get them, [build from source](#build-from-source).

### Build from source

Needs Go 1.21 or newer (Go fetches the toolchain Rolecall needs) and git.

```sh
git clone https://github.com/lukebrown14-code/rolecall.git
cd rolecall
go build -o rolecall ./cmd/rolecall
mkdir -p ~/.local/bin && ln -sf "$PWD/rolecall" ~/.local/bin/rolecall
```

- Make sure `~/.local/bin` is on your `PATH`: an AI client starts `rolecall mcp` by name.
- Keep the clone. The executable finds the Plugin in the `plugin` folder beside it, through the
  link. To update, `git pull` and run `go build` again.
- Building a resume or cover letter to PDF needs `pandoc` and `typst` on your `PATH`, and uses
  `pdftotext` (poppler) when present. On macOS: `brew install pandoc typst poppler`. Python is
  not needed for it.
- Check the result with `rolecall --version` (a source build reports `dev`) and
  `rolecall doctor`.

### Install script (v0.7.4, terminal app only)

No Go needed:

```sh
curl -fsSL https://raw.githubusercontent.com/lukebrown14-code/rolecall/main/scripts/install.sh | sh
```

The script downloads the latest release, verifies its checksum, and installs Rolecall with the
Plugin to `~/.local/bin/rolecall`; make sure `~/.local/bin` is on your `PATH`. Run it again to
update (your Workspace and settings are kept). Set `ROLECALL_VERSION=v0.7.4` to pick a release or
`ROLECALL_PREFIX=/usr/local` to install elsewhere. Until a release includes them, it installs
neither `rolecall serve` nor `rolecall mcp`.

#### Verify a download

From v0.8.0 each release carries a signed `checksums.txt`, a build provenance attestation and an
SBOM (`<archive>.sbom.json`, what the archive contains). To check an archive you downloaded,
either ask GitHub where it was built:

```sh
gh attestation verify rolecall_linux_amd64.tar.gz --repo lukebrown14-code/rolecall
```

or, with [cosign](https://docs.sigstore.dev/cosign/system_config/installation/) and the release's
`checksums.txt` and `checksums.txt.sigstore.json` beside it, check the signature and then the
checksum (on macOS, `shasum -a 256` in place of `sha256sum`):

```sh
cosign verify-blob checksums.txt --bundle checksums.txt.sigstore.json \
  --certificate-identity-regexp '^https://github\.com/lukebrown14-code/rolecall/\.github/workflows/release\.yml@refs/tags/v' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
sha256sum --ignore-missing -c checksums.txt
```

Or download `rolecall_<os>_<arch>.tar.gz` from the [releases][releases] page, extract it, and keep
the `rolecall` executable next to its `plugin` folder.

### Go

```sh
go install github.com/lukebrown14-code/rolecall/cmd/rolecall@latest
```

Needs Go 1.21 or newer. This installs only the executable, and today it is v0.7.4: no `serve`,
no `mcp`. Put `$(go env GOPATH)/bin` on your `PATH`.

[releases]: https://github.com/lukebrown14-code/rolecall/releases

## Getting started

[Build from source](#build-from-source) for the desktop app. Then create your first Workspace
and open it in your browser.

```sh
rolecall init ~/jobs
rolecall serve
```

1. Open **More › Profile** and choose Fill in Contact. Enter your name and email.
2. In **Leads**, choose Add a Lead. Enter the job title and company, or paste a URL and
   choose Fetch the ad. Review the details and choose Add Lead.
3. When you start preparing your application, use **Move** to change its Status to Draft.

You can [keep tracking jobs by hand](#use-rolecall-without-a-harness). For help preparing
documents, [connect your AI client](#connect-your-ai-client) and ask Rolecall to help draft your Profile.

`rolecall serve` listens only on `127.0.0.1`. Keep the printed link private. It grants access
until you press `Ctrl+C` to stop the server. Use `--no-open` to print the link without opening a browser.

### Managing Workspaces

`rolecall init` creates a private Git repository in `./rolecall` unless you specify a path.
It records your first Workspace in [`config.toml`](#the-config-file). Creating another
Workspace keeps your existing default.

- Open another Workspace once with `rolecall serve --dir ~/other-jobs`.
- Create a new default Workspace with `rolecall init --switch ~/other-jobs`.

Until you add a Lead, the app lists the setup steps left. Add Tracks and a Search area later
under **More › Settings**. `rolecall doctor` checks your setup and `rolecall --help` lists every
command.

### Try the demo

Open the fictional showcase Workspace (one Owner, Applications at every
Status, built PDFs) from a source checkout:

```sh
demo=$(mktemp -d) && cp -R examples/workspace/. "$demo/" && go run ./cmd/rolecall serve --dir "$demo"
```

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
`/rolecall:rolecall` in Claude Code. [Connect a Harness](docs/harnesses.md)
has the command for each client, how to point one at another Workspace, and the Plugin install.

### The MCP server

`rolecall mcp` serves one Workspace over stdio only, so it opens no port, and it has no account.
Its tools capture a Lead from an ad, read your Profile, set a Fit, write and build a Document,
sweep your Sources and record manual searches. What the client reads is sent to your own AI
provider, as any other AI work is. Moving an Application, and any write that replaces your own
text, is marked so the client asks you first; replaced text is kept in `.previous/`. Tools and
their permissions are in [docs/mcp.md](docs/mcp.md).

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
- Write your Profile by hand in `profile/master-profile.md`, which `init` creates with a how-to
  under each heading, or from More › Profile.
- To build PDFs, write `resume.md` and `cover-letter.md` in the Application's folder and ask an
  AI client to build them, or run the build through MCP. The desktop app does not build.
  Documents are checked against your Profile, so keep it current.

### Your CV

A CV is a resume for no particular job, kept as `cv/general.md` (add others beside it). Ask your
AI client to write one (`write_cv`) and build it (`build_cv`); download the PDF from More ›
Profile. See [SCHEMA.md](SCHEMA.md#cv-cvs).

### Make your documents yours

Copy `plugin/templates/brand.typ`, `resume.typ` or `cover-letter.typ` into your Workspace's
`templates/` folder and edit the copy. A copy overrides the bundled file but no longer gets
Plugin fixes. `rolecall doctor` lists the overrides in use. See
[SCHEMA.md](SCHEMA.md#templates-optional-document-template-overrides).

## Back up or restore a Workspace

In **Settings → This machine**, enter the full path of a new folder outside
the Workspace and choose **Save backup**. Finish external editor changes first.
Keep the entire folder private. It contains unencrypted records, private Profile
content, managed files, submitted copies and version history. Transfer hidden
files too, and preserve modification times for PDF freshness checks. Machine
settings, Git history and the original migration recovery folder stay behind.
CSV, JSON and calendar exports cannot restore a Workspace.

Choose **Restore a copy** with the backup folder and a new destination.
If Desktop cannot open, use the same recovery operation from a terminal.

```sh
rolecall restore ~/backups/rolecall-december ~/rolecall-recovered
rolecall --dir ~/rolecall-recovered
```

Restore checks file contents and database integrity before publishing the new
folder. It leaves the current Workspace and default location unchanged.
Only restore trusted backups. Checksums detect damage but do not prove origin.

## The CLI

These commands read the Workspace without changing it; each takes `--dir PATH`.

```sh
rolecall now                  # 2 follow-ups due | 1 next step within 7 days | 3 closing within 7 days
rolecall now --days 3 --list  # one tab-separated line per item
rolecall export --format csv --out applications.csv   # or --format json; stdout without --out
rolecall export --ics --out rolecall.ics              # next steps and close dates
rolecall doctor               # checks the Workspace, privacy and tools; --fix makes it private
```

### Status lines and cron

`rolecall now` prints nothing when nothing is due, so it fits a status line or cron:

```sh
set -g status-right '#(rolecall now) %H:%M'   # tmux
0 9 * * 1-5  rolecall now --dir ~/rolecall    # cron mails only when there is output
```

### Moving from a script

`rolecall move FOLDER STATUS` (for example `rolecall move jobs/SWE/acme applied`) moves an
Application the same way the app does. Applied is refused while its PDFs are not built, unless
you add `--force`. Moving to Applied saves what you sent in `sent/`, with a `manifest.yml`;
`--application-id ACME-4821` (before the folder) records the employer's reference in it.

### Python scripts

A few Plugin scripts remain, and need Python 3.9 or later: `import_csv.py` (import a spreadsheet
of past applications), `meta.py create`, `migrate.py` (a one-time upgrade of an old Workspace)
and `sync-github.py`. See [plugin/README.md](plugin/README.md).

**Warning:** `import_csv.py`, `meta.py create` and `migrate.py` take no Workspace lock. Stop
`rolecall serve` and any AI client using `rolecall mcp` while they run, so nothing else writes to
the Workspace meanwhile.

## The config file

`config.toml` lives at `$XDG_CONFIG_HOME/rolecall/config.toml`, otherwise
`~/.config/rolecall/config.toml`. `rolecall init` writes it, and **More › Settings** edits the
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

## Privacy

Rolecall has no telemetry, hosted server, account or sync. Your data stays in your local
Workspace; keep it private. When your Harness works on your Profile, CV or job text, it sends
that content to your AI provider. See [ADR-0005](docs/adr/0005-owner-data-never-leaves-the-workspace.md).

The Workspace is yours alone on this machine: folders `0700`, files `0600`. Rolecall runs with a
private umask, so what the app, the MCP server, the Editor, git and the build write stays private.
An AI client that writes files itself, or a script you run, uses your shell's umask;
`rolecall doctor` lists anything left readable by other users, and `rolecall doctor --fix` makes
it private.

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md). The Workspace file contract is [SCHEMA.md](SCHEMA.md), and
security reports go through the [security policy](SECURITY.md).

## Feedback

Found a bug or want a feature? [Open an issue](https://github.com/lukebrown14-code/rolecall/issues).

## License

[MIT](LICENSE)

### Desktop reminders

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
