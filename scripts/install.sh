#!/bin/sh
# Install rolecall and its bundled Plugin from a GitHub release; no Go required.
#
#   curl -fsSL https://raw.githubusercontent.com/lukebrown14-code/rolecall/main/scripts/install.sh | sh
#
# Environment:
#   ROLECALL_VERSION  release tag to install, such as v0.8.0 (default: latest)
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
# Upgrades never leave you without a working install. The new release is put in a folder of its own
# beside the old one, its binary must run (`rolecall --version`) and its Plugin must be present, and
# only then are the two renamed into place; the old one is deleted last. If the script is killed
# mid-swap, running it again restores the previous install first. Workspace data is never touched:
# if a Workspace is inside the program folder, the script stops before changing anything.
#
# On Linux, once the system package works, the program files that a 0.x script put under $PREFIX
# are removed and named. Only files that are as that release had them go (internal/oldinstall).
# The build without a window stops instead, if an update would replace a file you added or changed,
# and then deletes only the files it knows, one by one. Anything else stays and is named.
# Only an install of a 0.x release, or one on macOS, deletes the previous program folder as a whole
# (drop_previous).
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

# Copy the new release $1 into a new folder beside $2, so that a rename puts it in place. Nothing
# else has used that name, so what is in it later and not in $1 is somebody's. Sets staged to it.
stage() {
  for left in "$2".install.??????; do
    [ ! -d "$left" ] || echo "Kept: $left. An install that was stopped may have left it. If nothing in it is yours, you can delete it."
  done
  source=$1
  staged=$(mktemp -d "$2.install.XXXXXX") || { staged=; fail "could not stage the new install beside $2"; }
  # Neither way writes over a file that somebody saved there meanwhile.
  if [ "$os" = linux ]; then
    tar -C "$source" -cf "$tmp/staged.tar" . && tar -C "$staged" -xokf "$tmp/staged.tar"
  else
    cp -Rn "$source/." "$staged/" && diff -r "$source" "$staged" >/dev/null
  fi || fail "could not stage the new install beside $2"
  chmod +rx "$staged" # as open as any new folder, which mktemp's is not
}

# Take away what stage put in $staged, and only that: a file goes if it holds what its source holds,
# or the first part of it, as after a copy that was cut short. An edit that leaves exactly such a first
# part cannot be told from that, and goes.
discard_staged() {
  [ -d "$staged" ] || return 0
  find "$staged" -type f | while IFS= read -r file; do
    from="$source/${file#"$staged"/}"
    if [ -f "$from" ] && head -c "$(($(wc -c <"$file")))" "$from" | cmp -s - "$file"; then
      rm -f "$file"
    fi
  done
  find "$staged" -depth -type d -exec rmdir {} + 2>/dev/null || true
  [ ! -d "$staged" ] || echo "Kept: $staged. Something in it was saved or changed while this ran."
}

# Rename $1 to exactly $2. Plain mv puts $1 inside a folder that has appeared there.
rename_to() {
  if [ "$os" = linux ]; then
    mv -T "$1" "$2"
  else
    [ ! -e "$2" ] && [ ! -L "$2" ] && mv "$1" "$2"
  fi
}

# Put $1 (a verified, staged directory) at $2 and keep the old $2 as $2.previous. Both paths must be on
# one filesystem, so each step is a rename. If this stops in the middle, cleanup calls undo_swap.
swap_into_place() {
  if [ -e "$2.previous" ] || [ -L "$2.previous" ]; then
    fail "$2.previous is in the way. Move it somewhere else, then run this again."
  fi
  swapping="$2"
  if [ -e "$2" ] && ! rename_to "$2" "$2.previous"; then
    swapping=
    fail "could not move the existing install aside; it was left in place"
  fi
  rename_to "$1" "$2" || fail "could not move the new install into place"
  swapping=
}

# While $staged is still there, the new install is not in place. Put the previous one back, and keep
# what appeared where it belongs.
undo_swap() {
  [ -d "$staged" ] && [ -d "$swapping.previous" ] || return 0
  if [ -e "$swapping" ] || [ -L "$swapping" ]; then
    saved=$(mktemp -d "$swapping.saved.XXXXXX") && mv "$swapping" "$saved/" || return 1
    echo "Kept: $saved/${swapping##*/}. It appeared while this ran."
  fi
  rename_to "$swapping.previous" "$swapping" && echo "The previous install was restored."
}

