# Contributing to Rolecall

Contributions are welcome. Open a GitHub issue before a large change, describing the problem,
what you expect and what you have tried. Small fixes can go straight to a pull request.

## Run the checks

Install Go (the version is declared in `go.mod`) and Python 3, then run:

```sh
python3 scripts/check-personal-data.py .      # personal-data guard: Workspace paths and generic patterns
scripts/test-pre-commit.sh                    # the pre-commit hook's own tests
scripts/check-go.sh              # gofmt, architecture rules, go vet, golangci-lint if installed
go test -race ./...
go run golang.org/x/vuln/cmd/govulncheck@v1.3.0 ./...    # known vulnerabilities in dependencies
ruff check plugin                # Python plugin lint (needs: python3 -m pip install ruff==0.15.0 pytest==9.2.0)
python3 -m pytest plugin/tests scripts/test_check_personal_data.py
```

CI (`.github/workflows/go.yml`) runs these on every branch push and pull request, with
golangci-lint v2.15.0 as its own step. It also runs `go test ./...` once more with `NO_COLOR`,
`TERM=linux`, `LANG=C` and the other display variables set, and a macOS job
(`scripts/check-go.sh` and `go test ./...`). Go tests pin their own environment through
`internal/testenv`: a test package that renders, resolves an Editor or launches Rolecall calls
`testenv.Main` from its `TestMain`, and a test of one of those modes sets the variable itself.

### Personal data

Never commit Workspace data (`workspace.json`, `config.toml`, `jobs/`, `profile/`, `cv/`,
`sent/`, `meta.yml`, PDFs). The guard fails on those paths outside `fixtures/` and `examples/`,
and inside them every value must be fictional (emails only at `example.test` or `example.com`).
To also catch your own name or employers locally, put one term per line in the gitignored
`.rolecall-personal-data-terms`; the pre-commit hook uses it.

### Enable the pre-commit hook

Before each commit the hook runs the personal-data guard on the staged content
(`check-personal-data.py --staged .`, so what it checks is what gets committed), then
`scripts/check-go.sh`. Enable it once per clone:

```sh
git config core.hooksPath .githooks
```

## Reproduce bugs with the example workspace

```sh
go run ./cmd/rolecall --dir ./examples/workspace
```

`examples/workspace` is the showcase: one fictional Owner with a full Profile and Applications at
every Status. It is a real Workspace, so the app writes to it: copy it somewhere else first if
you will move or edit Applications. Report bugs as steps in this fictional workspace. If a bug needs your own data, describe its
shape (for example, a Status with no Application documents) and never paste the data.

## Never commit personal data

The repository holds no personal data
([ADR-0005](docs/adr/0005-owner-data-never-leaves-the-workspace.md)).

- Use only fictional people, companies and contact details in fixtures, tests and docs.
- Do not commit a Workspace, Profile, CV, Application or real job text.
- Check your diff for real names, emails, phone numbers and profile URLs before you push.
- Error messages show paths, never file contents.

## Working conventions

- [CODING_STANDARDS.md](CODING_STANDARDS.md) lists the review judgement calls and where tests live.
- [GLOSSARY.md](GLOSSARY.md) defines the terms to use in code, issues and docs.
- [docs/adr/](docs/adr/) holds the architecture decisions. Read the relevant ADR before
  changing a rule it sets; propose a new ADR to change one.
- Only `store` reads or writes Workspace files and only `internal/process` launches processes:
  `process.go`, and `terminal/terminal.go` for what needs Bubble Tea, so shared packages never
  import it. Colours live in `internal/ui/theme/theme.go` and UI styling in
  `internal/ui/styles.go`; the check script enforces the last two.

## Releasing (maintainers)

Merge to `main`, then tag it. There is no release branch.

```sh
git switch main && git pull
git tag vX.Y.Z && git push origin vX.Y.Z
```

The tag runs `.github/workflows/release.yml`: it first runs the whole CI workflow on the tagged
commit, then GoReleaser (pinned to an exact version) builds macOS and Linux archives (with
the Plugin) and publishes the GitHub Release with `checksums.txt`, which the install script
picks up, its cosign signature and an SBOM per archive; the job then attests the build's
provenance. Only the GoReleaser job holds a write token, and the identity token it signs with. Check it in a fresh shell:
`curl -fsSL https://raw.githubusercontent.com/lukebrown14-code/rolecall/main/scripts/install.sh | sh`.

## Licence

Contributions are released under the MIT licence ([LICENSE](LICENSE)).

## Source layout

| Path | Holds |
|---|---|
| `cmd/rolecall/` | the command-line entry point |
| `internal/` | `config`, `doctor`, `process`, `reporting`, `store`, `ui` ([UI guide](internal/ui/README.md)) |
| `plugin/` | the Harness plugin |
| `fixtures/` | shared fictional Workspaces |
| `scripts/` | the development checks |
