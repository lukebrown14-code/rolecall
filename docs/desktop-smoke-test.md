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
- **macOS (#376):** Xcode Command Line Tools (`AppKit` + `WebKit`, planned in #376).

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
  - Switch across Today, Leads, Applications, Profile, Stats, Settings, and Help.
  - Open an Application detail screen and switch tabs (Overview, JD, Fit, Gaps, Notes,
    Activity).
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

*Reserved for #376 (macOS native window).*
