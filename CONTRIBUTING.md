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
ruff check plugin                # lints the Plugin's tests (needs: python3 -m pip install ruff==0.15.0 pytest==9.2.0)
python3 -m pytest plugin/tests scripts/tests/test_check_personal_data.py scripts/tests/test_test_report.py scripts/tests/test_check_release_blockers.py
```

To see what a run skipped and how much it covers, write `go test -json` to a file and read it with
`scripts/test-report.py` (CI does this and prints the skipped tests and statement coverage in the job summary):

```sh
go test -json -coverpkg=./... -coverprofile=cover.out ./... > test.json; python3 scripts/test-report.py test.json
go tool cover -func=cover.out | tail -1
```

CI (`.github/workflows/go.yml`) runs these on every push to `main` or `v1` and pull request (cancelling
superseded pull request runs), with golangci-lint v2.15.0 and the CGo GTK window race check in a parallel `lint` job. In parallel, it runs the `-tags nogui` Go suite on `/dev/shm` (`ROLECALL_UNSYNCED_TEST_FS=1`) with `-race` and under hostile Editor, Plugin, locale and timezone settings (reporting coverage and skipped tests), builds and tests the `nogui` MCP-only variant (checking that it has no dynamic link to GTK or WebKit), runs the real `typst`/`pandoc` PDF build tests, runs `go vet` and `go test` for the `nogui` build on Windows (a test of something Windows cannot do yet skips and says why; draft pull requests skip Windows), and runs a macOS job on Intel
(`scripts/check-go.sh`, the window build for Intel and Apple Silicon, `go test ./...`, and the `nogui` build and tests). Nothing in CI runs the Apple Silicon build, because GitHub
often has no such runner free (#562). Pull requests skip the macOS job (it runs after a merge, in a release, and on request with `gh workflow run go.yml --ref <branch>`). The race tests are split over five machines (`screens`, `mcp`, `store`, `upgrade`, `other`, via `scripts/ci-packages.sh`). They leave out Go's `checkptr` check inside the SQLite module, where it is slow. The Windows tests use six: `store` is split into `store-internal` and `store-tests`. The macOS tests use four: `other` also runs `upgrade`. A pull request that changes only `docs/`, `design/` or a Markdown file at the root runs just `lint` and `python`; `docs/reference/SCHEMA.md` counts as code, because tests read it. Go tests pin their own environment through
`internal/testenv`: a test package that renders, resolves an Editor or launches Rolecall calls
`testenv.Main` from its `TestMain`, and a test of one of those modes sets the variable itself.

### Benchmarks

The benchmarks run on demand, never in CI: shared runners are too noisy for timings. Each one
generates a fictional Workspace of 500 Applications (`testenv.GenerateWorkspace`) and imports it.
Run them before and after a store or screen change, and compare with `benchstat`:

```sh
go test -run '^$' -bench . -count 6 ./internal/store/tests ./internal/desktop/screens/tests > new.txt
```

Baseline on an Apple M2 (Linux, btrfs), 500 Applications:

| Benchmark | Time |
| --- | --- |
| `BenchmarkScan` | 26–37 ms |
| `BenchmarkPage/leads` (page load) | 53 ms |
| `BenchmarkPage/leads-htmx` | 9 ms |
| `BenchmarkPage/today` (page load) | 52 ms |
| `BenchmarkPage/today-htmx` | 10 ms |
| `BenchmarkPage/stats-htmx` | 6 ms |
| `BenchmarkBackup` | 5.2 s |
| `BenchmarkImport` (one-time import) | 3.9 s |

CI guards the cost without timing it: `TestScanQueryCountDoesNotGrowWithApplications` fails if a
Scan's statement count grows with the number of Applications.

### MCP-only build (`nogui`)

The default Linux binary links dynamically against GTK4 and WebKitGTK 6.0 for the native Desktop
app window. On headless servers, bare WSL, CI containers, or any machine where a Harness needs
`rolecall mcp` without GUI libraries installed, build the pure-Go `nogui` variant with CGo disabled:

```sh
CGO_ENABLED=0 go build -tags nogui ./cmd/rolecall
```

Because it uses no CGo, it also cross-compiles cleanly from any host (for example,
`CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -tags nogui ./cmd/rolecall` or
`CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -tags nogui ./cmd/rolecall`).

The `nogui` build supports every headless command (`mcp`, `export`, `doctor`, `restore`, `--version`) and
browser mode (`rolecall --browser`). Launching `rolecall` with no subcommand prints a one-line message
explaining that the build has no desktop window and how to use browser mode, then exits non-zero.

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
demo=$(mktemp -d) && cp -R examples/workspace/. "$demo/" && go run ./cmd/rolecall --dir "$demo"
```

