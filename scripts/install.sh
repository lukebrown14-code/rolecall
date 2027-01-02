#!/bin/sh
# Install rolecall and its bundled Plugin from a GitHub release; no Go required.
#
#   curl -fsSL https://raw.githubusercontent.com/lukebrown14-code/rolecall/main/scripts/install.sh | sh
#
# Environment:
#   ROLECALL_VERSION  release tag to install, such as v0.8.0 (default: latest; on macOS, the
#                     newest finished release that has a Mac download)
#   ROLECALL_PREFIX   install prefix (default: ~/.local)
#   ROLECALL_VARIANT  release variant: desktop (default) or nogui (MCP-only, no GUI libraries)
#   ROLECALL_BASE_URL release download URL to use instead of GitHub (mirrors and tests)
#   ROLECALL_UPDATE   deb or arch: update that system package to ROLECALL_VERSION, or change
#                     nothing. The update command that an installed Rolecall shows sets this, and
#                     runs the script of the newer release, so keep what it means.
#
# Verification: the archive's SHA-256 is checked against the release's checksums.txt. If cosign
# is installed, the keyless signature on checksums.txt (checksums.txt.sigstore.json) is verified
# too and a bad signature stops the install; without cosign the script says it checked the
# checksum only. System packages always require a verified signature: without cosign, the script
# downloads a fixed version of it for that run.
#
# macOS desktop installs Rolecall.app from the Universal .dmg instead (see below), and:
#   ROLECALL_APP_DIR  where to put Rolecall.app (default: /Applications if writable, else ~/Applications)
#
# Layout: $PREFIX/share/rolecall holds the executable and plugin/ side by side, and
# $PREFIX/bin/rolecall links to it, so rolecall finds the Plugin without configuration.
# On Linux, V1 desktop installs a system package via sudo and requires a verified
# release signature. Ubuntu and Debian use the .deb; Arch uses its pacman package.
# The 0.x desktop tarballs install the .desktop launcher entry under
# $PREFIX/share/applications/ and the SVG icon under $PREFIX/share/icons/hicolor/scalable/apps/.
# On macOS, the desktop variant copies Rolecall.app into the app directory and links
# $PREFIX/bin/rolecall to Rolecall.app/Contents/MacOS/rolecall, which finds the Plugin in
# Contents/Resources/plugin. The nogui variant uses the tarball layout on every OS.
#
# Upgrades never leave you without a working install. The new release is unpacked beside the
# old one, its binary must run (`rolecall --version`) and its Plugin must be present, and only
# then are the two renamed into place; the old one is deleted last. If the script is killed
# mid-swap, running it again restores the previous install first. Workspace data is never touched:
# if a Workspace is inside the program folder, the script stops before changing anything.
set -eu

repo="lukebrown14-code/rolecall"
app_id="dev.rolecall.Rolecall"
upgrade_guide="https://github.com/$repo/blob/main/docs/handbook/operations/upgrade-and-rollback.md"

fail() {
  echo "rolecall install: $*" >&2
  [ -z "${outcome:-}" ] || say_installed >&2
  exit 1
}

download() {
  # A Linux mirror may already have supplied the manifest for package selection.
  if [ "$2" = "$tmp/checksums.txt" ] && [ -f "$2" ]; then
    return 0
  fi
  if command -v curl >/dev/null 2>&1; then
    curl -fsSL -o "$2" "$1"
  elif command -v wget >/dev/null 2>&1; then
    wget -q -O "$2" "$1"
  else
    fail "curl or wget is required"
  fi
}

# GitHub's list of releases is in $1. Print one line per release: "-" if it does not have the file
# $2, its version without the v if it is finished, else "unfinished". Fail if $1 is not a whole list,
# a release has no list of files, or $3 is given and a release has another tag.
# Release notes can hold any text, so this follows the JSON and does not search it. Once escaped
# quotes are replaced, every second piece between quotes is a string, and the brackets in the other
# pieces give the depth: 2 is inside a release and 4 is inside one of its files. The replacement is
# a "?", which no version or file name here has, so a name that held a quote matches nothing.
list_releases() {
  LC_ALL=C sed 's/\\\\/?/g; s/\\"/?/g' "$1" | LC_ALL=C awk -v want="$2" -v only="${3:-}" '
    BEGIN { RS = "\"" }
    NR % 2 == 0 { text = $0; next }
    {
      gsub(/[ \t\r\n]/, "")
      if (NR == 1) whole = /^\[/
      if (/^:/) {
        key = text
        if (depth == 2 && (key == "draft" || key == "prerelease") && /^:false/) finished++
      } else if (depth == 2 && key == "tag_name") {
        tag = text
      } else if (depth == 4 && key == "name") {
        name = text
      } else if (depth == 4 && key == "state") {
        state = text
      }
      for (i = 1; i <= length($0); i++) {
        c = substr($0, i, 1)
        if (c == "{" || c == "[") {
          depth++
          if (depth == 2) { tag = ""; finished = 0; found = 0; listed = 0 }
          if (depth == 3) list = key
          if (depth == 3 && key == "assets" && c == "[") listed = 1
          if (depth == 4) { name = ""; state = "" }
        } else if (c == "}" || c == "]") {
          if (depth == 4 && list == "assets" && name == want && state == "uploaded") found = 1
          if (depth == 2) {
            if (tag == "" || !listed || (only != "" && tag != only)) whole = 0
            usable = finished == 2 && tag ~ /^v[0-9]+\.[0-9]+\.[0-9]+$/
            print (!found ? "-" : usable ? substr(tag, 2) : "unfinished")
          }
          depth--
        }
      }
    }
    END { exit !(whole && depth == 0) }'
}

# Set version to the highest finished release that has the Mac download $1. The latest release
# may have none, and a fix for an older version can be published after it, so read every page.
find_mac_release() {
  page=1
  while :; do
    if ! download "https://api.github.com/repos/$repo/releases?per_page=100&page=$page" "$tmp/releases.json" ||
      ! list_releases "$tmp/releases.json" "$1" > "$tmp/page"; then
      fail "could not read the list of releases from GitHub; nothing was changed.
GitHub limits how many requests one network can make. Try again in an hour, or choose a release
with ROLECALL_VERSION."
    fi
    cat "$tmp/page" >> "$tmp/versions"
    [ "$(grep -c '' "$tmp/page")" -eq 100 ] || break
    page=$((page + 1))
  done
  version=$(grep '^[0-9]' "$tmp/versions" | sort -t. -k1,1n -k2,2n -k3,3n | tail -n 1)
  [ -n "$version" ] || fail "no finished release has a Mac download named $1; nothing was changed"
  version="v$version"
}

# Succeed only if GitHub describes the release $1 and it does not have the file $2. A failed
# request proves nothing.
lacks_file() {
  download "https://api.github.com/repos/$repo/releases/tags/$1" "$tmp/release.json" 2>/dev/null || return 1
  { echo "["; cat "$tmp/release.json"; echo "]"; } > "$tmp/releases.json"
  found=$(list_releases "$tmp/releases.json" "$2" "$1") && [ "$found" = "-" ]
}

sha256() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$1" | cut -d' ' -f1
  elif command -v shasum >/dev/null 2>&1; then
    shasum -a 256 "$1" | cut -d' ' -f1
  else
    fail "sha256sum or shasum is required to verify the download"
  fi
}