# If a previous run was killed between the two renames, $1 is missing and $1.previous is the
# last working install. Restore it first of all, so that whatever stops this run leaves it working.
# $2 is the program in it.
recover_swap() {
  if [ ! -e "$1" ] && [ ! -L "$1" ] && [ ! -L "$1.previous" ] && [ -f "$1.previous/$2" ]; then
    rename_to "$1.previous" "$1" && echo "Restored the previous install at $1 (an earlier install was interrupted)."
  fi
}

# Delete $1.previous, which the install at $1 replaced. This is the one place that deletes an install
# as a whole, as the 0.x scripts do. Only an install of a 0.x release, or one on macOS, comes here.
drop_previous() {
  [ -e "$1" ] || [ ! -e "$1.previous" ] ||
    fail "$1.previous is not a Rolecall install. Move it somewhere else, then run this again."
  rm -rf "$1.previous"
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

# Is there nothing at command $1, or the link that an install script makes there? Its whole text must
# be one that a script writes: the prefix as given, as cd and pwd give it or, by V1, with links followed.
may_replace_command() {
  [ -e "$1" ] || [ -L "$1" ] || return 0
  leads=$(readlink "$1") || return 1
  for dir in "$prefix/share" "$(CDPATH= cd -- "$prefix/share" 2>/dev/null && pwd)" "$(CDPATH= cd -- "$prefix/share" 2>/dev/null && pwd -P)"; do
    [ "$leads" != "$dir/rolecall/rolecall" ] || return 0
  done
  [ "$os" = darwin ] || return 1
  for dir in "${ROLECALL_APP_DIR:-/Applications}" /Applications "$HOME/Applications"; do
    [ "$leads" != "$(CDPATH= cd -- "$dir" 2>/dev/null && pwd)/Rolecall.app/Contents/MacOS/rolecall" ] || return 0
  done
  return 1
}

refuse_other_command() {
  may_replace_command "$1" || fail "$1 is not a link that this script made.
Nothing was changed. Move it somewhere else, then run this again."
}

# Point link $2 at $1 without a moment when $2 is missing (ln -sf unlinks, then creates). It may
# have been changed since refuse_other_command looked.
link_atomically() {
  may_replace_command "$2" && ln -s "$1" "$2.new.$$" && mv -f "$2.new.$$" "$2"
}

# The end of an install whose command $1 could not be made. $2 is the new program, which works.
fail_for_command() {
  fail "the new Rolecall is in place, but $1 may not start it, because it appeared or was changed while this ran, or could not be made.
If it is there, move it somewhere else. Then run this again. Until then, run $2."
}

# Exit and signal handler: if we are between the two renames put the previous install back, and
# remove what was staged and the temp dir.
cleanup() {
  [ -z "${swapping:-}" ] || undo_swap >&2 || echo "Your previous install is in $swapping.previous." >&2
  [ -z "${staged:-}" ] || discard_staged >&2
  [ -z "${mounted:-}" ] || hdiutil detach -quiet "$mounted" >/dev/null 2>&1 || true
  [ -z "${tmp:-}" ] || rm -rf "$tmp"
}

# Print launcher $1 as it is installed to start command $2.
launcher_text() {
  # Quote Exec per the FreeDesktop Desktop Entry Spec only when the path has spaces or
  # reserved characters, and point directly at $PREFIX/bin/rolecall so Wayland/systemd
  # launchers work even when ~/.local/bin is not in their default PATH.
  case "$2" in
    *[[:space:]\"\'\\\$]*)
      escaped=$(printf '%s' "$2" | sed 's/["\\$`]/\\&/g')
      exec_value="\"$escaped\""
      ;;
    *)
      exec_value="$2"
      ;;
  esac
  awk -v val="$exec_value" '/^Exec=/ { print "Exec=" val; next } { print }' "$1"
}

# Is the launcher or icon at $1 what the script installs from release folder $2, to start command $3?
asset_is_from() {
  [ ! -L "$1" ] && [ -f "$2/${1##*/}" ] || return 1
  case "$1" in
    *.desktop) launcher_text "$2/${1##*/}" "$3" | cmp -s - "$1" ;;
    *) cmp -s "$2/${1##*/}" "$1" ;;
  esac
}

