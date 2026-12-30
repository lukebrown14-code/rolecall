# Desktop pipe contract

How the program that shows the window (the **parent**, Electron in V1) runs the Go program that
serves the Desktop app (the **child**). The decision is
[ADR-0025](../adr/0025-electron-desktop-shell-on-three-platforms.md). The child's half is
[`internal/desktop/pipe`](../../internal/desktop/pipe/pipe.go) and
[`cmd/rolecall/desktop_pipe.go`](../../cmd/rolecall/desktop_pipe.go). The
[command tests](../../cmd/rolecall/tests/desktop_pipe_test.go) play the parent.

## Starting the child

```sh
rolecall desktop-pipe              # Workspace from config.toml, with first run and recovery
rolecall desktop-pipe --dir PATH   # or an explicit Workspace
```

The command is hidden from `--help`. The parent starts it by absolute path, with a pipe on each
standard stream:

| Stream | Carries |
| --- | --- |
| stdin | Messages from the parent. Closing it ends the run |
| stdout | Messages from the child, and nothing else |
| stderr | Text for people: import progress, and why the child failed. Keep reading it, or the child can block |

The child refuses to run when stdin or stdout is a terminal or a file, because the sign-in link
would end up there. In Node, `spawn(path, ['desktop-pipe'], { stdio: 'pipe' })` is right on each
system.

## Messages

Each message is one JSON object in UTF-8 on one line, ending in `\n`. Its `type` says what it is.

```mermaid
sequenceDiagram
    participant P as Parent
    participant C as Child (rolecall desktop-pipe)
    P->>C: start the process
    C->>P: hello, with the version
    Note over P: Same version? If not, close stdin
    P->>C: start
    Note over C: Opens the Workspace, binds 127.0.0.1
    C->>P: ready, with the sign-in link
    P->>C: redeems the link over HTTP
    C->>P: request 1, reload with a fresh sign-in link
    P->>C: reply 1, accepted
    Note over P: Redeem the link and wait for every save to be answered, then load the page
    P->>C: close stdin
    Note over C: Finishes any write, exits 0
```

| Type | From | Fields | Meaning |
| --- | --- | --- | --- |
| `hello` | child | `version` | Always the first message. The same text as `rolecall --version`, without `rolecall ` |
| `start` | parent | none | The version is accepted. Sent once |
| `ready` | child | `url` | The server is listening. `url` signs in once. Never log it or pass it as an argument |
| `request` | child | `id`, `action`, the action's own fields | Do a native action |
| `reply` | parent | `id`, then `error` or the action's result | Answers the request with that `id` |

```json
{"type":"hello","version":"v1.0.0"}
{"type":"start"}
{"type":"ready","url":"http://127.0.0.1:49152/RANDOM/?t=TOKEN"}
{"type":"request","id":1,"action":"reload","url":"http://127.0.0.1:49152/RANDOM/?t=NEW_TOKEN"}
{"type":"reply","id":1}
```

### Version

The two programs ship together, so their versions must be equal. The parent compares them. If they
differ, it closes stdin without sending `start` and tells the Owner that the install is incomplete,
and to install Rolecall again.
The child opens no Workspace and writes no file before `start`, so a mismatched pair changes nothing.

There is no second version number for the messages. Change both programs in the same commit.

### No `hello`

The child sends `hello` before it opens any file. If none comes within 30 seconds, the parent tells
the Owner that Rolecall did not start and kills the child. This is the only time it may.

### Between `start` and `ready`

The first opening of an old Workspace imports it, which can take minutes. Show that Rolecall is
starting, and do not set a short time limit. If the pipe closes before the child has changed any
Workspace, the child exits 0 at once, whatever it is waiting for, another program's lock included.
From its first change it finishes starting, then ends as below. If the Workspace cannot be opened, `ready` still
comes, and the link shows the recovery screen. If the child exits before `ready`, show its stderr.

## Native actions

Each action is one method of [`screens.Host`](../../internal/desktop/screens/host.go).

| Action | Request fields | Reply fields | Status |
| --- | --- | --- | --- |
| `reload` | `url`, a fresh sign-in link at the current loopback origin, optional `request_id` | none | Works |
| `pick_folder` | `title`, optional absolute `initial` path and `request_id` | Absolute `path`, absent if the Owner cancelled | Works |
| `open_external` | `url`, an absolute HTTPS address without credentials | none | Works |
| `reveal` | `paths`, one or more absolute paths | none | Reserved for #529 |
| `set_appearance` | `mode`: `system`, `light` or `dark` | none | Reserved for #529 |

Until a reserved action is built, the child sends no request for it and the screen gets an error.

