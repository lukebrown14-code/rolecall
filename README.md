# Rolecall

Track your job applications, deadlines and follow-ups in a private desktop app. Your data stays on your machine.

<p align="center">
    <a href="https://github.com/lukebrown14-code/rolecall/releases"><img src="https://img.shields.io/github/release/lukebrown14-code/rolecall.svg" alt="Latest Release"></a>
    <a href="https://github.com/lukebrown14-code/rolecall/actions/workflows/go.yml"><img src="https://github.com/lukebrown14-code/rolecall/actions/workflows/go.yml/badge.svg" alt="Build Status"></a>
    <a href="LICENSE"><img src="https://img.shields.io/github/license/lukebrown14-code/rolecall.svg" alt="MIT licence"></a>
</p>

![The Rolecall desktop app's Today view: follow-ups due on the left, the selected application's details on the right](docs/images/desktop-today.png)

## What it does

- **Tracks every job** from Lead or Shortlisted to Draft and Applied, then Interviewing, Offer, Accepted or Closed.
- **Shows what's next:** closing dates, booked interviews and follow-ups that are due.
- **Measures your search:** funnel, response rate and applications per week.
- **Works with your AI client (optional).** Claude Code, Codex, Gemini CLI or opencode can save a job ad as a Lead, write a tailored resume and cover letter, and build them to PDF.

Without an AI client, Rolecall is a tracker you fill in yourself.

## How it works

Rolecall is one program with two front ends. Both read and write the same local Workspace.

```mermaid
flowchart LR
    You((You))
    App["rolecall<br/>desktop app"]
    Client["Your AI client"]
    MCP["rolecall mcp"]
    WS[("Workspace<br/>~/.rolecall/workspace")]

    You -->|clicks| App
    You -->|chat| Client
    Client -->|tool calls| MCP
    App <--> WS
    MCP <--> WS
```

