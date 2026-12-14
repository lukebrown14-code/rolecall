---
status: accepted
---
# The Desktop app is Go and HTMX, served first in the browser

The Desktop app (ADR-0010) is written in Go like the rest of Rolecall. Its UI is server-rendered
HTML: Go `html/template` pages and fragments, made interactive with HTMX, all behind one
`http.Handler` in `internal/web`. It ships first as `rolecall serve`, which serves that
handler on 127.0.0.1 and opens the browser. A native window comes later by wrapping the same
handler in Wails, whose asset server takes a Go `http.Handler`.

We chose Go over a Rust rewrite because the core (`internal/store` and the commands, about 8k
lines and as much in tests) already works and is tested, and a rewrite would buy only a Rust
desktop shell. We chose Wails over Tauri for the window because Tauri would need a Go
sidecar process behind a Rust shell: two languages, two processes and a localhost server to
secure, for no feature Rolecall needs. We chose HTMX over a JavaScript framework so the UI
needs no Node toolchain or second build.

## Consequences

- One `rolecall` binary: `rolecall` (Lite TUI), `rolecall serve` (Desktop app in the
  browser) and `rolecall mcp`.
- `rolecall serve` binds to 127.0.0.1 only, on a random port, and requires a per-run token
  given in the URL it opens. It checks the `Host` header against rebinding, and every
  state-changing request is a POST checked against that token. It never binds another
  interface.
- htmx.js is vendored into the repo and embedded with `go:embed`; no CDN or network at runtime.
- Wails, when added, is a separate build target in `desktop/` so the CLI and TUI binary keep no
  webview or cgo dependency. That step needs its own approval.
- UI tests drive the handler with `net/http/httptest`; no browser in CI for the first stage.
