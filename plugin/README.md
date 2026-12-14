# Rolecall plugin

The skills and scripts a coding harness loads to work a Rolecall Workspace. The skills capture,
assess, write and build through the `rolecall mcp` server's tools ([docs/mcp.md](../docs/mcp.md)),
so the Harness [connects that server](../docs/harnesses.md#connect-the-mcp-server) too. Only
`import-applications` runs a script (`import_csv.py`). You review the results in the desktop app,
`rolecall serve`. The `help` skill answers questions about the other skills and the app from
`skills/*/SKILL.md` and `skills/help/app.md`; keep `app.md` in step when screens or settings
change.

## Scripts take no Workspace lock

`import_csv.py`, `meta.py create` and `migrate.py` take no Workspace lock (`rolecall serve` and
`rolecall mcp` do). **Stop `rolecall serve` and every MCP client using `rolecall mcp` before
running one, and start them again afterwards.** Otherwise a write from one can collide with a
write from the other. The rest of `meta.py`'s writing commands (`patch`, `append-status`) and
`sync-github.py` take no lock either.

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

Only the two manifests are Claude-specific. Any harness can read
`plugin/skills/<name>/SKILL.md` by path, and the scripts in `plugin/scripts/` take the
Workspace from `--data <path>` or `ROLECALL_WORKSPACE`, which must name the one `rolecall mcp`
serves. The skills call scripts as `${CLAUDE_PLUGIN_ROOT}/scripts/…`
because the Harness runs inside the Workspace; Claude Code
sets the variable, and another harness should set it to this folder's absolute path. See
[docs/harnesses.md](../docs/harnesses.md).

## Skills

| Skill | Use it to | Writes |
| --- | --- | --- |
| `create-profile` | build or update the Profile from a resume or an interview | `profile/` |
| `capture-job` | save a job ad (a URL, a file or pasted text) as an Application | `meta.yml`, `jd.md` |
| `find-jobs` | sweep the Sources and save the roles worth a look as Leads | Lead folders |
| `assess-fit` | judge an Application against the Profile | `fit.md`, `fit` |
| `prepare-documents` | write the tailored resume, cover letter and gaps, and build them | `resume.md`, `cover-letter.md`, `gaps.md`, `out/` |
| `draft-follow-up` | draft a nudge for a sent Application | `follow-up.md` |
| `import-applications` | bring in applications the Owner already made, from a CSV | Application folders |
| `interview-prep` | prepare for an interview: questions, a STAR story per gap, questions to ask | `prep.md` |
| `answer-questions` | answer an employer's application-form questions, and record the expected salary you gave | `answers.md`, `salary_*` keys |
| `help` | answer questions about Rolecall | nothing |

`prep.md` and `answers.md` are optional extra files (SCHEMA.md): the app does not read them and
they do not change an Application's Documents or Ready state.

## Importing an existing list

`scripts/import_csv.py` imports a CSV or TSV export. Stop `rolecall serve` and MCP clients first
(it takes no lock). The `import-applications` skill drives it, or run it by hand:

```sh
python3 plugin/scripts/import_csv.py --data <workspace> --file export.csv --inspect
python3 plugin/scripts/import_csv.py --data <workspace> --file export.csv --track SWE --dry-run
python3 plugin/scripts/import_csv.py --data <workspace> --file export.csv --track SWE
```

- `--inspect` shows the matched columns (title, company, status, date applied, URL, notes) and
  the status mapping. Fix them with `--map field=Column` and `--status-map "Value=Status"`.
- An unmapped status stops the import.
- Rows become folders through `meta.create` with date-only, `approx: true` status entries.
- A duplicate of a saved Application or an earlier row is skipped (`--allow-duplicate`
  overrides). `--dry-run` writes nothing.

## Search rules

`search_rules` and the Source registry (SCHEMA.md) rule a role out without judgement. The
Sweep (`run_sweep`), `meta.py create` and `capture_lead` apply them to a new role; `check_rules` and
`apply_rules` apply them to saved Applications, through `rolecall mcp`.

- `check_rules`: dry run listing the Leads a rule would dismiss, the borderline ones it keeps
  and the Drafts it would remove, with the reasons.
- `apply_rules`: dismisses the ids the Owner confirmed, with a `filter_reason`
  (`include_drafts` for Drafts).

## GitHub sync

`sync-github.py` needs the GitHub account and its in-scope repositories. They are personal
data, so set `ROLECALL_GITHUB_OWNER` and `ROLECALL_GITHUB_REPOS` (comma-separated) instead of
committing them.

## Fetching an ad

Rolecall fetches an ad, not the Plugin: the `fetch_ad` tool of `rolecall mcp`, which
`capture-job` calls before saving with `capture_lead`, and the Add form's Fetch the ad in the
desktop app (and in the terminal app). It reads the raw page from a
public http or https address (size and time capped), follows a known aggregator listing (Jora,
Adzuna, Jooble ...) to the employer's posting, which becomes `url`, keeping the listing as
`aggregator_url`, and saves nothing ([docs/mcp.md](../docs/mcp.md)).

## One-time migration from the dashboard era

`plugin/scripts/migrate.py` converts an older Workspace (job folders with `jd.md` front matter
plus `TRACKER.md`, `SHORTLIST.md` and `DISMISSED.md`) to SCHEMA v1. Stop `rolecall serve` and any
MCP client, close the terminal app, and print the plan first; `--dry-run` writes nothing:

```sh
python3 plugin/scripts/migrate.py --data /path/to/workspace --dry-run
python3 plugin/scripts/migrate.py --data /path/to/workspace
```

It writes `meta.yml` through the shared validating writer, keeps the `jd.md` body bytes and
moves the dashboard-era files to a read-only `jobs/_archive/` with a `README.md` notice. Nothing
is deleted, and a rerun skips folders that have `schema` (it adds a missing archive notice).
Unmappable Fit values are reported for the Owner to set. The full mapping is in
[docs/history.md](../docs/history.md#migration-one-time-migratepy).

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

`rolecall doctor`, and the `check_workspace` tool that `find-jobs` ends with, name a symlinked track or
Application folder (`symlink, not read`) and list folders under `jobs/` without a `meta.yml`, and, among Applications not Dismissed, an empty `jd.md`, a `fit`
set while it is, a search-page `url` and a `url` another has. Doctor also checks the
`workspace.json` settings the Sweep reads, through the same Go reader the Sweep uses.

## Form answers

The skills read `profile/form-answers.yml` (SCHEMA.md) through the MCP resource
`rolecall://profile/form-answers`, which checks the file and returns `answers` and `warnings`
(`docs/mcp.md`). A blank or absent key is unknown.

## Tone layering

Every document layers three files; later files win on tone and convention:

1. `plugin/writing-rules.md`: the general rules.
2. `plugin/styles/au.md`: the Australian style guide, also read by the letter gate.
3. `<workspace>/profile/writing-preferences.md`: the Owner's preferences and facts. It is
   personal data and never lives in this repository.

No file may override the facts-only rule in `plugin/writing-rules.md`.

## Script modules

The skills run only the CLIs. Each one puts `plugin/scripts/` on `sys.path`, so it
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
`typst` and `pdftotext` (`internal/testenv`); `internal/build/tests` builds the real Templates
when the tools are installed and skips otherwise.