- **`rolecall`** opens the desktop app. You add, edit and move applications here.
- **`rolecall mcp`** lets an AI client work on your Workspace through [MCP](https://modelcontextprotocol.io). Rolecall has no AI of its own.
- **The Workspace** is a folder on your machine. It holds a SQLite database plus your documents as ordinary files.

The app and an AI client can run at the same time. Each locks the Workspace while it writes.

## Install

Rolecall 1.0 runs on Linux. **Macs stay on 0.x until v1.1**: the same command installs the newest 0.x release there, with its security and data fixes. On Windows, use WSL.

Arch Linux and Arch Linux ARM users can [build from a checkout](docs/handbook/setup/install.md#linux) until the first signed Arch packages are published.

On Ubuntu 24.04 or later, Debian 13, Arch Linux and Arch Linux ARM, the Rolecall 1.0 desktop is a system package. Before the installer asks for your administrator password, it checks with [Cosign](https://docs.sigstore.dev/quickstart/quickstart-cosign/) that this project made the package. If you don't have Cosign, the installer downloads it (about 60 MB), uses it once and deletes it.

**Linux or macOS:**

```sh
curl -fsSL https://raw.githubusercontent.com/lukebrown14-code/rolecall/main/scripts/install.sh | sh
```

Make sure `~/.local/bin` is on your `PATH`. Run the same command again to update.

For the older 0.x Linux desktop, install GTK4 and WebKitGTK 6.0.

| Distribution | Command |
| --- | --- |
| Arch Linux | `sudo pacman -S gtk4 webkitgtk-6.0` |
| Ubuntu 24.04+ / Debian 13+ | `sudo apt install libgtk-4-1 libwebkitgtk-6.0-4` |
| Fedora | `sudo dnf install gtk4 webkitgtk6.0` |

**To build PDFs**, also install `pandoc` and `typst` (and optionally `poppler`). On macOS: `brew install pandoc typst poppler`.

Other options are in [docs/handbook/setup/install.md](docs/handbook/setup/install.md): the `.dmg`, release tarballs, building the Arch `PKGBUILD` from source, a headless (`nogui`) build, and checking a download's signature.

## Quick start

1. Run `rolecall`, or open Rolecall from your app launcher. It creates your Workspace at `~/.rolecall/workspace`.
2. Open **Profile** and fill in your name and email.
3. Open **Leads** and choose **Add a Lead**. Type the job title and company, or paste the ad's URL and choose **Fetch the ad**.
4. As the application moves on, use **Move** to change its Status.

Existing Workspaces stay where they are. You can [copy yours to the default folder](docs/handbook/operations/backup-and-restore.md#move-to-the-default-folder).

Run `rolecall doctor` at any time to check your setup.

**Try the demo.** From a clone of this repo, open the fictional example Workspace in a temporary copy:

```sh
demo=$(mktemp -d) && cp -R examples/workspace/. "$demo/" && go run ./cmd/rolecall --dir "$demo"
```

## Connect your AI client

Your AI client starts `rolecall mcp` itself. Open **Settings → Connect your AI client**, choose Claude Code, Codex, Gemini CLI or opencode 2, and copy the command into a terminal.

[docs/harnesses.md](docs/harnesses.md) has the steps, the commands for a headless install, and how to replace an entry you added before.

### What the Rolecall skill can do

The Plugin adds a Rolecall skill to your AI client. Ask in plain language, or run `/rolecall:rolecall` in Claude Code.

| Stage | You can ask… |
| --- | --- |
| Set up | "Help me build my Profile from my CV." · "Bring over the jobs from my old tracker spreadsheet." |
| Find jobs | "Find platform engineering jobs around Melbourne." · "Save this job ad." · "What other roles could I target?" |
| Decide | "How well do I meet the requirements for the Acme role?" · "What should I strengthen in my resume?" |
| Apply | "Tailor my resume for Acme and build a PDF." · "Help me answer these application form questions." · "Apply for this role in my browser." |
| Follow through | "Which applications should I chase this week?" · "Draft a follow-up to Acme." · "Help me prepare for tomorrow's interview." |
| Remember | "Remember that I led 12 projects." · "Record the salary I gave Acme." |

The skill only reads and writes your Workspace through `rolecall mcp`. It asks before it moves an application, replaces your text or makes other destructive changes, and it submits an application in your browser only after you approve that one application.

## Privacy

- No account, telemetry, server or sync.
- Your Workspace is readable only by you (folders `0700`, files `0600`; on Windows, your account, the system and administrators).
- When your AI client reads your Profile or a job ad, it sends that text to your AI provider, as any AI work does.

## Documentation

Start at the [Rolecall handbook](docs/handbook/README.md) for a question-based index, or open a guide directly:

| Topic | Read |
| --- | --- |
| Question-based handbook index | [docs/handbook/README.md](docs/handbook/README.md) |
| All install options and verifying downloads | [docs/handbook/setup/install.md](docs/handbook/setup/install.md) |
| Workspaces, `config.toml`, CLI and browser mode | [docs/handbook/setup/configuration.md](docs/handbook/setup/configuration.md) · [browser-mode.md](docs/handbook/setup/browser-mode.md) |
| Screens, search, Profile, documents and AI guardrails | [tracking](docs/handbook/features/tracking-applications.md) · [search](docs/handbook/features/job-search-and-tracks.md) · [profile](docs/handbook/features/profile-and-trusted-links.md) · [documents](docs/handbook/features/documents-and-templates.md) · [guardrails](docs/handbook/features/ai-guardrails-and-handoff.md) |
| Backups, upgrades, rollback and troubleshooting | [backup](docs/handbook/operations/backup-and-restore.md) · [upgrade](docs/handbook/operations/upgrade-and-rollback.md) · [troubleshooting](docs/handbook/operations/troubleshooting.md) |
| Connecting an AI client | [docs/harnesses.md](docs/harnesses.md) |
| Architecture, MCP contract and Workspace schema | [system-overview.md](docs/handbook/architecture/system-overview.md) · [mcp.md](docs/reference/mcp.md) · [SCHEMA.md](docs/reference/SCHEMA.md) |

### Make your documents yours

To override the bundled PDF styling (`brand.typ`, `resume.typ`, or `cover-letter.typ`) in a Workspace, see [Make your documents yours](docs/handbook/features/documents-and-templates.md#make-your-documents-yours).

## Contributing

[Find code by feature](internal/README.md) or read the [contributing guide](CONTRIBUTING.md). Report security issues through the [security policy](SECURITY.md). Found a bug or want a feature? [Open an issue](https://github.com/lukebrown14-code/rolecall/issues).

## License

[MIT](LICENSE)