- **Match replies by `id`.** Use a positive integer. Requests can overlap, and replies can come in
  any order. Go ignores a late reply after a request ends.
- **Always reply to a request with a valid ID.** Use a short `error` string for unknown actions,
  bad fields or a failed action. A reply has either an error or the action’s result.
- **Wait for the Owner.** A folder picker is parented to the window and has no reply deadline. A
  cancelled picker returns only `type` and `id`. A path is a JSON string and may contain whitespace,
  quotes and non-ASCII characters. Go stops waiting when the HTTP request or pipe ends. Electron
  ends a pending picker request when the window or its renderer goes away.
- **Identify the request.** Electron sets `X-Rolecall-Request` on local POSTs. Go echoes its numeric
  string as `request_id` on picker and reload actions. Only the matching POST is exempt from the
  save guard while its picker is open. The guard counts the POST again before Go receives a path.
- **Check links on both ends.** Only parsed HTTPS links with a hostname and no username or password
  go to the usual browser. Electron applies the same rule to new windows, top-level navigation and
  redirects from the page. A job ad can contain untrusted text.
- **Acknowledge a queued reload at once.** The POST that requested it cannot be answered until Go
  gets this reply. Electron redeems the latest link in its in-memory session and navigates once the window has no
  unanswered saves. If another write overlapped, the Owner can review its result before reloading.
  The token never enters a window address. Go sends no page redirect on a successful Electron
  switch or recovery.
- **Bound unattended waits.** Go gives up on `reload`, `open_external` and other actions that
  need no answer from the Owner after 10 seconds.

To add an action, add its fields to the message types in `pipe.go`, implement the `Host` method,
and add a short handler, tests and a row here.

## Ending the run

The parent closes the child's stdin, then waits for it to exit. If the parent crashes, the system
closes the pipe, and the same thing happens. No signal is needed, because Windows has none to send.
The child then:

1. answers as usual for a quarter of a second, so a request that has arrived but is not read yet
   is not cut off, then takes no new requests and ends live refresh;
2. fails native actions still waiting for a reply;
3. gives requests in progress 3 seconds to finish, and longer while one is writing to the
   Workspace, so a save is still answered. Opening a page can write too;
4. closes the connections that are left, finishes any other work it has begun, closes the
   Workspace and exits.

A write can wait 10 seconds for another writer's lock, and a backup can take longer.

**Do not kill the child after a short wait.** That could lose the Owner's last change.

If the child ends first, or the parent cannot start it or understand it, the parent closes stdin
(and before `start` kills the child), **then** says so in a message box, waits for the Owner to
close it, and exits. On macOS an open message box holds up the whole parent.

### While a save is unanswered

A failed save shows its message in the window, so the parent keeps the window, and the page in it,
until the child has answered. The parent waits for the answer. It cannot tell whether the answer
says the change was saved.

- **What counts as a save:** any request but `GET` and `HEAD`, and any `GET` that takes longer than a
  second, because opening a Document's history writes too. The live refresh stream never counts. There
  is no list of routes, so a new one that writes is covered. A request that fails or is given up
  counts as answered.
- **Before each close** the parent asks the page, which knows of a save before the parent sees it. A
  page that does not say within a second is stuck, and the parent goes by what it saw itself.
- **While a save is unanswered** the page cannot be left or loaded again, and a close that is held up
  shows "Saving…" in the title until the answer comes.

| The Owner, or the system, asks to close or quit | The parent |
| --- | --- |
| Nothing is unanswered | Closes at once. A `GET` still being answered has up to a second to end |
| First time with a save unanswered | Stays open, and shows the answer when it comes |
| Again, before the answer | Asks: **Wait** (the default) or **Close anyway** |
| Again, after the answer | Closes |

**Close anyway** closes the window and stdin. The child still answers what had reached it, but the save
may be refused, or not have left the window, so the parent does not promise it. If the answer comes
first, the question closes by itself.

The same holds for Quit, `SIGTERM`, and the end of the session at shutdown, restart or logout.
macOS and Linux ask the parent to quit. Windows instead sends `query-session-end` to the window,
which holds the session only while a save is unanswered, then `session-end`, which closes stdin.
Windows wants the answer to the first at once, so there the parent goes by what it has seen, without
asking the page.

If the page itself crashes, the parent closes stdin and tells the Owner to check that the last change was
saved.

| Exit status | Meaning |
| --- | --- |
| 0 | The pipe closed, or a signal asked the child to stop |
| 1 | It could not start, serving failed, or the parent sent a bad message. stderr says which |

**One bad message ends the run.** A line that is not JSON, an unknown `type`, a second `start` or a
line over 1 MiB is a fault in the parent. The child finishes its writes as above and exits 1.