For browser preview or browser-driven visual and design checks, pass the hidden `--browser` flag
(and `--no-open` to print the loopback sign-in URL without launching a browser):

```sh
demo=$(mktemp -d) && cp -R examples/workspace/. "$demo/" && go run ./cmd/rolecall --browser --no-open --dir "$demo"
```

`examples/workspace` is the showcase: one fictional Owner with a full Profile and Applications at
every Status. Run it from a temporary copy so migration and edits leave the checked-in files intact.
Report bugs as steps in this fictional Workspace. If a bug needs your own data, describe its
shape (for example, a Status with no Application documents) and never paste the data.

## Check the Electron app

The V1 window is in `desktop/`. Electron starts the Go program beside it and talks to it over a pipe
([desktop-pipe.md](docs/reference/desktop-pipe.md)). This installs the pinned Electron in a temporary
folder, opens the app on a hidden display with a copy of the example Workspace, and checks Today,
moving between screens and live refresh. It then checks each way a run can end: closing during a
write, a crash of either program, a missing, silent or other-version Go program. It needs Node 24,
`xvfb` and `flock`:

```sh
desktop/tests/smoke.sh
```

## Never commit personal data

The repository holds no personal data
([ADR-0005](docs/adr/0005-owner-data-never-leaves-the-workspace.md)).

- Use only fictional people, companies and contact details in fixtures, tests and docs.
- Do not commit a Workspace, Profile, CV, Application or real job text.
- Check your diff for real names, emails, phone numbers and profile URLs before you push.
- Error messages show paths, never file contents.

## Working conventions

- [docs/handbook/README.md](docs/handbook/README.md) indexes the user and contributor guides, including the [architecture overview](docs/handbook/architecture/system-overview.md).
- [CODING_STANDARDS.md](docs/reference/CODING_STANDARDS.md) lists the review judgement calls and where tests live.
- [spec.md](docs/reference/spec.md) specifies screens, storage, stats and Plugin workflows; [desktop-smoke-test.md](docs/reference/desktop-smoke-test.md) covers manual native-window verification.
- [GLOSSARY.md](GLOSSARY.md) defines the terms to use in code, issues and docs.
- [docs/adr/](docs/adr/) holds the architecture decisions. Read the relevant ADR before
  changing a rule it sets; propose a new ADR to change one.
- Only `store` reads or writes Workspace files, and only `internal/process` launches external programs.

## Releasing (maintainers)

