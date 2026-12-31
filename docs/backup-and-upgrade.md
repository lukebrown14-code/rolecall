# Back up, restore and upgrade

## Move to the default folder

The first desktop launch creates `~/.rolecall/workspace` with private permissions.
An existing setting still wins. If settings are lost and only the former default
`~/rolecall` contains a Workspace, Rolecall reopens it.

1. Finish external edits and pause AI clients. In **Settings → Backup and export**,
   choose **Copy to default folder**. This option appears when the destination is unused.
2. Rolecall saves a backup under `~/.rolecall/backups` and verifies the restored copy.
   The same restore rules below apply, including changes to AI guardrails.
   The original stays open. Further edits there will not reach the copy.
3. In **Settings → Folders and editor → Switch Workspace**, choose
   `~/.rolecall/workspace`. Show hidden folders with Ctrl+H on Linux or
   Command+Shift+. on macOS. Restart AI clients and check for explicit `--dir` overrides.

New Workspaces start without a Git repository. If you choose a folder in a Git
checkout, Rolecall asks you to select it again. Moving a Workspace leaves any
previously committed files in Git history and on existing remotes.

## Back up or restore a Workspace

In **Settings → Backup and export**, enter the full path of a new folder outside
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
A restored Workspace never keeps an AI guardrail at Allow: those come back as Ask each
time, and the restore says which. Block and Ask are kept.
Only restore trusted backups. Checksums detect damage but do not prove origin.

## Upgrade, pin a version and roll back

Treat an upgrade as one-way and keep a copy so you can go back. Rolling back means restoring data
that an older release can read. Installing the older binary does not do that.

### What an update does with your data

An update replaces the program, not your Workspace. Rolecall saves a full backup beside the
Workspace, such as `~/rolecall-backup-v3-20261229-101500.000`:

- before this version first opens an existing Workspace, even when the format has not changed
- before it changes the database format

If it cannot save one, it does not open the Workspace. Free some space or make the folder that holds
the Workspace writable, then open it again. Rolecall tells you where the first backup is, in a
notice and under **Settings → Backup and export**. It never removes these backups. Delete old ones
yourself; keep them as private as the Workspace. A new Workspace needs none.

Some disks, such as some network and removable ones, cannot confirm that a backup was saved. Rolecall
still opens the Workspace there and says so in the notice; keep a copy of the backup on another disk.
It does not change the database format there. Copy the Workspace folder to this computer's own disk
and open it there.

The number after `-backup-v` is the Workspace version, and `-v0-` is from before the database
(v0.7.4 and earlier). Restore any of them with `rolecall restore`.

The first backup holds the whole Workspace folder as it was found, your own files included, and
`rolecall-backup-files.txt` in it lists every one. The notice names what needs your attention:

- **Files that no longer match what Rolecall recorded**, such as a submitted file edited by hand. The
  backup holds them as they were. An upgrade from v0.8 to v0.10 still stops on such a file, as v0.11
  does.
- **Which of your own files the backup does not hold in full, and why**: one that could not be read, a
  link that leads out of the folder, or a file that never stopped changing. Restoring names them again.

Rolecall's own files must all be in it. If one cannot be copied, such as a submitted file you have no
permission to read, this version does not open the Workspace, even if v0.11 does. The message names
the file and says what to do. Your Workspace is not changed. Fix the file, then open it again.

If the folder has no Profile and no Application, only its Rolecall files are copied. A copy of a
Workspace that this version has already opened gets no second first backup.

An older release restores the first backup only when the folder held nothing beyond Rolecall's own
files, all in order. It refuses any other with `backup is damaged or incomplete`. To use one there,
copy the backup folder, delete `rolecall-backup.sha256` from the copy, and open the copy.

If another program says it is still working on the Workspace, it may be saving a backup. Wait, then
try again.

Never keep a Workspace inside the program folder (`Rolecall.app` or `~/.local/share/rolecall`).
Rolecall refuses to open one there, and `install.sh` stops without changing anything.

### Before you upgrade

1. Quit Rolecall and any AI client running `rolecall mcp`, so no older writer is running when the new
   release imports or upgrades the Workspace.
2. Save a backup (see [Back up a Workspace](#back-up-or-restore-a-workspace)) and keep that folder. It is your rollback point.
3. If you still have a Workspace from before v1 (it has `workspace.json` and no `rolecall.sqlite`),
   also copy the whole folder, hidden files included (`cp -a ~/rolecall ~/rolecall-before-v1`). The
   first v1 start saves a copy and imports it once. Backups saved by v1 hold `rolecall.sqlite`, which releases up to
   v0.7.4 cannot read.

### What an older release does with a newer Workspace

- **Workspace versions:** `rolecall.sqlite` records a Workspace version. v1 releases before the
  schema ladder (ADR-0018) wrote version 1, and releases with the ladder write version 2 or later.
  Version 3 adds the table that keeps what an AI client deletes. A writer (the Desktop app or
  `rolecall mcp`) upgrades an older database the first time it opens it. Upgrades only move forward.
- **An older release opening a newer database** is refused before anything is written:
  `rolecall.sqlite was written by a newer Rolecall (Workspace version N; this Rolecall reads up to
  version M). Install that Rolecall again, or restore a backup made with this one`. A v1 release from
  before the ladder reports `incomplete or unsupported Workspace version` instead.
- **A Rolecall that was already open during the upgrade**, such as `rolecall mcp` in an AI chat, keeps
  running the old program. It refuses every change until you restart it: quit and reopen Rolecall, or
  reconnect its MCP server in your AI client (in Claude Code, `/mcp`). Releases before this check do
  not refuse, so quit them first.
- **`doctor` and `export` on a database that still needs upgrading** never upgrade it. They stop with
  `rolecall.sqlite is from an older Rolecall (Workspace version N; this Rolecall uses version M). Open
  the Workspace once in Rolecall to upgrade it, then retry`.
- **v0.7.4 and earlier (before the SQLite Workspace):** these releases have no code that reads
  `rolecall.sqlite`. Pointed at a migrated Workspace, they read only the old files, which Rolecall
  stops updating at the import (see [SCHEMA.md](reference/SCHEMA.md)). Status changes, new Applications and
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