# Run the staged binary once. A download that checksums correctly can still not run here
# (wrong architecture, missing GTK/WebKit libraries), and finding that out before the swap
# keeps the working install. $1 is the executable, $2 the label for the message.
verify_runs() {
  if ! out=$("$1" --version 2>&1); then
    echo "$out" >&2
    fail "the new $2 does not run on this machine, so the existing install was left alone.
On Linux the desktop build needs GTK4 and WebKitGTK 6.0; see the README, or install the
MCP-only build with ROLECALL_VARIANT=nogui."
  fi
}

# Put $1 (a verified, staged directory) at $2 and keep the old $2 as $2.previous until the
# new one is in place. Both paths must be on one filesystem, so each step is a rename.
# A leftover $2.previous means an earlier run died mid-swap; recover_swap puts it back.
swap_into_place() {
  new="$1"
  dest="$2"
  rm -rf "$dest.previous"
  if [ -e "$dest" ]; then
    mv "$dest" "$dest.previous" || fail "could not move the existing install aside; it was left in place"
  fi
  swapping="$dest"
  if ! mv "$new" "$dest"; then
    [ ! -e "$dest.previous" ] || mv "$dest.previous" "$dest"
    swapping=
    fail "could not move the new install into place; the previous install was restored"
  fi
  swapping=
}

# If a previous run was killed between the two renames, $1 is missing and $1.previous is the
# last working install. Restore it so this run (or a failed one) starts from a working state.
recover_swap() {
  if [ ! -e "$1" ] && [ -e "$1.previous" ]; then
    mv "$1.previous" "$1" && echo "Restored the previous install at $1 (an earlier install was interrupted)."
  fi
  rm -rf "$1.new"
}

