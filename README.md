# Rolecall

Track job applications, deadlines and follow-ups in your terminal. Your files stay on your machine.

<p align="center">
    <a href="https://github.com/lukebrown14-code/rolecall/releases"><img src="https://img.shields.io/github/release/lukebrown14-code/rolecall.svg" alt="Latest Release"></a>
    <a href="https://github.com/lukebrown14-code/rolecall/actions/workflows/go.yml"><img src="https://github.com/lukebrown14-code/rolecall/actions/workflows/go.yml/badge.svg" alt="Build Status"></a>
    <a href="LICENSE"><img src="https://img.shields.io/github/license/lukebrown14-code/rolecall.svg" alt="MIT licence"></a>
</p>

<p align="center">
    <img src="docs/demo.gif" width="800" alt="Rolecall moving between screens, reading a Draft's Resume and moving it to Applied">
</p>

Rolecall shows which jobs are closing soon, who to follow up with and what’s next for each
interview. Each Application has its own folder in a private local Git repository called a
Workspace. You can read and edit the Markdown and YAML files in any editor.

You can track your whole search by hand. If you use Claude Code, Codex, Gemini CLI or opencode,
the optional [Rolecall Plugin](#connect-your-harness) helps your assistant assess fit and draft
a tailored resume and cover letter from your Profile.

## Quick start

On macOS, Linux or Windows with WSL, [install Rolecall](#installation) and make sure
`~/.local/bin` is on your `PATH`. Then create your first Workspace and open it.

```sh
rolecall init ~/jobs
rolecall
```

1. Enter your name and email, or press `Esc` to skip for now.
2. Press `a` to add a Lead. Enter the job title and company, then choose a Track (a type of
   role, such as Nursing or Marketing). Add the job ad’s URL so you can reopen it with `w`.
3. Select the Lead and press `m` to move it to Draft when you start preparing your application.
   Press `2` to see your Drafts.

Press `?` for help on any screen or `q` to quit. Run `rolecall` again to pick up where you left off.

### Try the demo

From a [source checkout](#build) with Go installed, explore the fictional applications from
the GIF. Changes you make here are saved in the example folder.

```sh
go run ./cmd/rolecall --dir ./examples/workspace
```

## Installation

This README covers the current source tree. Run `rolecall --help` to see which commands your
installed version supports. If a command such as `mcp` or `serve` is missing, [build from source](#build).

### Install script

The installer works without Go.

```sh
curl -fsSL https://raw.githubusercontent.com/lukebrown14-code/rolecall/main/scripts/install.sh | sh
```

The script downloads the latest release, verifies its checksum, and puts the command in
`~/.local/bin/rolecall` and the Plugin in `~/.local/share/rolecall/plugin`. Run it again to
update (your Workspace and settings are kept). Set `ROLECALL_VERSION=v0.3.0` to pick a release or
`ROLECALL_PREFIX=/usr/local` to install elsewhere.

#### Verify a download

Releases from v0.8.0 include a signed `checksums.txt`, a build provenance attestation and an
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

Needs Go 1.21 or newer (Go fetches the toolchain Rolecall needs). Put `$(go env GOPATH)/bin` on
your `PATH`.

```sh
go install github.com/lukebrown14-code/rolecall/cmd/rolecall@latest
```

This installs only the executable. For the Plugin, clone the repository and set `plugin` in
`config.toml` to the clone's `plugin` folder.

### Build

```sh
git clone https://github.com/lukebrown14-code/rolecall.git
cd rolecall
go build -o rolecall ./cmd/rolecall
```

The executable finds the Plugin in the `plugin` folder beside it.

[releases]: https://github.com/lukebrown14-code/rolecall/releases

## Managing Workspaces

With no path, `rolecall init` creates `./rolecall`. It records your first Workspace in
[`config.toml`](#the-config-file). Creating another Workspace keeps your existing default.

- Open a different Workspace once with `rolecall --dir ~/other-jobs`.
- Create a new Workspace and make it the default with `rolecall init --switch ~/other-jobs`.
- Run `rolecall doctor` to check your Workspace, permissions and installed tools.

## The TUI

Number keys switch screens; `←` `→` (or `s`) switch views; `j` `k` move through rows. `space`
opens the command palette and `?` shows full help for the current screen.

| Key | Action |
| --- | --- |
| `1` to `6` | Leads, Drafts, Pipeline (Applied through Closed), Stats, Profile, Settings (also `,`) |
| `a` | Add an Application |
| `v` / `Enter` | Open the selected Application's details |
| `m` | Move to another Status |
| `x` | Dismiss a Lead or Draft |
| `*` | Mark rows so `x` and `m` act on all of them |
| `u` | Undo the last move or recorded follow-up |
| `e` / `n` | Edit (the row's details, or the file on the current tab) / notes |
| `l` | Record that you followed up today |
| `f` / `p` / `F` | Ask the Harness to assess fit, prepare documents, or draft a follow-up |
| `b` / `d` | Build PDFs / copy them to your Downloads folder |
| `w` / `c` | Open the job ad's link / copy it |
| `/` | Filter by title or company |
| `t` / `T` | Next / previous Track filter |
| `q` | Quit |

Every key is listed under `?` in the app and in [the spec](docs/spec.md#keys).

### Connect your Harness

A Harness is your coding assistant. Follow [Connect a Harness](docs/harnesses.md) to install
the Plugin’s skills and configure the `f`, `p` and `F` keys. Then run `create-profile` in your
assistant to build your Profile. The Sweep and Search rules scripts need Python 3.9 or later.
Your assistant writes to the Workspace mostly through Rolecall’s
[MCP server](docs/harnesses.md#connect-the-mcp-server). Finding and importing jobs still use
the Plugin’s scripts.

### The MCP server

`rolecall mcp` is an MCP server that an AI client starts itself and works through: typed tools
to capture a Lead, read your Profile, set a Fit and write a Document. It speaks over stdio only,
so it opens no port, and it has no account. What the client reads is sent to your own AI
provider, as any other Harness work is. It can write only what
[SCHEMA.md](SCHEMA.md#who-may-change-what) allows an agent to write, and moving an Application
is marked so the client asks you first. Tools are in [docs/mcp.md](docs/mcp.md); how to connect
one is in [Connect a Harness](docs/harnesses.md#connect-the-mcp-server).

### Use Rolecall without a Harness

A Harness is optional. Without one:

- Set your Editor first (`6`, This machine, `e` on the Editor row). If unset, Rolecall uses
  `$VISUAL`, then `$EDITOR`, then `vi`. GUI editors need a wait flag, such as `code --wait`.
- Press `a` to add a Lead (Title and Company required). The first Lead asks for a Track, a kind
  of role such as Nursing or Marketing. Paste the job ad into `jd.md` or add a URL.
- Move Applications with `m`. Moving to Rejected or Withdrawn asks why (optional).
- `e` also sets a next step (date and what it is) and a contact. Next steps show on Applied,
  Interviewing and Offer rows and in Stats.
- On Drafts (`2`), `→` shows Deadlines: open Leads and Drafts by closing date.
- An Application with no news for 14 days (set in Settings) shows `⚑` Follow-up due. Press `l`
  once you have followed up.
- Stats (`4`) shows your funnel (how many ever reached each Status; the tabs count where they
  are now), Response rate and applications per week. Closed means Rejected or Withdrawn;
  Dismissed is counted on its own.
- Write your Profile by hand in `profile/master-profile.md`, which `init` creates with a how-to
  under each heading. On Profile (`5`), `c` edits your Contact and `e` the rest.
- To build PDFs, install the Plugin with `typst`, `pandoc` and `python3` on your `PATH`. Write
  `resume.md` and `cover-letter.md` in the Application's folder and press `b`. Documents are
  checked against your Profile, so keep it current.

### Your CV

A CV is a resume for no particular job, kept as `cv/general.md` (add others beside it). Ask your
Harness to write one, then build it with `b` on the Profile screen (`5`). See
[SCHEMA.md](SCHEMA.md#cv-cvs).

### Make your documents yours

Copy `plugin/templates/brand.typ`, `resume.typ` or `cover-letter.typ` into your Workspace's
`templates/` folder and edit the copy. A copy overrides the bundled file but no longer gets
Plugin fixes. `rolecall doctor` lists the overrides in use. See
[SCHEMA.md](SCHEMA.md#templates-optional-document-template-overrides).

## The CLI

These commands read the Workspace without changing it; each takes `--dir PATH`.

```sh
rolecall now                  # 2 follow-ups due | 1 next step within 7 days | 3 closing within 7 days
rolecall now --days 3 --list  # one tab-separated line per item
rolecall export --format csv --out applications.csv   # or --format json; stdout without --out
rolecall export --ics --out rolecall.ics              # next steps and close dates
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

### Browser preview

`rolecall serve` opens a local preview in your browser. The screens are placeholders.
Use the terminal app to view and edit Applications.

Use `rolecall serve --no-open` to print the link without opening a browser. Keep the link
private because it grants access for the session. Press `Ctrl+C` in the terminal to stop the server.

## The config file

`config.toml` lives at `$XDG_CONFIG_HOME/rolecall/config.toml`, otherwise
`~/.config/rolecall/config.toml`. `rolecall init` writes it, and Settings (`6`) edits it in place,
keeping your comments. If it has an error, `rolecall` and `rolecall doctor` name the line and the
reason.

```toml
workspace = "~/job-search"
editor = ""            # empty = $VISUAL, then $EDITOR, then vi
follow_up_days = 14
downloads = "~/Downloads"
harness = ""           # Handoff command template, e.g. 'claude "/rolecall:{skill} {dir}"'
plugin = ""            # path to rolecall/plugin; falls back to $ROLECALL_PLUGIN
inherit_terminal = false  # use the terminal's ANSI-16 colours, no painted background
ascii = false          # ASCII glyphs
compact_rows = false   # one-line list rows at wide sizes; z toggles it
```

`ROLECALL_THEME=dark` or `light` skips background detection, and `NO_COLOR` turns colour off.
`--dir` overrides `workspace` for one run.

## Privacy

Rolecall has no telemetry, hosted server, account or sync. Your data stays in your local
Workspace; keep it private. When your Harness works on your Profile, CV or job text, it sends
that content to your AI provider. See [ADR-0005](docs/adr/0005-owner-data-never-leaves-the-workspace.md).

The Workspace is yours alone on this machine: folders `0700`, files `0600`. Rolecall runs with a
private umask, so the Editor, git, the build and a Harness started from the app keep that. A Harness
you start yourself writes with your shell's umask; `rolecall doctor` lists anything left readable by
other users, and `rolecall doctor --fix` makes it private.

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md). The Workspace file contract is [SCHEMA.md](SCHEMA.md), and
security reports go through the [security policy](SECURITY.md).

## Feedback

Found a bug or want a feature? [Open an issue](https://github.com/lukebrown14-code/rolecall/issues).

## License

[MIT](LICENSE)
