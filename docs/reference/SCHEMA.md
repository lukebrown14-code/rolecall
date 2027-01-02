# Workspace schema

Desktop and MCP share `rolecall.sqlite`. Its schema version is SQLite's
`user_version`, currently 6. [ADR 0018](../adr/0018-schema-version-ladder.md)
describes the upgrade steps and what an older or newer build does with it.
It owns Applications, append-only Status history, sent-file references,
Tracks, settings, Profile records and reusable answers. Managed Documents,
attachments, exports, submitted files and Templates stay in the Workspace
at relative paths. Use Desktop or [MCP](mcp.md) for structured writes.

[ADR 0016](../adr/0016-sqlite-workspace.md) describes verification and
recovery. Imported Workspaces retain `.rolecall-original/` and legacy files.
Rolecall never synchronises subsequent edits back to those records.

It does tell the Owner of them. The files an import reads are `workspace.json`, `jobs/roles.json`,
each `meta.yml`, `profile/form-answers.yml` and the four Profile Markdown files. Each page, and
`check_workspace`, compares each with its own copy in `.rolecall-original/` and names every one whose
text differs, new files included. File times and line endings do not count, nor does a
file that is gone. A file that only moved, as with a renamed Track or a restore, is not named: the
import read no file at its place, and its text is that of an imported file that is gone. A file or folder
that cannot be read is named apart. **Got it** writes the SHA-256 of the files that the notice showed to
`.rolecall-original/changed-records.json`, so each change is told once. That holds too when only the
import's copy cannot be read: a later edit is told again. In a Workspace that no import made, it makes that folder,
private (`0700`). A folder with nothing else in it, and no legacy record beside it, does not count as an import. Backups and copies carry
that file. A file is read again only when its size or time changes, so an edit that keeps both may
stay unseen until Rolecall starts again. Where an import kept no copies, it notes the files as they were when Rolecall first
looked. This is also how the Owner learns of a file edited while the import ran or was stopped:
the import keeps the text it read, and the edited file stays.

### When another program replaces the database

A Store remembers the file it opened as `rolecall.sqlite`: its file number, its size and time, and

- SQLite's change counter;
- the newest row of `status_history`, `profile_versions`, `document_versions`,
  `application_event_revisions`, `interview_preparation` and `deleted_items`, with all that it holds
  (a deleted file of 64 KiB or more by its size), and the settings history;
- the revision and next step of each Application.

Before a write or a backup, under the Workspace lock, it looks again. It refuses when another file has
the name, or none. It also refuses when the same file has a change counter that went back, lacks one
of those rows, or has an Application with an earlier revision or with another next step at the same
revision: an older or a diverged copy was written over it. A file that is no database of
this version is refused too. A lock or a failing disk is not taken for a replacement before a write.

What that look saw is what the write compares its first commit with, so a copy as old as this Rolecall's last
save is noticed after another Rolecall has saved. Just before a transaction is committed, a file with another size, time or
change counter is looked at once more: SQLite would write its pages into a copy that came meanwhile.

Each commit notes at once what it left. It must follow from the commit before it in the same write, and the
look after the write compares with the last one. If what is there then cannot be read as a database of this version, the save is
reported as one that may be missing. After a lock, a full disk or one that fails to read, the next write looks.

A commit can be made while the disk does not confirm its last step, which empties SQLite's journal. A power cut
could then bring the journal back and undo it. The change is **done, with a warning**, and the rest of the
write goes on. Until a later commit is confirmed, no file is deleted or replaced on the strength of what the database records:
that step stops, and a submission is not approved.

The database is looked at just before a backup gets its name and once more after. Until that second look the
backup's `rolecall-backup.sha256` says that it may be out of date, and only then does the real one take its place. So restore
refuses a backup that a stopped Rolecall left unchecked. The backup before an update ends its own checks of its files before
that too. Once a backup has its name Rolecall does not delete it. If the second look or the disk fails, the folder becomes `do-not-use-<random>-<its name>`, its
`rolecall-backup.sha256` says that it may be out of date, and the error names it. No restore takes it, nor any folder with such a name,
nor a `.rolecall-copy-<number>` folder, which is a backup that was never finished. If the
folder cannot be renamed it stays, marked in the same way. The Owner deletes it. On a disk that gives a file a new number at each look, only
the content counts.

A copy that passes all of this is taken as the same database. That takes a copy which was changed at least as often
elsewhere and still has all of the above. It can lose, unnoticed, changes made only here to:

- **Applications:** any field of one that the copy changed more often, and any field but the next step of one that it
  changed as often; saved application forms, prepared submissions and the record of sent files;
- **Settings without a history:** Tracks and their order, pauses and positioning, Target roles, search
  preferences, discovery thresholds, skipped ads, trusted links and guardrails;
- **Onboarding:** the draft, CV sources and answered topics.

A copy that lands in the microseconds between a commit and its note is missed too, as it is itself what
is noted. So is one with the same size, time and change counter. An overwritten database is found at the
next write or backup, not by a page.

A refusal lasts until the Workspace is opened again, or the file that was there is put back. SQLite's own files are not looked at.

`.rolecall-last-client.json` keeps the latest MCP connection for Settings. It holds
only the client-supplied `name` and the connection time `at` in UTC. The server
replaces it when a client connects, if it can take the Workspace lock.

`.rolecall-activity.log` (and `.rolecall-activity.log.1`, the previous one) is
the activity log ([ADR 0019](../adr/0019-local-activity-log.md)): one JSON
line per MCP write or fetch, Desktop server error and background failure,
with `at`, `event`, `source`, `application`, `host`, `hosts`, `outcome` and `error`, for a
Profile write `file` and `version`, the file name and the version it recorded, and for a
settings write `settings`, the keys it changed. A call an AI guardrail refused has
`guardrail`, its name, and as `outcome` `blocked`, `declined`, `cannot_ask` or `changed`.
A call that ended with a prompt for the Owner has `guardrail` and the `outcome` `asked`, and the
call that brings the answer has its own line. An answer that comes too late, or matches no waiting
prompt, has the `outcome` `unapproved`; only a late one names its `guardrail`. A mode the Owner
changed is an event `guardrail` with `guardrail` and `mode`, the new mode.
It holds no contents, nothing a client sent and no address beyond its host.
Rolecall writes it private (`0600`), only appends to it and renames it to
`.1` at 256 KiB. Backups and restores carry it; no MCP tool, resource or
export serves it.