# An update replaces the whole program folder. If the Owner keeps a Workspace in $1, stop
# before anything there is moved or removed.
refuse_user_data() {
  [ -d "$1" ] || return 0
  found=$(find "$1" \( -name rolecall.sqlite -o -name workspace.json \) | head -n 1)
  [ -z "$found" ] || fail "your Rolecall data is inside the program folder, which an update deletes:
  ${found%/*}
Nothing was changed. Move that folder somewhere else, such as your home folder, then run this again."
}

# Point link $2 at $1 without a moment when $2 is missing (ln -sf unlinks, then creates).
link_atomically() {
  ln -s "$1" "$2.new.$$" && mv -f "$2.new.$$" "$2"
}

# Exit and signal handler: remove the temp dir and any half-staged copy, and if we are between
# the two renames put the previous install back.
cleanup() {
  if [ -n "${swapping:-}" ] && [ ! -e "$swapping" ] && [ -e "$swapping.previous" ]; then
    mv "$swapping.previous" "$swapping" 2>/dev/null || true
  fi
  [ -z "${staged:-}" ] || rm -rf "$staged"
  [ -z "${tmp:-}" ] || rm -rf "$tmp"
}

install_linux_desktop_assets() {
  prefix="$1"
  home_dir="$2"
  exec_path="$3"

  desktop_src="$home_dir/${app_id}.desktop"
  icon_src="$home_dir/${app_id}.svg"
  apps_dir="$prefix/share/applications"
  icons_root="$prefix/share/icons/hicolor"
  icons_dir="$icons_root/scalable/apps"

  if [ -f "$desktop_src" ]; then
    mkdir -p "$apps_dir"
    # Quote Exec per the FreeDesktop Desktop Entry Spec only when the path has spaces or
    # reserved characters, and point directly at $PREFIX/bin/rolecall so Wayland/systemd
    # launchers work even when ~/.local/bin is not in their default PATH.
    case "$exec_path" in
      *[[:space:]\"\'\\\$]*)
        escaped=$(printf '%s' "$exec_path" | sed 's/["\\$`]/\\&/g')
        exec_value="\"$escaped\""
        ;;
      *)
        exec_value="$exec_path"
        ;;
    esac
    awk -v val="$exec_value" '/^Exec=/ { print "Exec=" val; next } { print }' \
      "$desktop_src" > "$apps_dir/${app_id}.desktop"
    chmod 644 "$apps_dir/${app_id}.desktop"
    installed_entry=1
    if command -v update-desktop-database >/dev/null 2>&1; then
      update-desktop-database "$apps_dir" >/dev/null 2>&1 || true
    fi
  fi

  if [ -f "$icon_src" ]; then
    mkdir -p "$icons_dir"
    cp "$icon_src" "$icons_dir/${app_id}.svg"
    chmod 644 "$icons_dir/${app_id}.svg"
    if command -v gtk-update-icon-cache >/dev/null 2>&1; then
      gtk-update-icon-cache -q -t -f "$icons_root" >/dev/null 2>&1 || true
    fi
  fi
}

# The desktop launcher assets are installer-owned files that live outside the install
# directory. A nogui release carries none, so after a desktop-to-nogui switch the old entry
# would still be in the menu and fail, because nogui has no window. Remove the entry and icon
# the previous desktop release installed, but only if they are still what it installed; a
# file the Owner edited stays, with a note. $1 is the prefix, $2 the previous install
# directory (still on disk), which holds the entry and icon that release shipped.
retire_linux_desktop_assets() {
  prefix="$1"
  old_home="$2"

  entry="$prefix/share/applications/${app_id}.desktop"
  old_entry="$old_home/${app_id}.desktop"
  if [ -f "$entry" ] && [ -f "$old_entry" ]; then
    # The installer rewrites the Exec line, so compare everything else.
    if [ "$(grep -v '^Exec=' "$entry")" = "$(grep -v '^Exec=' "$old_entry")" ]; then
      rm -f "$entry"
      retired_entry=1
      if command -v update-desktop-database >/dev/null 2>&1; then
        update-desktop-database "$prefix/share/applications" >/dev/null 2>&1 || true
      fi
    else
      echo "Left $entry in place because it was edited. This variant has no desktop window, so it will not launch; delete it or point it at 'rolecall --browser'."
    fi
  fi

  icon="$prefix/share/icons/hicolor/scalable/apps/${app_id}.svg"
  old_icon="$old_home/${app_id}.svg"
  if [ -f "$icon" ] && [ -f "$old_icon" ] && cmp -s "$icon" "$old_icon"; then
    rm -f "$icon"
    if command -v gtk-update-icon-cache >/dev/null 2>&1; then
      gtk-update-icon-cache -q -t -f "$prefix/share/icons/hicolor" >/dev/null 2>&1 || true
    fi
  fi
}

# Tell the user about PATH and the next commands once an install is done.
# $1 is the absolute bin dir, $2 the one as configured.
finish_install() {
  case ":$PATH:" in
    *":$1:"* | *":$2:"*) ;;
    *) echo "Add $1 to your PATH to run rolecall from anywhere." ;;
  esac

  # An update keeps the Workspace; a first install says the next commands.
  if [ ! -f "$HOME/.config/rolecall/config.toml" ]; then
    echo
    echo "Next:"
    if [ "$variant" = "nogui" ]; then
      echo "  rolecall mcp        # start the MCP server from your AI client"
      echo "  rolecall --browser  # open the desktop app in your browser"
    else
      echo "  rolecall            # opens the desktop app and creates ~/.rolecall/workspace on first run (also in your application launcher)"
    fi
  fi
}

# checksums.txt comes from the same release as the archive, so matching it proves the download
# is intact but not who built it. The release also publishes a keyless cosign signature for
# checksums.txt, made by this repository's release workflow. Check it when cosign is installed,
# refuse the install if it does not verify, and say plainly which level of check happened.
# $1 is the copy from fetch_cosign, if there is one.
verify_signature() {
  cosign="${1:-cosign}"
  if ! command -v "$cosign" >/dev/null 2>&1; then
    echo "cosign is not installed, so only the SHA-256 checksum from the release was checked."
    echo "  That shows the download is intact, not that this project's release workflow built it."
    echo "  Install cosign to verify the signature, or check an archive with: gh attestation verify FILE --repo $repo"
    return 1
  fi
  if ! download "$base/checksums.txt.sigstore.json" "$tmp/checksums.txt.sigstore.json" 2>/dev/null; then
    echo "Could not download the signature, checksums.txt.sigstore.json. Check your internet connection."
    echo "  Releases before v0.8.0 have none, and a mirror may omit it."
    echo "  Only the SHA-256 checksum from the release was checked, so the signature was NOT verified."
    return 1
  fi
  # A known version must be signed as that version. A mirror's "latest" can be any release.
  if [ "$version" = latest ]; then
    set -- --certificate-identity-regexp '^https://github\.com/'"$repo"'/\.github/workflows/release\.yml@refs/tags/v'
  else
    set -- --certificate-identity "https://github.com/$repo/.github/workflows/release.yml@refs/tags/$version"
  fi
  if ! sigout=$(
    # Cosign gets Sigstore's keys from the internet, and keeps them in the home folder. The fetched
    # copy keeps them in $tmp, and ignores settings, such as another set of keys, meant for another copy.
    if [ "$cosign" != cosign ]; then
      export HOME="$tmp"
      unset $(export -p | sed -n 's/^export \([A-Z0-9_]*\)=.*/\1/p' | grep -e '^COSIGN_' -e '^SIGSTORE_' -e '^TUF_')
    fi
    "$cosign" verify-blob "$tmp/checksums.txt" \
      --bundle "$tmp/checksums.txt.sigstore.json" "$@" \
      --certificate-oidc-issuer https://token.actions.githubusercontent.com 2>&1
  ); then
    echo "$sigout" >&2
    fail "the signature on checksums.txt did not verify; nothing was installed.
If Cosign could not connect, check your internet connection and run this again."
  fi
  echo "Verified the release signature on checksums.txt with cosign."
}