# Have the desktop read the launchers and icons under prefix $1 again.
refresh_desktop() {
  if [ -d "$1/share/applications" ] && command -v update-desktop-database >/dev/null 2>&1; then
    update-desktop-database "$1/share/applications" >/dev/null 2>&1 || true
  fi
  if [ -d "$1/share/icons/hicolor" ] && command -v gtk-update-icon-cache >/dev/null 2>&1; then
    gtk-update-icon-cache -q -t -f "$1/share/icons/hicolor" >/dev/null 2>&1 || true
  fi
}

# Install the launcher and icon of the new release $2 under prefix $1, to start command $3. One that
# the previous release $4 did not install as it is now was edited, and stays with a note.
install_linux_desktop_assets() {
  for asset in "$1/share/applications/${app_id}.desktop" "$1/share/icons/hicolor/scalable/apps/${app_id}.svg"; do
    shipped="$2/${asset##*/}"
    [ -f "$shipped" ] || continue
    if { [ -e "$asset" ] || [ -L "$asset" ]; } && ! asset_is_from "$asset" "$4" "$3" && ! asset_is_from "$asset" "$2" "$3"; then
      echo "Left $asset in place because it was edited."
      continue
    fi
    mkdir -p "${asset%/*}"
    case "$asset" in
      *.desktop)
        launcher_text "$shipped" "$3" >"$asset"
        installed_entry=1
        ;;
      *) cp "$shipped" "$asset" ;;
    esac
    chmod 644 "$asset"
  done
  refresh_desktop "$1"
}

# The desktop launcher assets are installer-owned files that live outside the install
# directory. A nogui release carries none, so after a desktop-to-nogui switch the old entry
# would still be in the menu and fail, because nogui has no window. Remove the entry and icon
# the previous desktop release installed, but only if they are still what it installed; a
# file the Owner edited stays, with a note. $1 is the prefix, $2 the previous install directory
# (still on disk), which holds the entry and icon that release shipped, and $3 the command.
retire_linux_desktop_assets() {
  [ -f "$2/${app_id}.desktop" ] || [ -f "$2/${app_id}.svg" ] || return 0
  entry="$1/share/applications/${app_id}.desktop"
  if asset_is_from "$entry" "$2" "$3"; then
    rm -f "$entry"
    retired_entry=1
  elif [ -f "$entry" ]; then
    echo "Left $entry in place because it was edited. This variant has no desktop window, so it will not launch; delete it or point it at 'rolecall --browser'."
  fi
  icon="$1/share/icons/hicolor/scalable/apps/${app_id}.svg"
  ! asset_is_from "$icon" "$2" "$3" || rm -f "$icon"
  refresh_desktop "$1"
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
  mounted="$mount" # so that cleanup detaches it
  [ -x "$mount/Rolecall.app/Contents/MacOS/rolecall" ] || fail "the .dmg does not contain Rolecall.app"

  # Replace a previous install, but never delete a directory that is not a Rolecall app.
  if [ -e "$app_path" ] && [ ! -x "$app_path/Contents/MacOS/rolecall" ]; then
    fail "$app_path exists and is not a Rolecall app; remove it or set ROLECALL_APP_DIR"
  fi
  mkdir -p "$app_dir" "$bin_dir"
  recover_swap "$app_path" Contents/MacOS/rolecall
  # Stage beside the destination so the final step is a rename, and prove the new app runs
  # before the old one is touched.
  for dir in "$app_path" "$app_path.previous"; do
    refuse_user_data "$dir"
  done
  refuse_other_command "$bin_dir/rolecall"
  stage "$mount/Rolecall.app" "$app_path"
  [ -d "$staged/Contents/Resources/plugin" ] || fail "the .dmg's Rolecall.app has no bundled Plugin; the existing install was left alone"
  verify_runs "$staged/Contents/MacOS/rolecall" "Rolecall.app"
  drop_previous "$app_path"
  swap_into_place "$staged" "$app_path"
  staged=
  hdiutil detach -quiet "$mount" >/dev/null 2>&1 || true
  mounted=
  # Installed from a download the script verified, so skip the first-launch Gatekeeper prompt.
  if command -v xattr >/dev/null 2>&1; then
    xattr -dr com.apple.quarantine "$app_path" >/dev/null 2>&1 || true
  fi

  app_abs=$(CDPATH= cd -- "$app_path" && pwd)
  app_path="$app_abs"
  bin_abs=$(CDPATH= cd -- "$bin_dir" && pwd)
  link_atomically "$app_path/Contents/MacOS/rolecall" "$bin_abs/rolecall" ||
    fail_for_command "$bin_abs/rolecall" "$app_path/Contents/MacOS/rolecall"
  drop_previous "$app_path"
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
  legacy_entry="${XDG_DATA_HOME:-${HOME:-}/.local/share}/applications/$app_id.desktop"
  if [ -f "$legacy_entry" ]; then
    echo "The older launcher at $legacy_entry may hide /usr/share/applications/$app_id.desktop."
    echo "Use /usr/bin/rolecall, or move the older launcher out of that applications folder to keep a backup."
  fi
  legacy_bin=$(command -v rolecall || true)
  if [ -n "$legacy_bin" ] && [ "$legacy_bin" != /usr/bin/rolecall ]; then
    echo "Your PATH resolves rolecall to $legacy_bin. Use /usr/bin/rolecall and update your AI client to that path."
  fi
  if [ "$legacy_bin" != "${HOME:-}/.local/bin/rolecall" ] &&
      { [ -x "${HOME:-}/.local/bin/rolecall" ] || [ -L "${HOME:-}/.local/bin/rolecall" ]; }; then
    echo "The older command at ${HOME:-}/.local/bin/rolecall can take precedence on PATH. Use /usr/bin/rolecall in your terminal and AI client."
  fi
}

