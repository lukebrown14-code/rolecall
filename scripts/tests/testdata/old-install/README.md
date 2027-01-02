# What the old Linux install script left on disk

Used by `old_install_linux_test.go`. The files were read from the GitHub releases on 2 January 2027.
Each archive was first checked against its release's `checksums.txt`.

| File | Holds |
| --- | --- |
| `install-<tag>.sh` | `scripts/install.sh` at that tag, unchanged. The tests run it to make an old install |
| `files-<tag>.txt` | The paths in that release's `rolecall_linux_amd64.tar.gz`. The `arm64` archive has the same paths, and `nogui` has them without `dev.rolecall.Rolecall.*` |
| `released-files.txt` | Every file in every Linux archive, from v0.2.0 to v0.11.2, as `<sha256>  <tag>/<path>`. A hash belongs to one release, so a file of another release is not mistaken for part of this one |

`CONTRIBUTING.md` says how to add a later 0.x release to the list.

v0.1.1 has no Linux archive. v0.1.0, v0.10.0 and v0.11.0 were tagged but never released.

| Releases | Script | What it leaves |
| --- | --- | --- |
| v0.2.0 to v0.7.4 | Four versions, same layout. `install-v0.7.4.sh` has served since v0.3.0 | `share/rolecall/` and the link `bin/rolecall`. No launcher. It deletes the old folder before it moves the new one in |
| v0.8.0 to v0.10.1 | `install-v0.10.1.sh` | Also the launcher and icon. Stopped early, it can leave `share/rolecall.new`, `share/rolecall.previous` and `bin/rolecall.new.<number>` |
| v0.11.1, v0.11.2 | `install-v0.11.2.sh` | The same. It stops if a Workspace is inside the program folder |
