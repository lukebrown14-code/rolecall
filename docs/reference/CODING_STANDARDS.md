# Coding standards

Judgement calls for review. Mechanical rules live in `scripts/check-go.sh` and CI, not here.

- Pair colour with text or a meaningful glyph. Keep text contrast at 4.5:1 in both themes
  and give interactive controls a visible keyboard focus state.
- Put desktop colours in the shared CSS tokens and keep Help glyphs consistent with their
  meanings in the app.
- Read and write Workspace files through `store`. Launch external programs through
  `internal/process`.
- Exercise desktop forms and actions through their HTTP routes. Use fixture Workspace
  copies and stand-ins for external programs.

Public API tests live in each package's `tests/` folder with their `testdata/` fixtures.
Tests that need private implementation details stay beside the source. Run `go test ./...`
for the full suite or `go test ./internal/desktop/screens/...` for the desktop app.
