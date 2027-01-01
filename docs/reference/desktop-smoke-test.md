# Native Desktop Window Manual Smoke Checklist

Use this checklist to verify the native Desktop app window (`ADR-0014`) on a real display
server. Automated tests cover the HTTP gate, single-use in-memory sign-in token,
navigation policy, headless `mcp` isolation, and no-display exit behaviour; this checklist
covers live compositor, WebKit rendering, portal, and interactive flows.

## Build prerequisites

- **Linux (Arch Linux / Arch Linux ARM):**
  `pacman -S pkgconf gtk4 webkitgtk-6.0`
- **Linux (Ubuntu / Debian):**
  `sudo apt-get install -y pkg-config libgtk-4-dev libwebkitgtk-6.0-dev`
- **macOS:** Xcode Command Line Tools (`xcode-select --install`), which bring `clang`
  and the `AppKit` and `WebKit` frameworks.

## Automated smoke test

On a machine with a display and the libraries above, one test opens the native window
against a copy of `fixtures/restart-workspace` and checks it signs in, loads Today with its
styles and runs its scripts. It opens a real window, so it needs its own build tag:

```sh
go test -tags desktopsmoke -run TestNativeWindowLoadsTheSignedInPage ./internal/desktop/window/tests
```

It skips without a display. The checklist below covers what it does not: the compositor,
portals, file pickers, downloads and interactive flows.

Build with a plain `go build`:

```sh
go build -o /tmp/rolecall ./cmd/rolecall
```

---

## Linux (Hyprland / Wayland)

Test against a temporary copy of the fixture Workspace so `fixtures/workspace` stays clean:

```sh
WS=$(mktemp -d)
cp -a fixtures/workspace/. "$WS/"
TMPDIR_CHECK=$(mktemp -d)
TMPDIR="$TMPDIR_CHECK" /tmp/rolecall --dir "$WS"
```

### Checklist

- [ ] **Window opens signed in, with no handoff file**
  - The native window appears titled `Rolecall` at a usable default size (`1280x840`,
    resizable down to `420x480`) with clean OS/compositor chrome and no duplicate window
    title bar.
  - The Desktop app lands directly on the signed-in Today view without prompting for a
    token or flashing an error page.
  - `ls -A "$TMPDIR_CHECK"` shows no `rolecall-*` handoff directory or
    `open-rolecall.html` file was written.