# Install Rolecall.app from the Universal .dmg and link rolecall onto the PATH.
# Sets app_path (the installed bundle) for the caller's summary.
install_macos_app() {
  dmg="$1"
  bin_dir="$2"
  command -v hdiutil >/dev/null 2>&1 || fail "hdiutil is required to open the .dmg"

  app_dir="${ROLECALL_APP_DIR:-}"
  if [ -z "$app_dir" ]; then
    if [ -d /Applications ] && [ -w /Applications ]; then
      app_dir=/Applications
    else
      app_dir="$HOME/Applications"
    fi
  fi
  app_path="$app_dir/Rolecall.app"

  mount="$tmp/mount"
  mkdir "$mount"
  hdiutil attach -quiet -nobrowse -readonly -mountpoint "$mount" "$dmg" ||
    fail "could not open $dmg"
  # Detach on every exit path after this point; cleanup still removes $tmp and any staged copy.
  trap 'hdiutil detach -quiet "$mount" >/dev/null 2>&1 || true; cleanup' EXIT
  [ -x "$mount/Rolecall.app/Contents/MacOS/rolecall" ] || fail "the .dmg does not contain Rolecall.app"

  # Replace a previous install, but never delete a directory that is not a Rolecall app.
  if [ -e "$app_path" ] && [ ! -x "$app_path/Contents/MacOS/rolecall" ]; then
    fail "$app_path exists and is not a Rolecall app; remove it or set ROLECALL_APP_DIR"
  fi
  mkdir -p "$app_dir" "$bin_dir"
  # Stage beside the destination so the final step is a rename, and prove the new app runs
  # before the old one is touched.
  for dir in "$app_path" "$app_path.previous" "$app_path.new"; do
    refuse_user_data "$dir"
  done
  recover_swap "$app_path"
  staged="$app_path.new"
  cp -R "$mount/Rolecall.app" "$staged"
  hdiutil detach -quiet "$mount" >/dev/null 2>&1 || true
  [ -d "$staged/Contents/Resources/plugin" ] || fail "the .dmg's Rolecall.app has no bundled Plugin; the existing install was left alone"
  verify_runs "$staged/Contents/MacOS/rolecall" "Rolecall.app"
  swap_into_place "$staged" "$app_path"
  staged=
  # Installed from a download the script verified, so skip the first-launch Gatekeeper prompt.
  if command -v xattr >/dev/null 2>&1; then
    xattr -dr com.apple.quarantine "$app_path" >/dev/null 2>&1 || true
  fi
  rm -rf "$app_path.previous"

  app_abs=$(CDPATH= cd -- "$app_path" && pwd)
  app_path="$app_abs"
  bin_abs=$(CDPATH= cd -- "$bin_dir" && pwd)
  link_atomically "$app_path/Contents/MacOS/rolecall" "$bin_abs/rolecall"
}

