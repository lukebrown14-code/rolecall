# Rolecall

Track job applications, deadlines and follow-ups in a local desktop app. Rolecall runs on your machine, with or without an AI client.

<p align="center">
    <a href="https://github.com/lukebrown14-code/rolecall/releases"><img src="https://img.shields.io/github/release/lukebrown14-code/rolecall.svg" alt="Latest Release"></a>
    <a href="https://github.com/lukebrown14-code/rolecall/actions/workflows/go.yml"><img src="https://github.com/lukebrown14-code/rolecall/actions/workflows/go.yml/badge.svg" alt="Build Status"></a>
    <a href="LICENSE"><img src="https://img.shields.io/github/license/lukebrown14-code/rolecall.svg" alt="MIT licence"></a>
</p>

## What is it?

Rolecall tracks each Application from Lead to Draft to Applied and on to an Interview, an Offer
or a close, and shows where everything stands: what is due for a follow-up, which interviews are
booked, and how your search is converting. A private Workspace on your machine stores structured
records in `rolecall.sqlite` and keeps Documents and attachments as portable files. Two commands
provide the main interfaces:

- **`rolecall`** opens the desktop app in a native window, backed by a local server on this
  machine only. You read, add, edit, move and dismiss Applications there.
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
    App["rolecall<br/>desktop app"]
    Client["Your AI client<br/>+ Rolecall Plugin"]
    MCP["rolecall mcp<br/>stdio"]
    WS[("Workspace<br/>SQLite and managed files")]

    You -->|window| App
    You -->|chat| Client
    Client -->|tool calls| MCP
    App <-->|reads, writes| WS
    MCP <-->|reads, writes| WS
