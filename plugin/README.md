# Rolecall plugin

The `rolecall` skill handles job search, application import, Fit, Documents, answers,
interview preparation, follow-ups and help. Ask for what you want in ordinary language or use
`/rolecall:rolecall` in Claude Code. The skill loads the relevant guide from
[its routing table](skills/rolecall/SKILL.md).

[Connect the MCP server](../docs/harnesses.md#connect-the-mcp-server) to let the skill work with
the Workspace. Open the Desktop app with `rolecall` to review the results.

## The Python scripts work only before the SQLite import

`import_csv.py`, `meta.py`, `migrate.py` and `sync-github.py` are legacy tools for a Workspace
from before v1. Each refuses a folder that has `rolecall.sqlite` or `.rolecall-original/` (both
appear the first time Rolecall v1 opens a Workspace) with `SQLite Workspace detected. Use rolecall
mcp or Desktop.` They cannot read or change a v1 Workspace. Nothing replaces `sync-github.py` yet.

On a pre-v1 folder they take no Workspace lock (the Desktop app and `rolecall mcp` do).
**Stop the Desktop app and every MCP client using `rolecall mcp` before running one, and start
them again afterwards.** Otherwise a write from one can collide with a write from the other.
This covers all of `meta.py`'s writing commands (`create`, `patch`, `append-status`).

## Registering the local marketplace (Claude Code)

Register this directory as a local marketplace; edits then take effect on the next skill run
with no reinstall:

```sh
claude plugin marketplace add /path/to/rolecall/plugin
claude plugin install rolecall@rolecall
```

The manifests, `.claude-plugin/marketplace.json` and `.claude-plugin/plugin.json`, are plain
JSON with no build step. In a worktree, register that worktree's `plugin/`; re-run
`marketplace add` after moving it.

## Other harnesses

See [the Harness guide](../docs/harnesses.md) for discovery and explicit invocation.
Any Harness can open `skills/rolecall/SKILL.md` from the installed Plugin.

## Importing an existing list

Ask Rolecall to import your CSV or TSV export. Review column, Track and Status mappings, then
approve the preview. The skill calls `import_applications` with typed rows. The server uses
the Workspace lock and preserves approximate Status dates and notes.

For a pre-v1 folder only, `scripts/import_csv.py` is still available. See its `--help` and
the notes above. It refuses a v1 Workspace.

## Search rules

`search_rules` and the Source registry (SCHEMA.md) rule a role out without judgement. The
Sweep (`run_sweep`) and `capture_lead` apply them to a new role (`meta.py create` does the same
in a pre-v1 folder); `check_rules` and
`apply_rules` apply them to saved Applications, through `rolecall mcp`.

- `check_rules`: dry run listing the Leads a rule would dismiss, the borderline ones it keeps
  and the Drafts it would remove, with the reasons.
- `apply_rules`: dismisses the ids the Owner confirmed, with a `filter_reason`
  (`include_drafts` for Drafts).

## GitHub sync

`sync-github.py` works only on a pre-v1 folder; no v1 tool refreshes the GitHub fact table yet.
It needs the GitHub account and its in-scope repositories. They are personal
data, so set `ROLECALL_GITHUB_OWNER` and `ROLECALL_GITHUB_REPOS` (comma-separated) instead of
committing them.

## Fetching an ad

Rolecall fetches an ad, not the Plugin: the `fetch_ad` tool of `rolecall mcp`, which
the capture guide calls before saving with `capture_lead`, and the Add form's Fetch the ad in the
desktop app. It reads the raw page from a
public http or https address (size and time capped), follows a known aggregator listing (Jora,
Adzuna, Jooble ...) to the employer's posting, which becomes `url`, keeping the listing as
`aggregator_url`, and saves nothing ([docs/reference/mcp.md](../docs/reference/mcp.md)).

## One-time migration from the dashboard era

`plugin/scripts/migrate.py` (pre-v1 only; it refuses a Workspace that has `rolecall.sqlite`) converts an older Workspace (job folders with `jd.md` front matter
plus `TRACKER.md`, `SHORTLIST.md` and `DISMISSED.md`) to SCHEMA v1. Stop the Desktop app and any
MCP client, and print the plan first; `--dry-run` writes nothing:

```sh
python3 plugin/scripts/migrate.py --data /path/to/workspace --dry-run
python3 plugin/scripts/migrate.py --data /path/to/workspace
```

It writes `meta.yml` through the shared validating writer, keeps the `jd.md` body bytes and
moves the dashboard-era files to a read-only `jobs/_archive/` with a `README.md` notice. Nothing
is deleted, and a rerun skips folders that have `schema` (it adds a missing archive notice).
Unmappable Fit values are reported for the Owner to set. The full mapping is in
[docs/archive/history.md](../docs/archive/history.md#migration-one-time-migratepy).

## Building documents

`build_documents` and `build_cv` turn an Application's `resume.md` and `cover-letter.md`, or a
`cv/<name>.md`, into PDFs. The build runs inside Rolecall and needs `pandoc` and `typst`, and
uses `pdftotext` (poppler) for the ATS/contact check when present. On macOS:
`brew install pandoc typst poppler`. The templates and Hanken Grotesk fonts (with their OFL
licence) ship in `plugin/templates/`.

The build gates every document before compiling either one, and publishes to `out/` only when
every gate, build and ATS check has passed.

## Drift check

`profile_drift` (read-only) runs the build's fact rules against the current Profile for each
Lead or Draft with a `resume.md` or `cover-letter.md`, and lists the drifted ones with reasons.
Fit is not yet re-checked when evidence leaves the Profile.

The build also checks each http(s) URL in an Application's documents that the Profile holds
too: 404 and 410 are dead, 403/429/999 unverified, no network a warning. It fails only on a dead
link, and skips the check with `skip_url_check`. It never fetches any other URL, and names it as
not checked.

## Folder check

`rolecall doctor`, and the `check_workspace` tool the search guide uses, name a symlinked track or
Application folder (`symlink, not read`) and list folders under `jobs/` without a `meta.yml`, and, among Applications not Dismissed, an empty `jd.md`, a `fit`
set while it is, a search-page `url` and a `url` another has. Doctor also checks the
`workspace.json` settings the Sweep reads, through the same Go reader the Sweep uses.

## Form answers

The skills read `profile/form-answers.yml` (SCHEMA.md) through the MCP resource
`rolecall://profile/form-answers`, which checks the file and returns `answers` and `warnings`
(`docs/reference/mcp.md`). A blank or absent key is unknown.

## Tone layering

Every document layers three files; later files win on tone and convention:

1. `plugin/writing-rules.md`: the general rules.
2. `plugin/styles/au.md`: the Australian style guide, also read by the letter gate.
3. `<workspace>/profile/writing-preferences.md`: the Owner's preferences and facts. It is
   personal data and never lives in this repository.

No file may override the facts-only rule in `plugin/writing-rules.md`.

## Script modules

Each legacy CLI puts `plugin/scripts/` on `sys.path`, so it
imports the shared modules beside it from any working directory. A module name must be a valid
Python identifier, so shared code never lives in a script with a hyphen in its name.

- `meta.py` is the meta.yml CLI and the one import other scripts use. It re-exports
  `metayaml` (the line grammar), `metaread` (reading Applications), `metawrite` (the
  validating writers) and `followup` (Follow-up due).
- `adfacts` holds what an ad says — pay, terms, likely duplicates — and the Search rules an
  ad breaks, which `meta.py create` applies.
- `workspace` and `workspaceio` are shared by several scripts.

## Tests

See [CONTRIBUTING.md](../CONTRIBUTING.md#run-the-checks). The Go build tests stub `pandoc`,
`typst` and `pdftotext` (`internal/testenv`); `internal/documents/tests` builds the real Templates
when the tools are installed and skips otherwise.
