# fsnotify, patched

A copy of [fsnotify](https://github.com/fsnotify/fsnotify) v1.10.1 without its tests and
command. It keeps its own [licence](LICENSE).

On macOS, v1.10.1 can close a file descriptor twice when a Watcher is closed, or a path is
added, while its event goroutine is at work. The number may belong to another file by then,
so Rolecall lost or misdirected a write to an unrelated file.

`backend_kqueue.go` is the only file changed, apart from import paths. Its `fds` lock makes
each open, close and lookup of a descriptor one step. `descriptor_test.go` covers it.

On macOS, v1.10.1 can also drop the watch on a folder that is added as soon as its Create
event arrives: its event goroutine may be recording the same folder, and then replaces the
flags `Add` set. Files made in the folder later were never reported. `openWatch` now reads
the flags to keep under the `fds` lock. `new_folder_kqueue_test.go` covers it.

It is a copy, not a `replace` line in `go.mod`, because `go install` refuses a module that
has one. Dependabot does not update it. Go back to the released module once a release has
both fixes and both tests pass with it on macOS.