```

Both programs lock the Workspace while they write, so the app and a client can run together.

## Installation

macOS and Linux are supported. On Windows, use WSL.

### macOS

Rolecall ships as one Universal `Rolecall.app` (Apple Silicon and Intel, macOS 12 or later) in a
`.dmg`. It needs no extra libraries.

#### Install script

```sh
curl -fsSL https://raw.githubusercontent.com/lukebrown14-code/rolecall/main/scripts/install.sh | sh
```

The script downloads `rolecall_macos_universal.dmg`, verifies its SHA-256 checksum, copies
`Rolecall.app` to `/Applications` (or `~/Applications` when `/Applications` is not writable) and
links `~/.local/bin/rolecall` to the executable inside the app, so `rolecall mcp` works from a
terminal and finds the bundled Plugin (make sure `~/.local/bin` is on your `PATH`). Run it again to
update: the new app is copied beside the old one, must run (`rolecall --version`), and only then
replaces it, so a failed or interrupted update keeps the old app. `ROLECALL_VERSION`, `ROLECALL_PREFIX` (where the `rolecall` link goes) and
`ROLECALL_APP_DIR` (where the app goes) change the defaults; `ROLECALL_VARIANT=nogui` installs the
MCP-only tarball instead, with no app.

#### Download the `.dmg`

Open `rolecall_macos_universal.dmg` from the [releases][releases] page and drag `Rolecall.app` to
Applications. To get `rolecall` on your `PATH` as well:

```sh
sudo ln -sf /Applications/Rolecall.app/Contents/MacOS/rolecall /usr/local/bin/rolecall
```

#### Opening the app the first time

Release builds are ad-hoc signed, not yet notarized by Apple, so macOS blocks a downloaded copy on
first launch. Either:

- Control-click (right-click) `Rolecall.app`, choose **Open**, then **Open** again; or
- Remove the quarantine flag: `xattr -dr com.apple.quarantine /Applications/Rolecall.app`. On macOS
  15 and later, if **Open** is not offered, allow it under System Settings > Privacy & Security >
  **Open Anyway**.

Installing with the script avoids the prompt. Releases signed with a Developer ID and notarized
open without this step.

### Linux

#### Runtime libraries

The Linux desktop app uses GTK4 and WebKitGTK 6.0. Install the runtime libraries for your
distribution before launching the desktop build (or install the `nogui` build below on headless
machines and bare WSL, which needs no GUI libraries):

- **Arch Linux (`x86_64` and `aarch64`):** `sudo pacman -S gtk4 webkitgtk-6.0`
- **Ubuntu 24.04+ / Debian 13+:** `sudo apt install libgtk-4-1 libwebkitgtk-6.0-4`
- **Fedora:** `sudo dnf install gtk4 webkitgtk6.0`

#### Install script

No Go needed:

```sh
curl -fsSL https://raw.githubusercontent.com/lukebrown14-code/rolecall/main/scripts/install.sh | sh
```

The script downloads the latest release for your architecture (`amd64` or `arm64`), verifies its
SHA-256 checksum, installs `rolecall` and `plugin/` under `~/.local/share/rolecall`, symlinks
`~/.local/bin/rolecall` (make sure `~/.local/bin` is on your `PATH`), and installs the desktop
launcher entry (`~/.local/share/applications/dev.rolecall.Rolecall.desktop`) and SVG icon
(`~/.local/share/icons/hicolor/scalable/apps/dev.rolecall.Rolecall.svg`). Afterwards Rolecall
appears in your application launcher and `rolecall mcp` finds the Plugin automatically. Run it
again to update (your Workspace and settings are kept).

An update unpacks the new release next to the old one, checks that its binary runs
(`rolecall --version`) and that the Plugin is present, and only then swaps it in. If the check fails
or the script is interrupted, the previous install stays, or comes back the next time you run the
script. The desktop build needs the GTK and WebKit libraries above to pass the check; without them
the script stops and leaves your install alone. Installing the `nogui` variant over a desktop
install removes the launcher entry and icon the desktop install added (an entry you edited is kept,
with a note); installing the desktop build again restores them.

Environment options:

- `ROLECALL_VARIANT=nogui` installs the pure-Go MCP-only build (`rolecall_nogui_linux_<arch>.tar.gz`)
  with no GTK or WebKit dependency — useful on headless servers and bare WSL:
  ```sh
  curl -fsSL https://raw.githubusercontent.com/lukebrown14-code/rolecall/main/scripts/install.sh | ROLECALL_VARIANT=nogui sh
  ```
- `ROLECALL_VERSION=v0.8.0` pins a specific release tag.
- `ROLECALL_PREFIX=/usr/local` installs under a different prefix.

#### Release tarballs

Each release publishes native Linux tarballs on the [releases][releases] page for both `amd64`
and `arm64`:

- **Desktop app + MCP (`rolecall_linux_amd64.tar.gz`, `rolecall_linux_arm64.tar.gz`):** contains
  `rolecall`, `plugin/`, `dev.rolecall.Rolecall.desktop`, `dev.rolecall.Rolecall.svg`, `LICENSE`
  and `README.md`. Extract it, keep `rolecall` beside `plugin/` (symlink `~/.local/bin/rolecall`
  to it), and copy the `.desktop` file to `~/.local/share/applications/` and the SVG icon to
  `~/.local/share/icons/hicolor/scalable/apps/` for a launcher entry.
- **MCP-only (`rolecall_nogui_linux_amd64.tar.gz`, `rolecall_nogui_linux_arm64.tar.gz`):** pure-Go
  binary built with `CGO_ENABLED=0 -tags nogui` plus `plugin/`, `LICENSE` and `README.md`. Supports
  `rolecall mcp`, `rolecall doctor`, `rolecall export`, `rolecall restore`, and browser mode (`rolecall --browser`) with
  no GUI libraries installed.

#### Arch Linux (`PKGBUILD`)

An in-repo `PKGBUILD` at [packaging/arch/PKGBUILD](packaging/arch/PKGBUILD) supports `aarch64`
(Arch Linux ARM) and `x86_64`, declares `gtk4` and `webkitgtk-6.0` (plus optional `pandoc`,
`typst` and `poppler`), and installs `/usr/bin/rolecall` (linked to `/usr/share/rolecall/rolecall`
beside `/usr/share/rolecall/plugin`), the `.desktop` entry and the SVG icon:

```sh
cd packaging/arch
makepkg -si
```

#### Verify a download

The install script always checks the archive's SHA-256 against the release's `checksums.txt`. If
`cosign` is installed it also verifies the signature on `checksums.txt` and stops if it fails; without
`cosign` it prints that only the checksum was checked, which shows the download is intact but not who
built it. Releases before v0.8.0 have no signature, and the script says so.

From v0.8.0 each release carries a signed `checksums.txt`, a build provenance attestation and an
SBOM (`<archive>.sbom.json`, what the archive contains) covering every release artifact. To check
an archive you downloaded, either ask GitHub where it was built:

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

### Build from source

Needs Go 1.21 or newer (Go fetches the toolchain Rolecall needs) and git. On Linux, building the
native desktop app also requires CGo development packages for GTK4 and WebKitGTK 6.0:

- **Arch Linux:** `sudo pacman -S gtk4 webkitgtk-6.0 pkgconf`
- **Ubuntu 24.04+ / Debian 13+:** `sudo apt install pkg-config libgtk-4-dev libwebkitgtk-6.0-dev`
- **Fedora:** `sudo dnf install pkgconf-pkg-config gtk4-devel webkitgtk6.0-devel`

```sh
git clone https://github.com/lukebrown14-code/rolecall.git
cd rolecall
go build -o rolecall ./cmd/rolecall
mkdir -p ~/.local/bin && ln -sf "$PWD/rolecall" ~/.local/bin/rolecall
```

To build the MCP-only binary without GUI headers, run `CGO_ENABLED=0 go build -tags nogui -o rolecall ./cmd/rolecall`.

- Make sure `~/.local/bin` is on your `PATH`: an AI client starts `rolecall mcp` by name.
- Keep the clone. The executable finds the Plugin in the `plugin` folder beside it, through the
  link. To update, `git pull` and run `go build` again.
- Building a resume or cover letter to PDF needs `pandoc` and `typst` on your `PATH`, and uses
  `pdftotext` (poppler) when present. On macOS: `brew install pandoc typst poppler`. Python is
  not needed for it.
- Check the result with `rolecall --version` (a source build reports `dev`) and
  `rolecall doctor`.

### Go

```sh
go install github.com/lukebrown14-code/rolecall/cmd/rolecall@latest
```

Needs Go 1.21 or newer (and on Linux, the GTK4/WebKitGTK 6.0 development headers above, or pass
`-tags nogui` with `CGO_ENABLED=0`). This installs only the executable, without the bundled Plugin.
Put `$(go env GOPATH)/bin` on your `PATH`.

[releases]: https://github.com/lukebrown14-code/rolecall/releases

## Getting started

Install Rolecall (or [build from source](#build-from-source)), then launch it from your
application launcher or terminal:

```sh
rolecall
```

On first run, Rolecall creates a private Workspace with its own local Git repository at
`~/rolecall` and records it in [`config.toml`](#the-config-file).

1. Open **More › Profile** and choose Fill in Contact. Enter your name and email.
2. In **Leads**, choose Add a Lead. Enter the job title and company, or paste a URL and
   choose Fetch the ad. Review the details and choose Add Lead.
3. When you start preparing your application, use **Move** to change its Status to Draft.

You can [keep tracking jobs by hand](#use-rolecall-without-a-harness). For help preparing
documents, [connect your AI client](#connect-your-ai-client) and ask Rolecall to help draft your Profile.

### Managing Workspaces

- Switch to another Workspace, or create a new one, from **More › Settings › This machine**
  (**Switch Workspace…**).
- Open another Workspace for one run with `rolecall --dir ~/other-jobs`.

Until you add a Lead, the app lists the setup steps left. Add Tracks and a Search area later
under **More › Settings**. `rolecall doctor` checks your setup and `rolecall --help` lists the
remaining CLI commands.

### Try the demo

Open the fictional showcase Workspace (one Owner, Applications at every
Status, built PDFs) from a temporary copy so migration and edits leave the
checked-in examples intact:

```sh
demo=$(mktemp -d) && cp -R examples/workspace/. "$demo/" && go run ./cmd/rolecall --dir "$demo"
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
- Write your Profile by hand from **More › Profile**.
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