# Read only the distribution ID and numeric version. ID_LIKE does not make a
# derivative a supported package target.
supports_linux_deb() {
  cat /etc/os-release | awk -F= '
    $1 == "ID" { gsub(/"/, "", $2); id = $2 }
    $1 == "VERSION_ID" { gsub(/"/, "", $2); version = $2 }
    END {
      split(version, part, ".")
      exit !((id == "ubuntu" && version ~ /^[0-9]+\.[0-9]+$/ &&
              (part[1] > 24 || (part[1] == 24 && part[2] >= 4))) ||
             (id == "debian" && version == "13"))
    }'
}

supports_linux_arch() {
  cat /etc/os-release | awk -F= '
    $1 == "ID" { gsub(/"/, "", $2); id = $2 }
    END { exit !(id == "arch" || id == "archarm") }'
}

no_linux_desktop_package() {
  fail "the desktop window has no package for this Linux system and release yet.
To install the build without a window, set ROLECALL_VARIANT=nogui and run this script again.
To stay on 0.x, keep your current install or set ROLECALL_VERSION to a 0.x release tag."
}

# Ubuntu 24.04 has no Cosign package. Fetch one version for this run only, as the Owner; cleanup
# deletes it. Of Cosign's release files, the Alpine package is the smallest that tar alone can unpack.
# Nothing may run before its checksum is right. CONTRIBUTING.md says how to change the version.
fetch_cosign() {
  cosign_version=3.1.7
  case "$arch" in
    amd64)
      cosign_file="cosign_${cosign_version}_x86_64.apk"
      cosign_sum=d4c94d42d15f94d8bcc889c787a5c4c13e378d784100d74f429cd2a4305995be
      cosign_size="64 MB"
      ;;
    arm64)
      cosign_file="cosign_${cosign_version}_aarch64.apk"
      cosign_sum=ac18fd9aa100ee29a8196607bd59299f84bb8e1661f5296b9be2c87baea9c3e0
      cosign_size="58 MB"
      ;;
  esac
  [ "$(id -u)" != 0 ] || fail "Cosign is not installed, and this command does not download and run it as administrator.
Nothing was installed. Run this command as yourself, without sudo. It asks for your password when it needs it."
  trap 'exit 129' HUP # closing the terminal must not leave it behind
  echo "Cosign is not installed. It checks that this project made the download, so this command"
  echo "  downloads Cosign v$cosign_version (about $cosign_size) from its GitHub release, uses it once and deletes it."
  download "https://github.com/sigstore/cosign/releases/download/v$cosign_version/$cosign_file" "$tmp/$cosign_file" ||
    fail "could not download Cosign, so nothing was installed.
Check your internet connection, and that ${tmp%/*} has 400 MB of free space. Then run this again."
  [ "$(sha256 "$tmp/$cosign_file")" = "$cosign_sum" ] ||
    fail "the downloaded Cosign is not the file this script expects, so it did not run and nothing was installed. Run this again."
  tar --warning=no-unknown-keyword -xzf "$tmp/$cosign_file" -C "$tmp" "usr/bin/cosign-linux-$arch" ||
    fail "could not unpack Cosign, so nothing was installed.
Check that ${tmp%/*} has 400 MB of free space. Then run this again."
  rm -f "$tmp/$cosign_file"
  fetched_cosign="$tmp/usr/bin/cosign-linux-$arch"
  if ! out=$("$fetched_cosign" version 2>&1); then
    echo "$out" >&2
    fail "Cosign cannot run from ${tmp%/*}, so nothing was installed. That folder may not allow programs.
Run this first, then run this command again in the same terminal:
  export TMPDIR=\"\$HOME\""
  fi
}

verify_linux_package() {
  expected=$(awk -v f="$archive" '$2 == f { print $1 }' "$tmp/checksums.txt")
  [ -n "$expected" ] || no_linux_desktop_package
  fetched_cosign=
  command -v cosign >/dev/null 2>&1 || fetch_cosign
  echo "Downloading $archive ($version)..."
  download "$base/$archive" "$tmp/$archive" || fail "could not download $base/$archive"
  [ "$(sha256 "$tmp/$archive")" = "$expected" ] || fail "checksum mismatch for $archive"
  verify_signature "$fetched_cosign" || fail "installing a system package requires cosign and a verified release signature"
}

# In curl | sh, stdin is the script. Give the package manager the terminal
# for its prompts when there is one.
run_with_sudo() {
  if ( : </dev/tty ) 2>/dev/null; then
    sudo "$@" </dev/tty
  else
    sudo "$@"
  fi
}

warn_legacy_linux_install() {
  legacy_entry="${XDG_DATA_HOME:-$HOME/.local/share}/applications/$app_id.desktop"
  if [ -f "$legacy_entry" ]; then
    echo "The older launcher at $legacy_entry may hide /usr/share/applications/$app_id.desktop."
    echo "Use /usr/bin/rolecall, or move the older launcher out of that applications folder to keep a backup."
  fi
  legacy_bin=$(command -v rolecall || true)
  if [ -n "$legacy_bin" ] && [ "$legacy_bin" != /usr/bin/rolecall ]; then
    echo "Your PATH resolves rolecall to $legacy_bin. Use /usr/bin/rolecall and update your AI client to that path."
  fi
  if [ "$legacy_bin" != "$HOME/.local/bin/rolecall" ] &&
      { [ -x "$HOME/.local/bin/rolecall" ] || [ -L "$HOME/.local/bin/rolecall" ]; }; then
    echo "The older command at $HOME/.local/bin/rolecall can take precedence on PATH. Use /usr/bin/rolecall in your terminal and AI client."
  fi
}

# A system package is in place, from a first install or an update. What must follow both goes here.
after_linux_package() {
  warn_legacy_linux_install
}

# Install the system package of this kind, or update the one that is here.
install_linux_package() {
  # Each package manager spells a preview so that it is older than its finished version.
  case "$kind" in
    deb)
      archive="rolecall_linux_${arch}.deb"
      wanted=$(printf '%s' "${version#v}" | sed 's/-/~/')
      ;;
    arch)
      archive="rolecall_linux_${arch}.pkg.tar.zst"
      wanted=$(printf '%s' "${version#v}" | sed 's/-//')
      ;;
  esac
  target=
  read_installed
  if [ "$health" != none ]; then
    update_linux_package
    return
  fi
  [ -z "${ROLECALL_UPDATE:-}" ] || fail "no Rolecall system package is installed here, so there is nothing to update"

  verify_linux_package
  read_download
  echo "Installing the Rolecall system package. sudo may ask for your administrator password."
  case "$kind" in
    deb) install_with_sudo apt-get install "$tmp/$archive" ;;
    arch) install_with_sudo pacman -U --needed "$tmp/$archive" ;;
  esac
  echo "Installed Rolecall. Run /usr/bin/rolecall to open it."
  after_linux_package
}

# Set target, the full version of the verified package, which must be the release that was asked for.
read_download() {
  case "$kind" in
    deb) target=$(dpkg-deb --show --showformat='${Package} ${Version}' "$tmp/$archive") || target= ;;
    arch) target=$(pacman -Qp "$tmp/$archive") || target= ;;
  esac
  case "$target" in
    "rolecall "?*) target="${target#rolecall }" ;;
    *) fail "the download is not a Rolecall package" ;;
  esac
  # Only the package says which version the "latest" of a mirror is.
  if [ "$version" = latest ]; then
    wanted="${target%-*}"
    version="v$wanted"
  fi
  [ "${target%-*}" = "$wanted" ] || fail "the download is not Rolecall ${version#v}"
}

# Run the package manager through sudo. Return only if that version is now installed and works:
# pacman also succeeds when it is told to skip the package.
install_with_sudo() {
  status=0
  run_with_sudo "$@" || status=$?
  [ "$status" != 93 ] || fail "nothing was installed" # update_step_script said why
  outcome="Now:"
  read_installed
  if [ "$status" != 0 ] || [ "$health" != good ] || [ "$have" != "$target" ]; then
    fail "the install was cancelled or did not finish. Your Workspace was not touched.
If apt or pacman asked for something, do that. If another program is installing software, wait for
it to finish. Check that the disk has free space. If a system package is missing or too old, update
your whole system. Then run this command again. If that fails, see
$upgrade_guide"
  fi
}

# What an update must ask both as the Owner, before it downloads, and as root, just before it
# installs. It is text, so that one sudo call can check and install: see update_step.
update_step_script() {
  cat <<'STEP'
set -u
action=$1 kind=$2

stop() {
  echo "rolecall install: $*" >&2
  exit 93
}

# The package manager's own record, as "STATE VERSION", or nothing.
record() {
  case "$kind" in
    deb) dpkg-query -W -f='${db:Status-Status} ${Version}' rolecall 2>/dev/null ;;
    arch) pacman -Q rolecall 2>/dev/null | sed 's/^rolecall /installed /' ;;
  esac
}

# The process numbers of Rolecall from a system package. Only root sees those of other people.
running() {
  find /proc -maxdepth 2 -name exe \( -lname '/opt/rolecall/*' -o -lname '/usr/lib/rolecall/*' \) 2>/dev/null |
    sed 's|^/proc/\([0-9]*\)/exe$|\1|' | tr '\n' ' '
}

case "$action" in
  record) record ;;
  running) running ;;
  install)
    expected=$3 package=$4 sum=$5
    # Only root can change this copy, so what is checked here is what gets installed.
    unset TMPDIR
    copy=$(mktemp -d) || exit 1
    trap 'rm -rf "$copy"' EXIT
    trap 'exit 1' HUP INT TERM
    cp "$package" "$copy/" || exit 1
    package="$copy/${package##*/}"
    [ "$(sha256sum "$package" | cut -d' ' -f1)" = "$sum" ] || stop "the download changed after it was checked"
    [ "$(record)" = "$expected" ] || stop "the installed Rolecall changed while this command was running. Run it again"
    open=$(running)
    [ -z "$open" ] || stop "Rolecall or an AI client that uses it is still open, maybe for another person (process ${open% }).
Close it, then run this command again."
    case "$kind" in
      deb) apt-get install --reinstall "$package" ;; # without it, apt skips a damaged copy of this version
      arch) pacman -U "$package" ;;
    esac
    ;;
esac
STEP
}

update_step() {
  sh -c "$(update_step_script)" rolecall-update "$@"
}

# Read what is installed now. recorded is the package manager's record, have its version, and
# health is "good", "damaged" or "none".
read_installed() {
  recorded=$(update_step record "$kind") || recorded=
  have="${recorded#* }"
  case "$recorded" in
    "" | not-installed* | config-files*) health=none ;;
    installed*) if package_is_whole; then health=good; else health=damaged; fi ;;
    *) health=damaged ;;
  esac
}

