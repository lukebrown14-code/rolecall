# Install Rolecall

Rolecall 1.0 runs on Linux (`amd64` and `arm64`). **Macs stay on Rolecall 0.x until v1.1**, on macOS 12 or later (Universal: Apple Silicon and Intel). Windows users run Rolecall inside WSL. Add `~/.local/bin` to your `PATH` so terminals and AI clients locate `rolecall`.

## Quick install

Arch Linux and Arch Linux ARM users can [build from a checkout](#linux) until the first signed Arch packages are published.

On Ubuntu 24.04 or later, Debian 13, Arch Linux and Arch Linux ARM, the Rolecall 1.0 desktop is a system package. Before the installer asks for your administrator password, it checks with [Cosign](https://docs.sigstore.dev/quickstart/quickstart-cosign/) that this project made the package. If you don't have Cosign, the installer downloads it (about 60 MB), uses it once and deletes it. See [what it checks](#verify-a-download).

Run the installer on Linux or macOS.

```sh
curl -fsSL https://raw.githubusercontent.com/lukebrown14-code/rolecall/main/scripts/install.sh | sh
```

Confirm the install with `rolecall --version` and `rolecall doctor`. Run the same command to update. For a Linux desktop package, close Rolecall and your AI clients first: the command makes the [same checks](../operations/upgrade-and-rollback.md#update-a-linux-package) as the app's update command, and never installs an older version. APT installs the Ubuntu and Debian desktop packages; pacman installs the Arch package. Use `/usr/bin/rolecall --version` if an older copy appears first on your `PATH`. Never store a Workspace inside `Rolecall.app` or `~/.local/share/rolecall`; the installer aborts rather than overwriting user data there.

| Variable | Default | Purpose |
| --- | --- | --- |
| `ROLECALL_VARIANT` | `desktop` | Set `nogui` for the pure-Go headless binary |
| `ROLECALL_VERSION` | latest release; on macOS, the newest with a Mac download | Pin an exact release tag, such as `v0.11.2` |
| `ROLECALL_PREFIX` | `~/.local` | Install prefix for archives. System packages ignore this setting. |
| `ROLECALL_APP_DIR` | `/Applications` (or `~/Applications`) | Target folder for `Rolecall.app` on macOS desktop installs |
| `ROLECALL_UPDATE` | unset | `deb` or `arch`: only update that system package, never make a first install. The app's [update command](../operations/upgrade-and-rollback.md#update-a-linux-package) sets it. |

## macOS

Rolecall 1.0 has no Mac download, with or without the window. Until v1.1, the install script gives a Mac the newest 0.x release, and running it again updates to the newest 0.x security and data fixes. If you ask for a version with no Mac download, it says so and changes nothing.

The install script mounts `rolecall_macos_universal.dmg`, verifies its SHA-256 checksum, copies `Rolecall.app` into `/Applications` (or `~/Applications` without write access), and links `~/.local/bin/rolecall` to `Rolecall.app/Contents/MacOS/rolecall`.

To install manually, download `rolecall_macos_universal.dmg` from the newest 0.x release on [GitHub Releases][releases] (not the one marked **Latest**, once that is 1.0 or later), drag `Rolecall.app` to `Applications`, and link the CLI:

```sh
sudo ln -sf /Applications/Rolecall.app/Contents/MacOS/rolecall /usr/local/bin/rolecall
```

Releases carry ad-hoc signatures rather than Apple notarization. Installing with `install.sh` avoids Gatekeeper prompts; for a browser download, either Control-click `Rolecall.app` and choose **Open** twice, or run `xattr -dr com.apple.quarantine /Applications/Rolecall.app` (on macOS 15+, approve it under **System Settings › Privacy & Security › Open Anyway**).

## Linux

The 1.0 desktop packages install Electron and its runtime libraries. For 0.x, install GTK4 and WebKitGTK 6.0 before running the desktop binary. Pass `ROLECALL_VARIANT=nogui` on headless servers and bare WSL.

| Distribution | Runtime command |
| --- | --- |
| Arch Linux (`x86_64`, `aarch64`) | The 1.0 package includes Electron and installs its runtime libraries. For 0.x, run `sudo pacman -S gtk4 webkitgtk-6.0`. |
| Ubuntu 24.04+ / Debian 13+ | `sudo apt install libgtk-4-1 libwebkitgtk-6.0-4` |
| Fedora | `sudo dnf install gtk4 webkitgtk6.0` |

On 0.x Linux machines with 8 GiB of RAM or less, Rolecall defaults to software rendering to cut graphics memory; run `GSK_RENDERER=gl rolecall` to try hardware rendering.

- **Headless install:** `curl -fsSL https://raw.githubusercontent.com/lukebrown14-code/rolecall/main/scripts/install.sh | ROLECALL_VARIANT=nogui sh`
- **0.x release tarballs:** [GitHub Releases][releases] provides `rolecall_linux_<arch>.tar.gz` (desktop + MCP + `.desktop` entry + SVG icon) and `rolecall_nogui_linux_<arch>.tar.gz` (headless MCP + [browser mode](browser-mode.md)). Keep `rolecall` beside `plugin/` when extracting manually.
- **Build the Arch package from source:** From the repository root, run `cd packaging/arch && ROLECALL_SOURCE_DIR="$(git rev-parse --show-toplevel)" makepkg -si` as a regular user ([packaging/arch/PKGBUILD](../../../packaging/arch/PKGBUILD)). The package builds Rolecall and bundles the locked Electron runtime.

## Upgrade from 0.x on Linux

Run the install command again, as yourself and without `sudo`. Once the 1.0 package is installed, the script removes the program that a 0.x script put in `~/.local` (or in `ROLECALL_PREFIX`), so `rolecall` starts the new version. It does not touch your Workspace, Rolecall settings or AI client settings.

The script does this after every install or update of the package, and when the package is already installed. This includes the update command that the app shows. Running it again finishes a clean-up that stopped.

It removes only files that are unchanged from a 0.x release, and it says what it did:

| You see | What happened | What to do |
| --- | --- | --- |
| `Removed: …` | That part of the old program is gone | Nothing |
| `Kept: …` | You added or changed that file | Keep it, move it or delete it yourself |
| `If an AI client starts …` | The old program is gone from both of its paths | If a client has one of them, set it to `/usr/bin/rolecall` |
| `Kept: …/plugin, the whole folder, because these still lead to it:` | A setting or AI client uses the old Plugin | Point what is listed at the new Plugin, then delete the old folder yourself |
| `Kept: …/plugin, the whole folder, because it may still be used.` | A listed file or folder could not be read | Check it, then delete the old folder yourself |
| `Nothing was removed: …` | The message says why | Fix that, then run the command again |

The new Plugin is in `/opt/rolecall/plugin` on Ubuntu and Debian, and in `/usr/lib/rolecall/plugin` on Arch. Running the script again does not remove a kept Plugin.

To decide about the Plugin, Rolecall reads your settings, your AI clients' settings and skill folders, and those in your Workspace. It does not search your other project folders.

If an AI client starts Rolecall by the full path `~/.local/bin/rolecall` or `~/.local/share/rolecall/rolecall`, set it to `/usr/bin/rolecall` with the same arguments, then restart the client.

Nothing is removed if any of these is true:

- The new package did not install completely.
- You run it as `root`, or the old install belongs to another user.
- The old install is reached through a link, or something is mounted inside it.
- The old program is running or was changed.
- The command or launcher was changed.

### The build without a window

With `ROLECALL_VARIANT=nogui`, the new version goes into the same folder as the old one. The script stops and changes nothing if:

- the folder holds files that you added or changed: move them somewhere else, then run it again
- Python left `__pycache__` folders there when it ran the old Plugin: the script names them, and you can delete them
- `ROLECALL_PREFIX` has `..` after a link, so it could mean two folders
- the program folder, `share/rolecall`, is a link, or something is mounted inside it
- the install belongs to another user, or you run it with `sudo` over your own install
- `bin/rolecall` is not the link that the script made
- `bin` and `share` lead to the same folder
- a mirror's release has no list of its files and is not a 0.x release

`bin` and `share` may be links, for example into a dotfiles folder. `root` can update an install that `root` made for itself.

The new version is first put in a new folder, `share/rolecall.install.` and six characters. The previous files are then deleted one by one. Anything saved in either folder while the script ran stays, and the script names it. So does a `bin/rolecall` that you changed while it ran. If something makes `share/rolecall` again during the swap, the script puts the previous version back and moves what appeared to `share/rolecall.saved.` and six characters.

If the script is killed, run it again. It puts the previous version back and finishes. It only names a `rolecall.install.` folder that the killed run left, because another install may still use it. You can delete that folder.

An install of a 0.x release still replaces the whole program folder, with everything in it.

## PDF build tools

Building resumes and cover letters through `rolecall mcp` requires `pandoc` and `typst` on `PATH`, and uses `pdftotext` (`poppler`) for ATS contact verification when present.

```sh
brew install pandoc typst poppler   # macOS (or install via your Linux package manager)
```

## Verify a download

`install.sh` verifies every archive against `checksums.txt` and checks its keyless `cosign` signature when `cosign` is installed. Releases from `v0.8.0` onward ship `checksums.txt.sigstore.json`, build provenance attestations, and `<archive>.sbom.json`.

A Linux system package always needs the signature. If Cosign is missing, the script downloads one fixed version from Cosign's own GitHub release, and runs it only if its SHA-256 matches the one in the script. It runs as you, never as administrator, and is deleted afterwards, also when something fails. Nothing is installed if:

- the download fails or does not match. Check your internet connection, and that your temporary folder (`/tmp`) has 400 MB of free space.
- your temporary folder does not allow programs. Run `export TMPDIR="$HOME"`, then run the same command again in that terminal.
- you run the script itself with `sudo`. Run it as yourself.

If your network blocks GitHub or Sigstore, the check cannot pass. With a mirror, [install Cosign](https://docs.sigstore.dev/cosign/system_config/installation/) yourself; it still needs `tuf-repo-cdn.sigstore.dev` for Sigstore's keys.

Verify build provenance with the GitHub CLI:

```sh
gh attestation verify rolecall_linux_amd64.tar.gz --repo lukebrown14-code/rolecall
```

Or verify the signature with [cosign](https://docs.sigstore.dev/cosign/system_config/installation/) and check the SHA-256 digest (use `shasum -a 256` on macOS):

```sh
cosign verify-blob checksums.txt --bundle checksums.txt.sigstore.json \
  --certificate-identity-regexp '^https://github\.com/lukebrown14-code/rolecall/\.github/workflows/release\.yml@refs/tags/v' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
sha256sum --ignore-missing -c checksums.txt
```

## Build from source

Source builds require Git and Go 1.21 or newer (Go downloads the toolchain version in `go.mod`). Linux desktop builds also require CGo headers (`gtk4`, `webkitgtk-6.0`, and `pkgconf` / `pkg-config`, such as `libgtk-4-dev libwebkitgtk-6.0-dev` on Ubuntu/Debian or `gtk4-devel webkitgtk6.0-devel` on Fedora).

```sh
git clone https://github.com/lukebrown14-code/rolecall.git
cd rolecall
# On a Mac, first switch to the newest 0.x release, such as: git switch --detach v0.11.2
go build -o rolecall ./cmd/rolecall   # headless: CGO_ENABLED=0 go build -tags nogui -o rolecall ./cmd/rolecall
mkdir -p ~/.local/bin && ln -sf "$PWD/rolecall" ~/.local/bin/rolecall
```

Keep the clone in place so `rolecall` locates `plugin/` beside the executable through the symlink (`go install github.com/lukebrown14-code/rolecall/cmd/rolecall@latest` installs only the binary without `plugin/`). Run `rolecall doctor` to confirm every path resolves.

[releases]: https://github.com/lukebrown14-code/rolecall/releases
