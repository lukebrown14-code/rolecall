# Architecture overview

Rolecall ships one Go binary (`cmd/rolecall`) with two front ends over a shared local store (`internal/store`), keeping all AI logic outside Rolecall in the Owner's chosen Harness ([ADR-0011](../../adr/0011-mcp-is-the-harness-contract.md), [ADR-0012](../../adr/0012-go-only-desktop-with-htmx.md), [ADR-0016](../../adr/0016-sqlite-workspace.md)).

```mermaid
flowchart TD
    CLI["cmd/rolecall"] -->|default or --browser| Screens["internal/desktop/screens (Go + HTMX)"]
    CLI -->|rolecall mcp| MCP["internal/mcp (stdio JSON-RPC)"]
    Screens <-->|native window pipe/webview| Window["internal/desktop/window (WKWebView / WebKitGTK)"]
    Screens --> Tracker["internal/tracker + schedule + reporting"]
    MCP --> Tracker
    MCP --> Docs["internal/documents + sweep"]
    Tracker --> Store["internal/store (SQLite + .rolecall-lock + files)"]
    Docs --> Store
    Docs --> Proc["internal/process (sole exec boundary)"]
    Screens --> Proc
```

## Key boundaries and invariants

- **Loopback security gate (`internal/desktop/screens/security.go`):** Desktop binds to `127.0.0.1:0` behind a per-run random path prefix (`/RANDOM`), an in-memory single-use sign-in token, a path-scoped `HttpOnly; SameSite=Strict` session cookie, per-POST `X-Rolecall-Token` and `Host`/`Origin` checks, and a strict Content-Security-Policy (`default-src 'none'; script-src 'self'; style-src 'self'`, zero inline scripts or styles, and `hx-disable` around rendered Workspace Markdown).
- **Shared SQLite and file locking (`internal/store`):** Structured records, append-only Status history, settings history, Profile versions, Document versions, and `deleted_items` live in `rolecall.sqlite` (`PRAGMA user_version = 6`; [ADR-0018](../../adr/0018-schema-version-ladder.md)). Managed Markdown drafts, `out/*.pdf`, `attached/`, and immutable `sent/` packets stay on disk as `0600` files inside `0700` folders. Writers acquire `flock` on `.rolecall-lock` (up to 10 s) so Desktop and multiple `rolecall mcp` servers never interleave writes; long web fetches and `pandoc`/`typst` runs release the lock while executing and re-verify input digests before publishing.
- **Live refresh (`internal/watch` + `live_refresh.go`):** `fsnotify` watches Workspace directories alongside SQLite commit hooks and broadcasts Server-Sent Events (`/events`) to open Desktop pages, preserving unsaved inline drafts (`data-keep-drafts`).
- **Document build gates (`internal/documents`):** Before compiling any PDF, pure Go gates check Contact completeness, Key Skills bounds, Cover letter word limits and banned phrases (`plugin/styles/au.md`), every factual claim/date/title against `rolecall://profile`, and Owner-trusted Profile links (`404`/`410`), followed by an ATS `pdftotext` contact check after `pandoc` and `typst` run.
- **Single process-launch boundary (`internal/process`):** Only `internal/process` may spawn child processes (`pandoc`, `typst`, `pdftotext`, Editor, `notify-send`, `osascript`, or a configured Handoff adapter); `scripts/check-go.sh` and `forbidigo` fail builds that import `os/exec` elsewhere ([ADR-0003](../../adr/0003-files-are-the-only-harness-contract.md)).

## Further developer references

- **Code navigation:** [internal/README.md](../../../internal/README.md) and [internal/desktop/screens/README.md](../../../internal/desktop/screens/README.md)
- **Contracts and specs:** [SCHEMA.md](../../reference/SCHEMA.md), [mcp.md](../../reference/mcp.md), [spec.md](../../reference/spec.md), and [DESIGN.md](../../../DESIGN.md)
- **Standards, tests, and decisions:** [CONTRIBUTING.md](../../../CONTRIBUTING.md), [CODING_STANDARDS.md](../../reference/CODING_STANDARDS.md), [desktop-smoke-test.md](../../reference/desktop-smoke-test.md), and [docs/adr/](../../adr/)
