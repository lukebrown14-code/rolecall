---
status: accepted
superseded-in-part-by: 0014, 0025 (no Node toolchain, from the V1 cutover)
---
> **Superseded in part by ADR-0014.** Wails, the separate `desktop/` build target that kept the
> binary free of cgo, and "`rolecall serve` in the browser first" are replaced by a thin,
> hand-written CGo shell inside the single `rolecall` binary. Browser mode stays as a fallback
> behind `--browser`, and headless machines use the pure-Go `nogui` build. The rest stands: Go,
> `html/template` and HTMX in `internal/web`, the loopback server and its gate, vendored `htmx.js`,
> and `net/http/httptest` UI tests.
# The Desktop app is Go and HTMX, served first in the browser

The Desktop app (ADR-0010) is written in Go like the rest of Rolecall. Its UI is server-rendered
HTML: Go `html/template` pages and fragments, made interactive with HTMX, all behind one
`http.Handler` in `internal/web`. It ships first as `rolecall serve`, which serves that
handler on 127.0.0.1 and opens the browser. A native window comes later by wrapping the same
handler in Wails, whose asset server takes a Go `http.Handler`.

> Superseded in part by ADR-0014: `rolecall serve` is removed (browser mode stays as a fallback
> behind `--browser`), and the native window uses a thin CGo shell in the one `rolecall` binary
> instead of Wails.

We chose Go over a Rust rewrite because the core (`internal/store` and the commands, about 8k
lines and as much in tests) already works and is tested, and a rewrite would buy only a Rust
desktop shell. We chose Wails over Tauri for the window because Tauri would need a Go
sidecar process behind a Rust shell: two languages, two processes and a localhost server to
secure, for no feature Rolecall needs. We chose HTMX over a JavaScript framework so the UI
needs no Node toolchain or second build.

## Consequences

- One `rolecall` binary: `rolecall` (Lite TUI), `rolecall serve` (Desktop app in the
  browser) and `rolecall mcp`.
  *Note (ADR-0013): there is no Lite TUI. `rolecall` opens the full TUI until the Owner signs off
  desktop parity, and the TUI is dropped after that.*
  *Superseded by ADR-0014 for `rolecall serve`: `rolecall` opens the Desktop app in a native window,
  `rolecall serve` is removed (browser mode stays behind `--browser`), and `rolecall mcp` remains
  alongside a `nogui` MCP-only build.*
- `rolecall serve` binds to 127.0.0.1 only, on a random port, and never another interface.
  It checks the `Host` header against rebinding.
  *Note (ADR-0014): `rolecall serve` is removed; the loopback server and its `Host` check stand,
  now started by `rolecall` for the native window (and for `--browser`).*
- Every address is under a random per-run path, and the session cookie's `Path` is that path:
  browsers do not keep cookies apart by port, so this keeps the cookie from a server another
  user of the machine runs. The path is apart from the tokens and a refusal never tells it.
- The printed link holds a per-run token, which signing in swaps for the cookie. The program
  that opens the browser is given a private file that moves on to a link of its own, which
  works once, because every user of the machine can read a program's arguments. A browser
  that cannot read the file (some sandboxed ones) needs the printed link.
  *Note (ADR-0014): this browser sign-in flow now applies only to the `--browser` fallback; the
  native window signs in with a single-use in-memory token and writes no handoff file.*
- Every state-changing request is a POST checked for this origin and for a token only
  rolecall's pages hold.
- htmx.js is vendored into the repo and embedded with `go:embed`; no CDN or network at runtime.
- Wails, when added, is a separate build target in `desktop/` so the CLI and TUI binary keep no
  webview or cgo dependency. That step needs its own approval.
  *Superseded by ADR-0014: Wails and the separate `desktop/` target were rejected. The thin CGo
  webview shell lives inside the single `rolecall` binary; headless machines and bare WSL use the
  pure-Go `nogui` MCP-only build.*
- UI tests drive the handler with `net/http/httptest`; no browser in CI for the first stage.