`.rolecall-fetched/` holds the ads `fetch_ad` read, so `capture_lead` can save one by its
`ad_ref` ([MCP](mcp.md)): at most 20 private (`0600`) JSON files of up to 2 MiB, each usable
for an hour. It is a cache: old files that hold just what Rolecall wrote go when the next ad is kept, any other file there stays, deleting it loses nothing
saved, and whole backups carry it with the rest of the folder ([below](#the-first-backup)). Its own `.gitignore` (`*`) keeps it out of Git, and
`rolecall doctor` checks its permissions.

`.rolecall-feedback.md` holds notes about improving Rolecall
([ADR 0020](../adr/0020-local-feedback-notes.md)): one Markdown list item each,
with the date, app version and note. `record_feedback` creates it private
(`0600`) and only appends. Backups and restores carry it; no MCP tool, resource
or export serves it. The Owner may edit or delete it.

`rolecall.sqlite`'s `deleted_items` table (version 3,
[ADR 0023](../adr/0023-keep-what-a-client-deletes.md)) holds what an MCP client deleted or
replaced that has no version history: a Track with everything of its own, a role family, a CV
with what was built from it, or the general CV's attached file. It also holds each Source
`edit_source` removed, so that one can come back without undoing later changes to the others. Each row has its kind, name,
contents, who removed it and when. Rows are never removed. Backups carry them; the portable
export does not.

Version 4 extends `skipped_ads`. Each Track and ad digest identifies one row.
A new skip replaces the reason, title, company, URL, local date and search
preferences revision. Older rows keep their key and reason. Missing fields
stay blank until the client records the ad again. Rolecall keeps no ad text
and creates no Application or folder for a skip.

Backups include these rows. The portable export lists them in `skipped-ads.json`.
Deleting and restoring a Track takes its Skipped ads with it. Saving a Lead
removes the matching skip from every Track. Undo and Restore leave out ads
already saved on another Track. When neither record has a posting URL, they
compare the company and title because the skip has no ad text.
**Save as Lead** on the Track page sets `filter_overruled`
so Search rules leave that Lead alone.

Version 5 adds the tables `application_forms`, `application_form_items` and
`application_form_files` ([Form records](#form-records)). The step changes no existing row.

`.rolecall-privacy-seen.json` records the warnings that the Owner has dismissed (see below), as
`{"version": 1, "notes": [...], "leftovers": [...]}`. `notes` are the texts of notes about the
Workspace's disk. `leftovers` has, for each leftover temporary copy, its name and a hash of the
Workspace's location, which folder or file it is, who may use it and what is at its top level. It holds
no paths. A file that is missing, damaged or of another version dismisses nothing. Backups and restored
copies leave it out.

## Who can read it on Windows

Windows ignores the modes this file names (`0600`, `0700`), so Rolecall sets access lists there.
Linux and macOS are not affected.

- **Only the Owner's Windows account, the system and the Administrators group may have access.**
  Windows gives that group access to every user's folders, and an administrator can take any file over,
  like root on Linux. So Rolecall does not count the group as others: it keeps the access it has, and
  does not get any it lacks.
- **The Workspace folder** is left as it is when nobody else has access, as in the Owner's own user
  folder. Otherwise it gets a list of its own, which takes nothing from the folder it is in. What is
  made in the folder inherits the list.
- **Rolecall's own files in it** are checked each time the Workspace opens, because a file moved in
  keeps the list it had. They are the files and folders this page names, by their exact names. The
  Owner's other files in the folder, and `.git`, are left as they are. `rolecall doctor` lists any
  that others can read, but for what is in hidden folders, and `rolecall doctor --fix` makes those
  private too.
- **An older Workspace** is made private once the backup before its first open is saved, and before
  an upgrade or the imported database is written there. A folder whose records cannot be imported
  keeps the access it has.
- **What a crash of an earlier release left** at the Workspace's root is made private too: a folder
  named `.rolecall-import-`, `.rolecall-versions-` or `.rolecall-db-` and a number, and a file named
  `.meta-` and a number. One with a link in it, or with anything of a name or type that Rolecall does
  not put in that kind of folder, is left as it is, and so is anything else with such a name. Rolecall
  names it to the Owner. Beside the Workspace, it names a `.rolecall-copy-` folder that others can
  read and any `.rolecall-retiring-` folder, which holds an old update backup. It changes neither, as
  they may be of another Workspace. A `.config-` file with a number
  beside `config.toml` is made private as well. What is in use is made private first.
- **Backups, restored copies, new Workspaces and temporary copies** are made with a list of their own,
  with the Administrators group on it, so nobody else can open them even while they are empty. So are
  a new `config.toml`, the update files and reminder receipts beside it, the folder for downloaded updates and its files, the file `rolecall export --out` writes, and what Rolecall puts in the
  temporary folder.
- **The settings folder** is treated like the Workspace folder, and only the files
  named here are looked at. If it is a link, the folder it leads to is left as it is.
- **A new list is written only once Windows has worked out that it gives the Owner full control.**
  Each file changes in one step.

These are left as they are, and the Workspace still opens:

- a disk without access lists (FAT, exFAT), and a network drive, whose server may know the Owner by
  another account;
- a file or folder that another account owns, or may own;
- a file with more than one name on the disk (a hard link), as another name may be elsewhere;
- a file that others can read, or any folder, with an entry that denies access, as the outcome of a new list would not be certain.

An account that Windows cannot look up keeps its access while everyone else is shut out. It may be the
Owner's on another computer.

Rolecall tells the Owner of anything it could not make private, and of everyone it shut out: in a
notice in the app, under **Settings → Backup and export**, and to an AI client as it connects and in
`check_workspace`. A dismissed note about the disk does not come back to the app or to an AI client as
it connects. A failure does, at the next start, until it is put right. Who was shut out is said only by
the program that did it, until it closes.

A dismissed warning about leftover temporary copies stays away, in `check_workspace` too, until a new
one appears, one is replaced, its access list or what is at its top level changes, or the Workspace is
moved or copied. File contents are not read, so a rewrite that keeps a file's length and time is not
seen. A leftover that is a link or junction, or that cannot be read, is named at each start. **Settings → Backup and export** always names
every leftover, also when the warning stops at 20. Rolecall reads no deeper than the top level, and
never changes or deletes them.

## Legacy import and field names

Below, `workspace.json`, `meta.yml` and structured Profile files describe
the legacy input and logical fields. Rolecall only reads those files, to
import them once and to check a folder with `rolecall doctor`: until a folder
is imported, every write to it is refused. File-writing rules for those records
describe what older versions and tools wrote. New Workspaces omit those files.
Managed file layout and Owner permissions still apply after migration.

A record the import cannot read stops it, and nothing is changed. The message names the
file, the line if one is at fault, what is wrong and what to do.

Schema version: 1. A missing `schema` in `workspace.json` or `meta.yml` means 1 for
pre-schema files. Readers refuse a newer schema and tell the Owner to upgrade Rolecall;
they must not interpret files written for a format they do not know. A `meta.yml` with a
newer schema is shown as a warning row with the upgrade detail. Terms (Application, Status, Lead, Fit…) are
defined in `GLOSSARY.md`.

## Legacy Workspace layout

```
<workspace>/
├─ workspace.json              # tracks, gates, Search rules, Source registry
├─ .rolecall-lock              # empty; held by the program that is writing (see below)
├─ .rolecall-update-use        # update handoff lock shared by AI clients
├─ .rolecall-update-id         # random identity for this Workspace’s automatic update backups
├─ templates/                  # optional document Template overrides (see below)
│  ├─ brand.typ
│  ├─ resume.typ
│  └─ cover-letter.typ
├─ brand.typ                   # older spot for the brand.typ override (see below)
├─ profile/                    # Owner facts: read by the desktop app and the agent; written by the Owner, the desktop app and the agent
│  ├─ master-profile.md
│  ├─ form-answers.yml          # optional answers application forms ask for (see below)
│  ├─ phrasing-bank.md
│  ├─ projects.md
│  └─ writing-preferences.md
├─ cv/                         # CVs: general resumes for no Application (see below)
│  ├─ general.md
│  ├─ attached/                # the general CV file the Owner attached (see below)
│  ├─ .previous/               # the CV version an MCP client last replaced (see below)
│  └─ out/<name>/              # built CV PDFs; each one replaced is kept in its .previous/
└─ jobs/
   ├─ roles.json               # optional role catalogue (see below)
   ├─ sweep-candidates.md      # raw Sweep output; not an Application (see below)
   ├─ _archive/                # read-only dashboard-era files; never read (see below)
   └─ <track>/
      └─ <slug>/               # one folder per Application
```

- A folder is an Application if and only if it contains `meta.yml`.
- Any other file directly under `jobs/` that this schema does not name (stray files,
  `TRACKER.md` remnants) is ignored. `roles.json` and `sweep-candidates.md` are named and
  documented below.
- `jobs/_archive/` holds files a migration retired. No reader opens it. The dashboard-era
  migration (last in v0.9.0) made the files read-only and wrote `jobs/_archive/README.md`,
  a notice that the folder is a read-only archive.
- `<track>` is where the folder was created. After that, the `track` key in `meta.yml` wins.
  Folders are never moved when the track changes.

### What an import keeps apart from the records

The import of a Workspace from before the database opens what v0.7.4 opened:

- **Lines Rolecall does not use** in a `meta.yml`: each key this file does not give with a value
  on its line, and a `followed_up` that is not a date (imported as unset). They stay in the file,
  which the import and Rolecall never write. The Application page shows them word for word as
  plain text, read from the file as it is now, so an edit to it shows there. The portable export
  has them in `old_details` in `applications.json`. No MCP tool gives them. The value must be
  one v0.7.4 could read: plain or in double quotes. A list, a map, a `|` or `>` block, single
  quotes, `: ` in a plain value and any indented line under the key stop the import, as they made
  v0.7.4 mark the record as damaged.
- **A Track that `workspace.json` does not list** and a record names is added to the database
  after the listed ones, before the role catalogue is read. `workspace.json` is not changed. A
  name a Track may not have, one that differs from another only in capitals among them, still
  stops the import, as does a Track only the role catalogue names.
- **A folder under `jobs/` with no `meta.yml`** is left out, with its files as they are, and the
  export holds them. One with `sent`, or a `sent.*` or `.submission-*` folder, stops the import:
  its record was most likely lost. Hidden folders, `_archive` and `manual-sweeps` are neither named
  nor exported.

The first-open notice names the Tracks added, the folders left out and each `meta.yml` with
lines that are not used: 20 of a kind, and the rest behind one line that opens them. The import
writes these with its records to a preference `rolecall_import_notes-N`, where `PRAGMA
application_id` gives N, so a setting of the Owner's with such a name stays theirs. The first
open moves them into its own record (`import` in `first_open_backup`). No settings read holds
either. A V1 build from before this reads the preference as a setting, which happens only after
an open that stopped between the import and the notice.

### The Workspace lock

`.rolecall-lock` is an empty private file (`0600`) in the Workspace folder. The Desktop app and the MCP server hold the system's lock on it (`flock`; `LockFileEx` on Windows) while they read,
change and replace files, so one program writes at a time. They wait at most 10 seconds, then
refuse the write and name the file. The lock goes when its program ends, so one left behind locks
nothing. The first write makes the file; a symlink there is refused. Readers neither need it nor
make it. Editors do not take it, so a writer also checks that a file is
unchanged just before replacing it. On a disk without such locks, writes go on with that check alone,
except on Windows, where the write is refused and the Owner is told to copy the folder to a disk on
this computer ([the guide](../handbook/operations/troubleshooting.md#this-disk-cannot-lock-files)). Windows locks one byte at offset `0x7fffffff` × 4 GiB,
far past the end of the file, so the file can still be read and copied. While another program has the
file open without sharing it, a write waits as it does for the lock.

Waiting programs ask for the lock one at a time, through a second lock that is their place in line:
`flock` on the Workspace folder, or the byte after the lock's own on Windows. A program coming back
for the lock lets waiting ones go first where it can see them: after a write during which another was
in line, or before which it had to wait itself, it stays out of line for 100 ms. This is not a strict
queue. A program can occasionally be passed, and among several, who gets the place next is chance.
The place only orders the waiting: a program that has not had it after 5 seconds asks for the lock
without it.

On Windows, nothing can rename over or remove a file while another program, or a reader that takes
no lock, has it open. Such a rename, removal or look at an attached file is tried again for up to
2 seconds, and then fails with the system's error.

### Folder name

`<slug>` = `<company>-<title>-<YYYY-MM-DD>`: lowercase, every run of characters outside
`[a-z0-9]` becomes `-`, trimmed, cut to at most 60 characters at a `-`, with the creation
date in the Owner's time zone. Each character is lowercased on its own (`İ` is `i`, `K` (Kelvin) is `k`); when the
first 61 characters hold no `-`, the cut keeps the first 60. When nothing is left (a CJK or symbol-only name) it is `application`. If the name is taken, append `-2`,
`-3`, and so on. The name is only an identifier; never parse meaning out of it.

## Application folder

| File | Required | Written by | Meaning |
|---|---|---|---|
| `meta.yml` | ✅ | desktop app, agent, MCP server, `build_documents` | the record (below) |
| `jd.md` | ✅ (may be empty) | desktop app (Add, Edit), agent | job description, plain Markdown |
| `notes.md` | — | desktop app (Add note), Owner, MCP server (`edit_notes`) | free-text notes |
| `fit.md` | — | agent | the reasoning behind `fit`. Its `## Gaps` section (any `##` heading starting `Gaps`) lists one gap per `- ` bullet, name first, then ` — ` and the detail; Insights counts the names |
| `gaps.md` | — | agent | gaps found while writing |
| `follow-up.md` | — | agent | a drafted follow-up message for the Owner to send |
| `prep.md` | — | agent (`interview-prep`) | interview preparation: likely questions, a STAR story from the Profile per gap, questions to ask. Additive: not a Document, no Ready or Written state depends on it |
| `answers.md` | — | agent (`answer-questions`) | answers to the employer's application-form questions, from `jd.md` and the Profile. Additive: as `prep.md` |
| `resume.md` | — | agent | resume source (writing-rules Markdown format) |
| `cover-letter.md` | — | agent | cover letter source |
| `out/*.pdf` | — | `build_documents` | built documents, upload-ready names |
| `attached/<document>/<file>` | — | desktop app | a file the Owner attached to send ([Attached files](#attached-files)). `<document>` is `resume` or `cover-letter`, and each holds at most one file, under its own name. A current valid PDF counts toward Ready |
| `.previous/<file>` | — | MCP server | `resume.md`, `jd.md`, `fit.md` or another file as it was before an MCP client last replaced it: one copy of each, private (`0700`, the file `0600`). A server's rewrite of its own text keeps the older copy. Not a Document: never read, listed or frozen into `sent/`. The Owner may copy a file back, or delete the folder |
| `.previous/kept/<name>-<12 hex digits><ext>` | — | the store | a version that was in conflict with another program's save, or that a stopped change left (see **When another program saves the same file at the same moment**). Not read. The portable export leaves it out |
| `.submission-<attempt>/` | — | `browser_submission` | Private staging for the selected Resume and optional Cover letter PDFs. SQLite pins their digests and tracks the attempt. Keep this folder until reconciliation. Confirmation copies the PDFs the reviewed form record lists to `sent/`, under the names the Owner reviewed, with the form record and the manifest, then removes this folder. It copies no unrelated drafts or attachments. An attempt approved before form records existed sends every prepared PDF. When the Owner submitted the form themselves (`owner_submitted`), only the PDFs the employer received are copied to `sent/`, with the form record, and this folder is removed once the Application is Applied. Until then an empty `owner-submitted/` folder in it stops the form being submitted again. |
| `sent/` | — | every manual move to Applied: the Desktop app and the MCP server | frozen copy of what was sent: `resume.md`, `cover-letter.md`, `jd.md`, `fit.md`, `gaps.md`, `answers.md`, the newest built PDF per Document, `form-record.md` when the Application has a [form record](#form-records), any other unclassified `out/*.pdf` files and `attached/`, where each is a regular file (a symlink is not copied), private (`0700`; each file keeps only its Owner bits, so a `0644` draft is frozen `0600`). With them goes `manifest.yml` (below). Built in a `sent.tmp-*` folder and renamed into place whole, so a failed copy leaves no `sent/` and moves nothing. Never overwritten: a later move to Applied keeps it when it has the same documents and no application ID is given, and otherwise renames it to `sent.earlier-*` first and says so |
| `sent.tmp-*/` | — | as `sent/` | `sent/` while it is being copied. Only a crash leaves one; never read, safe to delete |
| `sent.undone-<YYYY-MM-DD>/` | — | desktop app (undo of → Applied) | a `sent/` renamed aside when the move that made it is undone, so the next real Applied freezes a fresh `sent/`. `-2`, `-3`… when taken. Not read |
| `sent.earlier-<YYYY-MM-DD>/` | — | a move to Applied | a `sent/` with other documents than the ones sent now, renamed whole before the new one is made. The undo of that move puts it back. `-2`, `-3`… when taken. The Owner is told |
| `sent.unfinished-<YYYY-MM-DD>/` | — | a move to Applied, or `browser_submission` | a `sent/` made by a move that failed at its database commit, or that `browser_submission` found with no submission of its own, or found changed since it made it. `-2`, `-3`… when taken. The Owner is told |

`jd.md` has no front matter. Older folders may still have it, and readers ignore it.

### Attached files

Files the Owner attaches in the desktop app: `attached/resume/` and `attached/cover-letter/` in
an Application folder, and `cv/attached/` for the general CV. Each folder holds at most one file.

- **What is accepted:** `.pdf`, `.doc`, `.docx`, `.odt`, `.rtf`, `.txt`, `.md` or `.markdown` (in
  any case), not empty, at most 20 MB (20 × 1024 × 1024 bytes), private (`0600`, in `0700`
  folders). Readiness separately checks the PDF header and end marker.
- **File name:** kept exactly as it is, or refused with the reason; never changed. Refused are a
  name over 255 bytes or not valid UTF-8; one holding `/ \ : * ? " < > |` or a character that
  cannot be seen (a control or format character; the two joiners U+200C and U+200D are allowed);
  one starting with a dot, or starting or ending with a space; and a Windows device name
  (`CON`, `NUL`, `COM1`…).
- **Copy, not a link:** attaching copies the file in. Replacing or removing deletes only that
  attached file, never the Owner's original or anything in `sent/`. Application PDFs retain
  their original filenames, contents and draft sources in Document history. Restore
  adds a new version to the slot.
- **The general CV's older files:** the general CV has no Document history. When the desktop app
  replaces or removes its file, a copy goes to `cv/attached/.previous/` first, as
  `<name>-<12 hex digits><ext>`, where the digits are from the contents. A name that anything else
  has, such as a copy edited since, is left, and the new copy ends in `-2`. The Owner may copy one
  back or delete the folder. An MCP client's change keeps the file in `deleted_items` instead.
- **Reading:** only a regular file that meets the rules above counts, reached through no symlink.
  Anything else there is ignored, the hidden `.meta-*` file of a copy still being made included
  (a crash can leave one; it is safe to delete). If a crash leaves two files, the newest counts
  and the next change to that folder clears the other.
- The desktop app writes here. So do the MCP server's `attach_file`, `remove_attached_file` and
  `restore_document_version` in an Application folder, and `attach_general_cv_file`,
  `remove_general_cv_file` and `restore_deleted_item` in `cv/attached/`.

### `sent/manifest.yml`

The record of one submission, written once with the copy. Browser confirmation checks its digest during recovery and
keeps the manifest it already saved. A `sent/`
made before this file existed has none.

```yaml
schema: 1
at: 2026-09-25T00:30:00Z
url: "https://jobs.example.test/acme/developer"
source: "seek"
application_id: "ACME-4821"
salary_expected: 160000
salary_basis: incl_super
salary_stated_as: "160000"
files:
  - {path: "resume.md", bytes: 4210}
  - {path: "out/Alex Quinn Resume Developer.pdf", bytes: 51877}
  - {path: "attached/cover-letter/Letter to Acme.docx", bytes: 18230}
```

`at` is when the copy was made: the time of the `Applied` entry, unless the Owner gave an earlier day. `url`, `source` and the `salary_*` lines are
`meta.yml`'s values at that moment, and `application_id` is the employer's reference supplied in Desktop or through MCP. `attempt` is the browser submission the Owner finished themselves (`owner_submitted`), so that a repeated call is matched to it; any other `sent/` has none. A value that is not known has no line. `files` lists every
copied file by its path in `sent/` with its size; with none it is `files: []`.

### A move that stopped

A move to Applied and its undo change a folder and the database. They rename whole folders first,
and the database commit decides. The database has the digest of every sent file, so a stop between
the two leaves recorded files in a folder with another name. Opening the Workspace, or the next
move to Applied, puts right only what the digests prove:

- The folder that the database names is missing, and one `sent` or `sent.*` folder beside it has
  exactly the recorded files. That folder gets the name back.
- The same, but several folders have exactly the recorded files. They are one copy: one gets the
  name back and the rest stay.

A move to Applied also first puts back any file of the Application that a stopped save had taken out of its place
(**When another program saves the same file at the same moment**), so that `sent/` has it.

When a complete copy of the recorded files is in another folder, and `sent/` has other files or that
folder has more in it or cannot be read in full, it is unclear what was sent. Rolecall chooses neither. The Owner is told which folder is which, and
backups hold all of it. The next move to Applied keeps the old folders, gives the records to the
folder that has their files, and makes a new `sent/`.

Everything else also stays as it is, and the Owner is told which folder to look at: a sent file that
was changed or is missing, and a `sent/` with no record. A Status or a date never decides, and no sent
copy is deleted. The one exception is the unchanged `sent/` of a browser submission that never reached
Applied: the PDFs it was copied from are still in `.submission-<attempt>/`. Undo gives back the records as they were before the move, or none. If a move to
Applied finds the recorded files nowhere, their records go to a new `sent.earlier-*` name, where the
files can be put back.

Opening looks at whether each recorded file is there with the size its manifest gives, and reads the
files only when that, or an unrecorded `sent.*` folder, gives a reason. Reading a sent file and saving
a backup check every byte.

A sent file that is missing or edited, with no complete copy beside it, still refuses an upgrade and
a backup.

### Form records

What a client entered in an employer's form ([ADR 0027](../adr/0027-keep-a-record-of-each-browser-form.md)),
in `rolecall.sqlite`. Only the `save_form_record` tool writes it. An Application has at most one.

| Table | Holds |
|---|---|
| `application_forms` | the form's address, when it was last filled, its `revision` and what blocks it |
| `application_form_items` | each question and consent box, in order. A question has an answer, a reason it is blank, or `not_kept`. A box is ticked, not ticked or `not_kept` |
| `application_form_files` | the prepared PDFs attached: Document, name and SHA-256 digest |

- **Sensitive answers.** An item is sensitive unless the client marks it as safe. Even then it
  is sensitive when its key is a consent, declaration, diversity or common question, or when
  its text plainly asks about visa or work rights, health, convictions, diversity or relatives.
  Its answer is saved only when `FormAnswers.MayKeep` allows it and it is the answer
  `form-answers.yml` holds under its key, apart from case, spacing and `true` for yes.
  Otherwise only `not_kept` is saved: the question was answered.
- **Consent boxes** are saved as ticked or not, agreement to a privacy policy and the
  declaration that the answers are true included. A tick that itself answers a sensitive
  question, such as "I have no convictions", is never saved.
- **State** (`blocked`, `needs_answers`, `ready_for_approval`, `submitted`) is worked out from
  the record, the browser submission and the Status, never stored.
- The record is fixed once the form is approved or the Application was ever sent, even after a
  move back to Draft. It is removed with its Application.
- `sent/form-record.md` is the record as text when the Application became Applied. Backups carry
  the tables, and the portable export has the record as `form` in `applications.json`.
- An answer the Owner chose to save stays in the record if they later choose `always_ask`, until
  the form is saved again.

### Documents state

Worked out from files, never stored:

| State | Rule |
|---|---|
| **Ready** | A current Resume PDF and, unless the requirement is omitted, a current Cover letter PDF |
| **Written** | not Ready, and `resume.md` has non-whitespace text |
| *(none)* | otherwise |

A current PDF can come from `out/` or from that Document's attachment slot. The attachment
must pass the file checks for the slot and have a PDF header and end marker. A changed draft digest immediately invalidates
a tracked PDF. The time check for non-empty drafts allows two seconds for a build.
An attachment predating the draft is stale even within that interval. Restoring an
attachment keeps the source it had at upload or import. Rebuild or attach a current replacement. A manual PDF
can be current without Markdown.

The progress count tracks Markdown written and PDF current for each needed Document.
`jd.md` and `gaps.md` are inputs and never counted. An unclear requirement is shown for
review and the letter is still checked for readiness while it is unresolved.

`build_documents` names Application PDFs `resume-<company>.pdf` and
`cover-letter-<company>.pdf`. When another Application past Lead is to the same company,
the role title follows the company. The label uses lower-case letters, combining marks
and numbers. Each run of spaces, punctuation or other characters becomes a single
hyphen, with leading and trailing hyphens removed. This removes characters such as
`< > : " | ? *` and control characters. The build refuses a label containing a slash,
backslash or NUL. If the label is empty after trimming, it uses `application`.

Earlier builds keep their names in `out/` and remain available for download and
submission. A manual move to Applied freezes only the newest build of each Document.
Readers identify the Document from the `resume-` or `cover-letter-` prefix or the
legacy `Resume` and `Cover Letter` markers. `browser_submission` stages each PDF
under its own name when it is safe for upload and identifies the Document.
Otherwise it uses `Resume.pdf` or `Cover Letter.pdf`.

## `meta.yml`

### Example

```yaml
schema: 1
title: Software Engineer
company: UpGuard
track: SWE
url: https://jobs.ashbyhq.com/upguard/78833788
closes: 2026-12-01
fit: Strong
cover_letter_requirement: required
next_step: {at: 2026-12-03T10:30, what: "Phone screen with the hiring manager"}
contacts:
  - {name: "Sam Lee", role: "Recruiter", email: sam.lee@example.test}
status_log:
  - {status: Lead, at: 2026-09-24T01:00:00Z}
  - {status: Draft, at: 2026-09-24T03:12:00Z}
  - {status: Applied, at: 2026-09-25T00:30:00Z}
```

### Keys

| Key | Type | Required | Notes |
|---|---|---|---|
| `schema` | int | ✅ | `1`. A missing key means 1 (pre-migration files) |
| `title` | string | ✅ | role title as advertised |
| `company` | string | ✅ | the real employer. For an agency ad, the client the recruiter is hiring for |
| `track` | string | ✅ | one of `workspace.json` → `tracks`. Unknown values are shown, not rejected |
| `url` | string | — | ad URL. The Sweep's dedupe key |
| `aggregator_url` | string | — | the aggregator listing the ad was found on, when `url` is the employer's own posting that the listing links to. Written by `capture_lead`; `url` stays the dedupe key |
| `closes` | date `YYYY-MM-DD` | — | application close date |
| `fit` | enum | — | `Strong` · `Good` · `Marginal` · `Poor`. Empty or missing = not assessed |
| `cover_letter_requirement` | str | — | `required` (employer), `requested` (Owner), `omitted` (Resume only), or `unclear` |
| `resume_only` | bool | — | Legacy. `true` maps to omitted and `false` to requested when no requirement is stored. Both keys absent means unclear. |
| `posted` | date `YYYY-MM-DD` | — | when the ad was posted, when known. Ages a Lead for the Search rules |
| `posted_label` | string | — | the age exactly as the Source showed it (`14d ago`, `Posted 30+ Days Ago`, `1mo ago`). Read when `posted` is absent |
| `applicants` | int ≥ 0 | — | the applicant count the Source showed, when it shows one |
| `source` | string | — | the Source registry `name` the Lead came from (`linkedin`, `greenhouse`) |
| `filter_reason` | enum | — | why a Search rule dismissed it: `expired` · `closed` (its `closes` date passed) · `pulled` (the ad is gone or says closed) · `duplicate` · `blocker` (ad text or excluded title) · `applicant_cap` · `location` · `contract_length`. Set with the `Dismissed` entry it explains |
| `filter_note` | string | — | the detail behind `filter_reason`, such as "title contains Staff Engineer" |
| `filter_overruled` | bool | — | `true` once the Owner restored a rule-dismissed Application, or asked for a refused ad to be saved. No rule dismisses it again |
| `location` | string | — | where the role is, as the ad states it (`Melbourne, VIC`, `Sydney or remote`). Free text on one line, any place name or none; never normalised, never parsed. Empty or missing = not recorded. Shown in the desktop app's Add, Edit and Job ad |
| `work_arrangement` | enum | — | how the role is worked: `on-site` · `hybrid` · `remote` (lower case, hyphen as shown). Empty or missing = not recorded; any other value makes the file malformed. The desktop app words them On-site, Hybrid and Remote |
| `recruiter` | string | — | the agency that posted the ad, when it is not the employer. Shown as `AGL via Chandler Macleod` |
| `employment_type` | enum | — | `permanent` · `contract` · `fixed-term` · `casual` · `part-time` |
| `term_months` | int ≥ 1 | — | the contract or fixed term's length |
| `extension` | enum | — | `yes` · `no` · `possible` |
| `sponsorship` | enum | — | what the ad says about visa sponsorship: `offered` · `not-offered` · `unknown` |
| `pay_min` · `pay_max` | number ≥ 0 | — | the pay figures as the ad states them (`95`, `95.5`). `pay_max` absent means a single figure |
| `pay_unit` | enum | — | `hour` · `day` · `week` · `month` · `year` |
| `currency` | string | — | ISO 4217 code in capitals: `AUD`, `USD` |
| `closes_unclear` | bool | — | `true` when the ad has a closing date that could not be read. `closes` stays empty rather than guessed |
| `jd_completeness` | enum | — | what `jd.md` holds: `full` · `summary` (condensed) · `blurb` (a snippet; assess-fit asks for the full ad first) |
| `added_by` | enum | — | who saved it: `sweep` · `agent` · `owner` (desktop Add writes `owner`) |
| `search_query` | string | — | the search that surfaced it |
| `listing` | enum | — | whether the ad was still up when last checked: `live` · `gone` · `closed` |
| `listing_checked` | date `YYYY-MM-DD` | — | when `listing` was last checked (`check_listings`) |
| `followed_up` | date `YYYY-MM-DD` | — | the day the Owner last followed up on a sent Application without its Status changing. Written by the desktop app (the Owner's action; its undo removes it or puts back the day before). Follow-up due counts from the later of this and the last change. A value that is not a date reads as unset (the file is not malformed). Not the legacy `followup` key |
| `next_step` | flow map `{at, what}` | — | what the Owner does next and when. `at` is `YYYY-MM-DD` or `YYYY-MM-DDTHH:MM` (local time, no zone) and required; `what` is text, quoted when it holds a comma, brace or `#`. One line, as a `status_log` entry is. Empty or missing = none. A map without a valid `at` makes the file malformed. Shown on Applied, Interviewing and Offer rows and on the record; `rolecall export` reads it |
| `contacts` | list of flow maps | — | the people to write to, one `  - {name, role, email, url}` line each, indented two spaces below `contacts:` (as `status_log` is). Each needs a `name`, an `email` or a `url`; `role` is optional; other inner keys are ignored. `contacts: []` or no key = none. The first is who a follow-up addresses. The old single `contact` still reads, as the one Contact, until the Owner saves a list |
| `close_reason` | string | — | why a Rejected or Withdrawn Application ended. Suggested values: `no-response` · `after-screen` · `after-interview` · `salary` · `role-closed` · `took-offer` · `other`; free text is allowed. Set from the Move pop-up when the move is to Rejected or Withdrawn (optional, skippable), or later from Edit. Shown only while the Status is Rejected or Withdrawn; the desktop app removes it when the Application leaves them (an undo included), and an undo of that move puts it back. How it's going shows why Applications ended by it |
| `salary_expected` | number ≥ 0 | — | the expected salary the Owner gave this employer, as one figure in plain digits (`160000`). Left out when they gave only a range or words |
| `salary_basis` | enum | — | what that salary covers: `base` · `incl_super` (including superannuation) |
| `salary_stated_as` | string | — | exactly what was typed or picked on the form (`$150k - $160k`) |
| `offer_pay` | number > 0 | — | the pay the employer offered, in plain digits (`165000`), per `pay_unit` and in `currency`, or a year when the ad gives no unit |
| `status_log` | list | ✅ | append-only history (below). The current Status is the last entry |

Readers estimate an annual AUD pay figure as pay × the unit's multiplier (hour 1976, day
230, week 52, month 12, year 1) × the currency's AUD rate (built in: AUD 1, USD 1.55, GBP 1.95,
EUR 1.65, NZD 0.92, CAD 1.12, SGD 1.15; `workspace.json` `pay_fx` overrides or adds codes, each a
3-letter capital code with a rate above 0). No `currency` reads as AUD; an unknown one has no
estimate. A figure that looks wrong for its unit is flagged as mislabelled, never changed: an
hourly `pay_min` of 300 or more looks like a day rate, a daily one of 5000 or more like an
annual figure, and an annual `pay_max` under 1000 like an hourly or daily rate. The flag is
set even when there is no estimate.

**Likely duplicate.** Two Applications match when they have the same ad `url` or the same
`jd.md` text. The text comparison hashes at least 200 characters after lowercasing and
collapsing whitespace. The same employer and normalised title also match unless both URLs
identify different jobs in the same way on the same host. For example, `/jobs/4811` and
`/jobs/4812` identify separate jobs, as do `/view?jobid=4811` and `/view?jobid=4812`.
The employer and title still match when either URL is missing, the IDs are ambiguous or
use different routes or parameters, or the ads come from different hosts.

Title matching lowercases the title, drops a trailing `(…)`, changes punctuation to spaces,
and drops `level`, `the`, `a`, and `an`. Employer matching lowercases the company and
recruiter names and drops `pty`, `ltd`, `limited`, `inc`, `group`, and `australia`. A
company can match the other ad's recruiter. A shared recruiter alone leaves two
companies separate.

`capture_lead` refuses a likely duplicate unless given `allow_duplicate`. Desktop Add
asks before saving one. `apply_rules` dismisses the later of two duplicate Leads. The Sweep
uses the capture check to skip saved ads, including matches on `aggregator_url`. It also
compares candidates it has already included in the report.

**Ad URL.** Two web addresses match by their URL keys. The key lowercases the host, removes
`www.`, drops trailing path slashes, and sorts query parameters. It drops the scheme,
username, password, and tracking parameters (`utm_*`, `gclid`, `fbclid`, `msclkid`,
`mc_cid`, `mc_eid`, `trk`, `trackingid`, `refid`, `gh_src`, `lever-source`, and
`lever-origin`). It also drops Seek's `ref=search-standalone` on job links and `source`
when the same set of parameters contains a job ID. LinkedIn's `/jobs/view/<slug>-<id>`
uses the same key as `/jobs/view/<id>`. The key keeps client-side routes containing `/`
and fragments with a job ID such as `#!job=4811`. It drops plain anchors.

Comparable job IDs are numbers or UUIDs at the end of the same path pattern, or values
under the same job ID parameter on the same path or client-side route. A query
parameter that repeats the path ID counts as one ID. SmartRecruiters puts the ID before
the title slug. Workday uses requisition numbers such as `_R12345`, `_JR12345`, and
`_R-12345-1`. A Workday requisition keeps its ID across variants ending in `-1` or `-2`.
Recognised parameters are `jobid`, `job_id`, `gh_jid`, `currentjobid`, `jk`, `vjk`, `jid`,
`id`, `reqid`, `req_id`, `requisitionid`, `adid`, and `advertid`, plus `job` in fragments.

A **search page** URL never matches by address. A URL looks like a search page when it
has no job ID, numbered detail path, or client-side route, and has one of these markers:

- A `search`, `search-results`, `jobsearch`, `job-search`, or `search-jobs` path segment.
  A `/search/jobs/<slug>` path without search or list parameters counts as a detail page.
- A `q`, `query`, `keyword`, `keywords`, `locationsearch`, `searchterm`, `what`, or
  `where` parameter.
- A path ending in `jobs`, `careers`, `vacancies`, or `positions` with a `location`,
  `department`, `team`, `page`, or `search` parameter.

`capture_lead` saves a search-page `url` with a warning.

A **Filtered** Application is one whose Status is `Dismissed` and that has a `filter_reason`.
The desktop app lists it under Leads → Filtered with its reason. Restoring it (back to the
earlier Status) also writes `filter_overruled: true` and removes `filter_reason` and
`filter_note`. An invalid `posted`, `applicants`, `filter_reason` or `filter_overruled` makes the
file malformed, as an invalid `closes` does.

Every writer must preserve unknown keys, byte for byte. Legacy keys from the dashboard era
(`applied`, `applied_approx`, `followup`, `contact`, `salary`, `outcome`, `outcome_date`,
`rejection_reason`) fall under this rule. No writer adds them. The legacy `followup` is unrelated to `followed_up` and is never read.

`offer_pay` is what they offered, apart from the ad's `pay_*` and what the Owner asked. 0 and words
make the file malformed. Version 6 of the database added it.

The three `salary_*` keys are the Owner's own answer, apart from the ad's `pay_*`. Each is
optional on its own, no writer works one out or suggests one, and the detail card shows what
is recorded as `YOU ASKED`. An invalid `salary_expected` or `salary_basis` makes the file
malformed. They are additive and the schema stays 1; an older Rolecall ignores them.

`location` and `work_arrangement` are additive keys, and the schema stays 1: a file without
them reads exactly as before, and a writer that does not touch them leaves them, comments and
spacing around them included, byte for byte. An older Rolecall keeps them as unknown keys. They
describe the one role, so they are separate from the Search area (below): `places` and `remote`
there say where the Owner will work, and the Sweep reads a candidate's location from its Source,
not from these keys. `work_arrangement: remote` is the same idea as the Sweep's remote roles, in
the one value set the Owner picks from rather than words found in an ad. No Search rule reads
either key yet, and `apply_rules` does not dismiss on them.

`next_step`, `contacts` and `close_reason` are additive keys, and the schema stays 1. A file
without them reads exactly as before. An older Rolecall cannot read a file
that has `next_step` or `contacts` (its reader does not know a flow-map value) and shows it as
malformed, so upgrade Rolecall before using them. The schema version guard is unchanged.

### `status_log`

Each entry is a flow map on one line:

```yaml
  - {status: <Status>, at: <RFC 3339 UTC, Z suffix>}
  - {status: Applied, at: <YYYY-MM-DD>}                         # the earlier day it was sent
  - {status: <Status>, at: <date or timestamp>, approx: true}   # migration only
  - {status: <Status>, at: <RFC 3339 UTC>, corrects: <Status>}  # the entry before was a mistake
```

- Status values: `Lead` · `Shortlisted` · `Draft` · `Applied` · `Interviewing` · `Offer` · `Accepted` · `Rejected` ·
  `Withdrawn` · `Dismissed`. Case-sensitive.
- Pipeline displays `Draft` as Preparing and `Interviewing` as Interview. Ready is derived from current PDFs before submission. Rejected and Withdrawn appear as Closed.
- An `Applied` entry has a date only when the Owner says it was sent on an earlier day (**Sent on** in the
  app). That day can be before the entry above it, as for a job saved after it was sent. It is never after
  today. Undo of that move marks its entry with `corrects`, because a date has no time to compare.
- The log is append only: entries are never edited or removed. Undo appends the earlier Status again.
- An entry is never appended if it repeats the current Status.
- An exact repeat (same Status and `at`) is never written: a write that replaces the whole
  log (migration) keeps only the last copy, and `rolecall doctor` names any repeat already
  in a file.
- An empty log (`status_log: []`, `status_log:` with no entries, or no `status_log` key) is
  read as `Lead`. The import keeps it empty, so the database has no Status entry and no date
  is made up; the first move writes the first entry.
- **Applied date** = `at` of the first `Applied` entry. It is never stored separately.
- **Last change** = `at` of the last entry. Follow-up due is measured from it, or from
  `followed_up` when that day is later.
- Follow-up due, exactly: an undone move is left out first (an entry that restores the
  Status before the previous entry, both timestamped and no more than 15 minutes apart,
  cancels that entry and itself; date-only entries never do). The day it counts from is the
  later of the last remaining entry's day and `followed_up`, the entry winning a tie. A
  timestamp's day is its date in the Owner's time zone; a date-only entry and `followed_up`
  keep the day written. It is due `follow_up_days` after that day and on every day after,
  for Applied and Interviewing only, except while `next_step` is on or after today.
- `corrects` marks an entry that puts the Application back because the Status before it, the one
  it names, was recorded by mistake (`recorded by mistake` in the app; database version 6). Counts,
  dates and follow-ups leave the mistake out, however old it is: an entry with `corrects` takes out
  the entry before it, and stays itself only when it goes to another Status than the entry then
  last. A correction right after another that goes back to the corrected Status puts that entry
  back, with its own date. The history shows both.
- `approx: true` marks a date rebuilt by migration. Readers show it with a `~` prefix.

### Who may change what

| Writer | May write | Must not |
|---|---|---|
| Desktop app | creates folders. Writes any key through Add / Edit (`next_step` and `contacts` included; Add and Edit have Location and Work arrangement, which write `location` and `work_arrangement`, and an empty one writes no key or empties it), `followed_up` when the Owner records a follow-up, and `close_reason` from Move or Edit. Appends any Status, and on Applied freezes `sent/`. Writes `jd.md` from Add / Edit, `notes.md`, `attached/` and `cv/attached/`; in `profile/master-profile.md`, the Contact table, one section, or one job, project or course at a time, keeping the rest byte for byte (it adds an expected section that is missing); `profile/projects.md`, `profile/writing-preferences.md` and `profile/phrasing-bank.md` as whole files from its built-in editor (see Profile: it makes one that is missing, in a `profile/` that is there); and in `workspace.json` the settings listed below | touch docs, `fit.md`, `out/`, anything else in `cv/`, or any other file in `profile/` |
| `rolecall export` | nothing in the Workspace. Read-only. `export` writes only where the Owner's `--out` names | any file under the Workspace |
| Agent (skills) | creates folders through MCP with `capture_lead` or `import_applications`. Import may copy the Owner's original notes into a new Application, never by hand. Writes `title` `company` `track` `url` `aggregator_url` `closes` `fit` `resume_only` `cover_letter_requirement` `posted` `posted_label` `applicants` `source` `jd_completeness`, and the `salary_*` keys with what the Owner says they gave, plus docs, `fit.md`, `follow-up.md`, `prep.md` and `answers.md`, and through MCP the four Profile files and professional facts, the form answers, and removing Documents and attached files (below), and any other detail of an Application, its Owner Interest and `notes.md`, and the settings `update_settings` takes, when the Owner asks in that session | append to `status_log`, except a new folder's first `Lead` entry (for `import_applications`, the entries of the Owner's own export, all `approx: true`), a rule dismissal the Owner confirmed after a `check_rules` dry run, a confirmed browser submission through `browser_submission` after explicit final approval, a prepared one the Owner says they submitted themselves (`owner_submitted`), or when the Owner explicitly asks in that session; then it uses `move_application` (which also freezes `sent/` on Applied) |
| MCP server (`rolecall mcp`), for an MCP client | what the Agent row allows, checked by the server: anything else is refused, a key added later included. `capture_lead` creates a folder with its first `Lead` entry and `added_by: agent`, and may also write what the ad says (`location`, `work_arrangement`, `recruiter`, `employment_type`, `term_months`, `extension`, `sponsorship`, `pay_*`, `currency`, `closes_unclear`, `search_query`), then only, and `filter_overruled: true` on that new folder when the Owner asked for an ad to be saved despite a Search rule or a likely duplicate. `update_application` patches the Agent row's keys except `fit`, which `set_fit` writes with `fit.md`, and `jd_completeness`, which `update_jd` writes with the `jd.md` it describes. `write_document` replaces `resume.md`, `cover-letter.md`, `gaps.md`, `follow-up.md`, `prep.md` or `answers.md`. `write_cv` writes `cv/<name>.md` (below), replacing one already there only when the call says `replace`, and keeping each text it replaces in `deleted_items`. `delete_track`, `delete_target_role`, `delete_cv`, the general CV file tools and `restore_deleted_item` delete and restore (below). The Profile tools write `profile/master-profile.md`, `projects.md`, `writing-preferences.md` and `phrasing-bank.md`, whole or one section at a time, retire and restore professional facts, and restore an earlier version of those files, each at the revision or version read, recording the version as the `Harness`'s (see Profile). `edit_application` writes every `meta.yml` key but `status_log`, `schema`, `added_by` and `filter_overruled`, `set_interest` the Owner's Interest and `edit_notes` `notes.md` (below, Application details over MCP). `write_document`, `update_jd`, `set_fit` and `write_cv` first copy the version they replace to `.previous/` beside it, and refuse the write when they cannot. `move_application` appends a Status and freezes `sent/` on Applied, requiring Ready documents unless explicitly forced. It dismisses only a Lead or Draft that has never been sent. `apply_rules` dismisses a Lead or Draft a Search rule rules out, with `filter_reason` and `filter_note`. `edit_source` adds, updates or removes one entry of `sources`. `update_settings` and `restore_setting` write only the settings `search_area`, `search_rules`, `sources`, `blockers`, `drop_default_blockers`, `letterWordCap`, `letterWordMin`, `keySkillsMin`, `keySkillsMax`, `resumePageTarget` and `templatePreset`, at the revision read, and a change that adds, changes or enables a Source only with `confirmed: true` (the server cannot verify the Owner asked). `check_listings` writes `listing` and `listing_checked` on a Lead. `save_form_record` writes the Application's form record. `record_manual_search` adds one new file under `jobs/manual-sweeps/` (below). `build_documents` builds an Application's PDFs into `out/` and appends `Draft` to a Lead or Shortlisted Application it builds (the `build_documents` row below); `build_cv` builds `cv/<name>.md` into `cv/out/<name>/` and appends no Status | any other key; `status_log` except through `capture_lead`, `move_application`, `apply_rules` and `build_documents` (`Draft` only); any other file in `profile/` but `form-answers.yml`, or private context; `_archive/`; anything reached through a symlink |
| the folder check (`check_workspace`, `rolecall doctor`) | nothing. Read-only: names a track or Application folder that is a symlink (`symlink, not read`; no reader follows a link, wherever it leads, so what is behind it is never opened), lists folders under `jobs/` without `meta.yml`, and, among Applications not Dismissed, an empty `jd.md`, a `fit` set while it is empty, a `url` that is a search page and a `url` another has. `rolecall doctor` shows its first five | any file |
| `apply_rules` | appends `Dismissed` with `filter_reason` and `filter_note` to a Lead (a Draft only with `include_drafts`) a Search rule rules out | an Application with `filter_overruled: true`; an Application whose `status_log` shows it was ever sent; any other key; moving a folder |
| `build_documents` | `out/`. Appends `Draft` only when the current Status is `Lead` or `Shortlisted` and the build produced PDFs | any other key or Status |

**AI guardrails** (ADR-0024). Within what the MCP row allows, the Owner sets each of six kinds of
change to Block, Ask each time or Allow: Profile, Form answers, Applications, Documents and files,
Tracks, and Search and settings. The MCP server refuses a change at Block, and at Ask each time makes
one only once the Owner approves it in the AI client. [mcp.md](mcp.md#guardrails) lists
the tools each one covers and the everyday work that none does. Profile onboarding is everyday
work only until the Workspace has Profile text or has recorded a professional fact, one since
retired included; the session that began it may finish the interview's questions unless Profile is
at Block. Only the Desktop app changes a
mode, and no mode relaxes a rule in this section.

**Form answers, Documents and attached files through MCP** (ADR-0022), only when the Owner asks:

- `set_form_answer` and `remove_form_answer` change one answer of `profile/form-answers.yml` at
  the revision read, and keep every other line. A `consents`, `declarations`, `diversity` or
  common question answer needs the Owner's explicit instruction for that value (`confirmed: true`), as does a
  `restore_profile_version` that would change one.
- `delete_document` removes `resume.md`, `cover-letter.md`, `gaps.md`, `follow-up.md`,
  `prep.md`, `answers.md` or a built PDF in `out/`. `attach_file` and `remove_attached_file`
  write `attached/`. `attach_general_cv_file` and `remove_general_cv_file` write `cv/attached/`.
- Each needs the current version, and what it replaces or removes stays in the Profile or
  Document history. `restore_profile_version` and `restore_document_version` bring it back.
- `delete_track` needs `confirmed: true`, the Track's name and revision, and is refused while
  any Application uses the Track. `delete_target_role` and `delete_cv` need the revision read.
  `delete_cv` also removes the CV's PDF and DOCX files in `cv/out/<name>/`, and leaves
  `cv/.previous/` and `cv/out/<name>/.previous/`.
- What these four kinds remove or replace is kept in `deleted_items` first, or nothing is
  removed, as is a Source `edit_source` removes. `restore_deleted_item` puts it back.

### Application details over MCP

When the Owner asks, an MCP client corrects an Application (ADR-0022). `edit_application` writes
any `meta.yml` key, `next_step` and `contacts` included, except `status_log` (append only),
`schema`, `added_by` (who saved it) and `filter_overruled` (no Search rule dismisses it). It
keeps the guards of the narrower tools: a new `fit` needs ad text in `jd.md`, a `close_reason` a
Rejected or Withdrawn Application, and `filter_reason` is only corrected or cleared where a Search
rule set one. `set_interest` sets the Owner's Interest, and `edit_notes` replaces `notes.md`.

Before `edit_application`, `update_application`, `set_interest`, `edit_notes` or
`restore_application_version` replaces anything, what it replaces is kept as a version in
`rolecall.sqlite` (`document_versions`, the record's values under the name `record.json`), with
its snapshot in `.versions/`, and the write is refused when it cannot be. No version is
dropped, backups carry them, and `restore_application_version` puts any one back.

### Format rules

The format is a strict subset of YAML, so it can be read with no YAML library and patched without
reformatting.

1. Top-level lines: `key: value`. Key matches `[A-Za-z_][A-Za-z0-9_-]*`. No nesting except `status_log` and `contacts`. A value may be a one-line flow map (`next_step`, and each `status_log` and `contacts` entry): `{key: value, key: "value"}`, values plain (no comma, brace, bracket or ` #`) or double-quoted, text after the closing brace only an inline comment.
2. Scalars may be plain or double-quoted. Inline `# comments` on scalar lines are allowed and kept.
3. `status_log:` is followed by entries indented two spaces, each `- {…}` on its own line. `contacts:` is written the same way, above `status_log:`.
4. UTF-8, LF line endings, trailing newline.
5. Writers patch the file and never rewrite it whole. Re-read the file right before writing, change only the
   lines for the keys being set (append missing keys at the end, before `status_log`), and
   write atomically (temp file in the same folder, then rename).
6. A file that breaks these rules is **malformed**. Readers show the Application with a warning
   and its path. Writers refuse to touch it.
7. A line that is empty or holds only spaces and tabs is blank, and a line starting with `#`
   is a comment; both are skipped anywhere, inside `status_log` and `contacts` too. Any other
   line, an indented `# …` included, must follow the rules above. A whole number (`schema`,
   `applicants`, `term_months`) is ASCII digits only, with no sign, and fits a signed 64-bit
   integer. A timestamp's offset is at most `23:59`.

## Profile

`profile/` belongs to the Owner and the agent. Its files are free Markdown, apart from the
Contact table below and `form-answers.yml` (after it). The desktop app can edit Contact, individual Profile sections, and the
jobs, projects and courses in them one at a time.

It reads an entry in its own box when the entry has this layout, which it also writes:

```markdown
## Experience

### Employer — Place

**Dates:** 2022 – Present
**Canonical title:** Software Engineer
**Approved variants:** Backend Engineer, Platform Engineer
**Work schedule:** Part-time

- One thing done, which may wrap
  onto indented lines.

## Education

### Course — School

**Dates:** 2016 – 2018

- An optional detail.

## Projects

- **Name** — What it is.
```

Use a month and year (such as `Apr 2020`) or a year alone for each end of a date range.
Use `Present` for an ongoing role. Mark part-time work with `**Work schedule:** Part-time`.
To scope a stated figure, add an entry under `## Experience totals`:

```markdown
## Experience totals

### Backend engineering

**Years:** 6+
**Roles:** Employer — Place | Another employer — Place
```

The optional Roles field lists full Experience headings separated by `|`. Omit it to include
all roles. Rolecall counts overlapping months once, reports part-time months separately, and
shows a range for year-only dates. The total is unchecked if any selected role has unreadable
dates or if a named role has no matching Experience heading.

When the Owner keeps an unsupported figure, Rolecall writes a
`<!-- rolecall:keep-experience <fingerprint> -->` comment before the first section. This is an
acknowledgement of the figure and covered dates. The fact gate excludes it from approved facts.

Every part but the name may be left out. The layout is not required: an entry that holds
anything else is kept as it is, and is edited as its own Markdown. That text may not hold a
`## ` heading or an unclosed code block, which would change what follows it. A change to an
entry rewrites only the lines whose values changed.

The Desktop app also writes three of the other files, `projects.md`, `writing-preferences.md`
and `phrasing-bank.md`, and no other file in `profile/`, from the editor on its Profile screen.
A save replaces the whole file with the text in the editor, byte for byte but for its line
breaks, which become the file's own (LF for a file it makes). It refuses, keeping what was
typed, when the text is not what the editor opened (it changed, appeared or went), is not
UTF-8 text without a NUL, mixes LF and CRLF, or is over 256 KiB. `rolecall.sqlite` keeps every
version. Undo puts the exact earlier bytes back, or removes a file the save made, unless the file
changed since. The agent's and the Owner's access to these files is unchanged.

The MCP server writes the same four files, `master-profile.md` included, and no other file in
`profile/` (but `form-answers.yml`, above), when the Owner asks a client to (ADR-0022): a whole file with `replace_profile_file`,
under the same rules as the Desktop editor, or the text under one `##` heading with
`replace_profile_section`, keeping every other byte. Each write needs the revision the client
read, and `rolecall.sqlite` keeps the version it replaced and records the new one as the
`Harness`'s, not the `Owner`'s. `restore_profile_version` brings back an earlier version of a
file or a professional fact, and `retire_evidence` retires a fact so Documents stop using it. The
builds fetch only the Profile links the Owner trusts: the links in the Profile before a client
first edited each file, and those the Owner trusts with **Trust this link** in the Desktop
app's **Links to check**. No save, undo, restore or client write trusts a link (ADR-0022). Resume and Cover letter text, `fit.md` and built
PDFs stay out of the Desktop app's reach.

### Contact table

The Contact is the `## Contact` section of `profile/master-profile.md`: a two-column table of
`| Field | Value |` rows. The section ends at the next `## ` heading or the end of the file.

```markdown
## Contact

| Field | Value |
| :-- | :-- |
| Name | Alex Quinn |
| Email | alex.quinn@example.test |
| Phone | +61 400 000 000 |
| Location | Brisbane, QLD |
| LinkedIn | linkedin.com/in/alexquinn |
| GitHub | github.com/alexquinn |
| Work rights | Full working rights in Australia *(subclass never printed)* |
```

- Required: `Name` and `Email`. A Profile missing either fails the build, and the Profile
  screen marks Contact with ○ (missing) and says why.
- Known fields: `Phone`, `Location`, `LinkedIn`, `GitHub`, `Work rights`. Other fields are
  kept and shown, and the build ignores them.
- Header and divider rows (`Field`, and rows of only `:`, `-` and spaces) are skipped.
- Cell values: a trailing italic note `*(…)*` is a note to the human and is dropped.
  `**bold**`, `*italic*` and `` `code` `` wrappers are removed. Whitespace is trimmed.
- Missing section or file: no fields, so both required fields are missing.

### `form-answers.yml`

Optional. The answers application forms ask for again and again, so they are given once. The
Owner or the agent (`create-profile`, or the form answer tools above) writes it; skills read it through the MCP resource
`rolecall://profile/form-answers`, which checks it against the keys and values below and
returns the answers (see `docs/reference/mcp.md`). It is never part of a resume, cover letter or CV:
the build and the Contact reader do not open it.

```yaml
schema: 1
identity: {title: Mx, legal_first: Alex, legal_last: Quinn, gender: "Prefer not to say"}
address:
  street: Unit 1 Example Quay
  city: Brisbane
  state: QLD
  postcode: "4000"
  country: Australia
phone: {display: "+61 400 000 000", compact: "+61400000000"}
links: {linkedin: linkedin.com/in/alexquinn, github: github.com/alexquinn}
work_rights: {visa: "Working Holiday (subclass 417)", needs_sponsorship: true, notice: "Available now"}
declarations: {default: "No", background_check_consent: "Yes"}
consents: {privacy_statement: accept, marketing_opt_ins: decline}
flexible_work: "No, happy with standard hybrid arrangements"
questions: {drivers_licence: "Yes", years_python: "5"}
unknown_policy: ask
```

| Section | Keys |
|---|---|
| `identity` | `title`, `legal_first`, `legal_middle`, `legal_last`, `preferred_name`, `gender`, `pronouns` |
| `address` | `street`, `city`, `state`, `postcode`, `country` |
| `phone` | `display`, and `compact` for forms that refuse spaces |
| `links` | `linkedin`, `github`, `website` |
| `work_rights` | `visa`, `visa_expiry`, `needs_sponsorship` (`true` · `false`), `notice` |
| `declarations` | any key. `default` is the Owner's answer to a standard declaration (conflict of interest, criminal record, background check) with no key of its own. `criminal_convictions` is a common question (below), which `default` never answers |
| `consents` | `privacy_statement`, `marketing_opt_ins`: each `accept` · `decline` · `always_ask` |
| `diversity` | any key: only what the Owner chooses to give |
| `questions` | any key: a recurring question no other section covers. The key names the question (`drivers_licence`), the value is the answer |
| `answered` | `travel_plans`, `current_pay`: the day (`YYYY-MM-DD`) Rolecall saved that answer. Only Rolecall writes it |

- Top level: `schema` (`1`; missing means 1), `flexible_work` (text) and `unknown_policy`,
  whose one value is `ask`.
- A section is a one-line `{key: value}` map, or `key: value` lines indented two spaces below
  `section:`. Values are plain or double-quoted text, as in `meta.yml`.
- Every answer is optional. A missing or blank one is unknown: a skill asks the Owner and never
  guesses. A missing file means every answer is unknown.
- An unknown section or key is warned about, naming its line, and left out of the answers.
  A value that breaks the format, or a closed value outside its list (`schema`,
  `unknown_policy`, `consents`, `needs_sponsorship`), makes the reader fail, naming the file,
  line and key. It never quotes an answer.
- The reader returns `needs_sponsorship` as a boolean and every other answer as text. A blank
  answer is left out. A missing file is `not_found`.

**Common questions.** Forms often ask these, and a client may not guess them. For each, the Owner
chooses to save an answer, to be asked every time (the value `always_ask`), or to skip it, which
saves nothing: `work_rights.visa_expiry`, `declarations.criminal_convictions`,
`questions.travel_plans`, `questions.current_pay` and `consents.privacy_statement`.
`questions.relatives_at_company` and `declarations.answers_true` are asked on each form and never
saved through MCP.

- The reader leaves out of `answers` every `always_ask` value, the `answered` days, a hand-written
  answer to a question asked on each form, and travel plans or current pay saved 30 days ago or
  more. Travel plans or pay with no `answered` day (written by hand) is out of date.
- Saving or changing a common question's answer needs the Owner's explicit instruction
  (`confirmed: true`), as does a `restore_profile_version` that would change one or its
  `answered` day.
- No restore, from Desktop or MCP, brings back an answer to a question asked on each form.
- An answer switched to `always_ask` stays in the Profile history and in backups.
- Whether an answer may be kept elsewhere, such as in a record of a form, is one check:
  `FormAnswers.MayKeep` in `internal/store`. It says no for a question asked on each form or
  marked `always_ask`, and for a consent, declaration, diversity or common question with no saved
  answer. A [form record](#form-records) still says whether a consent box was ticked.

## `workspace.json` (read by the desktop app, which writes `tracks`, `search_area`, `search_rules`, `sources` and the gates)

The desktop app reads `schema` and `tracks` (array of strings, display order) and shows `search_area`,
`search_rules`, `sources`, the gates (`letterWordCap`, `letterWordMin`, `keySkillsMin`,
`keySkillsMax`), the `resumePageTarget` and the number of `blockers` on the Settings screen. `sources` (below), when
present, wholly replaces the plugin's shipped source plan. `blockers` is a list of signal
names. `sources`, `blockers`, `drop_default_blockers` and the gates are used by the plugin.

The desktop app writes `tracks` (add, reorder, remove, rename), `search_area` (the Search
area pop-up), each `search_rules` field (the Rules section), `sources` entries (Sources: add,
enable, disable) and the Documents settings. The Resume page target is a whole number
from 1 to 10 and defaults to 2. The Cover letter cap is above 0 and its minimum. The Key
Skills minimum is at most its maximum. Every other key keeps its value and its
place, the file is indented with 2 spaces, the write is atomic, and an invalid file is never
overwritten.

In SQLite Workspaces the same settings are stored as preferences in `rolecall.sqlite`.
An explicit `templatePreset` of `default` or `large_text` selects the shipped Template.
When the preference is absent, existing Workspace Template overrides can apply.
The Harness writes the preset through `set_template_preset` or `update_settings`, and the
other keys listed under "Who may change what" through `update_settings`.

`settings_history` is the preference holding every earlier value of the settings, with who
wrote each (`Owner`, `Harness`, or `unrecorded` for a value older than the history). Every
writer adds to it in the transaction that changes a setting. It is not a setting: no settings
read, revision or write includes it. Tracks, `trusted_links` and `ai_guardrails` are never in it. Backups
carry it; the portable export leaves it out. An older Rolecall keeps it but adds nothing.

`source_confirmations` and `source_reads` are two preferences behind the Source labels on
Settings → Job boards. Neither is a setting: no settings read, revision, history, write or
restore includes them. A value that cannot be read counts as none. Backups carry both in
`rolecall.sqlite`; the portable export leaves them out, and an older Rolecall ignores them.

- `source_confirmations` holds the Owner's Confirmations: an object of Source name (lower case)
  → `on` (local day), `address` (a digest of the Source's `type`, `url` and `search_url`) and
  `settings_version` (the newest `settings_history` version at the time). Only the Desktop app
  writes it, and the store refuses a client's write. A Confirmation shows as **Check again** once
  it is over 30 days old, when the digest differs from the Source's, or when `settings_history`
  shows that the Source had another address since, even if it is back. Removing a Source and
  adding it with the same address keeps it. A confirmed Source changed to `api` also shows as
  **Check again**, until every one of its boards has been read in full since the change.
- `source_reads` holds how each board of an `api` Source was last read: Platform → target → `at`,
  `problem` (absent for none), `succeeded_at` and `found` (Jobs found). Only `run_sweep` writes
  it. A read that failed, or left out jobs or their ad text, changes `at` and `problem` and keeps the last full
  read's date and count.

`trusted_links` is the preference listing the Profile links the Owner trusts, each as a build
keys it: the address with its host in lower case, without the scheme's usual port, and with
every character outside ASCII percent-encoded (ADR-0022). Until the Owner first chooses
**Trust this link**, the preference is absent and the links of the Profile versions recorded as
`Owner` or `Import` before each file's first `Harness` version stand in for it; that first
choice writes them into the list with the new link. Only the Desktop app's **Trust this link**
writes it. No MCP tool or settings tool reads or writes it, and it is never on a settings
allow-list. Backups carry it in `rolecall.sqlite`; the portable export, which holds no
settings, leaves it out. A Workspace with no Profile history has no client edits and trusts
every Profile link.

`ai_guardrails` is the preference holding the modes of the AI guardrails (ADR-0024): an object
with any of the keys `profile`, `form_answers`, `applications`, `documents`, `tracks` and
`settings`, each `block`, `ask` or `allow`. A missing key, or a missing preference, is `ask`.
A preference that is not an object is `block` for all six, and any
other value of a key is `block` for that one. Only the Desktop app writes the preference: the store refuses a client's write, and
it is never on a settings allow-list. `get_settings` returns the modes apart from the settings.
Backups carry it in `rolecall.sqlite`; the portable export leaves it out. An older Rolecall
ignores it. A restore, by Desktop or `rolecall restore`, sets each guardrail stored as exactly
`allow` to `ask` in the new Workspace, so an old choice cannot return quietly. It does so after
the backup's seal is verified and before the Workspace is published, in the staged copy only:
the backup and the open Workspace are unchanged. `block`, `ask`, a missing key or preference,
and any value that does not read are left as stored. Desktop and `rolecall restore` say which
guardrails changed, only when one did.

Renaming a Track (on the Settings screen, after a confirm) is the one Workspace-wide write:
in one SQLite transaction it changes the `track` of every Application on it, `tracks` and the
role `track` values, so a failure changes nothing. Folders never move, a malformed record is
renamed too, and Undo does not undo it.

An invalid file is shown, with its parse error, on the Settings screen. Missing schema means 1;
a newer schema stops startup with an instruction to upgrade Rolecall. A missing file, or a
missing key such as `tracks`, means no track filter and the plugin's defaults.

`blockers` lists what rules a role out on its ad text, **added to** the built-in ones. An entry
is a text, matched as whole words in any case (`"COBOL"`), or a `[pattern, label]` pair whose
pattern is an [RE2](https://github.com/google/re2/wiki/Syntax) regular expression, matched in
any case; a pair with a built-in label replaces that built-in. RE2 has no lookahead,
lookbehind, backreferences or `\Z`, and a repeat count is at most 1000. Its `\s`, `\b`, `\d`
and `\w` are ASCII only (a no-break space is not `\s`, and `\b` does not see `é` as a letter;
write `[\s\x{a0}]` or `\p{L}` where that matters), and `{,n}` is the literal text, not "up to n"
(write `{0,n}`). A pattern RE2 refuses stops capture, the Sweep, `fetch_ad`, `list_sources`,
`check_rules` and `apply_rules` with `blockers entry N is not valid RE2` (N counts from 1; the
pattern is not quoted), and `check_workspace` reports the same entry. A sentence
saying the requirement does not apply is not a match. The built-ins, by the name
`drop_default_blockers` (a list) switches each off with: `citizenship`, `clearance`, `residency`,
`sponsorship` (not offered) and `work_rights` (unrestricted rights asked). An entry or name of
the wrong shape stops capture, the Sweep and `check_rules`, naming it. `rolecall doctor` checks
`sources`, `search_rules` and `blockers` by the Sweep's own rules (the same reader the Sweep
uses) and fails when the Sweep would refuse them.

```json
"blockers": ["COBOL", ["\\bsecret clearance\\b", "requires a secret clearance"]],
"drop_default_blockers": ["citizenship"]
```

`sources` has two forms. The older one is an object mapping a Platform name to its
targets. The **Source registry** is a list with one entry per Source, of every kind the
Owner searches:

| Field | Type | Required | Meaning |
|---|---|---|---|
| `name` | string | ✅ | unique, ignoring case. What `meta.yml` `source` and the rules name |
| `type` | `api` · `browser` · `manual` | ✅ | `api`: the Sweep fetches it. `browser`: a site the agent reads in a browser. `manual`: searched by hand |
| `kind` | `company` · `job_board` | — | company careers board, or a job board such as a recruiter or aggregator |
| `platform` | string | `api` | a registered Platform (`greenhouse`, `ashby`, `lever`, `smartrecruiters`, `michaelpage`) |
| `targets` | list of strings | `api` | that Platform's boards |
| `url` | string | — | the search page, for `browser` and `manual` Sources: a full `http://` or `https://` address, used as written |
| `access` | `works` · `403` · `login wall` · `cloudflare` · `unknown` | — | what happens when it is fetched. Default `unknown` |
| `enabled` | bool | — | `false` keeps the entry but skips it. Default `true` |
| `age_format` | string | — | how the site shows posting age, e.g. `14d ago · 1mo ago · Posted 30+ Days Ago` |
| `applicants_format` | string | — | how it shows the applicant count, e.g. `Over 100 applicants` |
| `notes` | string | — | anything else the agent needs to search it |
| `search_url` | string | — | HTTP(S) search URL template for browser or manual Sources, with `{location}` in its path or query |
| `last_swept` | date string (`YYYY-MM-DD`) | — | optional baseline date for the latest successful manual search |
| `rules` | object | — | this Source's own `max_applicants` and `max_posting_age_days` |
| `role_ids` | list of strings | — | the role ids in `jobs/roles.json` this Source is worth searching for; read by the agent |

When `kind` is absent, Greenhouse, Ashby, Lever and SmartRecruiters count as Company boards.
Michael Page counts as a Job board. Other Sources show as Not set until the
Owner chooses a kind. Opening Settings leaves the stored entries as they were.
The filters in Settings → Job boards affect which rows are shown. Source inclusion and
enabled state still determine what a search uses.

A field set to `null` is the same as one left out. No other field is read. The Sweep and
`list_sources` name any other (usually a typo) in one warning and carry on; the file keeps it.

```json
"sources": [
  {"name": "greenhouse", "type": "api", "platform": "greenhouse", "targets": ["canva"]},
  {"name": "LinkedIn", "type": "browser", "url": "https://www.linkedin.com/jobs/search/",
   "access": "login wall", "age_format": "2 weeks ago", "applicants_format": "Over 100 applicants",
   "rules": {"max_applicants": 100}},
  {"name": "Jora", "type": "manual", "enabled": false}
]
```

The Sweep fetches the enabled `api` entries and lists every other one in its report for the
agent to search. Settings → Job boards lists, adds, tests and disables
entries; a write converts the older object form to the list, keeping every Platform and
target. Checking a Source tests one entry and reports its access status.
The Sweep report expands `search_url` once per configured Place, URL-encoding the location.
The MCP server's `record_manual_search` saves one run's manual outcomes as a JSON file under
`jobs/manual-sweeps/` with `recorded_at` (Timestamp), `date` (local calendar date), and
`results`. Each result has
`source` (the Source name), `query`, optional `location`, and `status` (`searched`,
`blocked` or `skipped`). A searched result requires a non-negative integer `count`.
A blocked or skipped result requires a `note` and leaves `count` empty. Each result can also
hold:

| Key | Type | Meaning |
|---|---|---|
| `results_url` | string | the search's results page, for the Owner to compare. `""` when not given |
| `site_total` | int or null | the total the site showed, if it showed one |
| `jobs` | list or null | the roles `count` counts: `title`, and `company` and `url` when known |
| `source_address` | string | a digest of the Source's type, address and search link at the time |

Older clients used `count` for every role the site showed. A positive `count` means jobs found
when the client supplied a separate `site_total` or listed at least one matching job. Otherwise
Rolecall shows jobs reported, even when the server saved a `source_address` or a results link.
Zero means no matches under either contract. A missing count remains unknown.

The Owner can confirm a Source only from its last `searched` result, which needs the Source's
present `source_address` and a `results_url` on the Source's own site: the host of its `url` or
`search_url`, or a subdomain of it, ignoring case and a leading `www.`. A Source with neither
address cannot be confirmed. Seek and LinkedIn have known addresses when they come from the
defaults or the catalogue.

The tool limits `query`, `location` and each job's `title` and `company` to 300 characters,
`note` and each link to 2,000, a search to 100 jobs, a run to 500 results
and the file to 1 MiB, saves each text on one line without control or hidden characters, and
writes through no symlink. A link must be `http` or `https` with no user name; links are checked
again when the file is read. The next report
shows the latest successful search date, taking the later of recorded runs and the
configured baseline.
The catalogue's `additional_sources` and `manual_search_sources` (below) still work when
`sources` is absent. Prefer the registry.

`contactOmit` optionally maps exact Track names to lists of Contact field names, for
example `{"Analyst": ["GitHub"], "Events": ["LinkedIn", "GitHub"]}`.
Application PDF headers skip the named fields from Email, Phone, Location, LinkedIn,
and GitHub. Keep Email for the PDF contact check. General CVs use the full contact line.

`search_rules` (read by the Sweep, `capture_lead`, `check_rules` and the desktop app) holds the rules
that rule a role out, so none of them lives in prose:

| Field | Type | Meaning |
|---|---|---|
| `max_posting_age_days` | int ≥ 1 | a role this many days old or older is expired. A Source's own `rules.max_posting_age_days` replaces it for roles whose `source` names that Source (ignoring case), in the desktop app and `check_rules` |
| `expiry_warning_days` | int ≥ 0 | the desktop app warns "expires in N days" this close to the limit. Default 5. N is the limit minus the age in whole days (today minus `posted`), so the last day before expiry reads "expires in 1 day" |
| `ambiguous_age_labels` | object | label → `discard` or `keep`, for a label that may be either side of the limit (`"1mo ago"` is 28 to 61 days). Matched ignoring case and spacing. Unlisted, a borderline Lead is kept and flagged for the Owner |
| `max_applicants` | object | Source name → the most applicants a role may have there |
| `max_contract_months` | int ≥ 1 | a longer contract is flagged, never dismissed |
| `exclude_titles` | list of strings | literal words or phrases matched against the **title** alone, ignoring case. Each pattern must be nonblank, on one line, and free of commas and surrounding spaces. An invalid value stops the Sweep and `check_rules`, naming the key |

```json
"search_rules": {
  "max_posting_age_days": 30,
  "ambiguous_age_labels": {"1mo ago": "discard"},
  "max_applicants": {"linkedin": 100},
  "max_contract_months": 6,
  "exclude_titles": ["Lead", "Staff", "Principal"]
}
```

`search_area` (below) sets where a role must be, and `blockers` (above) adds to what rules a
role out on its ad text (citizenship, clearance, permanent residency); neither is repeated in
`search_rules`. The age is read from `posted`, else from `posted_label`. A Source's own
age and applicant limits take precedence for that Source. A value of the wrong shape stops
the Sweep and `check_rules` with the key named, and the Settings screen refuses it.

`exclude_titles` applies across the Workspace. Unicode letters, marks and numbers, plus
`#` and `+`, count as part of a word on either side. For example, `Lead` matches
`(Lead) Engineer`, and `C++` matches `C++ Engineer`. Blank text in Desktop, an empty list
or `null` clears the rule. Desktop Add and records whose first Status is approximate
(as in historical imports) are exempt from title dismissals.

`visa` (read by assess-fit) is the Owner's work-rights position:

| Field | Type | Meaning |
|---|---|---|
| `needs_sponsorship` | bool | the Owner needs visa sponsorship. A Lead whose `sponsorship` is `not-offered` is badged "no sponsorship", one whose `sponsorship` is `offered` "sponsors visa" |
| `max_contract_months` | int ≥ 1 | the longest term the Owner's visa allows. A Lead with `term_months` is badged "contract fits visa cap" or "12-mo contract > 6-mo visa cap" |

`pay_fx` is an object of currency code → AUD rate for the pay estimate (above).

`search_area` (read by the Sweep and `find-jobs`) is where roles must be:

| Field | Type | Meaning |
|---|---|---|
| `places` | array of strings | countries, regions, states or cities, e.g. `Australia`, `APAC`, `Sydney`. Matched ignoring case |
| `remote` | `in-places` \| `in-country` \| `anywhere` \| `no` | whether remote roles count. Default `in-places`: a remote role is kept when it names a Place or no known place. `in-country` also keeps a remote role that names the country of any Place, somewhere in that country, or a region containing it |
| `preferred_place` | string | optional; one of `places`. Changes order, never which roles are kept. A role matches when its location names it as a whole word, ignoring case. A Sweep lists roles with favourable signals first, then roles in this place, then by title. Among Leads with the same deadline, or none, those in this place come first. Removing the place from `places` clears it |

A missing `search_area` means no filter: the Sweep keeps every location and reports
`no Search area set: all locations kept`. A built-in gazetteer (`plugin/gazetteer.json`) maps
countries to their states and major cities, so `Australia` covers `Sydney, NSW`. A role is kept
if it names a Place, dropped if it names only known places outside the Places, and kept if its
location is empty or unknown. `run_sweep`'s `all_locations` bypasses the filter.

Under `in-country`, the gazetteer gives each Place its country, so `Melbourne` also keeps
`Remote, Australia` and `Remote, APAC`. A region, a name the gazetteer does not know or a name
it lists under several countries adds no country. A role is remote when its location says
`remote` or `anywhere`; other roles are matched against `places` only.

## `config.toml` (machine settings, outside the Workspace)

`$XDG_CONFIG_HOME/rolecall/config.toml` (when `XDG_CONFIG_HOME` is an absolute path), else
`~/.config/rolecall/config.toml`, is per machine and never part of a Workspace. The Settings
screen edits its keys in place and keeps comments.

| Key | Type | Default | Notes |
|---|---|---|---|
| `workspace` | string | `~/.rolecall/workspace` (first run) | Workspace folder path (`~` expanded); overridden for one run by `--dir` |
| `editor` | string | `""` | External Editor command; empty falls back to `$VISUAL`, then `$EDITOR`, then `vi` |
| `downloads` | string | `~/Downloads` | Destination folder for downloaded PDFs (`~` expanded; a relative path is under the home folder) |
| `plugin` | string | `""` | Path to `rolecall/plugin` (`~` expanded); empty falls back to `$ROLECALL_PLUGIN`, then a bundled `plugin` beside the binary |
| `theme` | string | `system` | `system`, `light` or `dark`. Unknown values fall back to `system` with a warning |
| `text_size` | int | `100` | Base type size: `100` or `120` (percent). Other values fall back to `100` with a warning |
| `compact_rows` | bool | `false` | Not used since 1.0.0. Older versions drew one-line list rows; the key is left as it is |
| `follow_up_days` | int | `14` | Follow-up threshold in days (`1`–`90`; out-of-range values clamp with a warning) |
| `deadline_alert` | string | `"off"` | Lead time in minutes (`"off"`, `"0"`, `"15"`, `"60"`, `"1440"`) for closing dates and posting-age expiry |
| `follow_up_alert` | string | `"off"` | Lead time (`"off"`, `"0"`, `"15"`, `"60"`, `"1440"`) for overdue follow-ups |
| `interview_alert` | string | `"off"` | Lead time (`"off"`, `"0"`, `"15"`, `"60"`, `"1440"`) for scheduled interviews |
| `assessment_alert` | string | `"off"` | Lead time (`"off"`, `"0"`, `"15"`, `"60"`, `"1440"`) for scheduled assessments |

## `jobs/roles.json` (optional role catalogue)

Read by the Sweep and the `find-jobs` skill. It is not an Application, and
the desktop app ignores it. Absent means the Sweep falls back to its built-in title keywords;
invalid data stops the Sweep with the reason.

| Key | Type | Required | Meaning |
|---|---|---|---|
| `version` | int | ✅ | `1` |
| `roles` | list | ✅ | non-empty; one object per role (below) |
| `additional_sources` | object | — | Platform name → list of targets, added to the shipped source plan. Ignored when `workspace.json` has `sources` |
| `manual_search_sources` | list of strings | — | Sources the agent searches by hand. Older form of the registry's `manual` entries |

Each role:

| Field | Type | Required | Meaning |
|---|---|---|---|
| `id` | string | ✅ | unique within the file |
| `category` | string | ✅ | e.g. `Engineering` |
| `track` | string | ✅ | must be one of `workspace.json` → `tracks` |
| `evidence` | string | ✅ | the Profile facts that justify the role |
| `gaps` | string | ✅ | what the Profile is missing for it |
| `priority` | `primary` · `secondary` · `stretch` | — | |
| `titles` | list of strings | ✅ | non-empty |
| `search_terms` | list of strings | ✅ | non-empty |

```json
{
  "version": 1,
  "roles": [
    {"id": "backend", "category": "Engineering", "track": "SWE",
     "priority": "primary", "titles": ["Software Engineer"],
     "search_terms": ["software engineer"], "evidence": "…", "gaps": "…"}
  ]
}
```

## `jobs/sweep-candidates.md` (Sweep output)

Written, and overwritten, on each Sweep, by the MCP server's `run_sweep`. It is a report for the Owner and
the `find-jobs` skill and is not an Application: no reader parses it
as data. It holds a summary line with the scan time, source health with each board's Jobs found
(a FAILED source names its access problem: `403`, `login wall` or `cloudflare`; one
read in part says how many jobs are missing, or that ad text is), the label of each Source, what each Search rule filtered out,
role coverage, a `## To assess` list (one `### <title> — <company>` block per candidate), a
`## Blocked` list, and a `## Not reachable by the Sweep` note.

## `cv/` (CVs)

A CV is a resume written from the Profile for no Application: the Owner's everyday,
untailored resume, or a long master version. Each `cv/<name>.md` is one, in the same
Markdown as an Application's `resume.md`. Nothing else in `cv/` is a CV, so the resume or
export `create-profile` imported stays there untouched.

- `build_cv` builds `cv/<name>.md` into `cv/out/<name>/`, replacing the PDF that
  folder held: `<Owner> Resume.pdf` for `general`, `<Owner> Resume <Name>.pdf` for any other.
  It runs every gate that needs no JD (Contact, Key Skills, facts, the PDF text check) and
  writes no `meta.yml` and no Status.
- The headline is the Profile's `General` row in its `## Headlines` table, unless
  `headline` names one. With neither, the build fails and says which to add.
- The Profile screen lists each CV, `general` first, and downloads its PDF (CVs are built by
  `build_cv`). A CV edited after its last build says its PDF is out of date.
- `cv/attached/` holds the general CV as the Owner's own file, at most one, by the rules of
  [Attached files](#attached-files). It is not a CV in the `cv/<name>.md` sense: it is never
  listed or built with them, whatever its name.
- `cv/.previous/<name>.md` is a CV as it was before an MCP client last replaced it, by the rules
  of an Application's `.previous/`. It is not a CV either. Every replaced text, not only the
  last, is also in `deleted_items`.
- `cv/out/<name>/.previous/` holds each PDF that a later build of that CV replaced, named as in
  `cv/attached/.previous/`. The Owner may delete the folder.

## Replacing and deleting files

**Before Rolecall replaces or deletes a file of the Owner's, a confirmed copy of what it holds is
where the Owner can get it back:** the Document history, `.previous/` or `deleted_items`. A copy is
confirmed once the file, every folder from it up to the Workspace, and any database record that
leads to it are flushed to disk. What was not copied, such as a link, a folder or a file that
Rolecall does not know, is neither replaced nor deleted. `internal/store/replace.go` does this for every such file.

| What the disk says to a folder flush | What Rolecall does |
| --- | --- |
| It is done | Goes on. |
| It failed | Stops, and puts back what was there. If that fails too, the message says which file is in use and where the other one is. A file that was already deleted stays deleted: the message says that a power cut may undo it, and where its copy is. |
| It has no such operation | An ordinary save goes on: the copy is as safe as that disk makes any file. A backup with any such folder says that it is not confirmed. An upgrade of the database format does not start, and an older update backup is not deleted. |

A change that was made while a later step failed is **done, with a warning**. It is not made again,
and an Undo of that kind is used up. A change of several files that stopped part way is **not
finished**: the message says what is done, what is left, which copy has all of it and what to do
next. Deleting a CV again after that goes on with the same deleted item. Restoring one says for each
file whether it is back, not confirmed, not saved, or left because something else has its name.

### When another program saves the same file at the same moment

An Editor or a sync program does not take the Workspace lock, so it can save a file just as Rolecall
replaces or deletes it. Rolecall keeps the file that really had the name and compares it with the one
it expected. `internal/store/outside_save.go` does this for notes, job ads, Documents, attached files,
CVs, built PDFs and the Undo of each.

| Rolecall was | If the file is not the one expected |
| --- | --- |
| Replacing it | Rolecall saves its version. The other one goes to `.previous/kept/` beside it, as `<name>-<12 hex digits><ext>`. The change is done, with a warning that says so and gives that path. If a later step of the change fails, the message gives the path too. |
| Replacing it, and it is now a link or a folder | It is put back, and nothing is changed. The message says so. A link is never moved, as it could lead elsewhere from another folder. |
| Deleting it | It is put back, and nothing is deleted. The message says that the file changed. |
| Making a new file, and one of that name appears | That file stays, and nothing is changed. For a new Application, Rolecall takes away only what it had made, and names the folder if that stays. |

While this goes on, a folder `.rolecall-saving-<number>/` beside the file holds one of the versions,
under its own name. If Rolecall stops there, the next opening of the Workspace, or the next change in
that folder, clears it up:

- **It deletes no file.**
- **A file gets its name back** only when the folder shows that Rolecall had taken the name and not yet
  filled it: the new file is still in `incoming/` there, and the name is free.
- **Every other file goes to `.previous/kept/`.** That can be the older version, another program's, one
  that was being deleted, or one that Rolecall had not finished saving. A notice names the folder: in
  the app and to an AI client, as for privacy (above). Only the program that did it says so, until it closes.
- **Anything else stays as it is.** Rolecall acts only on a folder with exactly the name and layout that
  it makes, at a place and for a file name that it manages. If only the name is as Rolecall gives it, the
  notice names the folder.

Nothing else is put in `.previous/kept/`, so no CV, Document or older copy takes the place of a file
there. The portable export leaves out `.previous/`, and so these copies too. They can be the only copy
of what another program saved, so look there before you rely on an export.

What the system does not give:

- **A program that keeps the file open.** If it writes into the open file after Rolecall has compared
  it, that text goes with the old file. Windows refuses to move a file that is open, unless the
  program allows it.
- **A later save.** All this is for the file that Rolecall replaces or deletes. Once Rolecall's file has
  its name, a save by another program is an ordinary later save: it is in use, and Rolecall says nothing.
  Only when the disk did not confirm Rolecall's file, so that it is to be taken back, does Rolecall look
  again. It then leaves the later save, and says so. A save in the instant between that look and the
  taking back goes to `.previous/kept/`, and the message gives the path.
- **Windows, and disks that cannot swap two files.** Linux and macOS swap the two versions in one step
  on their usual disks. Elsewhere there are two steps, and between them the name has no file. Rolecall's
  own readers of that file wait for up to 3 seconds. Another program that looks then finds none. After a stop it
  stays so until Rolecall clears up.
- **Disks without locks.** Another computer may be at work there, so Rolecall leaves a
  `.rolecall-saving-<number>/` folder alone until it is one hour old. Until then a file can be missing,
  also after the Workspace is opened or the folder is changed.
- **Disks with neither links nor a rename that never replaces,** such as exFAT on some systems.
  Rolecall looks whether the name is free and then takes it. A file that another program makes between
  the two is replaced, also by a new file of Rolecall's.
- **Rolecall's own files.** The copies in `.previous/` and `.versions/`, the Sweep report and the logs
  are written without this.

## `templates/` (optional document Template overrides)

The Plugin's default document Template is three files in `plugin/templates/`: `brand.typ`
(colours, fonts and the header band, shared by both documents), `resume.typ` and
`cover-letter.typ`. To customize one for a Workspace, copy it to `<workspace>/templates/`
under the same name and edit the copy. The next Build uses each Workspace file it finds and
the Plugin default for the rest, and names the overrides it used.

- `<workspace>/brand.typ` at the Workspace root is the older spot for the `brand.typ`
  override. It still applies when `templates/brand.typ` is absent.
- Keep the `#let` names that `resume.typ` and `cover-letter.typ` import from `brand.typ`, and
  the `{{BODY}}`, `{{CONTACT}}` and `{{NAME}}` markers in the document templates, or the
  Build fails.
- Plugin updates to a file never reach a Workspace copy of it. `rolecall doctor` names every
  override in use.
- Nothing else is read from `templates/`. `rolecall doctor` warns about any other file
  there, such as a `style.md` (writing rules belong in `profile/writing-preferences.md`) or
  `fonts/` (fonts load from the Plugin).

## Restore on Windows

A backup saved on Linux may hold names that Windows cannot keep: one with `< > : " | ? * \` or
a control character, one ending in a dot or a space, a device name, or two that differ only in
letter case. The backup is never written.

- A path that Rolecall reads, derives or records is never given another name. That covers
  Documents and their built and attached files, `.previous/` and `sent/`, CVs and
  `cv/out/<name>/`, the Profile files, templates, `.versions/` snapshots, imported Resumes,
  manual Sweeps, and every path in the database or a sent `manifest.yml`. Only another file
  is renamed, with `_` for a character or `-2` for a clash.
- A name Rolecall looks up is kept free even when nothing has it, so another spelling of it
  is renamed. On a disk that ignores letter case, each such name finds what had exactly that
  name in the backup, or nothing. That includes each CV's copy in `cv/.previous/`, and the `.pdf`
  name of a built file. `internal/store/restore_lookups.go` lists them.
- If two such paths clash, or one has a name the computer cannot keep, nothing is restored.
  Restore names the files. The Owner renames one in the original Workspace and saves another
  backup.
- The exception is the folder of a Track or an Application under `jobs/`, which is renamed
  together with every record of it. A Track whose name Windows cannot keep keeps that name;
  its folder is the safe name with a short hash, for a restored and a new Application alike.
  `applications.folder`, `application_sent_files.path` and `profile_versions.application`
  follow the folder.
- Links inside the folder follow renames. One that no longer leads where it did is named.
- Every rename is listed in `<restored folder>-renamed-files.txt`.

A disk that takes names differing only in letter case for one, such as a Mac's, follows the
same rules for those clashes, and renames nothing else. Restore asks the disk. Two forms of
one accented letter, which a Mac takes for one name, also stop the restore. A Save backup of an
earlier release also holds `rolecall-backup-names.txt`, one quoted path to a line, so that restore
can name a file lost in copying. The seal does not cover it and nothing is restored from it.

## Fixtures

`fixtures/workspace/` holds a fictional workspace that covers: every Status; Ready, Written and
no docs; `resume_only`; unknown keys; `approx` entries; an empty log; one malformed
`meta.yml`; attached files; and a Profile with a Contact table. The Go store tests and the Go `build`
tests both load it. Any change to this file updates the fixtures in the same commit.

`fixtures/v0.11-workspace/` is a SQLite Workspace (version 3) exactly as v0.11.2 left it: two example
Applications with stand-in PDFs, a Profile and a CV, imported by that release's `rolecall mcp`. It
tests the upgrade to version 6. `fixtures/v0.12-workspace/` is the same Workspace after `main` at
`2041f6e4`, just before v0.12, opened it: the last format before V1. It tests what V1 does with a
current Workspace it has never opened. Never open either in place or remake it with a newer Rolecall.

`examples/workspace/` is the showcase: a fictional Owner with a complete Profile and CV, and
Applications at every Status with built PDFs (`examples/README.md`). The README and bug reports use it; tests use `fixtures/workspace/`, apart from the
showcase tests listed in `examples/README.md`, which check it still covers what it promises. A change to
this file updates it in the same commit too.

`fixtures/conformance.json` holds this file's rules as vectors that the Go tests
assert for metadata, whole texts (malformed or not), folder names, Follow-up due, posting age, ad URLs
and likely duplicates. The expected values follow this file, not the implementation.

## The first-open record

The full backup before this version first opens a Workspace (ADR-0025) is saved once. The database
itself says so: its `application_id` is `0x526C6330` ("Rlc0") plus the number of the preference
below, once this version has made or opened it. The number is 0 when there was nothing to back up. Earlier releases leave it 0 and ignore it. No table changes, and `user_version` stays the same.
The mark goes wherever the records go, so no file, setting, import or MCP tool stands in for it. The
backup is saved before the mark, so a Workspace restored from it is backed up again.

The preference that tells the Owner about it is `first_open_backup` for number 1, and
`first_open_backup-2` and so on for the next ones. The first whose name is free is used, so a
preference of the Owner's with such a name keeps its value. It has `backup` (where it was saved),
`earlier` (the newest whole backup from before an import or upgrade beside a folder with the
Workspace's name, when `backup` was saved after one: nothing proves it is this Workspace's, and the
notice says so),
`differs`, `not_held` (each with `path` and `why`), `more` (how many names were left out),
`unconfirmed` (its disk cannot confirm that it was saved) and `seen` (the notice was dismissed). It means nothing in a database without the mark, and no settings read
holds it.

The database is marked last. **What is marked equals what the backup holds, but for what this open
made itself, and nothing is replaced that this open did not make.** Just before the mark:

- The backup and every folder that changed are on disk. One failed folder sync stops the open, even
  if a later one succeeds. A file system that has no such operation is let off only when the open
  replaces no record: an import, whose files stay, or a database already in this format. The notice
  then has `unconfirmed`. An upgrade of the format stops instead.
- Rolecall's files, and what links among them lead to, are compared with the backup. New files in
  `.versions` and `.rolecall-original` count as changes unless they are a copy the import made or a
  Document version the database records.
- The backup is still where it was saved, and every file in it matches its SHA-256. That is read
  before the database is locked, and again under the lock if a file's change time has moved. Windows
  gives no change time, so there it is always read twice.
- The database is the same file, and no other program has written in it.

If any of these changed, opening starts again. It starts again too when the only trouble with the
backup is that files of Rolecall's changed while it was being saved, such as an Editor's temporary
file that went. After three tries it stops, unmarked. An import never
replaces a database, folder or backup that another program made meanwhile: it starts again or stops.
It also stops at a `rolecall.sqlite-wal` or `-journal` without its database. One that appears as the
database is published stops it too: the database goes back to `.rolecall-original`, and both stay.
If it cannot go back, later tries stop at the `-wal`: the database is not marked, it is beside an
import's copy, and its header says that it keeps no such log. No release of Rolecall keeps one.
A `-journal` cannot be told apart from Rolecall's own, so a later try would take that in.

A crash can leave the database with a second name in `.rolecall-original`, which the next open takes
away. It refuses to when `.rolecall-original` is a link or is the Workspace folder itself.

Two more short gaps remain for a program that ignores the Workspace lock. Its change stays in the
Workspace, but the backup does not have it:

- a file changed while it is compared, after it was read, or before the mark is committed. The
  database cannot change then: the comparison holds its write lock.
- a database changed while an upgrade step runs

### Update backup retention

Rolecall saves a whole backup before downloading update files. It tracks this Workspace by a
random ID in `.rolecall-update-id`. The ID is local metadata and is excluded from backups, so
a restore can have its own ID without changing the SQLite schema. Rolecall keeps the latest
three successful handoff backups and up to three unmodified failed-attempt backups. It leaves
moved or edited backups and backups it cannot tidy for the Owner.

`.rolecall-update-use` coordinates a handoff with AI clients using this Workspace. The update
holds an exclusive lock while it hands over the package. AI clients hold a shared lock while
connected. Both update metadata files are ignored by the Workspace’s `.gitignore`.

### The first backup

It is a whole backup. **Save backup**, the backup before a later upgrade of the database format and an
update backup are whole backups too: each is the whole Workspace folder, with `rolecall.sqlite` as
one consistent copy and two files more:

- `rolecall-backup-files.txt` lists every file, folder and link that was there, with its SHA-256 or
  where it leads, and why the backup does not hold it in full, if it does not. Its last line is the
  SHA-256 of the rest. An Owner's file with the name of either of these two is stored under another,
  which its line gives. Restore checks every line, and names what the backup lacks and any file the
  list does not have.
  A backup lists every name and kind (file, folder, link, other) in the folder before it copies
  anything, and adds what each later reading sees. Each one it does not hold as that kind it names,
  even one that was moved or removed meanwhile; such a line may be under a name the backup holds as
  no folder, or not at all. If it is Rolecall's, the backup is not saved. Only these go unnamed, by
  their exact names and where Rolecall makes them: `.meta-<digits>` files at the root and in its
  folders, `sent.tmp-<8 hex>` folders directly in an Application folder and `.rolecall-import-`, `-versions-`
  or `-db-<digits>` folders at the root, each with what is in it, and what every backup leaves out
  (below).
  Rolecall does not open a folder with a `rolecall-backup.sha256` at its root, so restore gives an
  Owner's file of that name the name `rolecall-backup.sha256.yours`, or one like it that is free, and
  says so.
- `rolecall-backup.sha256` holds the seal that every release checks, when an older release would
  restore the backup in full. Otherwise it starts `Rolecall backup v2`: an older release refuses it,
  and restore refuses it without the list.

Every whole backup leaves out Rolecall's lock and update-in-use files while they are empty, SQLite's
working files (a journal that is left is kept as `unapplied-sqlite-journal.bin`, or a name like it
that is free), `.rolecall-update-id` and `.rolecall-privacy-seen.json`. A Save backup copies the
activity log and feedback notes after the other files, as they grow while Rolecall runs. It takes the
database snapshot under the Workspace lock and copies the files without it, and fails when one of
Rolecall's parts changed meanwhile. It names to the Owner every file it does not hold in full. Restore
also names the files of the list's `differs` lines, as missing or as changed.

**This version refuses a whole backup, and so the first open, when the backup cannot hold in full
what is Rolecall's**, even if v0.12 opens that Workspace. The message names the file, says that nothing was changed and says
what to do. Rolecall's are the parts of the Workspace in this file, and anything at the folder's root
whose name starts with `.rolecall`, `rolecall`, `.previous` or `.meta-`, ignoring case. What stops it:

- a file or folder that cannot be read, or that never stops changing
- a link out of the folder, or to something the backup does not hold in full
- anything that is not a file, folder or link
- a path that would be too long in the backup
- a name or a size that the backup's disk cannot store, or a name that it cannot tell from another there

The Owner's other files never stop it: the list says what the backup lacks. What is in a folder that cannot be stored is
listed as not held too, and never put in another folder of a like name. Nor does a submitted file
that is missing or was edited, when this is the first open, which keeps it as it was found. A Save
backup and an update backup refuse such a file. An upgrade is stricter: a
database of version 4 or earlier, so from before v0.12, does not open while such a file differs from
its record, as in v0.12.

A later try uses an earlier backup again when it holds exactly what is there, restore would accept
it, only the Owner can read it, and it can be opened to make it durable. Otherwise, as with a
read-only one, it saves another. It never changes the earlier one. Before an upgrade, the records in a
backup that is used again are checked as strictly as in a new one.