# The record alone proves nothing: pacman writes it even when the disk fills up partway. Every file
# of the program must match the package, and the program must run and give the package's version.
# A check that cannot answer counts as a failure.
package_is_whole() {
  case "$kind" in
    deb)
      program=/opt/rolecall
      dpkg-query --control-show rolecall md5sums 2>/dev/null | grep -q '/resources/app/main\.js$' || return 1
      report=$(LC_ALL=C dpkg --verify rolecall 2>&1) || [ -n "$report" ] || return 1
      ;;
    arch)
      program=/usr/lib/rolecall
      report=$(LC_ALL=C pacman -Qkk rolecall 2>&1) || true
      case "$report" in *" total files, "*) ;; *) return 1 ;; esac
      ;;
  esac
  ! printf '%s\n' "$report" | grep -q -e '^dpkg' -e '^error:' -e " $program/" -e "$app_id" || return 1
  # dpkg does not look at permissions, and a list that was cut short can leave this program out.
  [ -s "$program/rolecall-desktop" ] && [ -x "$program/rolecall-desktop" ] || return 1
  says=$(/usr/bin/rolecall --version 2>/dev/null) || return 1
  # A preview is 1.0.0-preview.1 to the program, 1.0.0~preview.1 to dpkg and 1.0.0preview.1 to pacman.
  [ "$(printf '%s' "$says" | tr -d '~-')" = "rolecall v$(printf '%s' "${have%-*}" | tr -d '~-')" ]
}

# The last line of a failure: what is installed now, whoever put it there.
say_installed() {
  read_installed
  case "$health" in
    good) echo "$outcome Rolecall $have is installed." ;;
    damaged) echo "$outcome Rolecall $have is installed, but some of its files are missing or changed, so it may not open." ;;
    none) echo "$outcome No Rolecall system package is installed." ;;
  esac
}

