# Rolecall handbook

Rolecall tracks your job search locally through one Go binary with two front ends—the `rolecall` desktop app and `rolecall mcp` for your AI client—over one private SQLite and file Workspace.

```text
docs/handbook/
├─ setup/
│  ├─ install.md                      # macOS, Linux, nogui, PDF tools, and verifying downloads
│  ├─ configuration.md                # Workspaces, config.toml, GUI Editor, CLI, and privacy
│  └─ browser-mode.md                 # Headless or fallback browser mode (--browser)
├─ features/
│  ├─ tracking-applications.md        # Screens, Status moves, manual workflow, and reminders
│  ├─ job-search-and-tracks.md        # Tracks, Search area, Job boards, limits, and blockers
│  ├─ profile-and-trusted-links.md    # Contact/Headlines gates, Profile boxes, trusted links, and form answers
│  ├─ documents-and-templates.md      # Ready rules, CVs, attached PDFs, Typst templates, and sent/ packets
│  └─ ai-guardrails-and-handoff.md    # Guardrail modes, .rolecall-activity.log, and Desktop handoff
├─ operations/
│  ├─ backup-and-restore.md           # Moving to ~/.rolecall/workspace, saving, and restoring backups
│  ├─ upgrade-and-rollback.md         # Schema version ladder, automatic backups, and rolling back
│  ├─ move-from-wsl.md                # Moving a Workspace from WSL to Rolecall for Windows
│  └─ troubleshooting.md              # rolecall doctor, Recovery screen, locks, and common fixes
└─ architecture/
   └─ system-overview.md              # Loopback security gate, SQLite + lock, live refresh, and build gates
```

## Setup and configuration

| What do you need? | Start here |
| --- | --- |
| How do I install or update Rolecall on macOS, Linux, or headless WSL (`nogui`)? | [Install Rolecall](setup/install.md) |
| How do I verify a release checksum, `cosign` signature, or provenance attestation? | [Verify a download](setup/install.md#verify-a-download) |
| How do I switch Workspaces, edit `config.toml`, configure a GUI Editor, or run CLI exports? | [Workspaces, machine config and CLI](setup/configuration.md) |
| How do I open the Desktop UI in my web browser instead of a native window? | [Browser mode (`--browser`)](setup/browser-mode.md) |
| How do I connect Claude Code, Codex, Gemini CLI, or opencode and install the Plugin? | [Connect a Harness](../harnesses.md) |

## Daily tracking, search and documents

| What do you need? | Start here |
| --- | --- |
| Which screen shows deadlines, sent roles, or every Application across Tracks, and how do reminders work? | [Tracking Applications and reminders](features/tracking-applications.md) |
| Can I use Rolecall by hand without connecting an AI client? | [Use Rolecall without an AI client](features/tracking-applications.md#use-rolecall-without-an-ai-client) |
| How do Tracks, Search area, Job boards, Listing limits, and RE2 blockers filter roles? | [Job search, job boards and Tracks](features/job-search-and-tracks.md) |
| Why did a PDF build fail on Contact or Profile facts, or skip checking a link? | [Profile, trusted links and form answers](features/profile-and-trusted-links.md) |
| How do **Ready** PDFs, manual attachments, general CVs, Typst template overrides, and `sent/` packets work? | [Documents, templates and submissions](features/documents-and-templates.md) |
| How do I control AI guardrails, audit `.rolecall-activity.log`, or set up Desktop handoff? | [AI guardrails, activity log and handoff](features/ai-guardrails-and-handoff.md) |

## Backups, upgrades and troubleshooting

| What do you need? | Start here |
| --- | --- |
| How do I copy an older Workspace to `~/.rolecall/workspace`, save a backup, or run `rolecall restore`? | [Back up and restore a Workspace](operations/backup-and-restore.md) |
| What happens to `rolecall.sqlite` on upgrade, and how do I pin a release and roll back safely? | [Upgrade and roll back](operations/upgrade-and-rollback.md) |
| How do I move a Workspace from WSL to Rolecall for Windows? | [Move from WSL to Windows](operations/move-from-wsl.md) |
| What do I do when a disk cannot lock files? | [This disk cannot lock files](operations/troubleshooting.md#this-disk-cannot-lock-files) |
| How do I fix `rolecall doctor` warnings, Recovery screen errors, lock timeouts, or stuck `verify` submissions? | [Troubleshooting and diagnostics](operations/troubleshooting.md) |

## Architecture, contracts and contributing

| What do you need? | Start here |
| --- | --- |
| How do the loopback security gate, SQLite locking, SSE live refresh, and PDF build gates fit together? | [Architecture overview](architecture/system-overview.md) |
| What tables, files, and write permissions define a Workspace? | [Workspace schema](../reference/SCHEMA.md) |
| Which MCP tools, resources, and guardrail rules does `rolecall mcp` expose? | [MCP server contract](../reference/mcp.md) |
| How are screens, the figures on How it's going, and all 20 Plugin guides specified? | [Feature specification](../reference/spec.md) |
| Where does each feature live in the Go codebase, and how do I run checks or window smoke tests? | [Find code by feature](../../internal/README.md), [Contributing](../../CONTRIBUTING.md), [Coding standards](../reference/CODING_STANDARDS.md), and [Desktop smoke checklist](../reference/desktop-smoke-test.md) |
| How do I report a security vulnerability? | [Security policy](../../SECURITY.md) |
