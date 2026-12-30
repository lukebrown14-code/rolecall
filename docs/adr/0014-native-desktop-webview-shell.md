---
status: accepted
superseded-in-part-by: 0025 (the web view shell, one binary with one process, from the V1 cutover)
supersedes: 0012 (Wails, the separate `desktop/` build target without cgo, `rolecall serve` in the browser first), 0013 ("Settings hides Downloads", `rolecall serve` references)
---
# The Desktop app runs in a thin native CGo shell, not Wails

ADR-0012 served the Desktop app in the browser first via `rolecall serve` and planned a native
window later by wrapping the Go `http.Handler` in Wails as a separate `desktop/` build target.
Running the Desktop app in a browser tab has no window, Dock icon or launcher entry of its own,
depends on a temporary handoff file that sandboxed browsers sometimes cannot read, leaves browser
cookies and cache outside the Workspace, and prevents Download all from working.

Instead, the Desktop app runs in a native window from a thin, hand-written CGo shell inside the
single `rolecall` binary: Objective-C (AppKit + WKWebView) on macOS and C (GTK4 + WebKitGTK 6.0,
Wayland-first) on Linux, selected by build tags. It keeps the existing `internal/web` loopback
server and its gate unchanged, uses an ephemeral WebKit session so no cookies, cache or storage
reach disk, and signs the window in with a single-use in-memory token.

We rejected Wails for two reasons: Wails' `AssetServer` buffers responses (breaking Server-Sent
Events live refresh) and conflicts with the gate's `Origin` and `Host` model, and the Owner wants
one `rolecall` binary rather than a separate `desktop/` build target. We still reject Tauri
(ADR-0012) because it would add Rust and a Go sidecar process behind a Rust shell — two languages
and two processes for no feature Rolecall needs. We also rejected replacing the loopback server
with a custom URI scheme because of WebKit quirks with POST bodies, SSE and cookies.

## Decisions

- **One binary, native window by default.** Running `rolecall` opens the Desktop app in a native
  window backed by the existing Go `html/template` + HTMX `http.Handler`. `rolecall mcp` remains a
  headless stdio server in the same binary and branches off before any GUI toolkit is initialised,
  so it needs no display and shows no Dock icon.
- **Keep the loopback server and its gate.** `internal/web` still binds `127.0.0.1:0` behind a
  random per-run path, `Host` and `Origin` checks, an `HttpOnly; SameSite=Strict` cookie,
  POST-only state changes and a strict CSP with no inline scripts.
- **Ephemeral WebKit session and single-use in-memory sign-in.** macOS uses a non-persistent
  `WKWebsiteDataStore` and Linux uses an ephemeral `WebKitNetworkSession`, keeping Workspace data
  off disk outside the Workspace (ADR-0005). The native window receives the sign-in token URL in
  memory, and the token works once and is burned on its first exchange for the session cookie; no
  handoff file is written for the native window.
- **Strict navigation policy and a small Desktop host interface.** The shell loads only the
  loopback server's own origin inside the window, opens `https://` links in the system browser and
  drops other schemes. Native actions that only the operating system can perform (picking a folder,
  revealing a file, opening an external URL, setting window appearance, reloading or closing the
  window) sit behind a small host interface injected into `internal/web`, so nearly all behaviour
  stays testable in Go without a GUI.
- **Downloads and Download all return.** Settings shows the Downloads row again when a native host
  is present (reversing ADR-0013's hidden Downloads row). Single-file Download and Download all PDFs
  copy files into the configured Downloads folder in Go (writing via a temporary file and rename)
  with clash prompts and a Reveal action.
- **MCP-only build (`nogui` build tag).** A `nogui` build tag produces a pure-Go binary with no CGo
  and no GUI libraries, shipped in releases beside the normal build for headless machines and bare
  WSL.
- **Browser mode stays as a hidden fallback.** A hidden `--browser` flag runs the former
  `rolecall serve` behaviour, including the handoff file and `--no-open`, for development, visual
  verification and fallback use. Only the native window uses the single-use in-memory token path.
  The link browser mode prints also works once (it may stay in scrollback or a captured log);
  pressing Enter in the terminal prints a new one.
- **CLI surface.** `serve`, `init`, `move` and `now` are removed (printing a short message naming
  their replacement and exiting non-zero). `export` and `doctor` (including `--fix`) stay until the
  Desktop app replaces them, alongside `mcp`, `--dir` and `--version`.

## Consequences

- **Known consequence on Linux:** the normal `rolecall` binary dynamically links against GTK4 and
  WebKitGTK 6.0, so those shared libraries must be present on the machine even when running only
  `rolecall mcp` (although `mcp` never initialises them). The pure-Go `nogui` MCP-only build is the
  answer for headless machines and bare WSL.
- **Explicitly supersedes parts of ADR-0012 and ADR-0013** (both marked superseded in place):
  - **ADR-0012:** Wails as the native window host; the separate `desktop/` build target that kept
    the CLI binary free of cgo and webview dependencies; and "`rolecall serve` in the browser
    first" as the primary Desktop app entry point. Its other decisions stand: Go, `html/template`
    and HTMX behind `internal/web`, the loopback server and its gate, vendored `htmx.js`, and
    `net/http/httptest` UI tests.
  - **ADR-0013:** "Settings hides Downloads" (and drawing no row for `config.toml`'s `downloads`
    key) and its `rolecall serve` references. Its other decisions stand: one front end, MCP-only
    for AI clients, the Workspace lock, no keyboard shortcuts or command palette, and the built-in
    editor.
- **Native-runner builds and CI.** Releases and CI build with CGo on native Linux (`amd64`, `arm64`)
  and macOS runners instead of pure-Go single-runner cross-compilation, alongside the `nogui`
  pure-Go MCP-only builds. Plain `go build` builds the app on Linux and macOS with no Wails or Node
  toolchain.
- **GLOSSARY.md:** **Desktop app** is reworded as a native window over the loopback server, with
  browser mode as a fallback behind `--browser`, and no longer names Wails as the plan.
