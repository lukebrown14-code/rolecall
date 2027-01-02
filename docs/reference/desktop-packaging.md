# Desktop app packaging

[Issue #510](https://github.com/lukebrown14-code/rolecall/issues/510) must apply these
checks to every package. The smoke test changes only its temporary copy of Electron.

## The two programs

Install both in one folder:

| Program | Name | Finds the other |
| --- | --- | --- |
| Electron's executable, with the app in `resources/app` | `rolecall-desktop` (`rolecall-desktop.exe` on Windows) | Starts `rolecall desktop-pipe` from its own folder |
| The Go program | `rolecall` (`rolecall.exe`) | Opens `rolecall-desktop` from its own folder |

On macOS both are in `Rolecall.app/Contents/MacOS`, and `rolecall-desktop` is the bundle's
executable. A `rolecall` on `PATH` must be a link to the one in that folder, not a copy.
The app launcher starts `rolecall-desktop`.

Without `rolecall-desktop` beside it, `rolecall` still opens the old window until the cutover
([#516](https://github.com/lukebrown14-code/rolecall/issues/516)). The build without a window
says where it looked. The names are set in
[`desktop_app.go`](../../cmd/rolecall/desktop_app.go) and `startDesktop` in
[`main.js`](../../desktop/main.js). Windows must not name the Electron executable `Rolecall.exe`,
which is the same file name as `rolecall.exe`.
Electron's `app.isPackaged` also goes by the executable's name, so a packaged program must not be
called `electron`, or Reload and Developer Tools would be included.

## Before signing

Stage the app, then set and read back the fuses on the **actual staged app**. Run these
commands from the repository root with the desktop development dependencies installed.
Set `app` to the Electron executable on Windows or Linux, or the .app bundle on macOS.

```sh
node desktop/fuses.mjs "$app"
node desktop/tests/fuses.mjs "$app"
```

Stop packaging if either command fails. Sign only after both pass. Changing the fuses
changes the signed binary. Keep RunAsNode, NODE_OPTIONS and the Node inspector disabled
on every platform.

## When shipping app.asar

On macOS and Windows, include the archive integrity metadata in the package. Enable
`EnableEmbeddedAsarIntegrityValidation` and `OnlyLoadAppFromAsar` in
[the fuse settings](../../desktop/fuses.mjs) for those packages. Update
[the check](../../desktop/tests/fuses.mjs) to require both switches on there.
The current unpacked test app still needs both off.

## Ubuntu sandbox

Install and load an AppArmor profile that grants `userns` to the exact installed
Electron executable. Unload it on removal. Keep the system restriction and Chromium
sandbox enabled. Verify renderer isolation on Ubuntu 24.04 using the
[package test and namespace checks](../research/electron-ubuntu-24-04.md#linux-packaging).

## Arch package

The Arch package bundles the Electron version pinned in `desktop/package-lock.json`. Build the
checked-out source as a regular user with Node.js and npm installed. From the repository root, run

```sh
cd packaging/arch
ROLECALL_SOURCE_DIR="$(git rev-parse --show-toplevel)" makepkg -si
```

Without `ROLECALL_SOURCE_DIR`, `makepkg` downloads the tag named by `pkgver`. That only works
after the tag is published.

Write a preview's `pkgver` as `1.0.0preview.1`. pacman then sorts it below 1.0.0, which
`1.0.0_preview.1` is not. The app and the tag call it `1.0.0-preview.1`.

Pacman installs Electron's runtime libraries, including GTK 3 and `libcups`.
Rolecall uses `xdg-utils` to open documents and links. It does not require a print server.

Keep Electron's Chromium sandbox enabled. The package removes the setuid sandbox helper, so
Chromium uses the Linux user namespace sandbox. Use a disposable Arch VM with Node.js, npm, Python,
`xorg-server-xvfb` and `xorg-xauth`. Containers may restrict user namespaces or access to
`/proc`, which the sandbox test needs. Install the locked fuse checker from the repository root as a regular user with
`npm ci --prefix desktop --ignore-scripts`. Then run
`desktop/tests/installed-arch.sh OLD.pkg.tar.zst NEW.pkg.tar.zst` as root. It checks package
install, upgrade, removal, Electron fuse settings, and renderer isolation under Xvfb using the
installed Electron binary. The test uses a copied fictional Workspace and checks that its files,
backup, settings, and old home-folder install stay unchanged. The test also checks the
runtime dependencies in each package's metadata.

## Manual Arch builds

From a pushed branch with the Arch jobs, run

```sh
gh workflow run go.yml --ref v1 -f arch_packages=true
```

For a pull request, replace `v1` with its branch name. The two Arch jobs run only
when requested. They use native GitHub runners and separate Arch filesystems to
build two 1.0.0 previews and 1.0.0. They test the upgrade between the previews, run the
[update command](#update-command-test) from a preview to 1.0.0 and upload the newer preview.
Download `tester-rolecall-arch-amd64` for x86_64 or `tester-rolecall-arch-arm64`
for aarch64. Use fictional data or a copy of your Workspace. In the extracted
folder, run `sha256sum -c checksums.txt`. These previews are for testing only.
The host kernel is Ubuntu's, so repeat the desktop checks on real Arch hardware.

## Debian and Ubuntu tester packages

Download the `tester-rolecall-linux-amd64` or `tester-rolecall-linux-arm64` artifact
from a passing CI run. **Use fictional data or a copy of your Workspace.** Check
the download with `sha256sum -c checksums.txt`. The preview is a CI artifact.
Release signing and SBOM publication are tracked in [#546](https://github.com/lukebrown14-code/rolecall/issues/546).

Build a package with `scripts/package-deb.sh 1.0.0-preview.1 arm64 tester`, replacing
`arm64` with `amd64` as needed. For the headless lifecycle test, install the locked
Node tooling with `npm ci --prefix desktop`, then run
`desktop/tests/installed-deb.sh OLD.deb NEW.deb` on a clean Ubuntu VM with sudo,
Xvfb and AppArmor user namespace restrictions enabled. Supply two packages of
that VM's architecture in ascending version order. The test checks both installed
binaries' fuses, data preservation and the installed app's renderer isolation. It then
builds 1.0.0, so it also needs Go, and runs the [update command test](#update-command-test).

In a clean Debian or Ubuntu container, run `apt-get update` first. Add `--package-only` before the two paths.
This checks the installed files and compares the fictional Workspace, backup, settings
and old home-folder install after installation, upgrade, removal and purge.

On the disposable Ubuntu desktop, open the installed app with a copy of
`examples/workspace` and an empty Rolecall configuration. Check these actions in
the installed app:

- Press Ctrl+Shift+I and F12. Developer Tools should stay closed.
- Open an Application's source link and check that it opens in the system browser.
- Choose an Editor, open a Document and approve the Editor when Rolecall asks.
- In Settings, save a backup to a new folder and restore it to a second new folder.
  Open the restored Workspace and check that its Profile and Applications are present.

## Update command test

`desktop/tests/update-command.py OLD NEW` runs the command that an installed copy shows under
**Update**. Run it as root on a disposable Debian, Ubuntu or Arch machine with curl, OpenSSL,
Python, sudo and wget. `NEW` must be a finished version, such as 1.0.0. In Docker, add
`--cap-add SYS_ADMIN --cap-add SYS_PTRACE --security-opt apparmor=unconfined`: the test mounts a
small disk, and root must see every account's programs. Never add them outside a disposable container.

The test installs `OLD`, opens it in Browser mode and copies the command from the card. It then
pastes the command into a terminal as a new account, whose sudo asks for a password. A proxy on the
same machine answers for GitHub, so nothing is published. apt, pacman, sudo, curl and
`install.sh` are the real ones. Cosign is a stand-in, because only the release workflow can sign.

First, one check uses the real internet: the functions of `install.sh` download the real Cosign and check
Rolecall v0.12.0 with it. The same signature must not pass for another version. This needs GitHub and
Sigstore to be up.

Each failure must show an error, and leave the package, the program's files and the whole home folder
as they were:

- no internet, or the package or the script cut off partway, even by one byte
- a wrong checksum, another release's signature, or an older package under the new version
- a wrong password, or a cancelled install
- without Cosign on the computer: another file in its place, a download cut off partway, no space for it,
  or a temporary folder that runs no programs
- apt or pacman in use, a missing dependency, or a package that fails while installing
- an AI client still open, for this account or another one
- another program changing the download, or installing Rolecall, after the command's first check

The disk also fills up during an install. dpkg puts the old version back. pacman does not, so the
command must say that the update did not finish. The same command must then repair it, as well as a
copy with a changed file, with or without the list to check it with. It must not replace a newer
revision of the package, and nor must the quick installer from the
[install guide](../handbook/setup/install.md).

On Arch, the test cuts an install off. The command must stop at the unfinished record, and the commands
in the [upgrade guide](../handbook/operations/upgrade-and-rollback.md#repair-an-unfinished-record-on-arch-linux)
must clear it away. Last, a first install must work. It must refuse another version than the release's, and must not claim
success when nothing was installed.

The update must then work, with and without Cosign on the computer, keep every file, and let the new version read every record. Running the
command again, or for an older version, must change nothing.

A first install, an update and running the command again must each remove a fictional 0.x install
from the account's home folder, and keep a file of the account's own in it. The released files that
ship hold real releases only, so the test adds its own to a copy of `NEW`.
