# Cross-system backups

Fictional backups that each system restores in CI. The tests are `TestABackupMadeOnAnotherSystemRestoresHere`, `TestBackupWithWindowsFormNamesRestoresOnEverySystem` and `TestWindowsRestoreListsEveryRename` in `internal/testenv/upgrade/tests`.

| Folder | Made on | How it was made | Stored or built |
| --- | --- | --- | --- |
| `linux-made/` | Linux | `ROLECALL_MAKE_BACKUP=<new folder> go test -run TestMakeCrossSystemBackup ./internal/testenv/upgrade/tests`. V1 saves this backup when it first opens `old-releases/v0.11.2-full`. | Made by the product, then stored. |
| `macos-made/` | macOS | The same command, on a GitHub Intel Mac runner. | Made by the product, then stored. |
| `windows-made/` | Windows | The same command, on a GitHub Windows runner. | Made by the product, then stored. |
| `linux-made-names/` | Linux | `ROLECALL_MAKE_NAMES_BACKUP=<new folder> go test -run TestMakeCrossSystemNamesBackup ...`. The Workspace holds five names with reserved characters in WSL's form (U+F000 plus the character), which a Windows disk can keep. | Made by the product, then stored. |

Make a backup from a clean checkout. Git keeps no empty folder, so a backup that lists one cannot be stored here.

Each CI system also makes and restores its own backup in the test run (`TestABackupMadeHereWithHardNamesRestoresHere`).

Not in these folders, and why:

- **Names a folder cannot hold on another system.** A letter-case pair, a device name (`CON.md`), a name that ends in a dot or a space, and the composed and decomposed forms of one accent cannot sit in one folder on Windows or macOS. A Git checkout on those systems would lose one of them or fail, so they are tested only on the system that holds them.

Git ignores everything in a backup folder, because each backup holds the Workspace's own `.gitignore`. Add files here with `git add -f`.
