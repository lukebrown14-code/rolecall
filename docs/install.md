# Install Rolecall

Rolecall runs on macOS and Linux. On Windows, use WSL. For the short version, see the [README](../README.md#install).

## macOS

Rolecall ships as one Universal `Rolecall.app` (Apple Silicon and Intel, macOS 12 or later) in a
`.dmg`. It needs no extra libraries.

### Install script

```sh
curl -fsSL https://raw.githubusercontent.com/lukebrown14-code/rolecall/main/scripts/install.sh | sh
```

The script downloads `rolecall_macos_universal.dmg`, verifies its SHA-256 checksum, copies
`Rolecall.app` to `/Applications` (or `~/Applications` when `/Applications` is not writable) and
links `~/.local/bin/rolecall` to the executable inside the app, so `rolecall mcp` works from a
terminal and finds the bundled Plugin (make sure `~/.local/bin` is on your `PATH`). Run it again to
update: the new app is copied beside the old one, must run (`rolecall --version`), and only then
replaces it, so a failed or interrupted update keeps the old app. `ROLECALL_VERSION`, `ROLECALL_PREFIX` (where the `rolecall` link goes) and
`ROLECALL_APP_DIR` (where the app goes) change the defaults; `ROLECALL_VARIANT=nogui` installs the
MCP-only tarball instead, with no app.

### Download the `.dmg`

Open `rolecall_macos_universal.dmg` from the [releases][releases] page and drag `Rolecall.app` to
Applications. To get `rolecall` on your `PATH` as well:

```sh
sudo ln -sf /Applications/Rolecall.app/Contents/MacOS/rolecall /usr/local/bin/rolecall
```

### Opening the app the first time

Release builds are ad-hoc signed, not yet notarized by Apple, so macOS blocks a downloaded copy on
first launch. Either:

- Control-click (right-click) `Rolecall.app`, choose **Open**, then **Open** again; or
- Remove the quarantine flag: `xattr -dr com.apple.quarantine /Applications/Rolecall.app`. On macOS
  15 and later, if **Open** is not offered, allow it under System Settings > Privacy & Security >
  **Open Anyway**.

Installing with the script avoids the prompt. Releases signed with a Developer ID and notarized
open without this step.

## Linux

### Runtime libraries

The Linux desktop app uses GTK4 and WebKitGTK 6.0. Install the runtime libraries for your
distribution before launching the desktop build (or install the `nogui` build below on headless
machines and bare WSL, which needs no GUI libraries):

- **Arch Linux (`x86_64` and `aarch64`):** `sudo pacman -S gtk4 webkitgtk-6.0`
- **Ubuntu 24.04+ / Debian 13+:** `sudo apt install libgtk-4-1 libwebkitgtk-6.0-4`
- **Fedora:** `sudo dnf install gtk4 webkitgtk6.0`

On Linux computers with 8 GiB of RAM or less, Rolecall uses software rendering
to reduce graphics memory use. Scrolling may use more CPU. To try hardware
rendering, launch with `GSK_RENDERER=gl rolecall`. Rolecall respects an existing
`GSK_RENDERER` setting.

### Install script

No Go needed:

```sh
curl -fsSL https://raw.githubusercontent.com/lukebrown14-code/rolecall/main/scripts/install.sh | sh
```

The script downloads the latest release for your architecture (`amd64` or `arm64`), verifies its
SHA-256 checksum, installs `rolecall` and `plugin/` under `~/.local/share/rolecall`, symlinks
`~/.local/bin/rolecall` (make sure `~/.local/bin` is on your `PATH`), and installs the desktop
launcher entry (`~/.local/share/applications/dev.rolecall.Rolecall.desktop`) and SVG icon
(`~/.local/share/icons/hicolor/scalable/apps/dev.rolecall.Rolecall.svg`). Afterwards Rolecall
appears in your application launcher and `rolecall mcp` finds the Plugin automatically. Run it
again to update (your Workspace and settings are kept).

An update unpacks the new release next to the old one, checks that its binary runs
(`rolecall --version`) and that the Plugin is present, and only then swaps it in. If the check fails
or the script is interrupted, the previous install stays, or comes back the next time you run the
script. The desktop build needs the GTK and WebKit libraries above to pass the check; without them
the script stops and leaves your install alone. Installing the `nogui` variant over a desktop
install removes the launcher entry and icon the desktop install added (an entry you edited is kept,
with a note); installing the desktop build again restores them.

Environment options:

- `ROLECALL_VARIANT=nogui` installs the pure-Go MCP-only build (`rolecall_nogui_linux_<arch>.tar.gz`)
  with no GTK or WebKit dependency — useful on headless servers and bare WSL:
  ```sh
  curl -fsSL https://raw.githubusercontent.com/lukebrown14-code/rolecall/main/scripts/install.sh | ROLECALL_VARIANT=nogui sh
  ```
- `ROLECALL_VERSION=v0.8.0` pins a specific release tag.
- `ROLECALL_PREFIX=/usr/local` installs under a different prefix.

### Release tarballs

Each release publishes native Linux tarballs on the [releases][releases] page for both `amd64`
and `arm64`:

- **Desktop app + MCP (`rolecall_linux_amd64.tar.gz`, `rolecall_linux_arm64.tar.gz`):** contains
  `rolecall`, `plugin/`, `dev.rolecall.Rolecall.desktop`, `dev.rolecall.Rolecall.svg`, `LICENSE`
  and `README.md`. Extract it, keep `rolecall` beside `plugin/` (symlink `~/.local/bin/rolecall`
  to it), and copy the `.desktop` file to `~/.local/share/applications/` and the SVG icon to
  `~/.local/share/icons/hicolor/scalable/apps/` for a launcher entry.
- **MCP-only (`rolecall_nogui_linux_amd64.tar.gz`, `rolecall_nogui_linux_arm64.tar.gz`):** pure-Go
  binary built with `CGO_ENABLED=0 -tags nogui` plus `plugin/`, `LICENSE` and `README.md`. Supports
  `rolecall mcp`, `rolecall doctor`, `rolecall export`, `rolecall restore`, and browser mode (`rolecall --browser`) with
  no GUI libraries installed.

### Arch Linux (`PKGBUILD`)

An in-repo `PKGBUILD` at [packaging/arch/PKGBUILD](../packaging/arch/PKGBUILD) supports `aarch64`
(Arch Linux ARM) and `x86_64`, declares `gtk4` and `webkitgtk-6.0` (plus optional `pandoc`,
`typst` and `poppler`), and installs `/usr/bin/rolecall` (linked to `/usr/share/rolecall/rolecall`
beside `/usr/share/rolecall/plugin`), the `.desktop` entry and the SVG icon:

```sh
cd packaging/arch
makepkg -si
```

### Verify a download

The install script always checks the archive's SHA-256 against the release's `checksums.txt`. If
`cosign` is installed it also verifies the signature on `checksums.txt` and stops if it fails; without
`cosign` it prints that only the checksum was checked, which shows the download is intact but not who
built it. Releases before v0.8.0 have no signature, and the script says so.

From v0.8.0 each release carries a signed `checksums.txt`, a build provenance attestation and an
SBOM (`<archive>.sbom.json`, what the archive contains) covering every release artifact. To check
an archive you downloaded, either ask GitHub where it was built:

```sh
gh attestation verify rolecall_linux_amd64.tar.gz --repo lukebrown14-code/rolecall
```

or, with [cosign](https://docs.sigstore.dev/cosign/system_config/installation/) and the release's
`checksums.txt` and `checksums.txt.sigstore.json` beside it, check the signature and then the
checksum (on macOS, `shasum -a 256` in place of `sha256sum`):

```sh
cosign verify-blob checksums.txt --bundle checksums.txt.sigstore.json \
  --certificate-identity-regexp '^https://github\.com/lukebrown14-code/rolecall/\.github/workflows/release\.yml@refs/tags/v' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
sha256sum --ignore-missing -c checksums.txt
```

## Build from source

Needs Go 1.21 or newer (Go fetches the toolchain Rolecall needs) and git. On Linux, building the
native desktop app also requires CGo development packages for GTK4 and WebKitGTK 6.0:

- **Arch Linux:** `sudo pacman -S gtk4 webkitgtk-6.0 pkgconf`
- **Ubuntu 24.04+ / Debian 13+:** `sudo apt install pkg-config libgtk-4-dev libwebkitgtk-6.0-dev`
- **Fedora:** `sudo dnf install pkgconf-pkg-config gtk4-devel webkitgtk6.0-devel`

```sh
git clone https://github.com/lukebrown14-code/rolecall.git
cd rolecall
go build -o rolecall ./cmd/rolecall
mkdir -p ~/.local/bin && ln -sf "$PWD/rolecall" ~/.local/bin/rolecall
```

To build the MCP-only binary without GUI headers, run `CGO_ENABLED=0 go build -tags nogui -o rolecall ./cmd/rolecall`.

- Make sure `~/.local/bin` is on your `PATH`: an AI client starts `rolecall mcp` by name.
- Keep the clone. The executable finds the Plugin in the `plugin` folder beside it, through the
  link. To update, `git pull` and run `go build` again.
- Building a resume or cover letter to PDF needs `pandoc` and `typst` on your `PATH`, and uses
  `pdftotext` (poppler) when present. On macOS: `brew install pandoc typst poppler`. Python is
  not needed for it.
- Check the result with `rolecall --version` (a source build reports `dev`) and
  `rolecall doctor`.

## Go install

```sh
go install github.com/lukebrown14-code/rolecall/cmd/rolecall@latest
```

Needs Go 1.21 or newer (and on Linux, the GTK4/WebKitGTK 6.0 development headers above, or pass
`-tags nogui` with `CGO_ENABLED=0`). This installs only the executable, without the bundled Plugin.
Put `$(go env GOPATH)/bin` on your `PATH`.

[releases]: https://github.com/lukebrown14-code/rolecall/releases
