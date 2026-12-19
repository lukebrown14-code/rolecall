# Rolecall

## Agent skills

### Issue tracker

GitHub Issues on lukebrown14-code/rolecall (via `gh`). See `docs/agents/issue-tracker.md`.

### Domain docs

Single-context: root `GLOSSARY.md` + `docs/adr/`. See `docs/agents/domain.md`.

## Where things are

- Spec and roadmap: `docs/spec.md`. File contract: `SCHEMA.md`. Use `fixtures/restart-workspace` for migration tests. The broader `fixtures/workspace` includes invalid records.
- Run the desktop app: `demo=$(mktemp -d) && cp -R examples/workspace/. "$demo/" && go run ./cmd/rolecall --dir "$demo"` (add `--browser` for browser preview).
- Checks: `scripts/check-go.sh` (also CI and the pre-commit hook; enable hooks with `git config core.hooksPath .githooks`).
- Review standards: `CODING_STANDARDS.md`.