## Upgrade, pin a version and roll back

Treat an upgrade as one-way and keep a copy so you can go back. Rolling back means restoring data
that an older release can read. Installing the older binary does not do that.

### Before you upgrade

1. Quit Rolecall and any AI client running `rolecall mcp`, so no older writer is running when the new
   release imports or upgrades the Workspace.
2. Save a backup (see above) and keep that folder. It is your rollback point.
3. If you still have a Workspace from before v1 (it has `workspace.json` and no `rolecall.sqlite`),
   also copy the whole folder, hidden files included (`cp -a ~/rolecall ~/rolecall-before-v1`). The
   first v1 start imports it once. Backups saved by v1 hold `rolecall.sqlite`, which releases up to
   v0.7.4 cannot read.

### What an older release does with a newer Workspace

- **Workspace versions:** `rolecall.sqlite` records a Workspace version. v1 releases before the
  schema ladder (ADR-0018) wrote version 1. Releases with the ladder write version 2, and a writer
  (the Desktop app or `rolecall mcp`) upgrades a version 1 database the first time it opens it.
  Upgrades only move forward.
- **An older release opening a newer database** is refused before anything is written:
  `rolecall.sqlite was written by a newer Rolecall (Workspace version N; this Rolecall reads up to
  version M). Install that Rolecall again, or restore a backup made with this one`. A v1 release from
  before the ladder reports `incomplete or unsupported Workspace version` instead.
