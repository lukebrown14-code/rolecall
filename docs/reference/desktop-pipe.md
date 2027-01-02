# Desktop pipe contract

How the program that shows the window (the **parent**, Electron in V1) runs the Go program that
serves the Desktop app (the **child**). The decision is
[ADR-0025](../adr/0025-electron-desktop-shell-on-three-platforms.md). The child's half is
[`internal/desktop/pipe`](../../internal/desktop/pipe/pipe.go) and
[`cmd/rolecall/desktop_pipe.go`](../../cmd/rolecall/desktop_pipe.go). The
[command tests](../../cmd/rolecall/tests/desktop_pipe_test.go) play the parent.

## Starting the child

`rolecall` itself [opens the Desktop app](desktop-packaging.md#the-two-programs), which then
starts it again as the child. `rolecall --dir PATH` reaches the app as `--rolecall-dir=PATH`, and
the app passes it on as `--dir PATH`.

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
| `cancel` | child | `id` of a `confirm_editor` request | The page that asked has gone. Close its question, then reply to the request. This message has no reply of its own |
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
Electron shows a small "Starting Rolecall" window when this takes more than two seconds. Closing it
closes the pipe.
From its first change it finishes starting, then ends as below. If the Workspace cannot be opened, `ready` still
comes, and the link shows the recovery screen. If the child exits before `ready`, show its stderr.

## One copy at a time

Electron takes a single-instance lock before it starts Go. A second copy ends at once, without a
child, so it never opens the Workspace. The first one then shows itself:

| The first copy | What the second opening does |
| --- | --- |
| Has its window, asking a question or not | Restores it if minimised, and focuses it |
| Is still starting | Shows the "Starting Rolecall" window |
| Is closing, with Go still running | Shows "Closing Rolecall", and opens again with the second opening's arguments once Go has ended |
| Is showing why it failed | Brings the message forward. Nothing new opens until it is closed |

A second `rolecall --dir PATH` says that the folder was not used, exits 1 and opens nothing later.
On macOS the system starts no second copy and sends `activate`, which is handled the same way.

A copy that is refused the lock and cannot write its own profile folder says so and exits 1.
Closing "Starting Rolecall" closes the pipe, even when the window is made and not yet shown.

## Native actions

Each action is one method of [`screens.Host`](../../internal/desktop/screens/host.go).

| Action | Request fields | Reply fields | Status |
| --- | --- | --- | --- |
| `reload` | `url`, a fresh sign-in link at the current loopback origin, optional `request_id` | none | Works |
| `confirm_editor` | `command`, the full ASCII-quoted Editor command, optional `request_id` | `approved: true` only after native confirmation, absent on cancel | Works |
| `pick_folder` | `title`, optional absolute `initial` path and `request_id` | Absolute `path`, absent if the Owner cancelled | Works |
| `open_external` | `url`, an absolute HTTPS address without credentials | none | Works |
| `reveal` | `paths`, one or more absolute paths | none | Works: Go selects files in Finder, Linux file managers and Explorer; paths are never sent to Electron |
| `set_appearance` | `mode`: `system`, `light` or `dark` | none | Works: set before the main window opens, then on each Settings change |

Before `ready`, the child may send `set_appearance` once it has read the saved Theme. The parent
applies it to Electron and the starting notice before opening the main window. Until then, both
follow the system setting.

- **Match replies by `id`.** Use a positive integer. Requests can overlap, and replies can come in
  any order. Go ignores a late reply after a request ends.
- **Always reply to a request with a valid ID.** Use a short `error` string for unknown actions,
  bad fields or a failed action. A reply has either an error or the action’s result.
- **Wait for the Owner.** A folder picker is parented to the window and has no reply deadline. A
  cancelled picker returns only `type` and `id`. A path is a JSON string and may contain whitespace,
  quotes and non-ASCII characters. For a picker, Go stops waiting when the HTTP request or pipe ends. Electron
  ends a pending picker request when the window or its renderer goes away.
- **Keep the Editor question on top.** Until it has closed, Go starts no program and Electron opens
  no link, folder picker or file window. `process.Hold` stops every start in `internal/process` at
  once: Editors, files, file managers, the Harness, notifications and short helper programs. A
  reminder that falls due meanwhile is not marked as sent, and shows at the next check after the question closes.
- **Say when an approval did not count.** If the page was silent, as it is behind a print window, an
  approval counts only once the question has been back in view for a second. A busy computer can
  look the same, so the same question shows again and says so. It is still one question, so this
  does not use up one of the two that a run may ask without an approval.
- **Close an abandoned Editor question.** When its HTTP request ends, Go sends `cancel` and keeps
  programs held until Electron replies that the question has closed. An approval in that reply is
  ignored. Go stops waiting when the pipe closes, or 10 seconds after the request ended.
- **Identify the request.** Electron sets `X-Rolecall-Request` on local POSTs. Go echoes its numeric
  string as `request_id` on picker, Editor confirmation and reload actions. Only the matching POST is exempt from the
  save guard while its dialog is open. The guard counts the POST again before Go receives a path or approval.
- **Check links on both ends.** Only parsed HTTPS links with a hostname and no username or password
  go to the usual browser. Electron applies the same rule to new windows, top-level navigation and
  redirects from the page. A job ad can contain untrusted text.
- **Acknowledge a queued reload at once.** The POST that requested it cannot be answered until Go
  gets this reply. Electron redeems the latest link in its in-memory session and navigates once the window has no
  unanswered saves. The page also sends any save it held back during a close check. If another write overlapped, the
  Owner can review its result before reloading.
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

1. answers as usual for a quarter of a second, to read requests that have already arrived, then
   takes no new requests and ends live refresh. On a computer that stalls for longer, a request
   that is still unread can be dropped;
2. fails native actions still waiting for a reply;
3. gives requests in progress 3 seconds to finish, and longer while one is writing to the
   Workspace, so a save is still answered. Opening a page can write too;
4. closes the connections that are left, finishes any other work it has begun, closes the
   Workspace and exits.

A write can wait 10 seconds for another writer's lock, and a backup can take longer.

**Do not kill the child after a short wait.** That could lose the Owner's last change.

The same applies while closing: a child that then ends by a signal or with an error may have lost
the last save, so the parent says so, and only then opens again if that was asked.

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
- **The page says** whether a save is unanswered, from the moment it starts one. That is before the
  parent sees a request. The page does not let itself be left or loaded again until the answer, and
  the parent asks it before each close. Links in an application list swap the record in place, so they
  do not go through `beforeunload`, and a save already sent carries on. One that was held back is sent
  before the swap takes its form away.
- **Agreeing to close is one step.** When the page says that nothing is unanswered, it also stops
  starting saves. Its answer is then still true when the window goes. If the window stays after all,
  the page sends what it held back at once. Until then it counts as unanswered, so the page cannot be
  left.
- **The parent can hear later than the page** that a request has ended. Once a close or a move was
  blocked, it goes by the page, and waits up to a second for the two to agree before it asks the Owner.
- **A page that does not answer within three seconds** is stuck, and the parent goes by the requests it
  saw itself. An error is not an answer, because the page may have crashed. If the next page takes its
  place, that one is asked instead. A `GET` that has just begun first gets a second to end, or to
  count as a save.
- **The title says "Saving…"** once a close or a move to another page is held up, until nothing is
  unanswered.

`guardSaves` in `desktop/main.js` follows this table. Each cell is what the window does or becomes.
Closed means that the window goes and stdin closes.

| What happens | Open | Checking: the page has been asked | Agreed: the page said yes, the parent is still deciding | Move blocked: "Saving…" | Close blocked: "Saving…" | Question open | Failed: error message open |
| --- | --- | --- | --- | --- | --- | --- | --- |
| Close or Quit | Checking, or straight to Close blocked if the parent already sees an unanswered request | Remembered, then checked again | Remembered, then checked again if the window stays | Close blocked, no question. If just answered, stays until the title goes back | The page is asked again. Question if still unanswered, otherwise stays until the title goes back | Nothing, the question is already there | Not checked. The app ends once the message is closed |
| Page: nothing unanswered | – | Agreed, then asked about [typed text](#typed-text) before the window closes | – | Open, title put back | Open, title put back | Question goes, Open | – |
| Page: a save is unanswered | – | Close blocked | – | Move blocked | Close blocked | Question | – |
| Page does not answer in 3 seconds | – | Closed, unless the parent has seen an unanswered request: then Close blocked | – | The same rule: Open or Move blocked | The same rule: Open or Close blocked | The same rule: Open or Question | – |
| The parent decides | – | – | **Closed**, or Close blocked if a `GET` has now taken over a second. The page is asked again while a `GET` is younger than that | – | – | – | – |
| Save started | Sent | Counts, so Close blocked | Held back. Sent as soon as the page is asked again or the window stays. Not made if the window closes in the same moment | Sent | Sent | Sent | – |
| Save answered | Shown | Counts as nothing unanswered | – | Open, title put back | Open, title put back | Question goes, Open | – |
| Link to another page, reload or Back. Links in an application list are not among these: they swap in place | Leaves, or Move blocked if a save is unanswered. A save started before the next page comes stops the leaving | The same | Leaves, or Move blocked if a save is held back. The close is then off | Page stays | Page stays | Page stays | – |
| Wait / Close anyway | – | – | – | – | – | Close blocked / Closed | – |
| Page crashes, or the child ends | Failed | Failed | Failed | Failed | Failed | Question goes first, then Failed | Ignored, one message is enough |
| `SIGTERM`, `SIGINT` or `SIGHUP` | As a close, but typed text is not asked about | The same | The same | The same | The same | The same | The same |
| Windows session end | Close blocked if the parent has seen an unanswered request, otherwise the session ends | The same | The same | Held off, and counts as a close | Held off, and counts as a close | Held off | Session ends |

**Close anyway** closes the window and stdin. The child still makes a save it had read, but the save
may be refused, be dropped unread, or not have left the window, so the parent does not promise it.
An ordinary close keeps stdin open until the save is answered, so nothing is dropped there. If the answer comes
first, the question closes by itself.

The same holds for Quit, `SIGTERM` sent to the parent alone, and the end of the session at shutdown, restart or logout.
macOS and Linux ask the parent to quit. Windows instead sends `query-session-end` to the window,
which holds the session only while a save is unanswered, then `session-end`, which closes stdin.
Windows wants the answer to the first at once, so there the parent goes by what it has seen, without
asking the page.

#### Typed text

Once nothing is unanswered, the parent asks the page one more thing before a close or Quit: does it
hold typed text that is not saved? `window.rolecallUnsaved()` in `shell.js` answers only yes or no. No
text leaves the page, and the page gains no way to call the parent.

- **Yes** opens a native question, "Close without saving?", with **Keep editing** first and
  **Discard**. Keep editing leaves the window and the text as they were.
- **A page that is stuck** is not asked. It closes after the three seconds it had to answer.
- **The end of the session** is not asked about, because nobody may be there to answer. This covers
  Windows session end and, on Linux, `SIGTERM`, `SIGINT` and `SIGHUP`. If the question is already
  open, or about to open, it goes away and the window closes. An unanswered save is still waited for.
- **A crash, or the child ending,** takes the question away before it shows its message.
- **Leaving the page inside the window** is the page's own business. `shell.js` asks "Leave without
  saving?" for a link, a tab, Back, Forward, a reload and **Switch Workspace**. In a browser, closing
  the tab, its Back button and a reload show the browser's own warning instead. If something is typed
  while the next page loads, the page stops the load and stays.
- **A queued reload,** after Switch Workspace, asks first if something was typed meanwhile. Once the
  Owner agrees, the parent calls `rolecallUnsaved(true)`, which drops the text so that the page lets
  itself be replaced. If something is typed while the other Workspace loads, the page calls
  `window.rolecallStayed()`. The parent stops the load, which the page cannot do itself, and asks again.

**Ctrl+C in a terminal is different.** It reaches the child as well as the parent, so the child can
stop while the page still has a save to send. This affects only someone who starts the app from a
terminal.

If the page itself crashes, the parent closes stdin at once, takes away the question if it is
open, and tells the Owner to check that the last change was saved.

| Exit status | Meaning |
| --- | --- |
| 0 | The pipe closed, or a signal asked the child to stop |
| 1 | It could not start, serving failed, or the parent sent a bad message. stderr says which |

**One bad message ends the run.** A line that is not JSON, an unknown `type`, a second `start` or a
line over 1 MiB is a fault in the parent. The child finishes its writes as above and exits 1.