# The 0.x script put Rolecall in the home folder. Once the system package is installed and whole,
# that program is removed, so that AI clients do not keep starting it. Deleting is done by the new
# program (internal/oldinstall, ADR-0025), as the Owner and never through sudo.

# As for the tarball install, stop before anything if a Workspace is in the old program folder.
stop_for_old_workspace() {
  old_prefix=${ROLECALL_PREFIX:-${HOME:+$HOME/.local}}
  case "$old_prefix" in
    /*) ;;
    *) return 0 ;;
  esac
  for dir in "$old_prefix/share/rolecall" "$old_prefix/share/rolecall.previous" "$old_prefix/share/rolecall.new"; do
    refuse_user_data "$dir"
  done
}

has_old_install() {
  old_prefix=${ROLECALL_PREFIX:-${HOME:-}/.local}
  for old_path in "$old_prefix/share/rolecall" "$old_prefix/share/rolecall.previous" "$old_prefix/share/rolecall.new" \
    "$old_prefix/bin/rolecall" "$old_prefix/share/applications/$app_id.desktop" \
    "$old_prefix/share/icons/hicolor/scalable/apps/$app_id.svg"; do
    if [ -e "$old_path" ] || [ -L "$old_path" ]; then return 0; fi
  done
  return 1
}

# The clean-up runs only after an install that worked. Say what that means for an older Rolecall. It
# says nothing about the new one: a package manager can install it whole and still report an error.
say_old_install_stays() {
  ! has_old_install || echo "Nothing was removed: the clean-up of the older Rolecall in your home folder was skipped."
}

remove_old_linux_install() {
  # As root, there is no telling whose files are whose.
  if [ "$(id -u)" = 0 ]; then
    if [ -n "${SUDO_USER:-}" ] || has_old_install; then
      echo "Nothing was removed: an older Rolecall in a home folder is never removed as root. Run this again as yourself, without sudo."
    fi
    return 0
  fi
  old_prefix=${ROLECALL_PREFIX:-${HOME:-}/.local}
  old_entry="$old_prefix/share/applications/$app_id.desktop"
  old_icon="$old_prefix/share/icons/hicolor/scalable/apps/$app_id.svg"
  had_entry=
  had_icon=
  [ ! -f "$old_entry" ] || had_entry=1
  [ ! -f "$old_icon" ] || had_icon=1
  /usr/bin/rolecall old-install remove ||
    echo "The older Rolecall could not be dealt with. Run this again; /usr/bin/rolecall is installed."
  if { [ -n "$had_entry" ] && [ ! -e "$old_entry" ]; } || { [ -n "$had_icon" ] && [ ! -e "$old_icon" ]; }; then
    refresh_desktop "$old_prefix"
  fi
}

# ".." after a link can mean the folder the link is in, or the one it leads to, so a path with
# one is not guessed at.
clear_path() {
  walked=.
  case "$1" in /*) walked= ;; esac
  passed_link=
  rest=$1/
  while [ -n "$rest" ]; do
    part=${rest%%/*}
    rest=${rest#*/}
    case "$part" in
      "" | .) ;;
      ..)
        [ -z "$passed_link" ] || return 1
        walked=$walked/.. ;;
      *)
        walked=$walked/$part
        [ ! -L "$walked" ] || passed_link=1 ;;
    esac
  done
}