Merge to `main`, then tag it. The one exception is a [0.x fix for Macs](#releasing-a-0x-fix-for-macs). Pushing a tag publishes to users:
`install.sh` installs the latest GitHub Release on Linux, and the newest one with a Mac download on a
Mac, so treat the tag push as the production decision.

Rolecall is in initial development (0.x). Read every change since the last tag, then bump the
minor version for a feature or a breaking change (such as a Workspace file change that needs a
migration) and the patch version for fixes only. Docs, tests or CI alone need no release.

Every release needs Release notes in `internal/desktop/screens/releasenotes/X.Y.Z.md`. The app
ships that file, and the GitHub release shows the same text. An agent drafts them and the Owner
approves them before release:

- Write for the person using Rolecall, in plain English: what changes for them, not a list of pull
  requests. Use only paragraphs, `##` headings, bullets and bold.
- A draft has a line that is exactly `**Draft**`, which stops the release. Delete it only once the
  Owner approves the text.
- Mark a security update with a line that is exactly `**Security update**`.

A release candidate (`vX.Y.Z-rc.N`) uses the `X.Y.Z` notes, so they need approval first too.

A pushed tag cannot be moved, so find problems before tagging:

```sh
git switch main && git pull
git log --oneline "$(gh release view --json tagName --jq .tagName)"..HEAD   # everything since the last published release
scripts/check-release-blockers.sh        # no open issue has the release-blocker label
scripts/check-release-notes.sh vX.Y.Z    # the Release notes exist and are approved
gh workflow run release.yml --ref main   # dry run: CI and every build, nothing published
```

Read the pull requests that `git log` lists for work they say must finish before the release. Once
the dry run passes on the commit you will tag:

```sh
git tag vX.Y.Z && scripts/check-release-tag.sh vX.Y.Z && git push origin vX.Y.Z
```

Label an issue `release-blocker` when the next release must wait for it. The first job, `tag`,
fails the release while one is open, while the Release notes are missing or a draft, or unless the
tag is `vMAJOR.MINOR.PATCH` (optionally `-rc.N`) on a commit on `main`.

The tag runs `.github/workflows/release.yml`: after the tag check, in parallel it runs the whole CI workflow on the tagged
commit, builds native Linux archives on `ubuntu-24.04` (`amd64`) and `ubuntu-24.04-arm`
(`arm64`) via `scripts/package-linux.sh` (both the GTK4/WebKitGTK desktop tarballs with the Plugin,
`.desktop` entry and SVG icon, and the pure-Go `nogui` MCP-only tarballs), and builds the universal macOS `.dmg` and `nogui` tarballs via `scripts/package-macos.sh`. Once CI and all builds pass:

1. `release-inputs` collects the artifacts, generates an SPDX SBOM per archive with syft (pinned) and
   writes `checksums.txt`.
2. `sign-update` waits for the Owner's approval in the `release` environment, then signs
   `checksums.txt` with the release signing key. Check the tagged commit before approving: the signer
   is built from it. No other job can read the key. A dry run signs with a throwaway key instead.
3. `release` checks that signature as the app does and that the files are exactly the signed ones
   (`scripts/check-release-files.sh`; add a new download to its list), signs with keyless cosign (pinned), attests the
   build provenance and publishes the GitHub Release. Only this job holds a write token and the
   identity token.

The public keys the app trusts are in `internal/releasesig/releasesig.go`. While none is set there,
step 3 stops the release, because every copy of Rolecall would refuse the update. To rotate a key,
ship the new public key in the second slot first, then change the environment secret.

Check the release in a fresh shell:
`curl -fsSL https://raw.githubusercontent.com/lukebrown14-code/rolecall/main/scripts/install.sh | sh`.

### Releasing a 0.x fix for Macs

v1.0 releases have no Mac files, so Macs stay on 0.x until v1.1. Once `v1` is merged into `main`, a 0.x
fix can no longer come from `main`. It comes from a maintenance branch called `0.x`, which starts at
the last 0.x tag.

**Set the branch up once.** Creating it and changing its workflow need the Owner's approval:

```sh
git fetch origin --tags
last=$(git tag --list 'v0.*' --sort=-v:refname | grep -Ex 'v0\.[0-9]+\.[0-9]+' | head -n 1)
git switch -c 0.x --no-track "$last" && git push -u origin 0.x
```

A tag runs the `release.yml` of the commit it points at, so these changes go in
`.github/workflows/release.yml` on `0.x`, by pull request to `0.x`. Changing `main` has no effect on a
0.x release.

| Step | Change | Without it |
| --- | --- | --- |
| Check the tag | `scripts/check-release-tag.sh "$TAG" origin/main` becomes `… "$TAG" origin/0.x` | The release stops, because the commit is not on `main` |
| Publish | Add `--latest=false` to `args` | Linux installs go back to 0.x |
| Publish | Set `previous` to the last 0.x release (below) | The notes start at a 1.x release |

```sh
previous=$(gh api "repos/$REPO/releases?per_page=100" --jq '[.[] | select((.draft or .prerelease) | not) | .tag_name | select(startswith("v0."))][0]')
```

`--latest=false` matters because GitHub's API marks a newly published release as latest unless it is
told not to ([`make_latest` defaults to `true`](https://docs.github.com/en/rest/releases/releases#create-a-release)).
The workflow passes nothing today, and Linux installs take whichever release is marked. Leave the flag
out of any 0.x release made before v1.0.0 is published: until then Linux needs that fix too.

**For each fix:**

1. If `main` has the same fault, fix it there first. Then `git cherry-pick -x` the fix onto a branch
   from `0.x`, or write it again if the code differs, and open a pull request to `0.x`.
2. Pull requests skip the macOS tests, so run them: `gh workflow run go.yml --ref <branch>`. Merge once
   both runs pass.
3. Dry run with `gh workflow run release.yml --ref 0.x`. It does not run the tag check or publish, so
   read those lines yourself: `git show origin/0.x:.github/workflows/release.yml | grep -nE 'origin/0.x|latest=false'`
   must show both.
4. Tag the commit you tested with the next 0.x patch version, when the Owner asks for it:
   `git switch 0.x && git pull && git tag v0.Y.Z && scripts/check-release-tag.sh v0.Y.Z origin/0.x && git push origin v0.Y.Z`.
   An open `release-blocker` issue stops this release too.
5. Check what Linux now installs: `gh api repos/lukebrown14-code/rolecall/releases/latest --jq .tag_name`
   must still name a 1.x release. If it names the 0.x one, run `gh release edit v1.Y.Z --latest` with the
   newest 1.x version at once.
6. On a Mac, run the install command and check `rolecall --version`.

Once v1.1 has Mac files, `install.sh` moves Macs to it by itself, and the `0.x` branch gets no more
releases.

### Recovering from a bad release

Never move or delete a published tag, and never replace a released file: users verify them by
checksum and signature. Instead:

1. Stop new installs of the bad version: `gh release edit vX.Y.Z --prerelease`. `install.sh` then
   installs the previous release, and a user can pin one with `ROLECALL_VERSION=vX.Y.W`. GitHub picks
   the next latest release by commit date, which can be a 0.x fix for Macs. If the bad version is 1.x,
   also run `gh release edit vX.Y.W --latest` with the last good 1.x version.
2. Fix forward on a branch, merge, and release the next patch version.
3. If the bad version changed Workspace files, an older build may not read them. Tell users to
   restore the backup they saved before upgrading ([backup-and-restore](docs/handbook/operations/backup-and-restore.md)).

### Workflow Actions

Every `uses:` in `.github/workflows/` names a full commit SHA with the tag in a comment, so a moved
tag cannot change what the release job runs. To add or change one, resolve the tag
(`gh api repos/OWNER/REPO/git/ref/tags/TAG`; for an annotated tag, read the commit from
`git/tags/<sha>`). Dependabot keeps the SHAs and the Go modules current.

## Licence

Contributions are released under the MIT licence ([LICENSE](LICENSE)).

## Source layout

[Find code by feature](internal/README.md) links each task to the relevant files and tests.

| Path | Holds |
|---|---|
| `cmd/rolecall/` | the command-line entry point |
| [`internal/desktop/screens/`](internal/desktop/screens/) | desktop pages, templates, styles and interactions |
| [`internal/desktop/window/`](internal/desktop/window/) | native window and operating system integration |
| [`internal/desktop/pipe/`](internal/desktop/pipe/) | the link to a parent program that shows the window ([contract](docs/reference/desktop-pipe.md)) |
| [`internal/tracker/`](internal/tracker/) | shared list, form, move and undo rules |
| [`internal/store/`](internal/store/) | Workspace database and files |
| [`internal/documents/`](internal/documents/) | PDF generation and checks |
| [`internal/mcp/`](internal/mcp/) | AI tools and resources |
| `plugin/` | the Harness plugin |
| `fixtures/` | shared fictional Workspaces |
| `scripts/` | the development checks |
