# Upgrade and roll back

Database migrations move forward only (`1 → 2 → 3 → 4 → 5`). Always save a verified backup before upgrading so you have a clean rollback copy that an older release can open.

## Before upgrading

Never place a Workspace inside `Rolecall.app` or `~/.local/share/rolecall`; Rolecall refuses to open a Workspace there and `install.sh` stops without modifying anything.

1. Quit the Rolecall desktop app and stop or disconnect AI clients running `rolecall mcp`.
2. Save a manual backup ([Save a backup](backup-and-restore.md#save-a-backup)) and keep that folder untouched.
3. If your Workspace predates SQLite (`workspace.json` present, no `rolecall.sqlite`), also copy the raw folder with hidden files (`cp -a ~/rolecall ~/rolecall-before-v1`) before launching a SQLite release for the first time. The first launch saves a copy and imports it once.

## Update a Linux package

When a newer version exists, **Update** shows its Release notes and a command to copy. On an Ubuntu,
Debian or Arch Linux package, the command installs exactly that version and keeps the same kind of
package. Follow the steps above it: save a backup, close Rolecall and close any AI client. Then paste
it into a terminal.

The command uses Cosign to check who made the download. If you don't have it, the command
[downloads it for that run only](../setup/install.md#verify-a-download). Before it asks for your
administrator password, it checks that:

- Rolecall is installed as that kind of package, and is not newer than the version shown
- Rolecall and every AI client of yours that uses it are closed
- the download matches the release's checksum, and this project's release workflow signed that version

With your password, it copies the download to a private folder and checks it again. It also checks
that the installed package has not changed, and that nobody else on this computer has Rolecall or an
AI client open. It then starts apt or pacman. Do not start another install of Rolecall, or open it, in
the moment between: nothing can check then. Afterwards the command reports success only if every file
is right and Rolecall runs and gives the new version.

If a check fails, or you cancel, the old version stays. The command says why, and what is installed
now. Two causes need a step from you:

- **Another program is installing software.** Wait for it to finish, then run the command again.
- **A system package is missing or too old.** Update your whole system, with `sudo pacman -Syu` on
  Arch Linux, then run the command again. Arch Linux does not support updating only some packages.

If the install stops partway, for example in a power cut or on a full disk, Rolecall may not open.
Your Workspace is not part of the package, so it is safe. Free some disk space if it is full, then
**run the same command again**. It installs a damaged copy again. Two cases need a step first:

- **Ubuntu and Debian:** apt may ask for `sudo dpkg --configure -a`.
- **Arch Linux:** after a power cut, pacman may say that it cannot lock its database. Check that no other
  package manager is running, then remove the lock: `sudo rm /var/lib/pacman/db.lck`.

If Rolecall cannot tell how it was installed, **Update** gives a command that opens the release page
instead.

### Repair an unfinished record on Arch Linux

A power cut can also leave pacman with an unfinished record of Rolecall, which it cannot update. The
command then stops and says so. First see what is there:

```sh
pacman -Dk
pacman -Qo /usr/bin/rolecall /usr/lib/rolecall /usr/share/licenses/rolecall \
  /usr/share/applications/dev.rolecall.Rolecall.desktop \
  /usr/share/icons/hicolor/scalable/apps/dev.rolecall.Rolecall.svg
```

The first command names the unfinished record, such as `'rolecall-1.2.0-1'`. The second says who owns
each file that the install left. Go on only if:

- the record is `rolecall-` and the version, and not another package, such as `rolecall-git`
- each path has no owner or does not exist. If a package owns one, stop: that file is not a leftover.

Then remove that one record, and move the files aside. pacman asks before it removes the record. An
error for a path that does not exist is fine.

```sh
sudo pacman -R rolecall
sudo mkdir /root/rolecall-unfinished
sudo mv /usr/bin/rolecall /root/rolecall-unfinished/command
sudo mv /usr/lib/rolecall /root/rolecall-unfinished/program
sudo mv /usr/share/licenses/rolecall /root/rolecall-unfinished/licenses
sudo mv /usr/share/applications/dev.rolecall.Rolecall.desktop /root/rolecall-unfinished/
sudo mv /usr/share/icons/hicolor/scalable/apps/dev.rolecall.Rolecall.svg /root/rolecall-unfinished/
```

[Install Rolecall](../setup/install.md) again. Once it opens, you can delete `/root/rolecall-unfinished`.

## Automatic backups and version rules

An update replaces the program, not your Workspace. Rolecall saves a full backup beside the
Workspace, such as `~/rolecall-backup-v4-20261229-101500.000`:

- before this version first opens an existing Workspace, even when the format has not changed
- before it changes the database format

If it cannot save one, it does not open the Workspace. Free some space or make the folder that holds
the Workspace writable, then open it again. Rolecall tells you where the first backup is, in a
notice and under **Settings → Backup and export**. It never removes these backups. Delete old ones
yourself; keep them as private as the Workspace. A new Workspace needs none.

An open can stop after it has updated the records, for example when the computer shuts down. The
next open then saves a second backup, which older releases cannot read. The notice names both. Rolecall
finds the first one by the folder's name, so it cannot tell whether that backup is of this Workspace or
of another that had the same name: check what is in it before you go back to it.

Some disks, such as some network and removable ones, cannot confirm that a backup was saved. Rolecall
still opens the Workspace there and says so in the notice; keep a copy of the backup on another disk.
It does not open a Workspace from v0.11 or earlier there, because that upgrade changes the records.
Copy the Workspace folder to this computer's own disk and open it there.

The number after `-backup-v` is the Workspace version, and `-v0-` is from before the database
(v0.7.4 and earlier). Restore any of them with `rolecall restore`.

**To go back to v0.12, restore the `-backup-v5-` copy.** V1 adds two empty columns for offered pay and
corrected Statuses, so v0.12 refuses a Workspace that V1 has opened.

The first backup holds the whole Workspace folder as it was found, your own files included, and
`rolecall-backup-files.txt` in it lists every one. The notice names what needs your attention:

- **Files that no longer match what Rolecall recorded**, such as a submitted file edited by hand. The
  backup holds them as they were. An upgrade from v0.8 to v0.11 still stops on such a file, as v0.12
  does, because it changes the database format.
- **Which of your own files the backup does not hold in full, and why**: one that could not be read, a
  link that leads out of the folder, or a file that never stopped changing. Restoring names them again.
- **Tracks Rolecall added**, from v0.7.4 or earlier: an Application named a Track that
  `workspace.json` did not list.
- **Folders under `jobs/` with no `meta.yml`**, from v0.7.4 or earlier: they are not Applications,
  and their files are left as they are. A folder with sent files and no `meta.yml` stops the
  upgrade.
- **Each `meta.yml` with lines Rolecall does not use**, such as `salary:` or a mistyped key. Check
  these: a mistyped key means the value was not read.

Those lines stay in the file. Each Application shows its own under **Old details Rolecall does not
use**, and the portable export includes them. Your AI client is not given them.

A list, a `|` block or other indented lines under such a key stop the upgrade, as v0.12 and v0.7.4
could not read them. The message names the file and the line. Put the value on the key's line, or
move it to `notes.md` in the same folder, then open again.

Rolecall's own files must all be in it. If one cannot be copied, such as a submitted file you have no
permission to read, this version does not open the Workspace, even if v0.12 does. The message names
the file and says what to do. Your Workspace is not changed. Fix the file, then open it again.

If the folder has no Profile and no Application, only its Rolecall files are copied. A copy of a
Workspace that this version has already opened gets no second first backup.

An older release restores the first backup only when the folder held nothing beyond Rolecall's own
files, all in order. It refuses any other with `backup is damaged or incomplete`. To use one there,
copy the backup folder, delete `rolecall-backup.sha256` from the copy, and open the copy.

If another program says it is still working on the Workspace, it may be saving a backup. Wait, then
try again.

```mermaid
flowchart TD
    Open["Open Workspace"] --> Match{"DB user_version vs binary"}
    Match -->|Equal, first open in this version| First["Save backup beside Workspace"] --> Run
    Match -->|Equal, opened before| Run["Read and write normally"]
    Match -->|Older DB + Desktop or MCP| Upgrade["Save backup beside Workspace, then migrate forward"]
    Match -->|Older DB + doctor or export| Prompt["Stop read-only: open once in Rolecall first"]
    Match -->|Newer DB + older binary| Block["Refuse to open: upgrade binary or restore older backup"]
```

| Scenario | Behaviour |
| --- | --- |
| **Desktop or `rolecall mcp` opens an older `rolecall.sqlite`** | Saves a backup beside the Workspace and migrates in transactional steps ([ADR-0018](../../adr/0018-schema-version-ladder.md)) |
| **This version first opens a Workspace whose format has not changed** | Saves a full backup beside it, then opens it |
| **`rolecall doctor` or `rolecall export` opens an older `rolecall.sqlite`** | Leaves the database untouched and asks you to open the Workspace once in Rolecall first |
| **Older SQLite release opens a newer `rolecall.sqlite`** | Refuses before writing (`written by a newer Rolecall`); install the newer release or restore a backup made by the older one |
| **Running `rolecall mcp` stays open across an upgrade** | Refuses every write until you restart Rolecall or reconnect MCP (for example, `/mcp` in Claude Code) |
| **`v0.7.4` or earlier opens a migrated SQLite Workspace** | Ignores `rolecall.sqlite` and reads only frozen pre-import legacy files ([SCHEMA.md](../../reference/SCHEMA.md)). If it changes them, this version names each changed file in a notice, once per change. Make the change again in Rolecall to keep it |

## Roll back

Installing an older binary does not downgrade `rolecall.sqlite`. Leave your current Workspace folder intact—it holds your latest edits—and restore into a new folder:

1. Quit Rolecall and stop any AI client running `rolecall mcp`.
2. Pin and install the older release (`curl -fsSL https://raw.githubusercontent.com/lukebrown14-code/rolecall/main/scripts/install.sh | ROLECALL_VERSION=v0.11.1 sh`) and check `rolecall --version`. The installer does not replace a 1.x Linux package with an older one, so remove it first with `sudo apt remove rolecall` or `sudo pacman -R rolecall`.
3. Restore data that release can read into a fresh folder:
   - **Back to a SQLite release:** run `rolecall restore ~/backups/before-upgrade ~/rolecall-rollback` with the release that created that backup.
   - **Back to `v0.7.4` or earlier:** copy `~/rolecall-before-v1` (or the Workspace's `.rolecall-original/` contents) into `~/rolecall-rollback`.
4. Launch `rolecall --dir ~/rolecall-rollback`, verify your Applications, and copy over by hand any edits made after the backup.
5. When upgrading forward again later, open one folder only—Rolecall never merges two diverged Workspaces.
