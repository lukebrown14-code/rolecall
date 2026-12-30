# Upgrade and roll back

Database migrations move forward only (`1 → 2 → 3`). Always save a verified backup before upgrading so you have a clean rollback copy that an older release can open.

## Before upgrading

Never place a Workspace inside `Rolecall.app` or `~/.local/share/rolecall`; Rolecall refuses to open a Workspace there and `install.sh` stops without modifying anything.

1. Quit the Rolecall desktop app and stop or disconnect AI clients running `rolecall mcp`.
2. Save a manual backup ([Save a backup](backup-and-restore.md#save-a-backup)) and keep that folder untouched.
3. If your Workspace predates SQLite (`workspace.json` present, no `rolecall.sqlite`), also copy the raw folder with hidden files (`cp -a ~/rolecall ~/rolecall-before-v1`) before launching a SQLite release for the first time.

## Automatic backups and version rules

When a writer (`rolecall` or `rolecall mcp`) opens an older `rolecall.sqlite`, it first saves a full backup beside the Workspace—such as `~/rolecall-backup-v2-20261229-101500.000`—and aborts if the backup fails. Rolecall never deletes automatic backups; keep them private and remove old ones yourself.

```mermaid
flowchart TD
    Open["Open Workspace"] --> Match{"DB user_version vs binary"}
    Match -->|Equal| Run["Read and write normally"]
    Match -->|Older DB + Desktop or MCP| Upgrade["Save backup beside Workspace, then migrate forward"]
    Match -->|Older DB + doctor or export| Prompt["Stop read-only: open once in Rolecall first"]
    Match -->|Newer DB + older binary| Block["Refuse to open: upgrade binary or restore older backup"]
```

| Scenario | Behaviour |
| --- | --- |
| **Desktop or `rolecall mcp` opens an older `rolecall.sqlite`** | Saves a backup beside the Workspace and migrates in transactional steps ([ADR-0018](../../adr/0018-schema-version-ladder.md)) |
| **`rolecall doctor` or `rolecall export` opens an older `rolecall.sqlite`** | Leaves the database untouched and asks you to open the Workspace once in Rolecall first |
| **Older SQLite release opens a newer `rolecall.sqlite`** | Refuses before writing (`written by a newer Rolecall`); install the newer release or restore a backup made by the older one |
| **Running `rolecall mcp` stays open across an upgrade** | Refuses every write until you restart Rolecall or reconnect MCP (for example, `/mcp` in Claude Code) |
| **`v0.7.4` or earlier opens a migrated SQLite Workspace** | Ignores `rolecall.sqlite` and reads only frozen pre-import legacy files ([SCHEMA.md](../../reference/SCHEMA.md)) |

## Roll back

Installing an older binary does not downgrade `rolecall.sqlite`. Leave your current Workspace folder intact—it holds your latest edits—and restore into a new folder:

1. Quit Rolecall and stop any AI client running `rolecall mcp`.
2. Pin and install the older release (`curl -fsSL https://raw.githubusercontent.com/lukebrown14-code/rolecall/main/scripts/install.sh | ROLECALL_VERSION=v0.11.1 sh`) and check `rolecall --version`.
3. Restore data that release can read into a fresh folder:
   - **Back to a SQLite release:** run `rolecall restore ~/backups/before-upgrade ~/rolecall-rollback` with the release that created that backup.
   - **Back to `v0.7.4` or earlier:** copy `~/rolecall-before-v1` (or the Workspace's `.rolecall-original/` contents) into `~/rolecall-rollback`.
4. Launch `rolecall --dir ~/rolecall-rollback`, verify your Applications, and copy over by hand any edits made after the backup.
5. When upgrading forward again later, open one folder only—Rolecall never merges two diverged Workspaces.