# Stop unless the installed version is at most $1. An error is not an answer.
refuse_older() {
  answer=0
  case "$kind" in
    deb) dpkg --compare-versions "$have" le "$1" || answer=$? ;;
    arch) answer=$(vercmp "$have" "$1") || answer=error ;;
  esac
  case "$answer" in
    0 | -1) ;;
    1) fail "the installed Rolecall is newer than $1" ;;
    *) fail "could not compare Rolecall $have with $1" ;;
  esac
}

# Download the package for an update, once.
download_update() {
  [ -z "$target" ] || return 0
  download "$base/checksums.txt" "$tmp/checksums.txt" || fail "could not download checksums.txt. Check your internet connection"
  awk -v f="$archive" '$2 == f { found=1 } END { exit !found }' "$tmp/checksums.txt" ||
    fail "Rolecall ${version#v} has no package for this computer"
  verify_linux_package
  read_download
}

# Update an installed system package, or install the same version again if it is damaged. It never
# changes the kind of install or goes back to an older version, and stops at anything else.
update_linux_package() {
  outcome="This command changed nothing."
  if [ "$kind" = arch ] && LC_ALL=C pacman -Dk 2>&1 | grep -qF "'rolecall-$have'"; then
    fail "pacman's record of Rolecall $have is unfinished, so an install was cut off. To repair it, see
$upgrade_guide"
  fi
  [ "$version" != latest ] || download_update
  if [ "${have%-*}" = "$wanted" ] && [ "$health" = good ]; then
    echo "Rolecall ${version#v} is already installed, so this command did not install it again."
    after_linux_package
    return
  fi
  refuse_older "$wanted"
  [ "${have%-*}" != "$wanted" ] ||
    echo "Some files of Rolecall $have are missing or changed, so this command installs it again."
  recorded_before="$recorded"
  open=$(update_step running "$kind")
  [ -z "$open" ] || fail "Rolecall or an AI client that uses it is still open (process ${open% }).
Close it, then run this command again."
  command -v sudo >/dev/null 2>&1 || fail "sudo is required to update a system package"

  download_update
  refuse_older "$target"

  echo "Updating Rolecall from $have to ${version#v}. sudo may ask for your administrator password."
  install_with_sudo sh -c "$(update_step_script)" rolecall-update install "$kind" "$recorded_before" "$tmp/$archive" "$expected"
  echo "Updated Rolecall to ${version#v}. Open it, then your AI client."
  after_linux_package
}

main() {
  case "$(uname -s)" in
    Linux) os=linux ;;
    Darwin) os=darwin ;;
    *) fail "unsupported OS $(uname -s); see the README for other install options" ;;
  esac
  case "$(uname -m)" in
    x86_64 | amd64) arch=amd64 ;;
    aarch64 | arm64) arch=arm64 ;;
    *) arch= ;;
  esac

  variant="${ROLECALL_VARIANT:-}"
  case "$variant" in
    "" | desktop)
      if [ "$os" = "darwin" ]; then
        archive="rolecall_macos_universal.dmg"
      else
        archive="rolecall_${os}_${arch}.tar.gz"
      fi
      ;;
    nogui)
      archive="rolecall_nogui_${os}_${arch}.tar.gz"
      ;;
    *)
      fail "unsupported ROLECALL_VARIANT '$variant' (expected empty, desktop, or nogui)"
      ;;
  esac

  kind="${ROLECALL_UPDATE:-}"
  case "$kind" in
    "") ;;
    deb | arch) [ "$os" = linux ] && [ -n "$arch" ] || fail "no Rolecall system package runs on $(uname -s) $(uname -m)" ;;
    *) fail "unsupported ROLECALL_UPDATE '$kind' (expected empty, deb or arch)" ;;
  esac

  tmp=$(mktemp -d)
  staged=
  swapping=
  # A signal exits through the EXIT trap, so cleanup runs once and the script stops.
  trap cleanup EXIT
  trap 'exit 130' INT
  trap 'exit 143' TERM

  version="${ROLECALL_VERSION:-latest}"
  if [ -n "${ROLECALL_BASE_URL:-}" ]; then
    base="$ROLECALL_BASE_URL"
  else
    if [ "$version" = latest ] && [ "$os" = darwin ]; then
      find_mac_release "$archive"
    elif [ "$version" = latest ]; then
      # Resolve the tag through the API: the releases/latest/download redirect can
      # stay cached on the previous release for a while after a new one ships.
      download "https://api.github.com/repos/$repo/releases/latest" "$tmp/latest.json" ||
        fail "could not look up the latest release"
      version=$(sed -n 's/.*"tag_name": *"\([^"]*\)".*/\1/p' "$tmp/latest.json" | head -n 1)
      [ -n "$version" ] || fail "could not read the latest release tag"
    fi
    base="https://github.com/$repo/releases/download/$version"
  fi

  if [ -n "$kind" ]; then
    install_linux_package
    return
  fi

  if [ "$os" = linux ] && [ "$variant" != nogui ]; then
    case "$version" in
      v0.*) ;;
      latest)
        # An unversioned mirror may still contain only 0.x tarballs.
        download "$base/checksums.txt" "$tmp/checksums.txt" || fail "could not download checksums.txt"
        if awk '$2 ~ /^rolecall_linux_(amd64|arm64)\.(deb|pkg\.tar\.zst)$/ { found=1 } END { exit !found }' "$tmp/checksums.txt"; then
          if [ -n "$arch" ] && supports_linux_deb &&
              awk -v f="rolecall_linux_${arch}.deb" '$2 == f { found=1 } END { exit !found }' "$tmp/checksums.txt"; then
            archive="rolecall_linux_${arch}.deb"
          elif [ -n "$arch" ] && supports_linux_arch && awk -v f="rolecall_linux_${arch}.pkg.tar.zst" '$2 == f { found=1 } END { exit !found }' "$tmp/checksums.txt"; then
            archive="rolecall_linux_${arch}.pkg.tar.zst"
          else
            no_linux_desktop_package
          fi
        fi
        ;;
      *)
        if [ -n "$arch" ] && supports_linux_deb; then
          archive="rolecall_linux_${arch}.deb"
        elif [ -n "$arch" ] && supports_linux_arch; then
          archive="rolecall_linux_${arch}.pkg.tar.zst"
        else
          no_linux_desktop_package
        fi
        download "$base/checksums.txt" "$tmp/checksums.txt" || fail "could not download checksums.txt"
        ;;
    esac
  fi
  [ -n "$arch" ] || fail "unsupported architecture $(uname -m)"
  case "$archive" in
    *.deb) kind=deb ;;
    *.pkg.tar.zst) kind=arch ;;
  esac
  if [ -n "$kind" ]; then
    install_linux_package
    return
  fi

  prefix="${ROLECALL_PREFIX:-$HOME/.local}"
  home_dir="$prefix/share/rolecall"
  bin_dir="$prefix/bin"

  echo "Downloading $archive ($version)..."
  if ! download "$base/$archive" "$tmp/$archive"; then
    if [ "$os" = darwin ] && [ -z "${ROLECALL_BASE_URL:-}" ] && lacks_file "$version" "$archive"; then
      fail "$version has no Mac download named $archive; nothing was changed.