# Where the install without a window goes, worked out once. Links on the way, such as ~/.local/bin
# into a dotfiles folder, are followed here, and the script and the new program then use these real
# folders, so they cannot mean different ones. $1 is the prefix.
find_real_folders() {
  clear_path "$1" || fail "$1 has .. after a link, so it could mean two different folders.
Nothing was changed. Set ROLECALL_PREFIX to the folder itself, then run this again."
  mkdir -p "$1/share" "$1/bin"
  share_dir=$(CDPATH= cd -P -- "$1/share" && pwd -P)
  link_dir=$(CDPATH= cd -P -- "$1/bin" && pwd -P)
  # A name that ends in a line break is cut short above.
  [ "$share_dir" -ef "$1/share" ] && [ "$link_dir" -ef "$1/bin" ] ||
    fail "it could not be told where $1 leads. Nothing was changed."
  home_dir="$share_dir/rolecall"
}

# In one folder, the command and the program folder would have one name.
refuse_one_folder() {
  ! [ "$1" -ef "$2" ] || fail "$1 and $2 are one folder, so the command and the program would have one name.
Nothing was changed. Make them two folders, or set ROLECALL_PREFIX to another folder, then run this again."
}

# After a checked update, delete the previous install file by file, and the launcher of a 0.x
# desktop install. $1 is the prefix, $2 the new install.
tidy_previous_install() {
  old_entry="$1/share/applications/${app_id}.desktop"
  had_entry=
  [ ! -f "$old_entry" ] || had_entry=1
  "$2/rolecall" old-install tidy "$share_dir" "$link_dir" ||
    echo "Part of the previous install could not be removed. Run this again."
  if [ -n "$had_entry" ] && [ ! -e "$old_entry" ]; then
    retired_entry=1
    refresh_desktop "$1"
  fi
}

# Only a 0.x release may replace the whole program folder. The release build writes its version
# without a v, and other builds with one. A program that names no version is believed to be what its
# tag says. $1 is the new program, which runs here.
refuse_unlisted_release() {
  says=$("$1" --version 2>/dev/null) || says=
  case "$says" in
    "rolecall 0."* | "rolecall v0."*) return 0 ;;
    "rolecall "*) ;;
    *) case "$version" in v0.*) return 0 ;; esac ;;
  esac
  fail "this release has no list of released files, so an update could not tell your files from its own.
Nothing was changed. For a 0.x release from a mirror, set ROLECALL_VERSION to its tag."
}

# Note what this release puts in its folder, so that the next update knows which files are its.
list_installed_files() {
  (cd "$1" && find . -type f -exec sha256sum {} +) >"$tmp/listed" || fail "could not list the files of the new release"
  sed 's|  \./|  |' "$tmp/listed" >"$1/installed-files.txt"
}