- **`doctor` and `export` on a database that still needs upgrading** never upgrade it. They stop with
  `rolecall.sqlite is from an older Rolecall (Workspace version N; this Rolecall uses version M). Open
  the Workspace once in Rolecall to upgrade it, then retry`.
- **v0.7.4 and earlier (before the SQLite Workspace):** these releases have no code that reads
  `rolecall.sqlite`. Pointed at a migrated Workspace, they read only the old files, which Rolecall
  stops updating at the import (see [SCHEMA.md](SCHEMA.md)). Status changes, new Applications and
  Profile edits made since then are not there, and anything you add is never read back by v1.
  Managed Documents under `jobs/` are still ordinary files, so later edits to them are visible.

### Roll back

Keep the current Workspace folder as it is. It is the only place the newest edits live.

1. Quit Rolecall and any AI client running `rolecall mcp`.
2. Install the release you want, such as
   `curl -fsSL https://raw.githubusercontent.com/lukebrown14-code/rolecall/main/scripts/install.sh | ROLECALL_VERSION=v0.7.4 sh`,
   and check it with `rolecall --version`.
3. Make a separate copy of the data that release can read. Never reuse the current folder.
   - **Back to a v1 release:** `rolecall restore ~/backups/before-upgrade ~/rolecall-rollback`.
     Restore refuses a folder that already exists and checks the backup before it publishes it.
     Use the release that saved the backup, since only that one is known to read it.
   - **Back to v0.7.4 or earlier:** copy `~/rolecall-before-v1`, the copy you made before the first
     v1 start. Failing that, copy the contents of the Workspace's `.rolecall-original/` folder
     (the records and files as they were at the import) into a new folder.
4. Start the old release on the copy: `rolecall --dir ~/rolecall-rollback`. Check that your
   Applications are there. Edits made after the backup or the import are not in the copy. Copy them
   over by hand from the retained Workspace if you need them.
5. When you upgrade again, open the retained Workspace, not the copy. Two folders that both received
   edits are two histories, and Rolecall never merges old records into a live database.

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
one-time upgrade of an old Workspace) and `sync-github.py`. See [plugin/README.md](plugin/README.md).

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

## Troubleshooting

### Browser mode fallback (`--browser`)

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