Run this again without ROLECALL_VERSION to install the newest release that has one."
    fi
    fail "could not download $base/$archive"
  fi
  download "$base/checksums.txt" "$tmp/checksums.txt" || fail "could not download checksums.txt"

  verify_signature || true

  expected=$(awk -v f="$archive" '$2 == f { print $1 }' "$tmp/checksums.txt")
  [ -n "$expected" ] || fail "$archive is not listed in checksums.txt"
  [ "$(sha256 "$tmp/$archive")" = "$expected" ] || fail "checksum mismatch for $archive"

  if [ "$os" = "darwin" ] && [ "$archive" = "rolecall_macos_universal.dmg" ]; then
    install_macos_app "$tmp/$archive" "$bin_dir"
    echo "Installed Rolecall.app to $app_path"
    echo "Linked $bin_abs/rolecall to the app (Plugin: $app_path/Contents/Resources/plugin)"
    finish_install "$bin_abs" "$bin_dir"
    return
  fi

  mkdir "$tmp/extract"
  tar -xzf "$tmp/$archive" -C "$tmp/extract"
  [ -f "$tmp/extract/rolecall" ] || fail "archive does not contain the rolecall executable"
  [ -d "$tmp/extract/plugin" ] || fail "archive does not contain the bundled plugin"

  # Replace a previous install, but never delete a directory rolecall did not create.
  mkdir -p "$prefix/share" "$bin_dir"
  for dir in "$home_dir" "$home_dir.previous" "$home_dir.new"; do
    refuse_user_data "$dir"
  done
  recover_swap "$home_dir"
  if [ -e "$home_dir" ] && [ ! -f "$home_dir/rolecall" ]; then
    fail "$home_dir exists and is not a rolecall install; remove it or set ROLECALL_PREFIX"
  fi
  # Stage on the destination filesystem so the swap is a rename, and prove the new binary
  # runs before the old install is touched.
  staged="$home_dir.new"
  mv "$tmp/extract" "$staged" || fail "could not stage the new install under $prefix/share"
  chmod 755 "$staged/rolecall"
  verify_runs "$staged/rolecall" "rolecall"
  swap_into_place "$staged" "$home_dir"
  staged=

  home_abs=$(CDPATH= cd -- "$home_dir" && pwd)
  bin_abs=$(CDPATH= cd -- "$bin_dir" && pwd)
  link_atomically "$home_abs/rolecall" "$bin_abs/rolecall"

  # Report only what this run did: an entry left by an earlier install does not count.
  installed_entry=0
  retired_entry=0
  if [ "$os" = "linux" ]; then
    if [ -f "$home_abs/${app_id}.desktop" ] || [ -f "$home_abs/${app_id}.svg" ]; then
      install_linux_desktop_assets "$prefix" "$home_abs" "$bin_abs/rolecall"
    else
      retire_linux_desktop_assets "$prefix" "$home_dir.previous"
    fi
  fi
  rm -rf "$home_dir.previous"

  echo "Installed rolecall to $bin_abs/rolecall (Plugin: $home_abs/plugin)"
  if [ "$installed_entry" -eq 1 ]; then
    echo "Installed desktop entry to $prefix/share/applications/${app_id}.desktop"
  fi
  if [ "$retired_entry" -eq 1 ]; then
    echo "Removed the desktop entry the previous desktop install added: this variant has no desktop window. Install without ROLECALL_VARIANT to get it back."
  fi
  finish_install "$bin_abs" "$bin_dir"
}

# In curl | sh, a download that stops early still runs what arrived. Without its last byte, which is
# this brace, nothing here runs. So no line may follow it, not even an empty one.
{ main "$@"; }