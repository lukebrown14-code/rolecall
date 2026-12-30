# fsnotify, patched

A copy of [fsnotify](https://github.com/fsnotify/fsnotify) v1.10.1 without its tests and
command. It keeps its own [licence](LICENSE).

On macOS, v1.10.1 can close a file descriptor twice when a Watcher is closed, or a path is
added, while its event goroutine is at work. The number may belong to another file by then,
so Rolecall lost or misdirected a write to an unrelated file.

On Windows, an error that waits to be read when the Watcher is closed took the request to
close and never answered it, so `Close` hung.

Two files are changed, apart from import paths:

- `backend_kqueue.go`: its `fds` lock makes each open, close and lookup of a descriptor one
  step. `descriptor_test.go` covers it.
- `backend_windows.go`: `sendError` puts the request to close back for the reader, as
  `sendEvent` does. `close_windows_test.go` covers it.

It is a copy, not a `replace` line in `go.mod`, because `go install` refuses a module that
has one. Dependabot does not update it. Go back to the released module once a release has
both fixes, `descriptor_test.go` passes with it on macOS and `close_windows_test.go` on
Windows.
