# Rolecall

## Agent skills

### Issue tracker

GitHub Issues on lukebrown14-code/rolecall (via `gh`). See `docs/agents/issue-tracker.md`.

### Domain docs

Single-context: root `GLOSSARY.md` + `docs/adr/`. See `docs/agents/domain.md`.

## Where things are

- [Find code by feature](internal/README.md) links screens, shared rules, storage and tests.
- Spec and roadmap: `docs/reference/spec.md`. File contract: `docs/reference/SCHEMA.md`. Use `fixtures/restart-workspace` for migration tests. The broader `fixtures/workspace` includes invalid records.
- Run the desktop app: `demo=$(mktemp -d) && cp -R examples/workspace/. "$demo/" && go run ./cmd/rolecall --dir "$demo"` (add `--browser` for browser preview).
- Checks: `scripts/check-go.sh` (also CI and the pre-commit hook; enable hooks with `git config core.hooksPath .githooks`). The full CI list, including the personal-data guard and Python plugin checks, is in `CONTRIBUTING.md`.
- Review standards: `docs/reference/CODING_STANDARDS.md`.

## Workflow and approvals

- Branch from `main` for 0.x work and from `v1` for issues labelled `v1`. Open the pull request to the same branch. Never push to `main` directly, and never bypass the hook or CI with `--no-verify`.
- Pushing a `v*` tag publishes a release to users. Create or push a tag, edit a GitHub Release, or change repository settings only when the user asks for that exact action. The release steps are in `CONTRIBUTING.md`.
- GitHub blocks direct pushes, force-pushes and deletion on `main`, and moving or deleting a `v*` tag. It does not yet block a merge with failing checks, so wait for CI to pass.

## Architecture

- One binary, two front ends over one Workspace. `rolecall` serves an HTMX UI (`internal/desktop/screens`) on localhost inside a native window (`internal/desktop/window`); `rolecall mcp` is the stdio MCP server an AI client starts (`internal/mcp`). Both read and write through `internal/store` (SQLite plus managed files) and lock the Workspace while writing.
- V1's Electron window starts the hidden `rolecall desktop-pipe` and speaks to it over stdin and stdout (`internal/desktop/pipe`). Read `docs/reference/desktop-pipe.md` before changing either side.
- `internal/process/process.go` is the only place that launches a process (ADR-0003). `check-go.sh` and forbidigo fail anywhere else.
- Linux GUI builds need GTK4 and WebKitGTK 6.0 dev libraries. Without them, build or test with `CGO_ENABLED=0 go build -tags nogui ./cmd/rolecall`.

## Tests

- Run one test: `go test ./internal/store/... -run TestName`. CI also runs `go test -race ./...`.
- Black-box tests live in each package's `tests/` folder; `*_internal_test.go` sits beside the code.
- A test package that renders, resolves an Editor or launches Rolecall calls `testenv.Main` from `TestMain`. Use `internal/testenv` fakes (such as `FakeBuildTools`) in place of real pandoc or typst.
- The default desktop screen `start` and MCP `fixtureStore`/`fixtureSession` helpers open a SQLite copy of `fixtures/workspace` (`testenv.SQLiteFixture`, then `store.OpenWorkspace`), as production does. `startIn(t, root)` imports any other folder the same way, so pass a copy, never a folder of the repository. `store.Open` on a folder that is not imported only reads it (every write is `store.ErrNotImported`); use it, or MCP's `legacyFixtureStore`, only for pre-import behaviour such as a malformed `meta.yml`, doctor or export.
- Fixtures and examples must hold only fictional data; `scripts/check-personal-data.py` enforces it.
