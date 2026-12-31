# Old-release Workspaces

Fictional Workspaces, each made by running one old Rolecall release. Upgrade tests open these copies. Never open them in place.

All data is fictional: Owner Alex Quinn at `example.test`, invented employers, and no real contact details.

## Status

| Release | Schema | Folder | Status |
| --- | --- | --- | --- |
| v0.7.4 | file Workspace (no `schema` in `workspace.json`) | `v0.7.4/` | Complete |
| v0.8.0 | 2 | `v0.8.0/` | Complete |
| v0.9.0 | 2 | `v0.9.0/` | Complete |
| v0.10.1 | 2 | `v0.10.1/` | Complete |
| v0.12 | 5 | not here; see below | `fixtures/v0.12-workspace`, made from `main` before v0.12.0 was released |
| v0.11.2 | 3 | not here; see below | The v0.11 Workspace is `fixtures/v0.11-workspace` in #520 (PR #574, branch `v1-520-first-open-backup-tests`) |

## Made to hold everything

Three more Workspaces serve the upgrade comparison (#524, `internal/testenv/upgrade`). Its damage tests use them.

| Folder | What it is | How it was made |
| --- | --- | --- |
| `v0.11.2-full/` | A schema 3 Workspace with rows in every table | [`generate-v0.11.2-full.go.txt`](generate-v0.11.2-full.go.txt), run inside a checkout of the `v0.11.2` tag as `cmd/genfull/main.go`: `CGO_ENABLED=0 go run -tags nogui ./cmd/genfull <new folder>`. It calls that release's own `store` functions. |
| `v0.12-full/` | A schema 5 Workspace with all that `v0.11.2-full/` has, and what v0.12 adds | [`generate-v0.12-full.go.txt`](generate-v0.12-full.go.txt), run the same way inside a checkout of `main` at `2041f6e4`, just before v0.12.0 was released. |
| `v0.7.4-full/` | A Workspace from before the database that **mixes several periods** | **Written by hand** to the file layout in `docs/reference/SCHEMA.md`. No release made it. v0.7.4 itself wrote no `sent/manifest.yml`, attached files, `form-answers.yml` or `.previous/`. |

All hold phone form answers, an attached Resume and cover letter, Resume and Cover letter Template overrides, a note of over 400 lines, passages that are not in English, and a file whose name starts like the database's.

Only the two with a database hold what a database alone keeps: a deleted attached CV (`cv_file`), an interview, an assessment and another Application event, a submission waiting for verification, and replaced notes.

Each generator walks slices, not Go maps, so two runs give the same history. Clock times, and the names the release picks at random (submission folders and `resume-sources/`), still differ. A random `resume-sources` name of ten digits matches the personal-data phone pattern, so run `scripts/check-personal-data.py .` after regenerating.

`v0.12-full/` also holds Skipped ads with their details, one of them kept with a deleted Track, a deleted Source, a Source the Owner confirmed, and what a Sweep last read of a board. It has four form records: one waiting for approval, one approved, one waiting for the Owner's answers, and one the Owner submitted themselves, whose PDFs have v0.12's names. The comparison also opens it as schema 4, with the form tables dropped in the test's copy.

If v0.12.0 changes the database format after `2041f6e4`, make both v0.12 Workspaces again from its tag.

The `.gitignore` in each of the two ignores everything, so add files under it with `git add -f`.

## Release folders

Each complete folder holds five Applications: a Lead, a Draft with Ready PDFs, an Applied one, an Interviewing one and a Rejected one. Each also holds a general CV with its PDF, Profile records, a Contact, and notes.

## How each was made

Run each release with `HOME` and `XDG_*` set to a scratch folder, and `--dir` set to a scratch Workspace. Build PDFs with pandoc 3.15 and typst 0.15.1 on `PATH` only.

**v0.7.4 (terminal app, file Workspace)**

- `rolecall init` made the Workspace.
- The Profile was filled in by hand, as the release's no-Harness path says. The Contact is included.
- The Track was added in the Settings › Tracking screen.
- `plugin/scripts/import_csv.py` made the five Leads, with notes.
- Resume, cover letter and CV Markdown were written as the Harness would write them, since the release has no script for them.
- `plugin/scripts/build.py` made the PDFs.
- `rolecall move` made the Applied and later Statuses and `sent/`.
- The Leads have an empty `jd.md`. The import does not capture ad text.

**v0.8.0, v0.9.0, v0.10.1 (desktop app with `rolecall mcp`)**

- The first launch of the release's GUI build under Xvfb made the starter Workspace.
- `rolecall mcp` tools made the Profile evidence, Track, Leads, Documents, PDFs, Status moves and CV.
- The Contact was saved through the Desktop Profile form (`POST /profile/contact`). No MCP tool writes it.
- Notes were added through the Desktop note form (`POST /record/note`). No MCP tool writes them.
- These releases have no AI guardrails, so every write went through.

**v0.11.2 (not made here)**

- The v0.11 Workspace is `fixtures/v0.11-workspace`, made by the real v0.11.2 program in #520 (PR #574). This folder does not copy it.
- Here, the release's AI guardrails default to "Ask each time", and MCP refuses every write with `cannot_ask`. The guardrails stay as they are.

**v0.12 (made here)**

- `fixtures/v0.12-workspace` is a copy of `fixtures/v0.11-workspace` that `store.OpenWorkspace` of `main` at `2041f6e4` opened, which upgraded it to schema 5. The backup it saved beside the folder and `.rolecall-lock` are left out.

## Personal-data guard

`scripts/check-personal-data.py` treats content that starts with `%PDF-` as a PDF, even with no `.pdf` name. Stored PDF versions in `.versions/` are checked this way. For them only `tel:` links count as phone numbers, as for built PDFs. Every other check is unchanged. A text file that starts with `%PDF-` gets the same phone-number exemption.

## The fixture test

`internal/store/tests/old_release_fixtures_test.go` opens a temporary copy of each Workspace. It checks the Application, Status, note, sent-copy, PDF, CV and evidence counts. The full comparison of every record and file, before and after the upgrade, is `internal/testenv/upgrade` (#524).

## Files left out or kept

- `.rolecall-lock` is left out. It is an empty lock file.
- `.git/` is left out in v0.7.4 and v0.8.0–v0.10.1. Each is an empty repository with no commits.
- Later releases write a `.gitignore` with `*` or `.previous/`. Git ignores `.previous/`, so those files need `git add -f`.

## Adding the next release

1. Download the release's own archive into a new empty folder, and check its `checksums.txt`.
2. Make a scratch `HOME`, and launch the release's GUI build under `xvfb-run` if its Workspace starts in the Desktop app.
3. Fill the Workspace with the same fictional Owner data through the release's own tools.
4. Copy the Workspace here, without `.rolecall-lock` and `.git/`. Add a row to the table above.