# A system package is in place, from a first install or an update. What must follow both goes here.
after_linux_package() {
  remove_old_linux_install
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
  stop_for_old_workspace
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
  if [ "$status" = 93 ]; then # update_step_script said why
    say_old_install_stays
    fail "nothing was installed"
  fi
  outcome="Now:"
  read_installed
  if [ "$status" != 0 ] || [ "$health" != good ] || [ "$have" != "$target" ]; then
    say_old_install_stays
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
  mounted=
  checked=
  # A signal exits through the EXIT trap, so cleanup runs once and the script stops.
  trap cleanup EXIT
  trap 'exit 129' HUP
  trap 'exit 130' INT
  trap 'exit 143' TERM

  version="${ROLECALL_VERSION:-latest}"
  if [ -n "${ROLECALL_BASE_URL:-}" ]; then
    base="$ROLECALL_BASE_URL"
  else
    if [ "$version" = latest ]; then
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
  link_dir=$bin_dir

  echo "Downloading $archive ($version)..."
  download "$base/$archive" "$tmp/$archive" || fail "could not download $base/$archive"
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
  # -o: unpacked by root, the files are root's, not those of the account that built the release.
  tar -xozf "$tmp/$archive" -C "$tmp/extract"
  [ -f "$tmp/extract/rolecall" ] || fail "archive does not contain the rolecall executable"
  [ -d "$tmp/extract/plugin" ] || fail "archive does not contain the bundled plugin"
  chmod 755 "$tmp/extract/rolecall"

  # On Linux, a release that lists its files updates by deleting only those, and internal/oldinstall
  # decides what may go. A 0.x release has no list, and replaces its whole folder as it always did.
  if [ "$os" = linux ] && [ -f "$tmp/extract/old-install-files.txt" ]; then
    checked=1
    find_real_folders "$prefix"
  else
    mkdir -p "$prefix/share" "$bin_dir"
  fi
  refuse_one_folder "$prefix/bin" "$prefix/share"
  recover_swap "$home_dir" rolecall
  [ -z "$checked" ] || list_installed_files "$tmp/extract"
  for dir in "$home_dir" "$home_dir.previous" "$home_dir.new"; do
    refuse_user_data "$dir"
  done
  [ -n "$checked" ] || refuse_other_command "$bin_dir/rolecall"

  # Stage on the destination filesystem so the swap is a rename, and prove the new binary
  # runs before the old install is touched.
  stage "$tmp/extract" "$home_dir"
  verify_runs "$staged/rolecall" "rolecall"
  if [ -n "$checked" ]; then
    "$staged/rolecall" old-install check "$share_dir" "$link_dir" || exit 1
    # Clear what an earlier update that was stopped left.
    "$staged/rolecall" old-install tidy "$share_dir" "$link_dir" || exit 1
  elif [ "$os" = linux ]; then
    refuse_unlisted_release "$staged/rolecall"
  fi
  # Replace a previous install, but never a directory rolecall did not create.
  if [ -e "$home_dir" ] && [ ! -f "$home_dir/rolecall" ]; then
    fail "$home_dir exists and is not a rolecall install; remove it or set ROLECALL_PREFIX"
  fi
  [ -n "$checked" ] || drop_previous "$home_dir"
  swap_into_place "$staged" "$home_dir"
  staged=

  home_abs=$(CDPATH= cd -- "$home_dir" && pwd)
  bin_abs=$(CDPATH= cd -- "$link_dir" && pwd)
  # Report only what this run did: an entry left by an earlier install does not count.
  installed_entry=0
  retired_entry=0
  if [ -n "$checked" ]; then
    "$home_abs/rolecall" old-install link "$share_dir" "$link_dir" ||
      fail_for_command "$bin_abs/rolecall" "$home_abs/rolecall"
    tidy_previous_install "$prefix" "$home_abs"
  else
    link_atomically "$home_abs/rolecall" "$bin_abs/rolecall" ||
      fail_for_command "$bin_abs/rolecall" "$home_abs/rolecall"
    if [ "$os" = "linux" ]; then
      if [ -f "$home_abs/${app_id}.desktop" ] || [ -f "$home_abs/${app_id}.svg" ]; then
        install_linux_desktop_assets "$prefix" "$home_abs" "$bin_abs/rolecall" "$home_dir.previous"
      else
        retire_linux_desktop_assets "$prefix" "$home_dir.previous" "$bin_abs/rolecall"
      fi
    fi
    drop_previous "$home_dir"
  fi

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