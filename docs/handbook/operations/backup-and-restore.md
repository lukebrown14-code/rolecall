# Back up and restore a Workspace

A Workspace backup is a copy of the whole Workspace folder, with `rolecall.sqlite` as one consistent snapshot, sealed by `rolecall-backup.sha256`. **Save backup**, the backup before an update and the backup before the first open all hold the same.

## What a backup holds

| In the backup | Examples |
| --- | --- |
| Rolecall's files | Records, Documents, attached files, `sent/`, version history, `.rolecall-original/`, the activity log and feedback notes |
| Your own files | Anything else you keep in the folder, such as certificates, and a `.git/` folder |
| The list | `rolecall-backup-files.txt` names every file, folder and link that was there |

It leaves out, on purpose, Rolecall's lock and update-in-use files, SQLite's working files, the random ID that names update backups and the privacy warnings you have dismissed.

- **Privacy warnings start again in a restored Workspace.** They are about one folder on one disk.
- **The other two notices stay dismissed**, because what you dismissed travels with the backup. One is about old record files that changed after the import (kept in `.rolecall-original/changed-records.json`). The other says where your Workspace was backed up before its first open (kept in the database).

Some things cannot be held in full: a link that leads out of the folder (the backup holds the link, not what it leads to), a file or folder that cannot be read, a file that keeps changing or is moved away while the backup is saved, or a pipe or other special file. A disk can also be the reason: a USB stick formatted as exFAT or FAT cannot store a name such as `What next?.txt`, two names that differ only in capitals, or, with FAT, a file of 4 GB or more.

- **If it is one of your own files**, the backup is saved. The message after **Save backup** names each one and why, and so does the list.
- **If it is one of Rolecall's files**, nothing is saved. The message names it and says what to do. A missing or edited submitted file also stops **Save backup**.

## Move to the default folder

First-time desktop launches create `~/.rolecall/workspace` with `0700`/`0600` permissions. Existing `config.toml` paths remain active, and if `config.toml` is missing while `~/rolecall` contains an older Workspace, Rolecall reopens `~/rolecall`.

To copy an older Workspace into `~/.rolecall/workspace` when that folder is unused:

1. Save external Editor files, pause AI clients running `rolecall mcp`, and click **Copy to default folder** under **More › Settings › Backup and export**.
2. Wait for Rolecall to write a backup under `~/.rolecall/backups` and verify the restored copy at `~/.rolecall/workspace` (any AI guardrail set to `Allow` resets to `Ask each time` in the copy). Your original folder stays open; edits made there afterward do not reach the copy.
3. Open **More › Settings › Folders and editor › Switch Workspace…** and select `~/.rolecall/workspace` (`Ctrl+H` on Linux or `Command+Shift+.` on macOS reveals hidden folders). Restart AI clients and remove outdated `--dir` overrides.

Keep Workspaces outside Git repositories; moving a Workspace leaves behind any files previously committed to Git history or pushed to remotes.

## Save a backup

Keep backup folders private: backups are unencrypted. Machine preferences (`config.toml`) stay outside backups, and CSV, JSON, or `.ics` exports cannot restore a Workspace.

1. Finish and save open Editor changes so files do not change mid-copy.
2. Open **More › Settings › Backup and export**, use **Choose backup parent…** to pick a folder outside the Workspace, and select **Save backup**. Rolecall names a new folder inside it. In browser mode, type the full path to a new folder instead. Read the message: it names anything the backup does not hold in full. With more than 20, it gives the number and folds the names away.
3. If saving fails once the folder has its name, Rolecall renames the folder to `do-not-use-…` and never deletes it. It may be out of date and cannot be restored. Delete it when a later backup succeeds. If Rolecall itself is stopped before the backup is finished, the folder may keep its own name, and restore refuses it too.
4. When copying backups across drives, include hidden files and preserve file modification times so PDF freshness checks stay valid.

## Restore a backup

Only restore backups you trust—`rolecall-backup.sha256` proves integrity after creation, not origin. Restore always creates a new folder and leaves your active Workspace and `config.toml` unchanged.

Under **More › Settings › Backup and export**, use **Choose existing backup…** and **Choose restore parent…**, then select **Restore a copy**. Or run the CLI from a terminal when the Desktop app cannot start or you want to name the new folder yourself:

```sh
rolecall restore ~/backups/rolecall-december ~/rolecall-recovered
rolecall --dir ~/rolecall-recovered
```

Restore names what did not come back: files the backup does not hold in full, and files that were not where or as Rolecall had recorded them when it was saved. It accepts backups saved by earlier releases. If the disk for the restored copy is full, nothing is restored and the backup stays as it was.

A file of your own named `rolecall-backup.sha256` is restored as `rolecall-backup.sha256.yours`, or another name like it when that one is taken, and the message says so. Links to it follow. Rolecall does not open a folder with a file of the first name, because it takes it for a backup: if you added such a file to your Workspace, rename it and open the Workspace again.

Check your Applications in `~/rolecall-recovered` before switching `config.toml` to it. Every AI guardrail stored as `Allow` resets to `Ask each time` in the restored Workspace, and Rolecall prints which guardrails changed.

An older release restores a backup only when the folder held nothing beyond Rolecall's own files, all in order. To use any other there, copy the backup folder, delete `rolecall-backup.sha256` from the copy, and open the copy.
