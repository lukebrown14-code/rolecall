# Back up and restore a Workspace

A Workspace backup captures an atomic `rolecall.sqlite` snapshot (`VACUUM INTO`) alongside every managed document, attachment, `sent/` packet, version history, `.rolecall-original/` migration recovery folder, `.rolecall-activity.log`, and `.rolecall-feedback.md`, sealed by `rolecall-backup.sha256`.

## Move to the default folder

First-time desktop launches create `~/.rolecall/workspace` with `0700`/`0600` permissions. Existing `config.toml` paths remain active, and if `config.toml` is missing while `~/rolecall` contains an older Workspace, Rolecall reopens `~/rolecall`.

To copy an older Workspace into `~/.rolecall/workspace` when that folder is unused:

1. Save external Editor files, pause AI clients running `rolecall mcp`, and click **Copy to default folder** under **More › Settings › Backup and export**.
2. Wait for Rolecall to write a backup under `~/.rolecall/backups` and verify the restored copy at `~/.rolecall/workspace` (any AI guardrail set to `Allow` resets to `Ask each time` in the copy). Your original folder stays open; edits made there afterward do not reach the copy.
3. Open **More › Settings › Folders and editor › Switch Workspace…** and select `~/.rolecall/workspace` (`Ctrl+H` on Linux or `Command+Shift+.` on macOS reveals hidden folders). Restart AI clients and remove outdated `--dir` overrides.

Keep Workspaces outside Git repositories; moving a Workspace leaves behind any files previously committed to Git history or pushed to remotes.

## Save a backup

Keep backup folders private: backups are unencrypted. Machine preferences (`config.toml`) and `.git/` history stay outside backups, and CSV, JSON, or `.ics` exports cannot restore a Workspace.

1. Finish and save open Editor changes so files do not change mid-copy.
2. Open **More › Settings › Backup and export**, use **Choose backup parent…** to pick a folder outside the Workspace, and select **Save backup**. Rolecall names a new folder inside it. In browser mode, type the full path to a new folder instead.
3. When copying backups across drives, include hidden files and preserve file modification times so PDF freshness checks stay valid.

## Restore a backup

Only restore backups you trust—`rolecall-backup.sha256` proves integrity after creation, not origin. Restore always creates a new folder and leaves your active Workspace and `config.toml` unchanged.

Under **More › Settings › Backup and export**, use **Choose existing backup…** and **Choose restore parent…**, then select **Restore a copy**. Or run the CLI from a terminal when the Desktop app cannot start or you want to name the new folder yourself:

```sh
rolecall restore ~/backups/rolecall-december ~/rolecall-recovered
rolecall --dir ~/rolecall-recovered
```

Check your Applications in `~/rolecall-recovered` before switching `config.toml` to it. Every AI guardrail stored as `Allow` resets to `Ask each time` in the restored Workspace, and Rolecall prints which guardrails changed.
