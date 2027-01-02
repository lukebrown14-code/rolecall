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

### Updating the Cosign that install.sh downloads

`fetch_cosign` in `scripts/install.sh` holds one version of Cosign, and the SHA-256 of its `amd64` and
`arm64` files. People without Cosign run exactly that file. **Move to a newer one when:**

- a [Cosign security advisory](https://github.com/sigstore/cosign/security/advisories) affects `verify-blob`
- `cosign-release` in `release.yml` moves to a new major version, which may sign in a new format
- the real check in the [update command test](docs/reference/desktop-packaging.md#update-command-test) fails
  because Sigstore changed

Otherwise leave it. A published `install.sh` keeps its version, so an old tag is not fixed by this.

1. Check the new files with a Cosign that does not come from that release. Debian packages its own. Copy
   the `--certificate-identity` that [Cosign's documentation](https://docs.sigstore.dev/cosign/system_config/installation/#verifying-cosign-releases)
   gives for its releases, and put it in place of `IDENTITY`. This must print `Verified OK` twice, then
   the two checksums:

   ```sh
   docker run --rm -i debian:13 sh -eu -s 3.1.7 IDENTITY <<'CHECK'
   apt-get update -qq && apt-get install -y -qq ca-certificates cosign curl >/dev/null 2>&1
   for file in "cosign_$1_x86_64.apk" "cosign_$1_aarch64.apk"; do
     for part in "$file" "$file.sigstore.json"; do
       curl -fsSLO "https://github.com/sigstore/cosign/releases/download/v$1/$part"
     done
     cosign verify-blob "$file" --bundle "$file.sigstore.json" --new-bundle-format \
       --certificate-identity "$2" \
       --certificate-oidc-issuer https://accounts.google.com
   done
   sha256sum ./*.apk
   CHECK
   ```
2. Put the version, both checksums and the sizes in `fetch_cosign`. Put the version and the `amd64` size in
   `scripts/tests/install_cosign_test.go`.
3. Run `go test -tags nogui ./scripts/tests -run Cosign`. CI then runs the real file on both processors.

The `.apk` files are Alpine packages. `tar` alone can unpack them, and they are less than half the size of
the plain programs.

### Releasing a 0.x fix for Macs

v1.0 releases have no Mac files, so Macs stay on 0.x until v1.1. Once `v1` is merged into `main`, a 0.x
fix can no longer come from `main`. It comes from a maintenance branch called `0.x`, which starts at
the last 0.x tag. Creating it and changing its workflow need the Owner's approval.

**Linux installs use the release GitHub marks as latest**, and GitHub's API marks every newly published
release as latest unless it is told not to
([`make_latest` defaults to `true`](https://docs.github.com/en/rest/releases/releases#create-a-release)).
So every release from `0.x` is published with `--latest=false`. It then cannot take Linux away from 1.0,
whenever it finishes. Only while v1.0.0 is unpublished do you mark it as latest yourself, in step 7.

**Set the branch up once:**

```sh
git fetch origin --tags
last=$(git tag --list 'v0.*' --sort=-v:refname | grep -Ex 'v0\.[0-9]+\.[0-9]+' | head -n 1)
git switch -c 0.x --no-track "$last" && git push -u origin 0.x
```

A tag runs the `release.yml` of its own commit, so change that file on `0.x`, by pull request to `0.x`:

1. In the tag check, change `origin/main` to `origin/0.x`. Otherwise the release stops, because the
   commit is not on `main`.
2. In the publish step, start the notes at the last 0.x release:
   `previous=$(gh api "repos/$REPO/releases?per_page=100" --jq '[.[] | select((.draft or .prerelease) | not) | .tag_name | select(startswith("v0."))][0]')`.
3. In the publish step, add `--latest=false` to `args`.

**For each fix**, in one terminal:

1. If `main` has the same fault, fix it there first. Then `git cherry-pick -x` the fix onto a branch
   from `0.x`, or write it again if the code differs. Open a pull request to `0.x`.
2. Merge once CI passes, macOS included. The branch keeps the CI of the tag it started from: v0.11.2
   runs the macOS tests on pull requests. If a later tag's `go.yml` skips them there, run
   `gh workflow run go.yml --ref <branch>` first.
3. Record the commit to release and start its dry run:

   ```sh
   git fetch origin && sha=$(git rev-parse origin/0.x)
   gh workflow run release.yml --ref 0.x
   ```

4. Wait until this lists a successful run. If it lists none, `0.x` moved on, so go back to step 3:
   `gh run list --workflow release.yml --event workflow_dispatch --commit "$sha"`.
5. The dry run skips the tag check and the publish step, so read both in that commit. `origin/0.x` and
   `--latest=false` must both be there:
   `git show "$sha:.github/workflows/release.yml" | grep -nE 'check-release-tag|args'`.
6. When the Owner asks for the release, tag that commit, whatever `0.x` holds by then. An open
   `release-blocker` issue stops this release too:

   ```sh
   git fetch origin
   git tag v0.Y.Z "$sha" && scripts/check-release-tag.sh v0.Y.Z origin/0.x && git push origin v0.Y.Z
   ```

7. Once it is published, look at the finished releases and the latest one:

   ```sh
   gh release list --exclude-drafts --exclude-pre-releases
   ```

   If a 1.x release is listed, the newest good one must be the latest. If none is, Linux needs this fix
   too, so mark it: `gh release edit v0.Y.Z --latest`. Finish this before you tag v1.0.0. If that tag
   already exists, wait for its release to finish before you look.
8. On a Mac, run the install command and check `rolecall --version`.

Once v1.1 has Mac files, `install.sh` moves Macs to it by itself, and `0.x` gets no more releases.

### Adding a 0.x release to the old-install list

V1 removes an old 0.x program from a Linux home folder only if its files match a list of everything
Rolecall released. The `.deb`, the Arch package and the build without a window carry that list as
`old-install-files.txt`. A 0.x release that is not in the list stays on people's computers beside V1, so
**add each new 0.x release with Linux files before the next V1 release**, by pull request to the branch
V1 is released from (`v1`, until it is merged into `main`):

```sh
tag=v0.Y.Z    # the published release to add
(
  set -euo pipefail    # any failed step stops here, and the list stays as it was
  list=$PWD/scripts/tests/testdata/old-install/released-files.txt
  work=$(mktemp -d)
  gh release download "$tag" --dir "$work" --pattern 'rolecall_*linux_*.tar.gz' --pattern checksums.txt
  cp "$list" "$work/list"
  cd "$work"
  for archive in *.tar.gz; do
    awk -v name="$archive" '$2 == name' checksums.txt | sha256sum --check --strict -
    mkdir "$archive.files"
    tar -xzf "$archive" -C "$archive.files"
    (cd "$archive.files" && find . -type f -printf '%P\0' | xargs -0 sha256sum | sed "s|  |  $tag/|") >> list
  done
  LC_ALL=C sort -u -k2,2 -k1,1 -o list list
  cp list "$list" && echo "Added $tag."
)
```

It must end with `Added`. Then add the tag to `linuxPrograms` in
`scripts/tests/old_install_linux_test.go`, with the number of Linux archives, and run
`go test -tags nogui ./scripts/tests -run OldInstall`. If the release changed where `install.sh` puts
files, add it to `oldReleases` too, with its script and file list. See
`scripts/tests/testdata/old-install/README.md`.

### Recovering from a bad release

Never move or delete a published tag, and never replace a released file: users verify them by
checksum and signature. Instead:

1. Mark the last good release as latest, **before** you touch the bad one:
   `gh release edit <good tag> --latest`. Once 1.x is out, this must be a 1.x release. If you demote the
   bad one first, GitHub picks the next latest itself, and that can be a 0.x fix for Macs. Skip this step
   if the bad release is a 0.x fix that is not the latest.
2. Stop new installs of the bad version: `gh release edit <bad tag> --prerelease`. `install.sh` then
   installs a good one, and a user can pin one with `ROLECALL_VERSION=vX.Y.W`.
3. Check the latest release: `gh api repos/lukebrown14-code/rolecall/releases/latest --jq .tag_name`.
4. Fix forward on a branch, merge, and release the next patch version.
5. If the bad version changed Workspace files, an older build may not read them. Tell users to
   restore the backup they saved before upgrading ([backup-and-restore](docs/handbook/operations/backup-and-restore.md)).

**If v1.0.0 itself is bad**, there is no good 1.x release to go back to. Demoting it sends new Linux
installs, and anyone on Linux who runs the install command again, to 0.x. A 0.x
version with an older database format, such as v0.11.2, refuses a Workspace that 1.0 has upgraded:
nothing is lost, but it does not open.

- **If the fault cannot lose or expose data**, leave v1.0.0 as the latest and release v1.0.1 quickly.
- **If it can**, ask the Owner, then:
  1. Mark the newest 0.x release as latest and check it, then demote v1.0.0.
  2. Tell people who have v1.0.0 to quit Rolecall and their AI clients, leave the Workspace as it is, and
     wait for v1.0.1 instead of running the install command. Anyone who cannot wait can
     [roll back to a backup](docs/handbook/operations/upgrade-and-rollback.md#roll-back).
  3. Release v1.0.1, and check that it is now the latest.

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