- [ ] **Wayland application ID**
  - Run `hyprctl clients` while the window is open.
  - Confirm `class: dev.rolecall.Rolecall` (matching `dev.rolecall.Rolecall.desktop` for
    Linux packaging in #384).
- [ ] **Every screen and navigation**
  - Switch across Today, Leads, Drafts, Submitted, Pipeline, Search all, Profile, Stats, Settings, and Help.
  - Open an Application detail screen and switch tabs (Overview, Description, Fit, Gaps, Notes,
    Activity, Interviews).
- [ ] **AI guardrails warning**
  - Open Settings › AI guardrails. Press **Block** on Tracks: it saves at once, with no warning.
  - Press **Allow** on Tracks. A dialog opens with focus on **Cancel**; Tab reaches
    **Accept the risk** and the ✕, and a screen reader reads the risk with Cancel. Press Escape: the
    dialog closes and Tracks still shows Block. Repeat with Cancel and with ✕.
  - Press **Allow** again, then **Accept the risk**: Tracks shows Allow and the page says Saved,
    with no Undo.
  - Press **Block** on Profile, then **Allow** on **Set all**: one warning lists every Guardrail
    that loosens. **Accept the risk** saves all six. Press **Block** on one Guardrail and confirm
    **Set all** shows Mixed.
  - With Tracks at **Ask each time**, connect an AI client to this Workspace and ask it to pause a
    Track. Decline its prompt: the Track is not paused. Ask again and approve: Settings › Tracks
    shows it paused.
- [ ] **Live refresh (SSE)**
  - Keep an Application or Leads screen visible.
  - Edit a file in `"$WS/jobs/"` from another terminal (for example, append a line to a
    `notes.md`).
  - Confirm the view refreshes automatically without manual reload.
- [ ] **External links and navigation policy**
  - Click an external `https://` link (such as **Open ad** / **Job ad** with
    `target="_blank"`).
  - Confirm the link opens in the system default browser and the Rolecall window stays on
    the current Rolecall screen (no second WebKit window opens).
- [ ] **Native file picker & multipart upload**
  - On an Application detail screen (or Profile CV section), click **Attach** / **Replace**
    on a Document slot.
  - Confirm the native GTK4 / XDG Desktop Portal file picker opens.
  - Select a PDF or Markdown file and confirm the upload completes and the attached file
    appears in the UI.
- [ ] **Ephemeral session (no WebKit state on disk)**
  - Close the window and inspect `~/.local/share`, `~/.cache`, and `~/.config` for any
    `dev.rolecall.Rolecall` WebKit cookie, cache, or local storage directories. Confirm
    none were created.
- [ ] **Clean quit and Workspace lock release**
  - Close the window (via compositor close keybind or window close button).
  - Confirm `/tmp/rolecall` exits with status `0`.
  - Immediately run a write command or open another instance against `"$WS"` (for example
    `/tmp/rolecall doctor --dir "$WS"`) and confirm no lock is held.
  - Repeat once closing via `Ctrl+C` (`SIGINT`) in the terminal and confirm exit status
    `0`.
- [ ] **Headless behaviour (`DISPLAY` and `WAYLAND_DISPLAY` unset)**
  - `env -u DISPLAY -u WAYLAND_DISPLAY /tmp/rolecall --dir "$WS"` prints a clear
    no-display error to stderr and exits `1` (no crash/core dump).
  - `env -u DISPLAY -u WAYLAND_DISPLAY /tmp/rolecall --version` prints the version and
    exits `0`.
  - `env -u DISPLAY -u WAYLAND_DISPLAY /tmp/rolecall mcp --dir "$WS"` answers an MCP
    `initialize` request on stdio and exits `0`.

Clean up temporary directories:

```sh
rm -rf "$WS" "$TMPDIR_CHECK" /tmp/rolecall
```

---

## macOS (AppKit + WKWebView)

Run once on Apple Silicon and once on an Intel Mac (or under Rosetta with
`GOARCH=amd64 go build`). Test against a temporary copy of the fixture Workspace:

```sh
WS=$(mktemp -d)
cp -a fixtures/workspace/. "$WS/"
TMPDIR_CHECK=$(mktemp -d)
TMPDIR="$TMPDIR_CHECK" /tmp/rolecall --dir "$WS"
```

### Checklist

- [ ] **Window opens signed in, with no handoff file**
  - A native window titled `Rolecall` opens at `1280x840`, centred, resizable down to
    `420x480`, with the standard macOS title bar and traffic-light buttons and no
    duplicate title bar drawn by the page.
  - It lands on the signed-in Today view with no token prompt or error page.
  - `ls -A "$TMPDIR_CHECK"` is empty: no `rolecall-*` folder or `open-rolecall.html`.
- [ ] **Dock and menu bar**
  - A Dock icon appears while the window is open and goes when it closes.
  - The menu bar shows the app menu (About, Hide, Hide Others, Show All, Quit Rolecall),
    **Edit** (Undo, Redo, Cut, Copy, Paste, Select All) and **Window** (Minimize, Zoom,
    Close, Bring All to Front).
- [ ] **Cmd shortcuts in text fields**
  - In an Application's Notes editor: type text, then Cmd+A, Cmd+C, Cmd+X, Cmd+V and
    Cmd+Z (and Shift+Cmd+Z) all work.
  - Cmd+M minimises the window and Cmd+H hides the app.
- [ ] **Every screen and navigation**
  - Switch across Today, Leads, Drafts, Submitted, Pipeline, Search all, Profile, Stats, Settings, and Help.
  - Open an Application detail screen and switch tabs (Overview, Description, Fit, Gaps, Notes,
    Activity, Interviews).
- [ ] **AI guardrails warning**
  - Open Settings › AI guardrails. Press **Block** on Tracks: it saves at once, with no warning.
  - Press **Allow** on Tracks. A dialog opens with focus on **Cancel**; Tab reaches
    **Accept the risk** and the ✕, and a screen reader reads the risk with Cancel. Press Escape: the
    dialog closes and Tracks still shows Block. Repeat with Cancel and with ✕.
  - Press **Allow** again, then **Accept the risk**: Tracks shows Allow and the page says Saved,
    with no Undo.
  - Press **Block** on Profile, then **Allow** on **Set all**: one warning lists every Guardrail
    that loosens. **Accept the risk** saves all six. Press **Block** on one Guardrail and confirm
    **Set all** shows Mixed.
  - Approve and decline a prompt in an AI client, as in the Linux list.
- [ ] **Live refresh (SSE)**
  - Keep an Application or Leads screen visible, append a line to a `notes.md` under
    `"$WS/jobs/"` from Terminal, and confirm the view refreshes without a reload.
- [ ] **External links and navigation policy**
  - Click **Open ad** / **Job ad** (`target="_blank"`): it opens in the default browser and
    no second Rolecall window opens.
  - The Rolecall window stays on the current screen.
- [ ] **Native open panel and multipart upload**
  - Click **Attach** / **Replace** on a Document slot: the macOS open panel slides down
    as a sheet on the window.
  - Pick a PDF or Markdown file; the upload completes and the file appears.
  - Cancel the panel once and confirm nothing is uploaded.
- [ ] **Downloads, Reveal and folder pickers**
  - Settings › Folders and editor › **Save downloads to** opens a **Choose Downloads folder** sheet; choose a
    folder and confirm the setting shows it.
  - Download a built PDF, then click **Reveal** in the toast: Finder opens with the file
    selected.
  - **Download all PDFs** on a record copies every PDF; Reveal selects them in Finder.
  - Settings › Folders and editor › **Switch Workspace…** opens a folder sheet; pick another Workspace and the
    window reloads on it.
- [ ] **Editor question**
  - Set **Open files with** to a windowed Editor, then choose **Open in editor** on a file: a sheet
    shows the whole command. Press Return: it closes and no Editor starts.
  - Open the file again and click **Approve**: the Editor starts. Open another file: it starts
    without a question.
  - Change the command to one of more than 160 characters: the question takes several sheets, and
    only the last offers **Approve**.
- [ ] **Backup folders**
  - Settings › Backup and export: the path fields cannot be typed in. Pick folders with the
    buttons, save a backup, then restore it.
- [ ] **Appearance**
  - Set Appearance to Dark, then Light: the title bar and the open panel follow at once.
  - Set it to System and switch macOS between Light and Dark in System Settings: the
    window follows.
- [ ] **Ephemeral session (no WebKit state on disk)**
  - After closing, confirm nothing new for Rolecall or `rolecall` appeared under
    `~/Library/WebKit`, `~/Library/Caches`, `~/Library/Cookies` or
    `~/Library/HTTPStorages`.
- [ ] **Clean quit and Workspace lock release**
  - Quit each of these ways, one run at a time, and confirm `/tmp/rolecall` exits with
    status `0` (`echo $?`): Cmd+Q, Cmd+W, the red close button, and Ctrl+C in Terminal.
  - After each, `/tmp/rolecall doctor --dir "$WS"` reports no lock held.
- [ ] **Headless commands show no Dock icon**
  - `/tmp/rolecall --version` prints the version and no Dock icon appears.
  - `/tmp/rolecall mcp --dir "$WS"` answers an MCP `initialize` request on stdio, and no
    Dock icon or menu bar appears while it runs.
  - Over SSH (no window server session), `/tmp/rolecall --dir "$WS"` prints the
    no-display error and exits `1`.

Clean up temporary directories:

```sh
rm -rf "$WS" "$TMPDIR_CHECK" /tmp/rolecall
```

---

## AI Guardrails in real clients

Needs a signed-in client, so a person runs it. Use a copy of `examples/workspace`, never a
real Workspace. For each of Claude Code, Claude Desktop, Codex CLI, Cursor, VS Code, opencode
and Gemini CLI:

- [ ] Set a Guardrail to **Block** under **Settings → AI guardrails** and ask the client to make
  a change it covers. Nothing is written, and the refusal says where to change the mode.
- [ ] Set it to **Ask each time**. Approve once and decline once. Only the approval writes.
- [ ] Set it to **Allow**. The change is made without a question.
- [ ] A client that cannot show the question refuses with `cannot_ask:`, and the message is
  enough to fix it without help.

Record each client, its version, the modes tried and the date under Tested clients in
[mcp.md](mcp.md). Record a client you did not try as untested.
